package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"gad/internal/config"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/plancopy"
	"gad/internal/store"
)

// After each save, gad copies the plans that changed to the plans repo that the repo's config names, and commits there
// (internal/plancopy). A copy that fails never fails the save: gad warns, and the next copy has what was missed.

// saved is what a command's saves leave to do once it's done.
type saved struct {
	db    string   // the database saved to; "" when nothing was
	plans []string // the plans the saves touched
	first bool     // the save stored the repo's first plan
}

// copier copies the plans of the repo gad is run in, from the open database at dbPath. It's nil without a plans repo, and for
// a database named with --db, which is usually a scratch one.
func (env Env) copier(st *store.Store, dbPath string) *plancopy.Copier {
	if env.Config == nil || env.Config.PlansRepo == "" {
		return nil
	}
	path, err := filepath.Abs(dbPath)
	if err != nil {
		return nil
	}
	if ours, err := filepath.Abs(env.Config.DBPath); err != nil || ours != path {
		return nil
	}
	r := env.repoAt(env.Config.RepoRoot)
	if r.Name == "" {
		return nil
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	_, host, _, _, _ := env.provenance("")
	return &plancopy.Copier{
		Dir: env.Config.PlansRepo, Repos: []string{r.Name, r.Folder}, Checkout: env.Config.RepoRoot, Plans: "plans",
		DB: plancopy.Database{Path: tildeHome(path, env.Getenv("HOME")), Host: host}, Store: st,
	}
}

// afterSave copies what a command saved. The command's output is already printed.
func (env Env) afterSave() {
	if env.saved == nil || env.saved.db == "" {
		return
	}
	env.warnBig()
	if env.Config == nil {
		return
	}
	if env.Config.PlansRepo == "" {
		if env.saved.first && env.Config.RepoRoot != "" {
			fmt.Fprintf(env.Stderr, "gad: this repo's plans are only in the database: for a copy in a git repo, set plans.repo in %s, and run gad sync copy\n", //nolint:errcheck // stderr: nowhere left to report a failed write
				filepath.Join(env.Config.RepoRoot, config.RepoDir, config.FileName))
		}
		return
	}
	st, err := openExisting(env, env.saved.db)
	if err != nil {
		warnf(env, "saved, but the copy in the plans repo failed: %v", err)
		return
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	if c := env.copier(st, env.saved.db); c != nil {
		env.copyNow(c)
	}
}

// maxPlan is the size of a plan's markdown that an agent can still read whole. A git hook kept plans under it while they
// were committed here.
const maxPlan = 100 << 10

// warnBig warns of a plan that the command's saves made bigger than maxPlan: it should go on in a new plan.
func (env Env) warnBig() {
	st, err := openExisting(env, env.saved.db)
	if err != nil {
		return
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	ctx := context.Background()
	_ = st.View(ctx, func(tx *store.Tx) error {
		for _, id := range env.saved.plans {
			doc, err := tx.LoadByID(ctx, id)
			if err != nil {
				continue // deleted
			}
			version, err := tx.PlanVersion(ctx, id)
			if err != nil {
				continue
			}
			if n := len(mdplan.RenderAt(doc, version)); n > maxPlan {
				warnf(env, "plan %s is %d KB, over the %d KB that an agent can read whole. Go on in a new plan: /plan-spinoff replace", doc.Plan.Slug, n>>10, maxPlan>>10)
			}
		}
		return nil
	})
}

// pusher pushes the plans repo, after gitleaks with the code repo's config, if it has one.
func (env Env) pusher() *plancopy.Pusher {
	p := &plancopy.Pusher{Dir: env.Config.PlansRepo}
	if c := filepath.Join(env.Config.RepoRoot, ".gitleaks.toml"); env.Config.RepoRoot != "" {
		if _, err := os.Stat(c); err == nil {
			p.Config = c
		}
	}
	return p
}

// pushLater has another gad push the plans repo in a while, with what's committed by then. Nothing waits for it.
func (env Env) pushLater() {
	if env.Spawn != nil {
		if err := env.Spawn([]string{"sync", "copy", "--push", "--later"}); err != nil {
			warnf(env, "the plans repo isn't pushed: %v", err)
		}
	}
}

// spawn starts gad with args, apart from this one, which doesn't wait for it to end.
func spawn(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, args...)                    //nolint:gosec // gad itself, with gad's own arguments
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // a Ctrl-C to this one doesn't stop it
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() //nolint:errcheck // in gad serve, so that it isn't left a zombie; nobody reads how it ended
	return nil
}

// copyNow copies what changed, and warns of what it couldn't. It returns the problem, "" when there's none.
func (env Env) copyNow(c *plancopy.Copier) string {
	ctx := context.Background()
	res, err := c.Copy(ctx, plancopy.Options{})
	if err != nil {
		warnf(env, "saved, but the copy in the plans repo failed, and gad tries again after the next save: %v", err)
		return err.Error()
	}
	for _, k := range res.Kept {
		warnf(env, "not copied to %s: %s", c.Dir, k)
	}
	if res.Commit != "" || env.pusher().PushProblem(ctx) != "" {
		env.pushLater()
	}
	return strings.Join(res.Kept, "\n")
}

// copyWatch is what the page shows of the copy: gad serve copies after its own saves, and looks now and then at how the
// copies of other commands went.
type copyWatch struct {
	env     Env
	c       *plancopy.Copier
	mu      sync.Mutex
	problem string // the copy's
	pushed  string // the push's
	at      time.Time
}

const copyLook = 10 * time.Second

// pushDelay is how long gad waits after a save before it pushes, so that the saves of a minute become one push.
const pushDelay = 20 * time.Second

func (w *copyWatch) saved([]string) {
	problem := w.env.copyNow(w.c)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.problem, w.at = problem, time.Now()
}

// Problem says what's wrong with the copy, or with its push: "" when nothing is.
func (w *copyWatch) Problem(ctx context.Context) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if time.Since(w.at) > copyLook {
		w.problem, w.at = w.c.Problem(ctx), time.Now()
		w.pushed = w.env.pusher().PushProblem(ctx)
	}
	switch {
	case w.problem != "":
		return "The plans are saved, but not all of them are copied to the plans repo: " + w.problem
	case w.pushed != "":
		return "The plans are copied to the plans repo, but it isn't pushed: " + w.pushed
	}
	return ""
}

// runSyncCopy copies every plan of the repo to the plans repo, and starts the copy in a new one.
func runSyncCopy(env Env, args []string) int {
	fs := newFlagSet(env, "gad sync copy")
	dbPath := dbFlag(env, fs)
	takeOver := fs.Bool("take-over", false, "copy into a plans repo that another database wrote, and over what others committed there")
	push := fs.Bool("push", false, "then push the plans repo, after the checks")
	later := fs.Bool("later", false, "with --push: what gad runs after a save, which waits a while for more, and only pushes")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "sync copy: takes no arguments")
	}
	switch {
	case env.Config == nil || env.Config.RepoRoot == "":
		return fail(env, "sync copy: no repo config here. Make one with gad config init --repo, and set plans.repo in it")
	case env.Config.PlansRepo == "":
		return fail(env, "sync copy: plans.repo isn't set in %s: give it the git repo to copy this repo's plans to", filepath.Join(env.Config.RepoRoot, config.RepoDir, config.FileName))
	}
	ctx := context.Background()
	if *later {
		if !*push {
			return usageError(env, "sync copy: --later goes with --push")
		}
		if _, err := env.pusher().Later(ctx, pushDelay); err != nil {
			return fail(env, "sync copy: %v", err)
		}
		return ExitOK
	}
	st, err := openExisting(env, *dbPath)
	if errors.Is(err, errNoDB) {
		return fail(env, "sync copy: no database at %s", *dbPath)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	c := env.copier(st, *dbPath)
	if c == nil {
		return fail(env, "sync copy: copies only the database in the config, %s, and the plans of a git repo", env.Config.DBPath)
	}
	res, err := c.Copy(ctx, plancopy.Options{All: true, TakeOver: *takeOver})
	if err != nil {
		return fail(env, "sync copy: %v", err)
	}
	out := struct {
		plancopy.Result
		Pushed *plancopy.Pushed `json:"pushed"`
	}{Result: res}
	if *push {
		p, err := env.pusher().Push(ctx)
		if err != nil {
			return fail(env, "sync copy: copied, but not pushed: %v", err)
		}
		if p.Problem != "" {
			warnf(env, "copied, but not pushed: %s", p.Problem)
		}
		out.Pushed = &p
	} else if res.Commit != "" {
		env.pushLater()
	}
	for _, k := range res.Kept {
		warnf(env, "not copied: %s", k)
	}
	for _, m := range res.Missing {
		warnf(env, "not copied: %s isn't in this checkout. Run gad sync copy in the one that has it", m)
	}
	return output(env, encodeIndented(out))
}

// manifestAt is the manifest of the plans repo that dir is in, nil when it's in no such repo.
func (env Env) manifestAt(dir string) (*plancopy.Manifest, error) {
	r := env.repoAt(dir)
	if r.Worktree == "" {
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(r.Worktree, plancopy.ManifestName)); err != nil {
		return nil, nil //nolint:nilerr // not a plans repo
	}
	return plancopy.ReadManifest(r.Worktree)
}

// storedNew finishes storing a new plan from a file or an object in dir. One from a plans repo gets the repo and the status it
// had, so a lost database can be rebuilt from there.
func storedNew(ctx context.Context, tx *store.Tx, env Env, planID, dir string) error {
	m, err := env.manifestAt(dir)
	if err != nil {
		return err
	}
	if m != nil {
		known := false
		for _, p := range m.Plans {
			known = known || p.ID == planID
		}
		if !known { // a file from before the copy, such as an archive's: closed, since gad didn't copy it
			if err := tx.SetPlanOrigin(ctx, planID, m.Repo, "", ""); err != nil {
				return err
			}
			warnf(env, "plan %s isn't in %s, so it was closed before gad kept copies here: stored as archived", planID, plancopy.ManifestName)
			_, err := tx.SetPlanStatus(ctx, planID, plan.PlanArchived)
			return err
		}
		for _, p := range m.Plans {
			if p.ID != planID {
				continue
			}
			if err := tx.SetPlanOrigin(ctx, planID, m.Repo, p.Branch, ""); err != nil {
				return err
			}
			if p.Status == "" || p.Status == plan.PlanActive {
				return nil
			}
			if !p.Status.Valid() {
				return fmt.Errorf("%s: plan %s has the status %q, which gad doesn't know", plancopy.ManifestName, planID, p.Status)
			}
			_, err := tx.SetPlanStatus(ctx, planID, p.Status)
			return err
		}
	}
	if err := setOrigin(ctx, tx, env, planID, dir); err != nil || env.saved == nil {
		return err
	}
	names := env.repoNames(false)
	ids, err := tx.PlanIDs(ctx, names...)
	env.saved.first = env.saved.first || len(names) > 0 && len(ids) == 1
	return err
}

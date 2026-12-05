// Package plancopy keeps a copy of a repo's plans in a separate git repo, the plans repo: each plan's markdown, its status,
// and its files. The database stays what gad reads. The copy is for reading, for git history, and for rebuilding a lost
// database.
package plancopy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// ManifestName is the file in a plans repo that says whose plans it has, and what their markdown doesn't: their status.
const ManifestName = "gad.json"

const (
	stateName = "gad-copy.json" // in the plans repo's git directory, so it's this clone's alone
	lockName  = "gad-copy.lock" // beside it
	lockWait  = 30 * time.Second
	gitWait   = 60 * time.Second // for one copy's git commands together
)

// Manifest is gad.json.
type Manifest struct {
	About    string          `json:"about"`
	Repo     string          `json:"repo"`     // the code repo the plans are for, as gad names it
	Database Database        `json:"database"` // the one that wrote here last
	Plans    map[string]Plan `json:"plans"`    // by slug
}

// Database is a gad database: the ID of its first change, which a restored backup keeps, and where it is.
type Database struct {
	ID   string `json:"id"`
	Path string `json:"path"` // the home directory as ~
	Host string `json:"host"`
}

// Plan is what a plan's markdown doesn't say.
type Plan struct {
	ID     string          `json:"id"`
	Status plan.PlanStatus `json:"status"`
	Branch string          `json:"branch,omitempty"` // where it was first stored
}

const about = "Written by gad, which keeps a copy of these plans here. To change a plan, use gad: an edit here is kept, but gad doesn't read it until you run `gad sync push <file>`."

// ReadManifest reads the manifest of the plans repo at dir: nil when it has none.
func ReadManifest(dir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, ManifestName)) //nolint:gosec // a fixed name in the user's plans repo
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s isn't what gad writes: %w", filepath.Join(dir, ManifestName), err)
	}
	if m.Repo == "" {
		return nil, fmt.Errorf("%s isn't what gad writes: it names no repo", filepath.Join(dir, ManifestName))
	}
	return &m, nil
}

// state is what this clone of the plans repo has from the database.
type state struct {
	Database string             `json:"database"`
	Plans    map[string]int64   `json:"plans"`             // plan ID -> its last change that's copied
	Written  map[string]written `json:"written"`           // path -> what gad last wrote there
	Pending  []string           `json:"pending,omitempty"` // paths gad removed that aren't committed yet
	Problem  string             `json:"problem"`           // why the last copy wasn't complete
}

type written struct {
	Hash string `json:"hash"`
	From string `json:"from,omitempty"` // the checkout a plan's file came from
}

// Copier copies one code repo's plans.
type Copier struct {
	Dir      string       // the plans repo
	Repos    []string     // the code repo's names: its remote's, and its folder's
	Checkout string       // the checkout to take plans' files from
	Plans    string       // the plans directory in it
	DB       Database     // without its ID
	Store    *store.Store // the database
}

// Options is how to copy.
type Options struct {
	// All looks at every plan and its files, and not only at plans that changed. It also starts the copy in a plans repo that
	// has none.
	All bool
	// TakeOver copies into a plans repo that another database wrote, and over what someone else committed there.
	TakeOver bool
}

// Result is what a copy did.
type Result struct {
	Dir     string   `json:"dir"`
	Repo    string   `json:"repo"`
	Plans   int      `json:"plans"`   // plans of the repo
	Changed []string `json:"changed"` // files it changed there
	Kept    []string `json:"kept"`    // files it left alone, each with why
	Missing []string `json:"missing"` // plans' files that aren't there, nor in this checkout
	Commit  string   `json:"commit"`  // "" when nothing changed
}

// work is one copy under way.
type work struct {
	*Copier
	opts    Options
	ctx     context.Context
	root    *os.Root
	st      state
	res     Result
	touched []string        // paths to commit, changed now or by a copy that didn't get to its commit
	first   bool            // nothing has been copied here before
	partly  map[string]bool // plans with a file it kept, which the next copy tries again
	held    bool            // a path was left out of the commit: no plan counts as copied
	others  []string        // the paths someone staged other text for, left out of the commit
}

type source struct {
	store.CopyPlan
	doc     plan.Document
	version string
	changed bool
}

// Copy writes what changed since the last copy, and commits it.
func (c *Copier) Copy(ctx context.Context, opts Options) (res Result, err error) {
	ctx, cancel := context.WithTimeout(ctx, lockWait+gitWait)
	defer cancel()
	gitDir, err := c.check(ctx)
	if err != nil {
		return Result{}, err
	}
	release, err := lock(ctx, filepath.Join(gitDir, lockName))
	if err != nil {
		return Result{}, err
	}
	defer release()

	w := &work{Copier: c, opts: opts, ctx: ctx, res: Result{Dir: c.Dir, Repo: c.Repos[0], Changed: []string{}, Kept: []string{}, Missing: []string{}}}
	statePath := filepath.Join(gitDir, stateName)
	if w.st, err = readState(statePath); err != nil {
		return Result{}, err
	}
	// After the lock, so that the last of several copies has the newest plans.
	m, err := ReadManifest(c.Dir)
	if err != nil {
		return Result{}, err
	}
	db := c.DB
	var all []store.CopyPlan
	var plans []source
	err = c.Store.View(ctx, func(tx *store.Tx) error {
		if db.ID, err = tx.DatabaseID(ctx); err != nil {
			return err
		}
		if w.st.Database != db.ID {
			w.st.Database, w.st.Plans = db.ID, map[string]int64{}
		}
		if all, err = tx.CopyPlans(ctx); err != nil {
			return err
		}
		for _, p := range all {
			if p.Repo == nil || !slices.Contains(c.Repos, *p.Repo) {
				continue
			}
			s := source{CopyPlan: p, changed: opts.All || opts.TakeOver || w.st.Plans[p.ID] != p.Change}
			if s.changed {
				if s.doc, err = tx.LoadByID(ctx, p.ID); err != nil {
					return err
				}
				if s.version, err = tx.PlanVersion(ctx, p.ID); err != nil {
					return err
				}
			}
			plans = append(plans, s)
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	if err := c.mayWrite(m, db, opts); err != nil {
		return Result{}, err
	}
	w.res.Plans, w.first = len(plans), m == nil

	defer func() {
		w.st.Problem = ""
		if err != nil {
			w.st.Problem = err.Error()
		} else if len(w.res.Kept) > 0 {
			w.st.Problem = strings.Join(w.res.Kept, "\n")
		}
		if serr := writeState(statePath, w.st); err == nil {
			err = serr
		}
	}()
	if w.root, err = openRoot(c.Dir); err != nil {
		return w.res, err
	}
	defer w.root.Close() //nolint:errcheck // each write is already closed
	if err := w.write(m, db, all, plans, statePath); err != nil {
		return w.res, err
	}
	if err := w.commit(message(w.touched, plans)); err != nil {
		return w.res, err
	}
	w.st.Pending = nil
	for _, p := range plans {
		if !w.partly[p.ID] && !w.held {
			w.st.Plans[p.ID] = p.Change
		} else if p.changed {
			delete(w.st.Plans, p.ID) // an older checkpoint would say it's copied
		}
	}
	return w.res, nil
}

// write writes the plans that changed, their files and the manifest, and takes away the markdown of plans that are gone.
func (w *work) write(m *Manifest, db Database, all []store.CopyPlan, plans []source, statePath string) error {
	next := Manifest{About: about, Repo: w.Repos[0], Database: db, Plans: map[string]Plan{}}
	if m != nil {
		maps.Copy(next.Plans, m.Plans)
	}
	stored, files := map[string]string{}, map[string]bool{} // files: each artifact's file copied, true, or kept, false
	w.partly = map[string]bool{}
	w.touched = append(w.touched, w.st.Pending...) // removed by a copy whose commit failed
	for _, p := range all {
		stored[p.ID] = p.Slug
	}
	for slug, p := range next.Plans { // deleted, or renamed
		now, ok := stored[p.ID]
		if ok && now == slug {
			continue
		}
		if !ok && m.Database.ID != db.ID {
			continue // a plan that this database never had
		}
		if err := w.remove(slug + ".md"); err != nil {
			return err
		}
		delete(next.Plans, slug)
	}
	for _, p := range plans {
		next.Plans[p.Slug] = Plan{ID: p.ID, Status: p.Status, Branch: deref(p.Branch)}
		if !p.changed {
			continue
		}
		kept := len(w.res.Kept)
		if err := w.markdown(p); err != nil {
			return err
		}
		partly := false
		for _, a := range p.doc.Artifacts {
			if plan.IsURL(a.Target) {
				continue
			}
			if done, ok := files[a.Target]; ok { // another plan's too: kept for it, kept for this one
				partly = partly || !done
				continue
			}
			before := len(w.res.Kept)
			if err := w.file(a.Target); err != nil {
				return err
			}
			files[a.Target] = len(w.res.Kept) == before
		}
		// Not copied yet: the next copy looks again, once the file is put right.
		w.partly[p.ID] = partly || len(w.res.Kept) > kept
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(next); err != nil {
		return err
	}
	if err := w.put(ManifestName, b.Bytes(), ""); err != nil {
		return err
	}
	if _, err := w.root.Stat(".gitignore"); errors.Is(err, fs.ErrNotExist) {
		// `gad sync push` leaves its working files beside a plan.
		if err := w.put(".gitignore", []byte("*.gad.json\n*.gad.base.json\n"), ""); err != nil {
			return err
		}
	}
	// Before the commit: if gad stops there, the next copy must know these files for its own.
	return writeState(statePath, w.st)
}

// markdown writes a plan's markdown, unless someone else changed the copy.
func (w *work) markdown(p source) error {
	name := p.Slug + ".md"
	now, err := w.read(name)
	if err != nil {
		return err
	}
	want := mdplan.RenderAt(p.doc, p.version)
	if now != nil {
		if bytes.Equal(now, mdplan.RenderAt(p.doc, mdplan.Version(now))) { // only the version differs, if anything
			want = now
		} else if ok, err := w.mayReplace(name, now); err != nil {
			return err
		} else if !ok && !w.wasPlan(p.ID, now) {
			w.keep(name, "someone changed it in the plans repo. To put the change in the plan, run gad sync push %s. To drop it, "+
				"restore the file with git, or commit it and run gad sync copy --take-over", filepath.Join(w.Dir, name))
			return nil
		}
	}
	return w.put(name, want, "")
}

// mayReplace reports whether the copy's text is gad's own, or is safe in git when the user said to write over it.
func (w *work) mayReplace(name string, now []byte) (bool, error) {
	if w.st.Written[name].Hash == hash(now) {
		return true, nil
	}
	if w.opts.TakeOver || w.first && w.opts.All {
		return w.committed(name)
	}
	return false, nil
}

// wasPlan reports whether now is the plan as it was at the version that now names: the copy of a clone that gad hasn't
// written in, or that gad stopped in before it noted what it wrote.
func (w *work) wasPlan(id string, now []byte) bool {
	at := mdplan.Version(now)
	if at == "" {
		return false
	}
	var doc plan.Document
	err := w.Store.View(w.ctx, func(tx *store.Tx) (err error) { doc, err = tx.PlanAtVersion(w.ctx, id, at); return err })
	return err == nil && mdplan.Unedited(now, doc, at)
}

// committed reports whether git has the file as it is now.
func (w *work) committed(name string) (bool, error) {
	if _, err := w.git("ls-files", "--error-unmatch", "--", name); err != nil {
		return false, nil //nolint:nilerr // git doesn't know the file
	}
	out, err := w.git("status", "--porcelain", "--", name)
	return out == "", err
}

// file copies one of a plan's files from the checkout. Another checkout can have an older one, so what's there is written
// over only when this one is known to be newer.
func (w *work) file(target string) error {
	if msg := checkTarget(target); msg != "" {
		w.keep(target, "%s", msg)
		return nil
	}
	there, err := w.read(target)
	if err != nil {
		return err
	}
	src := filepath.Join(w.Checkout, filepath.FromSlash(w.Plans), filepath.FromSlash(target))
	ours, err := w.readCheckout(target)
	if err != nil {
		w.keep(target, "can't read %s: %v", src, err)
		return nil
	}
	if ours == nil {
		if there == nil {
			w.res.Missing = append(w.res.Missing, target)
		} else if hash(there) == w.st.Written[target].Hash {
			w.touched = append(w.touched, target) // perhaps not committed yet
		}
		return nil
	}
	if there == nil || bytes.Equal(there, ours) {
		return w.put(target, ours, w.Checkout)
	}
	// What the copy had before is an older version, from a checkout that's behind.
	if old, err := w.had(w.Dir, target, ours); err != nil || old {
		return err
	}
	newer := w.st.Written[target] == written{hash(there), w.Checkout}
	if !newer { // this branch had what's there now, and went on from it
		if newer, err = w.had(w.Checkout, path.Join(w.Plans, target), there); err != nil {
			return err
		}
	}
	if !newer && w.opts.TakeOver {
		if newer, err = w.committed(target); err != nil {
			return err
		}
	}
	if !newer {
		w.keep(target, "it differs from %s, and gad can't tell which is newer. Make them the same, or run gad sync copy --take-over to copy this one", src)
		return nil
	}
	return w.put(target, ours, w.Checkout)
}

// checkTarget says why a plan's file can't be in the plans repo, or returns "".
func checkTarget(target string) string {
	if strings.HasPrefix(target, ".") || strings.Contains(target, "/.") || !strings.Contains(target, "/") || path.Clean(target) != target {
		return "gad keeps only files in a folder, such as notes/, and no hidden ones"
	}
	return ""
}

// had reports whether a commit of the branch checked out in dir has name with this text.
func (w *work) had(dir, name string, text []byte) (bool, error) {
	blob, err := gitrepo.Run(w.ctx, dir, text, "hash-object", "--stdin")
	if err != nil {
		return false, err
	}
	if _, err := gitrepo.Run(w.ctx, dir, nil, "rev-parse", "--verify", "-q", "HEAD"); err != nil {
		return false, nil //nolint:nilerr // no commits yet
	}
	if _, err := gitrepo.Run(w.ctx, dir, nil, "cat-file", "-e", blob); err != nil {
		return false, nil //nolint:nilerr // the repo never had this text, and log refuses an object it doesn't know
	}
	out, err := gitrepo.Run(w.ctx, dir, nil, "log", "-1", "--format=%H", "--find-object="+blob, "HEAD", "--", name)
	return out != "", err
}

// maxFile is the largest file of a plan that's copied.
const maxFile = 10 << 20

// readCheckout reads a plan's file in the checkout: nil when it isn't there. os.Root refuses a path that leaves the checkout.
func (w *work) readCheckout(target string) ([]byte, error) {
	root, err := os.OpenRoot(w.Checkout)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // opened for reading
	name := path.Join(w.Plans, target)
	info, err := root.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it isn't a regular file")
	}
	if info.Size() > maxFile {
		return nil, fmt.Errorf("it's %d MB, and the limit is %d", info.Size()>>20, maxFile>>20)
	}
	b, err := root.ReadFile(name)
	if b == nil && err == nil {
		b = []byte{}
	}
	return b, err
}

func (w *work) keep(name, format string, args ...any) {
	w.res.Kept = append(w.res.Kept, name+": "+fmt.Sprintf(format, args...))
}

// read reads a file of the plans repo: nil when it isn't there.
func (w *work) read(name string) ([]byte, error) {
	b, err := w.root.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if b == nil && err == nil {
		b = []byte{}
	}
	return b, err
}

// put writes a file of the plans repo, if it differs. A rename puts it in place, so a reader never sees half of one.
func (w *work) put(name string, data []byte, from string) error {
	now, err := w.read(name)
	if err != nil {
		return err
	}
	if now == nil || !bytes.Equal(now, data) {
		if err := w.realDirs(name); err != nil {
			return err
		}
		if err := w.root.MkdirAll(path.Dir(name), 0o755); err != nil { //nolint:gosec // files the user reads
			return err
		}
		tmp := path.Join(path.Dir(name), "."+path.Base(name)+".gad.json") // ignored by git, if gad stops here
		if err := w.writeNew(tmp, data); err != nil {
			return err
		}
		if err := w.root.Rename(tmp, name); err != nil {
			w.root.Remove(tmp) //nolint:errcheck // the rename's error says more
			return err
		}
	}
	w.st.Written[name] = written{hash(data), from}
	w.touched = append(w.touched, name)
	return nil
}

// realDirs refuses a path whose folders in the plans repo include a link, which could lead into .git.
func (w *work) realDirs(name string) error {
	for dir := path.Dir(name); dir != "." && dir != "/"; dir = path.Dir(dir) {
		fi, err := w.root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s: its folder %s is a link, and gad writes only in the plans repo's own folders", name, dir)
		}
	}
	return nil
}

// writeNew writes a file that it makes itself, so it never writes through a link left in its place.
func (w *work) writeNew(name string, data []byte) error {
	if err := w.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) { // left by a copy that stopped
		return err
	}
	f, err := w.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // files the user reads
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()           //nolint:errcheck // the write's error says more
		w.root.Remove(name) //nolint:errcheck // as above
		return err
	}
	return f.Close()
}

// remove takes a plan's markdown away, unless someone else changed it.
func (w *work) remove(name string) error {
	now, err := w.read(name)
	if err != nil {
		return err
	}
	if now != nil {
		if ok, err := w.mayReplace(name, now); err != nil {
			return err
		} else if !ok {
			w.keep(name, "gad has no plan of this name any more, and someone changed the file. Delete it, or store it with gad sync push")
			return nil
		}
		if err := w.root.Remove(name); err != nil {
			return err
		}
	}
	if !slices.Contains(w.st.Pending, name) { // the manifest won't name it again, so the state has to
		w.st.Pending = append(w.st.Pending, name)
	}
	delete(w.st.Written, name)
	w.touched = append(w.touched, name)
	return nil
}

// commit commits what was written, and nothing else that's changed or staged in the plans repo.
func (w *work) commit(msg string) error {
	out, err := w.git(append([]string{"status", "--porcelain", "-z", "--ignored", "--no-renames", "--untracked-files=all", "--"}, w.touched...)...)
	if err != nil || out == "" {
		return err
	}
	var add, gone []string
	for _, l := range strings.Split(out, "\x00") {
		if len(l) < 4 {
			continue
		}
		name := l[3:]
		if _, err := w.root.Stat(name); errors.Is(err, fs.ErrNotExist) {
			gone = append(gone, name)
		} else {
			add = append(add, name)
		}
	}
	add, err = w.notStagedByOthers(add)
	if err != nil {
		return err
	}
	if len(add) > 0 {
		if _, err := w.git(append([]string{"add", "-f", "--"}, add...)...); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		if _, err := w.git(append([]string{"rm", "-q", "--cached", "--ignore-unmatch", "--"}, gone...)...); err != nil {
			return err
		}
	}
	names := slices.Concat(add, gone)
	if len(names) == 0 { // a diff with no paths would take in everything that's staged
		return nil
	}
	// A file that was added and is gone again, before any commit, isn't known to git.
	staged, err := w.git(append([]string{"diff", "--cached", "--name-only", "--no-renames", "-z", "--"}, names...)...)
	if err != nil || staged == "" {
		return err
	}
	names = strings.Split(strings.TrimRight(staged, "\x00"), "\x00")
	names = slices.DeleteFunc(names, func(n string) bool { return w.held && slices.Contains(w.others, n) }) // commit -- takes the worktree's text
	if len(names) == 0 {
		return nil
	}
	// Nobody is there to unlock a signing key.
	if _, err := w.git(append([]string{"-c", "commit.gpgsign=false", "commit", "-q", "-m", msg, "--"}, names...)...); err != nil {
		return err
	}
	w.res.Changed = names
	w.res.Commit, err = w.git("rev-parse", "HEAD")
	return err
}

// notStagedByOthers leaves out the paths someone staged other content for: git add would write over it.
func (w *work) notStagedByOthers(names []string) ([]string, error) {
	if len(names) == 0 {
		return names, nil
	}
	out, err := w.git(append([]string{"diff", "--cached", "--name-only", "--no-renames", "-z", "--"}, names...)...)
	if err != nil || out == "" {
		return names, err
	}
	var keep []string
	for _, name := range strings.Split(strings.TrimRight(out, "\x00"), "\x00") {
		differs, err := w.git("diff", "--name-only", "--", name) // the staged text isn't what gad wrote
		if err != nil {
			return nil, err
		}
		if differs != "" {
			keep, w.held = append(keep, name), true
			w.others = append(w.others, name)
			w.keep(name, "someone staged other changes to it in the plans repo. Commit or unstage them, and gad copies it again")
		}
	}
	return slices.DeleteFunc(names, func(n string) bool { return slices.Contains(keep, n) }), nil
}

// message is a commit's subject, which names the plan when it's about one.
func message(names []string, plans []source) string {
	var slugs []string
	for _, p := range plans {
		if p.changed && slices.Contains(names, p.Slug+".md") {
			slugs = append(slugs, p.Slug)
		}
	}
	switch len(slugs) {
	case 0:
		return "docs(plans): update the plans' files and status"
	case 1:
		return "docs(plans): update " + slugs[0]
	}
	return fmt.Sprintf("docs(plans): update %d plans", len(slugs))
}

func (w *work) git(args ...string) (string, error) { return gitrepo.Run(w.ctx, w.Dir, nil, args...) }

// check finds the plans repo's git directory.
func (c *Copier) check(ctx context.Context) (gitDir string, err error) {
	gitDir, err = repoGitDir(ctx, c.Dir)
	if err != nil {
		return "", err
	}
	code, err := gitrepo.Run(ctx, c.Checkout, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err == nil && sameFile(code, gitDir) {
		return "", fmt.Errorf("%s is the code repo itself, and the plans repo must be another one", c.Dir)
	}
	return gitDir, nil
}

// repoGitDir is the git directory of the plans repo at dir, which must be the top of a repo of its own.
func repoGitDir(ctx context.Context, dir string) (string, error) {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%s isn't there. Clone the plans repo there, or make it with git init", dir)
	}
	out, err := gitrepo.Run(ctx, dir, nil, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	top, gitDir, ok := strings.Cut(out, "\n")
	if err != nil || !ok || !sameFile(top, dir) {
		return "", fmt.Errorf("%s isn't a git repo of its own. Clone the plans repo there, or make it with git init", dir)
	}
	return gitDir, nil
}

// mayWrite refuses a plans repo that isn't this repo's, or that another database writes.
func (c *Copier) mayWrite(m *Manifest, db Database, opts Options) error {
	switch {
	case opts.TakeOver:
		return nil
	case m == nil && !opts.All:
		return fmt.Errorf("%s has no copies from gad yet. To start, run gad sync copy", c.Dir)
	case m == nil:
		return nil
	case !slices.Contains(c.Repos, m.Repo):
		return fmt.Errorf("%s has the plans of %s, and this is %s. Set plans.repo to another repo, or, if this one was renamed, run gad sync copy --take-over", c.Dir, m.Repo, c.Repos[0])
	case m.Database != db:
		return fmt.Errorf("%s is written from another database, %s on %s, and this one is %s. If that one isn't used any more, run gad sync copy --take-over", c.Dir, m.Database.Path, m.Database.Host, db.Path)
	}
	return nil
}

// Problem is why the copy isn't complete: "" when it is. It only reads, and runs no save.
func (c *Copier) Problem(ctx context.Context) string {
	gitDir, err := c.check(ctx)
	if err != nil {
		return err.Error()
	}
	m, err := ReadManifest(c.Dir)
	if err != nil {
		return err.Error()
	}
	db := c.DB
	if err := c.Store.View(ctx, func(tx *store.Tx) (err error) { db.ID, err = tx.DatabaseID(ctx); return err }); err != nil {
		return err.Error()
	}
	if err := c.mayWrite(m, db, Options{}); err != nil {
		return err.Error()
	}
	st, err := readState(filepath.Join(gitDir, stateName))
	if err != nil {
		return err.Error()
	}
	return st.Problem
}

func readState(name string) (state, error) {
	st := state{Plans: map[string]int64{}, Written: map[string]written{}}
	b, err := os.ReadFile(name) //nolint:gosec // a fixed name in the plans repo's git directory
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("%s: %w. Delete it, and run gad sync copy", name, err)
	}
	if st.Plans == nil {
		st.Plans = map[string]int64{}
	}
	if st.Written == nil {
		st.Written = map[string]written{}
	}
	return st, nil
}

func writeState(name string, st state) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(name+".tmp", name)
}

// lock waits for the copies of other gads. release lets the next one go.
func lock(ctx context.Context, name string) (release func(), err error) {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // a fixed name in the plans repo's git directory
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(lockWait); ; {
		err := flock(f)
		if err == nil {
			return func() { f.Close() }, nil //nolint:errcheck // opened only for the lock, which this releases
		}
		busy := errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR)
		if !busy || time.Now().After(end) {
			f.Close() //nolint:errcheck // already returning the real error
			return nil, fmt.Errorf("waiting for another gad's copy: %w", err)
		}
		select {
		case <-ctx.Done():
			f.Close() //nolint:errcheck // already returning the real error
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func openRoot(dir string) (*os.Root, error) { return os.OpenRoot(dir) }

// flock takes the lock on f, if no one has it.
func flock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
}

func hash(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

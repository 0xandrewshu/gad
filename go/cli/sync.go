package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gad/api"

	"gad/internal/cache"
	"gad/internal/mdplan"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The sync commands move a plan between its markdown file and SQLite
//. `sync push <dir>/<slug>.md`
// creates the plan from a new file, or merges an edited one into SQLite three ways; `sync pull`
// writes the file from SQLite. Both keep two hidden files beside the markdown, which nobody
// edits: the working copy, <dir>/.<slug>.gad.json, the markdown as a plan document; and the base,
// <dir>/.<slug>.gad.base.json, the plan as last pushed or pulled, which tells the file's edits
// apart from changes made in SQLite since.
//
// The file's title says which version of the plan it was written from (mdplan.Version), and the base
// says the same of itself. When they differ, git has swapped the file for another version, and the base
// is rebuilt from history instead (mergeBase): comparing with the wrong one would read the older
// file's values as edits, and undo newer work.

// syncFiles returns the paths of a plan's markdown and its hidden working copy and base in dir.
func syncFiles(dir string, p plan.Plan) Files {
	return Files{
		PlanID: p.ID, Slug: p.Slug,
		Cache:    filepath.Join(dir, "."+p.Slug+cacheSuffix),
		Base:     filepath.Join(dir, "."+p.Slug+baseSuffix),
		Markdown: filepath.Join(dir, p.Slug+".md"),
	}
}

// runSyncPush stores a markdown plan: the first push of a file creates the plan, and later pushes
// merge the file's edits with SQLite. Then it rewrites the markdown (with each row's ID comment)
// and the hidden working copy and base. With --all it does so for every plan file in a directory, in
// one transaction: if any file fails, none is saved or written.
func runSyncPush(env Env, args []string) int {
	fs := newFlagSet(env, "gad sync push")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	all := fs.Bool("all", false, "push every plan file in [dir] (default plans), all or none")
	resolveFlag := fs.String("resolve", "", "settle every conflict with the file's values (file) or SQLite's (db)")
	keepVersion := fs.Bool("keep-version", false, "the file is unedited since its version: leave it alone if only its version would change")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	switch {
	case *all && (len(pos) > 1 || len(pos) == 1 && strings.HasSuffix(pos[0], ".md")):
		return usageError(env, "sync push: --all takes at most one directory (default plans), not files")
	case !*all && (len(pos) != 1 || !strings.HasSuffix(pos[0], ".md")):
		return usageError(env, "sync push: want one markdown plan, plans/<slug>.md, or --all [dir]")
	}
	resolve := cache.Resolve(*resolveFlag)
	if resolve != cache.ResolveNone && resolve != cache.ResolveFile && resolve != cache.ResolveDB {
		return usageError(env, "sync push: --resolve is file or db, not %q", *resolveFlag)
	}
	paths, dir := pos, ""
	if *all {
		dir = "plans"
		if len(pos) == 1 {
			dir = pos[0]
		}
		var err error
		if paths, err = planFilesIn(dir); err != nil {
			return fail(env, "sync push: %v", err)
		}
		if len(paths) == 0 {
			return fail(env, "sync push: no plan files (<slug>.md) in %s", dir)
		}
	} else {
		dir = filepath.Dir(pos[0])
	}

	// failed reports, for --all, how many files stopped it. Each file's own error is already printed.
	failed := func(codes []int) int {
		if *all {
			fail(env, "sync push --all: %d of %d files in %s failed (above); nothing was saved and no file was written", len(codes), len(paths), dir)
		}
		return slices.Min(codes) // ExitFix only when that's all any file needs
	}
	var ps []*push
	var codes []int
	for _, path := range paths {
		p, code := readPush(env, path)
		if code != ExitOK {
			codes = append(codes, code)
			continue
		}
		ps = append(ps, p)
	}
	if len(codes) > 0 {
		return failed(codes)
	}

	if env.remoteFor(*dbPath) {
		return remotePush(env, ps, resolve, *all, dir, *dryRun, *keepVersion)
	}
	ctx := context.Background()
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open

	in := ops.PushInput{
		Resolve: resolve, All: *all, Dir: dir, Origin: env.origin(dir), NewID: env.newID,
		Discard: func(id string) string { return pullDiscard(env, id, dir) },
	}
	for _, p := range ps {
		in.Files = append(in.Files, p.Push)
	}
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error { return ops.PushFiles(ctx, tx, env.deps(), in) })
	if code := pushFailed(env, err); code != ExitOK {
		return code
	}
	for _, p := range ps {
		p.report(env, p.Report(resolve))
		p.files.Created, p.files.Updated, p.files.Deleted = ops.CountChanges(p.Before, p.Saved)
	}
	return pushed(env, ps, *all, dir, *dryRun, *keepVersion, func(repos []string) (map[string][]string, error) {
		return st.ArtifactTargets(ctx, repos)
	})
}

// pushFailed prints why a push failed, every file's error when some did; ExitOK when it didn't.
func pushFailed(env Env, err error) int {
	var pf *ops.PushFailed
	switch {
	case errors.As(err, &pf):
		for _, line := range pf.Lines {
			fail(env, "%s", line)
		}
		if errors.Is(err, ops.ErrUsage) { // such as two files of one plan: as a server answers it
			return ExitUsage
		}
		return ExitError
	case err != nil:
		return fail(env, "%v", err)
	}
	return ExitOK
}

// report prints what the push says of p, and sets the plan its files are of.
func (p *push) report(env Env, lines []string) {
	for _, line := range lines {
		fmt.Fprintln(env.Stderr, line) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	p.files.PlanID, p.files.Slug = p.Saved.Plan.ID, p.Saved.Plan.Slug
}

// pushed writes the files of the plans a push saved, unless dryRun, and prints them. stored gives the targets of the
// stored plans' artifacts, to warn of files in dir no plan links.
func pushed(env Env, ps []*push, all bool, dir string, dryRun, keepVersion bool, stored func([]string) (map[string][]string, error)) int {
	out := make([]Files, len(ps))
	code := ExitOK
	for i, p := range ps {
		out[i] = p.files
		out[i].DryRun = dryRun
		if !dryRun && !p.write(env, keepVersion) {
			code = ExitSaved // go on: the other plans are saved too, and their files should say so
		}
	}
	if code != ExitOK {
		return code
	}
	if all {
		code = printAllFiles(env, out, !dryRun)
	} else {
		code = printFiles(env, out[0], !dryRun)
	}
	if dryRun {
		if code == ExitOK {
			fmt.Fprintln(env.Stderr, "dry run: nothing saved or written") //nolint:errcheck // stderr: nowhere left to report a failed write
		}
		return code
	}
	if !keepVersion { // loading a database pushes every plan, and would say it each time
		warnUnlinked(env, stored, dir, out)
	}
	return code
}

// remotePush is sync push through a server: it sends the files and their bases, and writes back what it saved.
func remotePush(env Env, ps []*push, resolve cache.Resolve, all bool, dir string, dryRun, keepVersion bool) int {
	req := api.PushRequest{Resolve: string(resolve), All: all, Dir: dir, Origin: env.origin(dir), Targets: !dryRun && !keepVersion}
	if req.Targets {
		if d, err := readPlanDir(dir); err == nil {
			req.Repos = d.repos(env)
		}
	}
	for _, p := range ps {
		req.Files = append(req.Files, api.PushFile{Path: p.Path, Slug: p.Slug, BasePath: p.BasePath, Markdown: string(p.Src), Base: p.baseRaw})
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fail(env, "%v", err)
	}
	a, code, ok := fetchServer[api.PushAnswer](env, call{method: http.MethodPost, path: "/api/v1/sync/push", body: body, dryRun: dryRun})
	if !ok {
		return code
	}
	if len(a.Plans) != len(ps) {
		return fail(env, "%s: the server %s pushed %d plans of %d", env.cmd, env.Config.ServerURL, len(a.Plans), len(ps))
	}
	for i, p := range ps {
		got := a.Plans[i]
		if p.Saved, err = plan.Decode(bytes.NewReader(got.Document)); err != nil {
			return fail(env, "%s: the server %s answered something this gad can't read: %v", env.cmd, env.Config.ServerURL, err)
		}
		p.Version = got.Version
		p.report(env, got.Stderr)
		p.files.Created, p.files.Updated, p.files.Deleted = got.Created, got.Updated, got.Deleted
	}
	return pushed(env, ps, all, dir, dryRun, keepVersion, func([]string) (map[string][]string, error) {
		if a.TargetsError != "" {
			return nil, errors.New(a.TargetsError)
		}
		return a.Targets, nil
	})
}

// planFilesIn lists the plan files in dir, by name: each <slug>.md, but not the folder's own
// instructions.
func planFilesIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ".") &&
			!slices.Contains([]string{"AGENTS.md", "CLAUDE.md", "README.md"}, name) {
			out = append(out, filepath.Join(dir, name))
		}
	}
	return out, nil
}

// push is one file being pushed: what ops saves, and the files the client writes.
type push struct {
	*ops.Push
	files   Files
	baseRaw []byte // the base copy's file, as read; nil when there's none
}

// readPush reads a plan file and its base. On failure it has printed the error, and returns the exit code.
func readPush(env Env, path string) (*push, int) {
	src, err := os.ReadFile(path) //nolint:gosec // the plan file the user named
	if err != nil {
		return nil, fail(env, "%v", err)
	}
	slug := strings.TrimSuffix(filepath.Base(path), ".md")
	doc, code := parseMarkdown(env, path, src, slug, "run gad sync push "+path+" again")
	if code != ExitOK {
		return nil, code
	}
	p := &push{files: syncFiles(filepath.Dir(path), doc.Plan)}
	p.files.Markdown = path
	p.Push = &ops.Push{Path: path, Slug: slug, BasePath: p.files.Base, Src: src, Doc: doc}
	warnOldFiles(env, filepath.Dir(path), doc.Plan.Slug)
	if p.Hidden, p.baseRaw, err = readBase(p.files.Base); err != nil {
		return nil, fail(env, "%v", err)
	}
	return p, ExitOK
}

// readBase reads a hidden base copy, and its file; nil when there's none.
func readBase(path string) (*ops.BaseCopy, []byte, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the base copy beside the plan the user named
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	b, err := ops.ParseBase(path, data)
	return b, data, err
}

// write rewrites the markdown and the hidden files from the saved plan. It reports whether it could,
// having said on stderr what to do if not.
func (p *push) write(env Env, keepVersion bool) bool {
	// A version names one set of contents, so an edited file always gets a new one. A file that's as it was
	// at its version keeps it, or loading a database would change every plan file in git.
	var md []byte
	version := p.Version
	unedited := keepVersion || (p.Hidden != nil && mdplan.Unedited(p.Src, p.Hidden.Doc, p.Hidden.Version))
	if v := mdplan.Version(p.Src); v != "" && unedited && mdplan.Unedited(p.Src, p.Saved, v) {
		version = v
		if keepVersion {
			md = p.Src // even from before plans had an ## Artifacts section
		}
	}
	if md == nil {
		md = mdplan.RenderAt(p.Saved, version)
	}
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, p.Saved) })
	if err == nil {
		// The markdown first, the base last. If gad stops between them, the next push reads the new
		// file, whose version isn't the old base's, so it takes its base from history.
		err = writeFiles(map[string][]byte{
			p.files.Cache: data.Bytes(), p.files.Base: ops.BaseBytes(data.Bytes(), version), p.files.Markdown: md,
		}, p.files.Markdown, p.files.Cache, p.files.Base)
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "gad: saved, but couldn't write the files: %v\n  to write them again: %s\n", err, pullDiscard(env, p.Saved.Plan.ID, filepath.Dir(p.Path))) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return err == nil
}

// runSyncPull writes a stored plan's markdown and its hidden working copy and base into dir. It
// refuses to overwrite a markdown file with edits not yet pushed (one that differs from the render
// of its base, or that has no base), unless --discard. With --all it writes every active plan of the
// repo, after checking every file: if any is refused, none is written.
func runSyncPull(env Env, args []string) int {
	fs := newFlagSet(env, "gad sync pull")
	dbPath := dbFlag(env, fs)
	all := fs.Bool("all", false, "pull every active plan of the repo you're in, into [dir] (default plans), all or none")
	dir := fs.String("dir", "plans", "directory to write <slug>.md and its hidden working files in")
	discard := fs.Bool("discard", false, "overwrite a markdown file that has edits not yet pushed, losing them")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if *all {
		if len(pos) > 1 || len(pos) == 1 && (flagSet(fs, "dir") || strings.HasSuffix(pos[0], ".md")) {
			return usageError(env, "sync pull: --all takes at most one directory (default plans), not plans or files")
		}
		if len(pos) == 1 {
			*dir = pos[0]
		}
		return pullAll(env, *dbPath, *dir, *discard)
	}
	if len(pos) != 1 {
		return usageError(env, "sync pull: want exactly one <plan-id>, or --all [dir]")
	}
	var p *pull
	if env.remoteFor(*dbPath) {
		ps, _, code := remotePulls(env, url.Values{"plan": {pos[0]}})
		if code != ExitOK {
			return code
		}
		p = ps[0]
	} else {
		st, doc, code := loadPlan(env, *dbPath, pos[0])
		if st == nil {
			return code
		}
		ps, err := loadPulls(st, []string{doc.Plan.ID})
		st.Close() //nolint:errcheck // only read from: nothing to lose
		if err != nil {
			return fail(env, "%v", err)
		}
		p = ps[0]
	}
	if status := p.doc.Plan.Status; status != plan.PlanActive && status != "" && !flagSet(fs, "dir") {
		// A closed plan isn't worked on: don't write it into plans/ by accident.
		return fail(env, "plan %s is %s, and isn't written to %s. To write it anyway, name the directory: gad sync pull %s --dir <dir>",
			p.doc.Plan.Slug, status, *dir, pos[0])
	}
	if err := p.check(env, *dir, *discard); err != nil {
		return fail(env, "%v", err)
	}
	if err := p.write(env, *dir); err != nil {
		return fail(env, "%v", err)
	}
	return printFiles(env, p.files, false)
}

// pullAll is `sync pull --all`. Completed and archived plans are left out, even with a directory: their
// files were moved.
func pullAll(env Env, dbPath, dir string, discard bool) int {
	var ps []*pull
	closed := 0
	// No database yet means no plans; don't create an empty one just to say so.
	if env.remoteFor(dbPath) {
		var code int
		if ps, closed, code = remotePulls(env, url.Values{"all": {"1"}, "repo": env.repoNames(false)}); code != ExitOK {
			return code
		}
	} else if st, err := openExisting(env, dbPath); err == nil {
		defer st.Close() //nolint:errcheck // only read from: nothing to lose
		list, err := st.List(context.Background())
		if err != nil {
			return fail(env, "%v", err)
		}
		repos := env.repoNames(false)
		var ids []string
		for _, p := range list {
			switch {
			case !store.InRepo(p.Repo, repos):
			case p.Status != plan.PlanActive && p.Status != "":
				closed++
			default:
				ids = append(ids, p.ID)
			}
		}
		if ps, err = loadPulls(st, ids); err != nil {
			return fail(env, "%v", err)
		}
		ps = slices.DeleteFunc(ps, func(p *pull) bool { // completed or archived since the list was read
			done := p.doc.Plan.Status != plan.PlanActive && p.doc.Plan.Status != ""
			if done {
				closed++
			}
			return done
		})
	} else if !errors.Is(err, errNoDB) {
		return fail(env, "%v", err)
	}
	if len(ps) == 0 {
		fmt.Fprintf(env.Stderr, "gad: no active plans to pull from %s\n", dbPath) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if closed > 0 {
		fmt.Fprintf(env.Stderr, "gad: left out %d completed or archived; to write one: gad sync pull <plan> --dir <dir>\n", closed) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	refused := 0
	for _, p := range ps {
		if err := p.check(env, dir, discard); err != nil {
			fail(env, "%v", err)
			refused++
		}
	}
	if refused > 0 {
		return fail(env, "sync pull --all: %d of %d plans refused (above); no file was written", refused, len(ps))
	}
	out := make([]Files, len(ps))
	for i, p := range ps {
		if err := p.write(env, dir); err != nil {
			return fail(env, "%v\n  %d of %d plans were written before it; then run sync pull --all again for the rest", err, i, len(ps))
		}
		out[i] = p.files
	}
	return printAllFiles(env, out, false)
}

// pull is one stored plan being written to its files.
type pull struct {
	doc     plan.Document
	version string
	files   Files
}

// remotePulls gets the plans a pull writes from the server, and how many it left out as completed or archived.
func remotePulls(env Env, q url.Values) ([]*pull, int, int) {
	a, code, ok := fetchServer[api.PullAnswer](env, call{method: http.MethodGet, path: "/api/v1/sync/pull", query: q})
	if !ok {
		return nil, 0, code
	}
	out := make([]*pull, len(a.Plans))
	for i, got := range a.Plans {
		doc, err := plan.Decode(bytes.NewReader(got.Document))
		if err != nil {
			return nil, 0, fail(env, "%s: the server %s answered something this gad can't read: %v", env.cmd, env.Config.ServerURL, err)
		}
		out[i] = &pull{doc: doc, version: got.Version}
	}
	return out, a.Closed, ExitOK
}

// loadPulls loads plans with their versions, all from the same moment.
func loadPulls(st *store.Store, ids []string) ([]*pull, error) {
	ctx := context.Background()
	var out []*pull
	err := st.View(ctx, func(tx *store.Tx) error {
		for _, id := range ids {
			doc, err := tx.LoadByID(ctx, id)
			if err != nil {
				return err
			}
			version, err := tx.PlanVersion(ctx, id)
			if err != nil {
				return err
			}
			out = append(out, &pull{doc: doc, version: version})
		}
		return nil
	})
	return out, err
}

// check sets the files to write in dir, and refuses if the markdown there has edits not yet pushed,
// unless discard.
func (p *pull) check(env Env, dir string, discard bool) error {
	p.files = syncFiles(dir, p.doc.Plan)
	warnOldFiles(env, dir, p.doc.Plan.Slug)
	if discard {
		return nil
	}
	md, err := os.ReadFile(p.files.Markdown)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	base, _, err := readBase(p.files.Base)
	if err != nil {
		return err
	}
	if base == nil || !mdplan.Unedited(md, base.Doc, base.Version) {
		return fmt.Errorf("%s has edits that aren't pushed yet (or no base copy); push it first, settling any conflict with --resolve=file or --resolve=db:\n  gad sync push %s\n  then pull again, or discard the file's edits: %s",
			p.files.Markdown, p.files.Markdown, pullDiscard(env, p.doc.Plan.ID, dir))
	}
	return nil
}

// write writes the files in dir. If it fails partway, the markdown and its base may not match, and a
// plain pull would take that for unpushed edits: the error gives the command that doesn't.
func (p *pull) write(env Env, dir string) error {
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, p.doc) })
	if err != nil {
		return err
	}
	err = writeFiles(map[string][]byte{
		p.files.Cache: data.Bytes(), p.files.Base: ops.BaseBytes(data.Bytes(), p.version), p.files.Markdown: mdplan.RenderAt(p.doc, p.version),
	}, p.files.Cache, p.files.Base, p.files.Markdown)
	if err != nil {
		return fmt.Errorf("couldn't write the files of %s: %w\n  to write them again, losing any edits made in %s since: %s", p.doc.Plan.Slug, err, p.files.Markdown, pullDiscard(env, p.doc.Plan.ID, dir))
	}
	return nil
}

// warnOldFiles warns about a visible working copy or base left by the retired `plans pull` and
// `plans apply`, which nothing reads any more.
func warnOldFiles(env Env, dir, slug string) {
	for _, suffix := range []string{cacheSuffix, baseSuffix} {
		p := filepath.Join(dir, slug+suffix)
		if _, err := os.Stat(p); err == nil {
			fmt.Fprintf(env.Stderr, "gad: warning: %s is left from gad plans pull and isn't used any more; delete it\n", p) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
}

// pullDiscard is the command that rewrites a plan's file and hidden files from SQLite, in dir.
// It names the database when the command that failed was given another than the default.
func pullDiscard(env Env, id, dir string) string {
	cmd := "gad sync pull " + id
	if env.refs != nil && env.refs.db != nil && *env.refs.db != defaultDB(env) {
		cmd += " --db " + ops.ShellArg(*env.refs.db)
	}
	if filepath.Clean(dir) != "plans" {
		cmd += " --dir " + ops.ShellArg(dir)
	}
	return cmd + " --discard"
}

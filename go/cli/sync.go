package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gad/internal/cache"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The sync commands move a plan between its markdown file and SQLite.
// `sync push <dir>/<slug>.md`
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

	ctx := context.Background()
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open

	stop := errors.New("some files failed")
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		codes = nil
		check := func(p *push, err error) bool {
			if err != nil {
				codes = append(codes, p.fail(env, err))
			}
			return err == nil
		}
		// Every base first: saving one plan can touch another, and its version then isn't the one
		// its file is compared with.
		var ready []*push
		byID := map[string]string{}
		for _, p := range ps {
			err := p.findBase(ctx, tx, env)
			if other, ok := byID[p.planID]; ok && err == nil {
				err = fmt.Errorf("%s is the same plan as %s (%s); move one of them away", p.path, other, p.planID)
			}
			byID[p.planID] = p.path
			if check(p, err) {
				ready = append(ready, p)
			}
		}
		// With --all, the plans not saved yet: their tasks may still be renumbered.
		var later map[string]bool
		if *all {
			later = map[string]bool{}
			for _, p := range ready {
				for _, slug := range p.slugs() {
					later[slug] = true
				}
			}
		}
		for _, p := range ready {
			for _, slug := range p.slugs() {
				delete(later, slug)
			}
			if check(p, p.save(ctx, tx, env, resolve, later)) {
				warnNewQuestions(tx, p.before, p.saved)
			}
		}
		if len(codes) == 0 {
			for _, p := range ready {
				check(p, p.addHeld(ctx, tx))
			}
		}
		if len(codes) > 0 {
			return stop
		}
		// Likewise, a plan saved early may have changed since (a link to a later one, now stored).
		for _, p := range ps {
			var err error
			if p.saved, err = tx.LoadByID(ctx, p.saved.Plan.ID); err != nil {
				return err
			}
			if p.version, err = tx.PlanVersion(ctx, p.saved.Plan.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, stop) {
		return failed(codes)
	}
	if err != nil {
		return fail(env, "%v", err)
	}

	out := make([]Files, len(ps))
	code = ExitOK
	for i, p := range ps {
		p.report(env, resolve)
		out[i] = p.files
		out[i].DryRun = *dryRun
		if !*dryRun && !p.write(env, *keepVersion) {
			code = ExitSaved // go on: the other plans are saved too, and their files should say so
		}
	}
	if code != ExitOK {
		return code
	}
	if *all {
		code = printAllFiles(env, out, !*dryRun)
	} else {
		code = printFiles(env, out[0], !*dryRun)
	}
	if *dryRun {
		if code == ExitOK {
			fmt.Fprintln(env.Stderr, "dry run: nothing saved or written") //nolint:errcheck // stderr: nowhere left to report a failed write
		}
		return code
	}
	if !*keepVersion { // loading a database pushes every plan, and would say it each time
		warnUnlinked(env, st, dir, out)
	}
	return code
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

// slugs are the names a blocker in another file may use for the plan: the file's, and the stored one.
func (p *push) slugs() []string {
	out := []string{p.doc.Plan.Slug}
	if p.before != nil {
		out = append(out, p.before.Plan.Slug)
	}
	return out
}

// holdBlockers takes blockers out of doc that can't be saved yet, and keeps them in p for addHeld: those on
// a task that isn't stored, which would be saved as external ones, or in a plan in later, whose push may
// give that number to another task. It takes the same task's other new blockers too. Stored ones stay, so
// the save still checks the task's status against them. A 🚫 task needs an open blocker, so without any it's
// ⬜ until then.
func (p *push) holdBlockers(ctx context.Context, tx *store.Tx, doc plan.Document, later map[string]bool) (plan.Document, error) {
	p.held, p.heldStatus = nil, map[string]plan.Status{}
	wait := map[string]bool{} // blockers that can't be saved yet, by ID
	for _, b := range doc.Blockers {
		if b.Kind != plan.BlockerTask || b.BlockingTaskID != "" || b.BlockingTaskRef == nil {
			continue
		}
		slug, task, _ := plan.SplitTaskRef(*b.BlockingTaskRef)
		if !later[slug] {
			on, err := tx.Load(ctx, slug)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return doc, err
			}
			if err == nil && slices.ContainsFunc(on.Tasks, func(t plan.Task) bool { return t.Slug == task }) {
				continue
			}
		}
		wait[b.ID], p.heldStatus[string(b.TaskID)] = true, ""
	}
	if len(wait) == 0 {
		return doc, nil
	}
	stored, was := map[string]bool{}, map[string]plan.Status{}
	if p.before != nil {
		for _, b := range p.before.Blockers {
			stored[b.ID] = true
		}
		for _, t := range p.before.Tasks {
			was[t.ID] = t.Status
		}
	}
	blockers, kept := []plan.Blocker{}, map[string]bool{}
	for _, b := range doc.Blockers {
		if _, ok := p.heldStatus[string(b.TaskID)]; ok && (wait[b.ID] || !stored[b.ID]) {
			p.held = append(p.held, b)
			continue
		}
		blockers = append(blockers, b)
		kept[string(b.TaskID)] = true
	}
	doc.Blockers, doc.Tasks = blockers, slices.Clone(doc.Tasks)
	for i, t := range doc.Tasks {
		if _, ok := p.heldStatus[t.ID]; !ok {
			continue
		}
		p.heldStatus[t.ID] = t.Status
		if t.Status == plan.StatusBlocked {
			doc.Tasks[i].Status = plan.StatusTodo
			if s, ok := was[t.ID]; ok && kept[t.ID] {
				doc.Tasks[i].Status = s // ⬜ would be refused while a stored blocker is open
			}
		}
	}
	return doc, nil
}

// addHeld saves the blockers holdBlockers took out, now that every plan pushed is stored.
func (p *push) addHeld(ctx context.Context, tx *store.Tx) error {
	if len(p.held) == 0 {
		return nil
	}
	doc, err := tx.LoadByID(ctx, p.saved.Plan.ID)
	if err != nil {
		return err
	}
	doc.Blockers = append(doc.Blockers, p.held...)
	for i, t := range doc.Tasks {
		if s, ok := p.heldStatus[t.ID]; ok {
			doc.Tasks[i].Status = s
		}
	}
	if _, err := tx.SaveByID(ctx, doc); err != nil {
		return fmt.Errorf("%s: %w", p.path, err)
	}
	return nil
}

// push is one file being pushed.
type push struct {
	path, slug string // the file, and its name without .md
	src        []byte
	doc        plan.Document // the file as parsed
	files      Files
	hidden     *baseCopy // the base beside the file; nil when there's none

	planID string
	before *plan.Document // the stored plan; nil when the push creates it
	base   plan.Document
	noBase string // why there's nothing to compare the file with but SQLite; "" when there is

	held       []plan.Blocker         // with --all: saved once every plan is (holdBlockers)
	heldStatus map[string]plan.Status // the status in the file of each task they're on, by ID

	res     cache.Result
	gone    []goneRow // what the push deletes, for the summary on stderr
	saved   plan.Document
	version string // the saved plan's
}

// errConflicts is a push whose conflicts (in res) nothing settles.
var errConflicts = errors.New("conflicts")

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
	p := &push{path: path, slug: slug, src: src, doc: doc, files: syncFiles(filepath.Dir(path), doc.Plan)}
	p.files.Markdown = path
	warnOldFiles(env, filepath.Dir(path), doc.Plan.Slug)
	if p.hidden, err = readBase(p.files.Base); err != nil {
		return nil, fail(env, "%v", err)
	}
	return p, ExitOK
}

// findBase loads the stored plan and the base to merge with; neither when the plan is new. Call it
// before the transaction saves anything.
func (p *push) findBase(ctx context.Context, tx *store.Tx, env Env) error {
	p.planID = p.doc.Plan.ID
	if p.hidden != nil {
		p.planID = p.hidden.doc.Plan.ID
	}
	stored, err := tx.LoadByID(ctx, p.planID)
	if errors.Is(err, store.ErrNotFound) {
		if p.hidden != nil {
			return fmt.Errorf("%s: plan %s isn't stored (deleted since the last push?). To store this file as a new plan, delete %s and push again", p.path, p.planID, p.files.Base)
		}
		return nil
	}
	if err != nil {
		return err
	}
	p.before = &stored
	if p.doc.Plan.ID != p.planID && bytes.Contains(p.src, []byte("gad:plan:"+p.doc.Plan.ID)) {
		// The file names its plan, and the base beside it is another plan's (copied or
		// misplaced): merging would rewrite this file into that plan.
		return fmt.Errorf("%s is plan %s, but its base copy %s is plan %s; move the base away, or pull the plan this file belongs to", p.path, p.doc.Plan.ID, p.files.Base, p.planID)
	}
	if p.base, p.noBase, err = mergeBase(ctx, tx, p.src, p.hidden, stored, env.newID); err != nil {
		return fmt.Errorf("%s: %w", p.path, err)
	}
	return nil
}

// save stores the file as a new plan, or merges it into the stored one. later is nil for a single file.
// With --all it's the plans still to be saved, and blockers on tasks that aren't settled yet wait for addHeld.
func (p *push) save(ctx context.Context, tx *store.Tx, env Env, resolve cache.Resolve, later map[string]bool) error {
	hold := later != nil
	if p.before == nil {
		doc := p.doc
		if hold {
			var err error
			if doc, err = p.holdBlockers(ctx, tx, doc, later); err != nil {
				return err
			}
		}
		// A new plan: the same checks and save as `plans create`.
		r, err := createPlan(ctx, tx, doc, p.path, func(id string, _ bool) string {
			return "if this file is that plan, copy any edits in it elsewhere, rewrite it from SQLite, and make them again:\n  " +
				pullDiscard(env, id, filepath.Dir(p.path)) + "\n  If it's another plan, rename the file"
		})
		if err != nil {
			return err
		}
		p.saved = r.Doc
		return storedNew(ctx, tx, env, p.saved.Plan.ID, filepath.Dir(p.path))
	}
	stored, err := tx.LoadByID(ctx, p.planID) // again: with --all, an earlier file may have changed it
	if err != nil {
		return err
	}
	doc, base, opts := &p.doc, p.base, cache.Options{Resolve: resolve}
	if p.noBase != "" {
		opts.NoBase, opts.Fresh = true, freshIDs(*doc, p.src)
	}
	if doc.Plan.Slug != base.Plan.Slug {
		// The slug comes from the filename, which a push never renames; the base has the
		// slug as stored (renamed in SQLite since, say). Don't read the old filename as an edit.
		doc.Plan.Slug = base.Plan.Slug
	}
	unsaid := !mdplan.HasArtifacts(p.src)
	if unsaid && p.noBase == "" && len(base.Artifacts) > 0 {
		return fmt.Errorf("%s: its ## Artifacts section is gone, and the plan had %d; put the section back (to take them all off the plan, keep only its header row)", p.path, len(base.Artifacts))
	}
	var old *plan.Document
	if unsaid { // an older file, with no base to compare it with: it says nothing about its artifacts
		old = &base
	}
	all := pushingAll{later: later}
	if later != nil {
		all.hold = func(d plan.Document) (plan.Document, error) { return p.holdBlockers(ctx, tx, d, later) }
	}
	m, err := mergeMarkdown(ctx, tx, env, p.path, doc, base, stored, old, opts, all)
	p.res, p.gone = m.res, m.gone
	if err != nil {
		return err
	}
	p.saved = m.saved
	return setOrigin(ctx, tx, env, p.saved.Plan.ID, filepath.Dir(p.path)) // a plan stored before gad recorded it
}

// pushingAll is what push --all tells mergeMarkdown: the plans not saved yet, and what takes out the blockers that
// have to wait for them (holdBlockers). The zero value for one plan.
type pushingAll struct {
	later map[string]bool
	hold  func(plan.Document) (plan.Document, error)
}

// merged is what saving a plan's markdown did.
type merged struct {
	res   cache.Result
	gone  []goneRow // the rows that it deletes
	saved plan.Document
}

// mergeMarkdown merges doc, a plan read from markdown that was written from base, into the stored plan, and saves it. It
// returns errConflicts, with the conflicts in res, when both changed the same thing and opts settles nothing. With
// artifactsOf, doc's markdown says nothing about artifacts, and it has that plan's.
func mergeMarkdown(ctx context.Context, tx *store.Tx, env Env, name string, doc *plan.Document, base, stored plan.Document, artifactsOf *plan.Document, opts cache.Options, all pushingAll) (m merged, err error) {
	if err := adoptIDs(doc, base); err != nil {
		return m, err
	}
	if artifactsOf != nil {
		doc.Artifacts = artifactsOfTasksIn(*doc, artifactsOf.Artifacts)
	}
	if err := resolveBlockerRefs(ctx, tx, doc, base, all.later); err != nil {
		return m, err
	}
	if err := adoptWaits(ctx, tx, doc, base, stored); err != nil {
		return m, err
	}
	var draft []byte
	if draft, m.gone, err = draftFor(*doc, base); err != nil {
		return m, err
	}
	if m.res, err = cache.MergeWith(draft, &base, &stored, env.newID, opts); err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if len(m.res.Conflicts) > 0 && opts.Resolve == cache.ResolveNone {
		return m, errConflicts
	}
	mdplan.EnsureSections(&m.res.Doc, env.newID)
	if err := checkSlugFree(ctx, tx, m.res.Doc.Plan.ID, m.res.Doc.Plan.Slug); err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if err := startPushed(ctx, tx, *doc, base, m.res.Doc); err != nil { // before the save, which could bring back an older start
		return m, fmt.Errorf("%s: %w", name, err)
	}
	save := m.res.Doc
	if all.hold != nil {
		if save, err = all.hold(save); err != nil {
			return m, fmt.Errorf("%s: %w", name, err)
		}
	}
	r, err := tx.SaveByID(ctx, save)
	if err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	m.saved = r.Doc
	return m, nil
}

// fail prints why the file wasn't pushed.
func (p *push) fail(env Env, err error) int {
	if !errors.Is(err, errConflicts) {
		return fail(env, "%v", err)
	}
	// Save nothing, write nothing, and say how to settle them.
	for _, c := range p.res.Conflicts {
		fmt.Fprintf(env.Stderr, "gad: %s: %s\n", p.path, c) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	why := ""
	if p.noBase != "" {
		why = fmt.Sprintf(" (%s %s, so every difference from SQLite is one)", p.path, p.noBase)
	}
	return fail(env, "%s: %d conflict(s)%s; nothing was saved and no file was written. To settle every one:\n"+
		"  gad sync push %s --resolve=file   (the file's values)\n"+
		"  gad sync push %s --resolve=db     (SQLite's values; the file's other edits still save)\n"+
		"  add --dry-run to see what either would do; to mix, edit the file to the values you want, then --resolve=file",
		p.path, len(p.res.Conflicts), why, p.path, p.path)
}

// report fills in files and says on stderr what the push settled, renamed and deleted.
func (p *push) report(env Env, resolve cache.Resolve) {
	for _, c := range p.res.Conflicts {
		_, _ = fmt.Fprintf(env.Stderr, "gad: %s: %s; settled with --resolve=%s\n", p.path, c, resolve)
	}
	p.files.PlanID, p.files.Slug = p.saved.Plan.ID, p.saved.Plan.Slug
	if p.saved.Plan.Slug != p.slug {
		fmt.Fprintf(env.Stderr, "gad: warning: %s: the plan's slug is %s, but the file is named %s.md; gad sync pull %s writes %s.md\n", //nolint:errcheck // stderr: nowhere left to report a failed write
			p.path, p.saved.Plan.Slug, p.slug, p.saved.Plan.ID, p.saved.Plan.Slug)
	}
	p.files.Created, p.files.Updated, p.files.Deleted = countChanges(p.before, p.saved)
	if p.before != nil {
		for _, a := range p.before.Artifacts {
			if i := slices.IndexFunc(p.saved.Artifacts, func(x plan.Artifact) bool { return x.ID == a.ID }); i >= 0 && p.saved.Artifacts[i].Slug != a.Slug {
				warnf(env, "%s: %s (%s) is now %s; text that names it isn't rewritten", p.path, a.Label(), a.Title, p.saved.Artifacts[i].Label())
			}
		}
	}
	for _, g := range p.gone {
		if !hasID(p.saved, g.id) { // --resolve=db keeps a stored row the file lacks
			fmt.Fprintf(env.Stderr, "gad: %s: deleted %s\n", p.path, g.name) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
}

// write rewrites the markdown and the hidden files from the saved plan. It reports whether it could,
// having said on stderr what to do if not.
func (p *push) write(env Env, keepVersion bool) bool {
	// A version names one set of contents, so an edited file always gets a new one. A file that's as it was
	// at its version keeps it, or loading a database would change every plan file in git.
	var md []byte
	version := p.version
	unedited := keepVersion || (p.hidden != nil && mdplan.Unedited(p.src, p.hidden.doc, p.hidden.version))
	if v := mdplan.Version(p.src); v != "" && unedited && mdplan.Unedited(p.src, p.saved, v) {
		version = v
		if keepVersion {
			md = p.src // even from before plans had an ## Artifacts section
		}
	}
	if md == nil {
		md = mdplan.RenderAt(p.saved, version)
	}
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, p.saved) })
	if err == nil {
		// The markdown first, the base last. If gad stops between them, the next push reads the new
		// file, whose version isn't the old base's, so it takes its base from history.
		err = writeFiles(map[string][]byte{
			p.files.Cache: data.Bytes(), p.files.Base: baseBytes(data.Bytes(), version), p.files.Markdown: md,
		}, p.files.Markdown, p.files.Cache, p.files.Base)
	}
	if err != nil {
		fmt.Fprintf(env.Stderr, "gad: saved, but couldn't write the files: %v\n  to write them again: %s\n", err, pullDiscard(env, p.saved.Plan.ID, filepath.Dir(p.path))) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return err == nil
}

// warnNewQuestions warns about each question of saved that's new or asks something else than before.
func warnNewQuestions(tx *store.Tx, before *plan.Document, saved plan.Document) {
	asked := map[string]plan.Blocker{}
	if before != nil {
		for _, b := range before.Blockers {
			asked[b.ID] = b
		}
	}
	for _, b := range saved.Blockers {
		if was, ok := asked[b.ID]; !ok || was.Kind != b.Kind || !eqStr(was.Body, b.Body) {
			warnQuestion(tx, saved, b)
		}
	}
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
	st, doc, code := loadPlan(env, *dbPath, pos[0])
	if st == nil {
		return code
	}
	ps, err := loadPulls(st, []string{doc.Plan.ID})
	st.Close() //nolint:errcheck // only read from: nothing to lose
	if err != nil {
		return fail(env, "%v", err)
	}
	p := ps[0]
	if status := p.doc.Plan.Status; status != plan.PlanActive && status != "" && !flagSet(fs, "dir") {
		// A closed plan's file is archived; don't bring it back into
		// plans/ by accident.
		return fail(env, "plan %s is %s: its file isn't written to %s. To write it anyway, name the directory: gad sync pull %s --dir <dir>",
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
	st, err := openExisting(env, dbPath)
	if err == nil {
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
	base, err := readBase(p.files.Base)
	if err != nil {
		return err
	}
	if base == nil || !mdplan.Unedited(md, base.doc, base.version) {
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
		p.files.Cache: data.Bytes(), p.files.Base: baseBytes(data.Bytes(), p.version), p.files.Markdown: mdplan.RenderAt(p.doc, p.version),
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

// mergeBase is the plan as it was when the file was written, to tell the file's edits from changes
// made in SQLite since. hidden is the base beside the file, nil when there's none.
//
// When nothing says what that was, it returns the stored plan as its file would read, and why: then
// every difference is a conflict, since gad can't tell whose it is. Comparing with the file as it would
// read leaves out what markdown can't hold (a resolved time, say).
func mergeBase(ctx context.Context, tx *store.Tx, src []byte, hidden *baseCopy, stored plan.Document, newID plan.IDGen) (base plan.Document, noBase string, err error) {
	version := mdplan.Version(src)
	switch {
	case hidden != nil && version == hidden.version:
		return hidden.doc, "", nil
	case hidden != nil && version == "" && !bytes.Contains(src, []byte("gad:plan:"+hidden.doc.Plan.ID)):
		return hidden.doc, "", nil // the title lost its comment in an edit
	case version != "":
		// No base (a second checkout), or git swapped the file for another version.
		d, err := tx.PlanAtVersion(ctx, stored.Plan.ID, version)
		if err == nil || !errors.Is(err, store.ErrNotFound) {
			return d, "", err
		}
		now, err := tx.PlanVersion(ctx, stored.Plan.ID)
		if err != nil {
			return d, "", err
		}
		if hidden != nil && version > now {
			return hidden.doc, "", nil // newer work from another database, brought in by git
		}
		noBase = "was written from a version this database doesn't have, " + version
	case hidden != nil:
		// The base has a version, and gad writes both at once: the file is from before versions.
		noBase = "is from before gad wrote a plan's version in its title"
	default:
		noBase = "has no base copy"
	}
	base, _, err = mdplan.Parse(mdplan.Render(stored), stored.Plan.Slug, newID)
	if err != nil {
		return base, "", fmt.Errorf("the stored plan doesn't read back from its markdown: %w", err)
	}
	return base, noBase, nil
}

// baseCopy is a hidden base: a plan as last pushed or pulled, and its version then ("" in a base from
// before gad wrote versions). The file is the plan document with a "version" key first.
type baseCopy struct {
	doc     plan.Document
	version string
}

// baseBytes adds the version to an encoded plan document.
func baseBytes(doc []byte, version string) []byte {
	return append(fmt.Appendf(nil, "{\n  \"version\": %q,", version), bytes.TrimPrefix(doc, []byte("{"))...)
}

// readBase reads a hidden base copy; nil when there's none.
func readBase(path string) (*baseCopy, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the base copy beside the plan the user named
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var b baseCopy
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) == nil && top["version"] != nil { // anything else is for Decode to report
		if err = json.Unmarshal(top["version"], &b.version); err == nil {
			delete(top, "version")
			data, err = json.Marshal(top)
		}
	}
	if err == nil {
		b.doc, err = plan.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w; to rewrite it from SQLite (losing the file's unpushed edits): gad sync pull <plan-id> --discard", path, err)
	}
	return &b, nil
}

// adoptIDs gives rows the markdown lost their ID comment from (so parsing gave them new IDs) the
// ID of the base row with the same slug: the plan itself, its phases and its tasks. Notes,
// blockers and links have no slug a reader writes, so one without its comment is new; parsing
// refuses an artifact without one.
func adoptIDs(doc *plan.Document, base plan.Document) error {
	swap := map[string]string{}
	if doc.Plan.ID != base.Plan.ID {
		swap[doc.Plan.ID] = base.Plan.ID
	}
	ids := map[string]bool{}
	for _, p := range doc.Phases {
		ids[p.ID] = true
	}
	for _, t := range doc.Tasks {
		ids[t.ID] = true
	}
	phaseBySlug, taskBySlug := map[string]string{}, map[string]string{}
	for _, p := range base.Phases {
		phaseBySlug[p.Slug] = p.ID
	}
	for _, t := range base.Tasks {
		taskBySlug[t.Slug] = t.ID
	}
	for _, p := range doc.Phases {
		if id, ok := phaseBySlug[p.Slug]; ok && id != p.ID && !ids[id] && !hasID(base, p.ID) {
			swap[p.ID] = id
		}
	}
	for _, t := range doc.Tasks {
		if id, ok := taskBySlug[t.Slug]; ok && id != t.ID && !ids[id] && !hasID(base, t.ID) {
			swap[t.ID] = id
		}
	}
	if len(swap) == 0 {
		return nil
	}
	return rewriteIDs(doc, swap)
}

// artifactsOfTasksIn is as without the tasks doc doesn't have.
func artifactsOfTasksIn(doc plan.Document, as []plan.Artifact) []plan.Artifact {
	out := slices.Clone(as)
	for i := range out {
		out[i].TaskIDs = slices.DeleteFunc(slices.Clone(out[i].TaskIDs), func(id string) bool {
			return !slices.ContainsFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == id })
		})
	}
	return out
}

// resolveBlockerRefs gives each task blocker that waits on a task in another plan that task's ID.
// Markdown holds only its "<plan-slug>:<task-slug>", and the merge compares IDs: without this, a
// stored blocker read back from its own file looks like its blocking task was resolved. A
// reference as the base wrote it is still the base's task, even if that task was renumbered
// since. One that names no stored task is left for the store, which says what to do with it, and one in a
// plan in later for holdBlockers.
func resolveBlockerRefs(ctx context.Context, tx *store.Tx, doc *plan.Document, base plan.Document, later map[string]bool) error {
	was := map[string]plan.Blocker{}
	for _, b := range base.Blockers {
		was[b.ID] = b
	}
	for i := range doc.Blockers {
		b := &doc.Blockers[i]
		if b.Kind != plan.BlockerTask || b.BlockingTaskID != "" || b.BlockingTaskRef == nil {
			continue
		}
		if w, ok := was[b.ID]; ok && w.BlockingTaskID != "" && eqStr(w.BlockingTaskRef, b.BlockingTaskRef) {
			b.BlockingTaskID = w.BlockingTaskID
			continue
		}
		planSlug, taskSlug, ok := plan.SplitTaskRef(*b.BlockingTaskRef)
		if !ok || later[planSlug] {
			continue
		}
		on, err := tx.Load(ctx, planSlug)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		for _, t := range on.Tasks {
			if t.Slug == taskSlug {
				b.BlockingTaskID = plan.NullID(t.ID)
			}
		}
	}
	return nil
}

// adoptWaits gives the file's waits, which the markdown has no ID for, the ID of the same wait in the base or in
// SQLite: the one with the same two ends. It first finds what each waits on in another plan.
func adoptWaits(ctx context.Context, tx *store.Tx, doc *plan.Document, base, stored plan.Document) error {
	known := map[[2]string]string{}
	for _, d := range []plan.Document{stored, base} {
		for _, w := range d.Waits {
			known[[2]string{w.Waiting(), w.On()}] = w.ID
		}
	}
	for i := range doc.Waits {
		w := &doc.Waits[i]
		if w.On() == "" && w.BlockingRef != nil {
			for _, d := range []plan.Document{base, stored} { // as the base wrote it, also if it was renumbered since
				for _, o := range d.Waits {
					if w.On() == "" && o.Waiting() == w.Waiting() && eqStr(o.BlockingRef, w.BlockingRef) {
						w.BlockingTaskID, w.BlockingBlockerID = o.BlockingTaskID, o.BlockingBlockerID
					}
				}
			}
		}
		if w.On() == "" && w.BlockingRef != nil {
			planSlug, slug, _ := plan.SplitTaskRef(*w.BlockingRef)
			on, err := tx.Load(ctx, planSlug)
			if errors.Is(err, store.ErrNotFound) {
				continue // the store says so
			}
			if err != nil {
				return err
			}
			w.BlockingTaskID, w.BlockingBlockerID = plan.NullID(findSlug(on, "task", slug)), plan.NullID(findSlug(on, "blocker", slug))
		}
		if id, ok := known[[2]string{w.Waiting(), w.On()}]; ok {
			w.ID = id
		}
	}
	return nil
}

// rewriteIDs replaces each old ID in doc with its new one, everywhere it appears: the row's own
// id and every reference to it. IDs are UUIDs, so replacing the quoted string in the JSON is exact.
func rewriteIDs(doc *plan.Document, swap map[string]string) error {
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, *doc) })
	if err != nil {
		return err
	}
	b := data.Bytes()
	for old, id := range swap {
		b = bytes.ReplaceAll(b, []byte(`"`+old+`"`), []byte(`"`+id+`"`))
	}
	d, err := plan.Decode(bytes.NewReader(b))
	if err != nil {
		return err
	}
	*doc = d
	return nil
}

// goneRow is a row a push deletes: its ID, and how stderr names it.
type goneRow struct{ id, name string }

// waitText says what a wait is, for a message: "wait of 3.1 on B2".
func waitText(d plan.Document, w plan.Wait) string {
	name := func(id string) string {
		for _, b := range d.Blockers {
			if b.ID == id {
				return b.Slug
			}
		}
		return taskSlugIn(d, id)
	}
	on := name(w.On())
	if on == "" && w.BlockingRef != nil {
		on = *w.BlockingRef
	}
	return fmt.Sprintf("wait of %s on %s", name(w.Waiting()), on)
}

// draftFor is the working copy for a push: the parsed markdown as a plan document, plus each row
// of the base the markdown no longer has, marked "deleted": true, which the merge needs (it
// refuses a row that's just missing). It also returns each deletion.
func draftFor(doc plan.Document, base plan.Document) ([]byte, []goneRow, error) {
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, doc) })
	if err != nil {
		return nil, nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data.Bytes(), &m); err != nil {
		return nil, nil, err
	}
	var gone []goneRow
	add := func(list string, have map[string]bool, ids []string, name func(int) string) error {
		var items []json.RawMessage
		if raw, ok := m[list]; ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &items); err != nil {
				return err
			}
		}
		if list == "tasks" || list == "blockers" {
			// The document leaves out an empty Task Breakdown field, which the merge reads as unchanged.
			// The file holds every field, so one it doesn't have is null.
			for i, raw := range items {
				var t map[string]json.RawMessage
				if err := json.Unmarshal(raw, &t); err != nil {
					return err
				}
				fields := []string{"design", "relevant_files", "unknowns", "verification"}
				if list == "blockers" {
					fields = []string{"body", "relevant_files"}
				}
				for _, f := range fields {
					if t[f] == nil {
						t[f] = json.RawMessage("null")
					}
				}
				var err error
				if items[i], err = json.Marshal(t); err != nil {
					return err
				}
			}
		}
		for i, id := range ids {
			if !have[id] {
				items = append(items, json.RawMessage(fmt.Sprintf(`{"id": %q, "deleted": true}`, id)))
				gone = append(gone, goneRow{id, name(i)})
			}
		}
		raw, err := json.Marshal(items)
		m[list] = raw
		return err
	}
	have := map[string]bool{}
	for _, p := range doc.Phases {
		have[p.ID] = true
	}
	for _, t := range doc.Tasks {
		have[t.ID] = true
	}
	for _, n := range doc.Notes {
		have[n.ID] = true
	}
	for _, b := range doc.Blockers {
		have[b.ID] = true
	}
	for _, w := range doc.Waits {
		have[w.ID] = true
	}
	for _, l := range doc.Links {
		have[l.ID] = true
	}
	for _, a := range doc.Artifacts {
		have[a.ID] = true
	}
	ids := func(n int, id func(int) string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = id(i)
		}
		return out
	}
	steps := []struct {
		list string
		ids  []string
		name func(int) string
	}{
		{
			"phases", ids(len(base.Phases), func(i int) string { return base.Phases[i].ID }),
			func(i int) string { return fmt.Sprintf("phase %s (%s)", base.Phases[i].Slug, base.Phases[i].Title) },
		},
		{
			"tasks", ids(len(base.Tasks), func(i int) string { return base.Tasks[i].ID }),
			func(i int) string { return fmt.Sprintf("task %s (%s)", base.Tasks[i].Slug, base.Tasks[i].Title) },
		},
		{
			"notes", ids(len(base.Notes), func(i int) string { return base.Notes[i].ID }),
			func(i int) string { return fmt.Sprintf("note %s", base.Notes[i].Slug) },
		},
		{
			"blockers", ids(len(base.Blockers), func(i int) string { return base.Blockers[i].ID }),
			func(i int) string { return fmt.Sprintf("blocker %s", base.Blockers[i].Slug) },
		},
		{
			"waits", ids(len(base.Waits), func(i int) string { return base.Waits[i].ID }),
			func(i int) string { return waitText(base, base.Waits[i]) },
		},
		{
			"links", ids(len(base.Links), func(i int) string { return base.Links[i].ID }),
			func(i int) string { return fmt.Sprintf("link %s", base.Links[i].Slug) },
		},
		{
			"artifacts", ids(len(base.Artifacts), func(i int) string { return base.Artifacts[i].ID }),
			func(i int) string { return fmt.Sprintf("%s (%s)", base.Artifacts[i].Label(), base.Artifacts[i].Title) },
		},
	}
	for _, s := range steps {
		if err := add(s.list, have, s.ids, s.name); err != nil {
			return nil, nil, err
		}
	}
	out, err := json.MarshalIndent(m, "", "  ")
	return out, gone, err
}

// pullDiscard is the command that rewrites a plan's file and hidden files from SQLite, in dir.
// It names the database when the command that failed was given another than the default.
func pullDiscard(env Env, id, dir string) string {
	cmd := "gad sync pull " + id
	if env.refs != nil && env.refs.db != nil && *env.refs.db != defaultDB(env) {
		cmd += " --db " + *env.refs.db
	}
	if filepath.Clean(dir) != "plans" {
		cmd += " --dir " + dir
	}
	return cmd + " --discard"
}

// freshIDs returns the IDs of doc's rows that src has no ID comment for: the ones parsing made.
func freshIDs(doc plan.Document, src []byte) map[string]bool {
	out := map[string]bool{}
	check := func(id string) {
		if !bytes.Contains(src, []byte(":"+id+" -->")) {
			out[id] = true
		}
	}
	for _, p := range doc.Phases {
		check(p.ID)
	}
	for _, t := range doc.Tasks {
		check(t.ID)
	}
	for _, n := range doc.Notes {
		check(n.ID)
	}
	for _, b := range doc.Blockers {
		check(b.ID)
	}
	for _, l := range doc.Links {
		check(l.ID)
	}
	for _, a := range doc.Artifacts {
		check(a.ID)
	}
	return out
}

// hasID reports whether any row of d has the ID.
func hasID(d plan.Document, id string) bool {
	return slices.ContainsFunc(d.Phases, func(p plan.Phase) bool { return p.ID == id }) ||
		slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }) ||
		slices.ContainsFunc(d.Notes, func(n plan.Note) bool { return n.ID == id }) ||
		slices.ContainsFunc(d.Blockers, func(b plan.Blocker) bool { return b.ID == id }) ||
		slices.ContainsFunc(d.Links, func(l plan.Link) bool { return l.ID == id }) ||
		slices.ContainsFunc(d.Artifacts, func(a plan.Artifact) bool { return a.ID == id })
}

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
// and the hidden working copy and base.
func runSyncPush(env Env, args []string) int {
	fs := newFlagSet(env, "gad sync push")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	resolveFlag := fs.String("resolve", "", "settle every conflict with the file's values (file) or SQLite's (db)")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 || !strings.HasSuffix(pos[0], ".md") {
		return usageError(env, "sync push: want one markdown plan, plans/<slug>.md")
	}
	resolve := cache.Resolve(*resolveFlag)
	if resolve != cache.ResolveNone && resolve != cache.ResolveFile && resolve != cache.ResolveDB {
		return usageError(env, "sync push: --resolve is file or db, not %q", *resolveFlag)
	}
	path := pos[0]
	src, err := os.ReadFile(path) //nolint:gosec // the plan file the user named
	if err != nil {
		return fail(env, "%v", err)
	}
	slug := strings.TrimSuffix(filepath.Base(path), ".md")
	doc, code := parseMarkdown(env, path, src, slug, "run gad sync push "+path+" again")
	if code != ExitOK {
		return code
	}
	files := syncFiles(filepath.Dir(path), doc.Plan)
	files.Markdown = path
	warnOldFiles(env, filepath.Dir(path), doc.Plan.Slug)
	base, err := readBase(files.Base)
	if err != nil {
		return fail(env, "%v", err)
	}

	ctx := context.Background()
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open

	var (
		res      cache.Result
		draft    []byte
		saved    plan.Document
		before   *plan.Document
		gone     []goneRow // what the push deletes, for the summary on stderr
		conflict = errors.New("conflicts")
		opts     = cache.Options{Resolve: resolve}
	)
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		if base == nil {
			stored, err := tx.LoadByID(ctx, doc.Plan.ID)
			if errors.Is(err, store.ErrNotFound) {
				// A new plan: the same checks and save as `plans create`.
				r, err := createPlan(ctx, tx, doc, path, func(string, bool) string { return "" })
				if err != nil {
					return err
				}
				saved = r.Doc
				return nil
			}
			if err != nil {
				return err
			}
			// A stored plan's file with no base: a second checkout. Compare the file with the
			// stored plan as its file would read, so what markdown can't hold (a cleared time, say)
			// isn't a difference. Every difference is a conflict.
			asFile, _, err := mdplan.Parse(mdplan.Render(stored), stored.Plan.Slug, env.newID)
			if err != nil {
				return fmt.Errorf("%s: the stored plan doesn't read back from its markdown: %w", path, err)
			}
			base = &asFile
			opts.NoBase, opts.Fresh = true, freshIDs(doc, src)
		}
		stored, err := tx.LoadByID(ctx, base.Plan.ID)
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("%s: plan %s isn't stored (deleted since the last push?). To store this file as a new plan, delete %s and push again", path, base.Plan.ID, files.Base)
		}
		if err != nil {
			return err
		}
		before = &stored
		if doc.Plan.ID != base.Plan.ID && bytes.Contains(src, []byte("gad:plan:"+doc.Plan.ID)) {
			// The file names its plan, and the base beside it is another plan's (copied or
			// misplaced): merging would rewrite this file into that plan.
			return fmt.Errorf("%s is plan %s, but its base copy %s is plan %s; move the base away, or pull the plan this file belongs to", path, doc.Plan.ID, files.Base, base.Plan.ID)
		}
		if doc.Plan.Slug != base.Plan.Slug {
			// The slug comes from the filename, which a push never renames; the base has the
			// slug as stored (renamed in SQLite since, say). Don't read the old filename as an edit.
			doc.Plan.Slug = base.Plan.Slug
		}
		if err := adoptIDs(&doc, *base); err != nil {
			return err
		}
		if err := resolveBlockerRefs(ctx, tx, &doc, *base); err != nil {
			return err
		}
		if draft, gone, err = draftFor(doc, *base); err != nil {
			return err
		}
		if res, err = cache.MergeWith(draft, base, &stored, env.newID, opts); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if len(res.Conflicts) > 0 && resolve == cache.ResolveNone {
			return conflict
		}
		mdplan.EnsureSections(&res.Doc, env.newID)
		if err := checkSlugFree(ctx, tx, res.Doc.Plan.ID, res.Doc.Plan.Slug); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		r, err := tx.SaveByID(ctx, res.Doc)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		saved = r.Doc
		return nil
	})
	if errors.Is(err, conflict) {
		// Save nothing, write nothing, and say how to settle them.
		for _, c := range res.Conflicts {
			fmt.Fprintf(env.Stderr, "gad: %s: %s\n", path, c) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
		why := ""
		if opts.NoBase {
			why = fmt.Sprintf(" (%s has no base copy, so every difference from SQLite is one)", path)
		}
		return fail(env, "%s: %d conflict(s)%s; nothing was saved and no file was written. To settle every one:\n"+
			"  gad sync push %s --resolve=file   (the file's values)\n"+
			"  gad sync push %s --resolve=db     (SQLite's values; the file's other edits still save)\n"+
			"  add --dry-run to see what either would do; to mix, edit the file to the values you want, then --resolve=file",
			path, len(res.Conflicts), why, path, path)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, c := range res.Conflicts {
		_, _ = fmt.Fprintf(env.Stderr, "gad: %s: %s; settled with --resolve=%s\n", path, c, resolve)
	}

	files.PlanID, files.Slug = saved.Plan.ID, saved.Plan.Slug
	if saved.Plan.Slug != slug {
		fmt.Fprintf(env.Stderr, "gad: warning: %s: the plan's slug is %s, but the file is named %s.md; gad sync pull %s writes %s.md\n", //nolint:errcheck // stderr: nowhere left to report a failed write
			path, saved.Plan.Slug, slug, saved.Plan.ID, saved.Plan.Slug)
	}
	files.Created, files.Updated, files.Deleted = countChanges(before, saved)
	for _, g := range gone {
		if !hasID(saved, g.id) { // --resolve=db keeps a stored row the file lacks
			fmt.Fprintf(env.Stderr, "gad: %s: deleted %s\n", path, g.name) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
	if *dryRun {
		files.DryRun = true
		if code := printFiles(env, files, false); code != ExitOK {
			return code
		}
		fmt.Fprintln(env.Stderr, "dry run: nothing saved or written") //nolint:errcheck // stderr: nowhere left to report a failed write
		return ExitOK
	}
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, saved) })
	if err != nil {
		return fail(env, "saved, but couldn't encode the plan: %v\n  to write the files: %s", err, pullDiscard(saved.Plan.ID, filepath.Dir(path)))
	}
	// The markdown first, the base last. If gad stops between them, the next push reads the new
	// file against the old base: every difference is a value SQLite already has, so nothing is
	// reverted (a row this push created is refused as unknown to the base, with a hint to pull).
	// The other order would read the old file against the new base, as edits that undo the push.
	err = writeFiles(map[string][]byte{
		files.Cache: data.Bytes(), files.Base: data.Bytes(), files.Markdown: mdplan.Render(saved),
	}, files.Markdown, files.Cache, files.Base)
	if err != nil {
		fmt.Fprintf(env.Stderr, "gad: saved, but couldn't write the files: %v\n  to write them again: %s\n", err, pullDiscard(saved.Plan.ID, filepath.Dir(path))) //nolint:errcheck // stderr: nowhere left to report a failed write
		return ExitSaved
	}
	return printFiles(env, files, true)
}

// runSyncPull writes a stored plan's markdown and its hidden working copy and base into dir. It
// refuses to overwrite a markdown file with edits not yet pushed (one that differs from the render
// of its base, or that has no base), unless --discard.
func runSyncPull(env Env, args []string) int {
	fs := newFlagSet(env, "gad sync pull")
	dbPath := dbFlag(env, fs)
	dir := fs.String("dir", "plans", "directory to write <slug>.md and its hidden working files in")
	discard := fs.Bool("discard", false, "overwrite a markdown file that has edits not yet pushed, losing them")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "sync pull: want exactly one <plan-id>")
	}
	st, doc, code := loadPlan(env, *dbPath, pos[0])
	if st == nil {
		return code
	}
	st.Close() //nolint:errcheck // only read from: nothing to lose
	if _, dirGiven := flagValue(args, "dir"); doc.Plan.Status != plan.PlanActive && doc.Plan.Status != "" && !dirGiven {
		// An archived plan's file is archived; don't bring it back into
		// plans/ by accident.
		return fail(env, "plan %s is %s: its file isn't written to %s. To write it anyway, name the directory: gad sync pull %s --dir <dir>",
			doc.Plan.Slug, doc.Plan.Status, *dir, pos[0])
	}
	files := syncFiles(*dir, doc.Plan)
	warnOldFiles(env, *dir, doc.Plan.Slug)
	if !*discard {
		md, err := os.ReadFile(files.Markdown)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return fail(env, "%v", err)
		default:
			base, err := readBase(files.Base)
			if err != nil {
				return fail(env, "%v", err)
			}
			if base == nil || !bytes.Equal(md, mdplan.Render(*base)) {
				return fail(env, "%s has edits that aren't pushed yet (or no base copy); push it first, settling any conflict with --resolve=file or --resolve=db:\n  gad sync push %s\n  then pull again, or discard the file's edits: %s",
					files.Markdown, files.Markdown, pullDiscard(doc.Plan.ID, *dir))
			}
		}
	}
	data, err := encoded(func(w io.Writer) error { return plan.Encode(w, doc) })
	if err != nil {
		return fail(env, "%v", err)
	}
	err = writeFiles(map[string][]byte{
		files.Cache: data.Bytes(), files.Base: data.Bytes(), files.Markdown: mdplan.Render(doc),
	}, files.Cache, files.Base, files.Markdown)
	if err != nil {
		return fail(env, "%v", err)
	}
	return printFiles(env, files, false)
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

// readBase reads a hidden base copy; nil when there's none.
func readBase(path string) (*plan.Document, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the base copy beside the plan the user named
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%s: %w; to rewrite it from SQLite (losing the file's unpushed edits): gad sync pull <plan-id> --discard", path, err)
	}
	return &d, nil
}

// adoptIDs gives rows the markdown lost their ID comment from (so parsing gave them new IDs) the
// ID of the base row with the same slug: the plan itself, its phases and its tasks. Notes,
// blockers and links have no slug a reader writes, so one without its comment is new.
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

// resolveBlockerRefs gives each task blocker that waits on a task in another plan that task's ID.
// Markdown holds only its "<plan-slug>:<task-slug>", and the merge compares IDs: without this, a
// stored blocker read back from its own file looks like its blocking task was cleared. A
// reference as the base wrote it is still the base's task, even if that task was renumbered
// since. One that names no stored task is left for the store, which says what to do with it.
func resolveBlockerRefs(ctx context.Context, tx *store.Tx, doc *plan.Document, base plan.Document) error {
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
		if !ok {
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
	for _, l := range doc.Links {
		have[l.ID] = true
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
			"links", ids(len(base.Links), func(i int) string { return base.Links[i].ID }),
			func(i int) string { return fmt.Sprintf("link %s", base.Links[i].Slug) },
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
func pullDiscard(id, dir string) string {
	cmd := "gad sync pull " + id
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
	return out
}

// hasID reports whether any row of d has the ID.
func hasID(d plan.Document, id string) bool {
	return slices.ContainsFunc(d.Phases, func(p plan.Phase) bool { return p.ID == id }) ||
		slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }) ||
		slices.ContainsFunc(d.Notes, func(n plan.Note) bool { return n.ID == id }) ||
		slices.ContainsFunc(d.Blockers, func(b plan.Blocker) bool { return b.ID == id }) ||
		slices.ContainsFunc(d.Links, func(l plan.Link) bool { return l.ID == id })
}

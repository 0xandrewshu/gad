package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/cache"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// gad sync push's work on the database, which a server does for a client:
// the client reads the plan files and their bases, and writes what the push saved back to them.

// PushInput is a push of one plan file, or with All, of every one in a directory, all or none.
type PushInput struct {
	Files   []*Push
	Resolve cache.Resolve
	All     bool
	Dir     string                 // the directory, as the client names it, for the summary of a failed --all
	Origin  Origin                 // where a new plan is from: the repo, branch and checkout of the files
	Discard func(id string) string // the command that rewrites a plan's files from the database, for hints
	NewID   plan.IDGen
}

// PushFailed is why some files of a push failed: a line for each, after `gad: `. Nothing was saved.
type PushFailed struct {
	Lines []string
	errs  []error // each file's error, for its kind
}

func (e *PushFailed) Error() string { return strings.Join(e.Lines, "\ngad: ") }

// Is gives a failed push the kind of its files' errors. A conflict with what's stored is ErrStale, which a server
// answers with 409; a request no retry can fix, such as two files of one plan, is ErrUsage (400), and a missing row
// ErrNotFound; any other failure is ErrStale, as a push's have always been.
func (e *PushFailed) Is(target error) bool {
	for _, err := range e.errs {
		if errors.Is(err, ErrConflicts) {
			return target == ErrStale
		}
	}
	for _, kind := range []error{ErrUsage, ErrNotFound, ErrNeedsFix} {
		if len(e.errs) > 0 && errors.Is(e.errs[0], kind) {
			return target == kind
		}
	}
	return target == ErrStale
}

// set records o as where a plan is from, if it's in a repo.
func (o Origin) set(ctx context.Context, tx *store.Tx, planID string) error {
	if o.Repo == "" {
		return nil
	}
	return tx.SetPlanOrigin(ctx, planID, o.Repo, o.Branch, o.Directory)
}

// PushFiles saves every file of in, in tx: a new plan for a file that isn't stored, else a three-way merge of its edits
// with SQLite. When any file fails, it returns a *PushFailed, and the caller rolls tx back. On success each Push has
// the plan as saved and its version.
func PushFiles(ctx context.Context, tx *store.Tx, d Deps, in PushInput) error {
	switch in.Resolve {
	case cache.ResolveNone, cache.ResolveFile, cache.ResolveDB:
	default: // an unknown one would merge as if none were given, and say nothing
		return Usage(fmt.Sprintf("--resolve %q: want file or db", in.Resolve))
	}
	var lines []string
	failed := 0
	var errs []error
	check := func(p *Push, err error) bool {
		if err != nil {
			lines = append(lines, p.failLines(err)...)
			errs = append(errs, err)
			failed++
		}
		return err == nil
	}
	// Every base first: saving one plan can touch another, and its version then isn't the one its file is compared
	// with.
	var ready []*Push
	byID := map[string]string{}
	for _, p := range in.Files {
		err := p.findBase(ctx, tx, in.NewID)
		if other, ok := byID[p.PlanID]; ok && err == nil {
			err = errorOf(ErrUsage, "%s is the same plan as %s (%s); move one of them away", p.Path, other, p.PlanID)
		}
		byID[p.PlanID] = p.Path
		if check(p, err) {
			ready = append(ready, p)
		}
	}
	// With --all, the plans not saved yet: their tasks may still be renumbered.
	var later map[string]bool
	if in.All {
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
		if check(p, p.save(ctx, tx, d, in, later)) {
			if err := CheckNewQuestions(ctx, tx, p.Before, p.Saved); err != nil {
				check(p, fmt.Errorf("%s: %w", p.Path, err))
			}
		}
	}
	if failed == 0 {
		for _, p := range ready {
			check(p, p.addHeld(ctx, tx))
		}
	}
	if failed > 0 {
		if in.All {
			lines = append(lines, fmt.Sprintf("sync push --all: %d of %d files in %s failed (above); nothing was saved and no file was written", failed, len(in.Files), in.Dir))
		}
		return &PushFailed{Lines: lines, errs: errs}
	}
	// Likewise, a plan saved early may have changed since (a link to a later one, now stored).
	for _, p := range in.Files {
		var err error
		if p.Saved, err = tx.LoadByID(ctx, p.Saved.Plan.ID); err != nil {
			return err
		}
		if p.Version, err = tx.PlanVersion(ctx, p.Saved.Plan.ID); err != nil {
			return err
		}
	}
	return nil
}

// NewPush reads a plan file the client sent, named path, its name without .md slug (with its base copy's name,
// basePath, and its bytes, nil when there's none), as the client read it: the client has reported the markdown's
// warnings and errors.
func NewPush(path, slug, basePath string, src, base []byte, newID plan.IDGen) (*Push, error) {
	doc, _, err := mdplan.Parse(src, slug, newID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	p := &Push{Path: path, Slug: slug, BasePath: basePath, Src: src, Doc: doc}
	if base != nil {
		if p.Hidden, err = ParseBase(basePath, base); err != nil {
			return nil, err
		}
	}
	return p, nil
}

// slugs are the names a blocker in another file may use for the plan: the file's, and the stored one.
func (p *Push) slugs() []string {
	out := []string{p.Doc.Plan.Slug}
	if p.Before != nil {
		out = append(out, p.Before.Plan.Slug)
	}
	return out
}

// holdBlockers takes blockers out of doc that can't be saved yet, and keeps them in p for addHeld: those on
// a task that isn't stored, which would be saved as external ones, or in a plan in later, whose push may
// give that number to another task. It takes the same task's other new blockers too. Stored ones stay, so
// the save still checks the task's status against them. A 🚫 task needs an open blocker, so without any it's
// ⬜ until then.
func (p *Push) holdBlockers(ctx context.Context, tx *store.Tx, doc plan.Document, later map[string]bool) (plan.Document, error) {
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
	if p.Before != nil {
		for _, b := range p.Before.Blockers {
			stored[b.ID] = true
		}
		for _, t := range p.Before.Tasks {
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
func (p *Push) addHeld(ctx context.Context, tx *store.Tx) error {
	if len(p.held) == 0 {
		return nil
	}
	doc, err := tx.LoadByID(ctx, p.Saved.Plan.ID)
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
		return fmt.Errorf("%s: %w", p.Path, err)
	}
	return nil
}

// Push is one plan file being pushed (gad sync push). The client reads the file and its base; PushFiles saves it.
type Push struct {
	Path, Slug string // the file as the client names it, and its name without .md
	BasePath   string // the base copy beside it, as the client names it
	Src        []byte
	Doc        plan.Document // the file as parsed
	Hidden     *BaseCopy     // the base beside the file; nil when there's none

	PlanID string
	Before *plan.Document // the stored plan; nil when the push creates it
	base   plan.Document
	noBase string // why there's nothing to compare the file with but SQLite; "" when there is

	held       []plan.Blocker         // with --all: saved once every plan is (holdBlockers)
	heldStatus map[string]plan.Status // the status in the file of each task they're on, by ID

	Res     cache.Result
	Gone    []GoneRow // what the push deletes, for the summary on stderr
	Saved   plan.Document
	Version string // the saved plan's
}

// findBase loads the stored plan and the base to merge with; neither when the plan is new. Call it
// before the transaction saves anything.
func (p *Push) findBase(ctx context.Context, tx *store.Tx, newID plan.IDGen) error {
	p.PlanID = p.Doc.Plan.ID
	if p.Hidden != nil {
		p.PlanID = p.Hidden.Doc.Plan.ID
	}
	stored, err := tx.LoadByID(ctx, p.PlanID)
	if errors.Is(err, store.ErrNotFound) {
		if p.Hidden != nil {
			return fmt.Errorf("%s: plan %s isn't stored (deleted since the last push?). To store this file as a new plan, delete %s and push again", p.Path, p.PlanID, p.BasePath)
		}
		return nil
	}
	if err != nil {
		return err
	}
	p.Before = &stored
	if p.Doc.Plan.ID != p.PlanID && bytes.Contains(p.Src, []byte("gad:plan:"+p.Doc.Plan.ID)) {
		// The file names its plan, and the base beside it is another plan's (copied or
		// misplaced): merging would rewrite this file into that plan.
		return fmt.Errorf("%s is plan %s, but its base copy %s is plan %s; move the base away, or pull the plan this file belongs to", p.Path, p.Doc.Plan.ID, p.BasePath, p.PlanID)
	}
	if p.base, p.noBase, err = mergeBase(ctx, tx, p.Src, p.Hidden, stored, newID); err != nil {
		return fmt.Errorf("%s: %w", p.Path, err)
	}
	return nil
}

// save stores the file as a new plan, or merges it into the stored one. later is nil for a single file.
// With --all it's the plans still to be saved, and blockers on tasks that aren't settled yet wait for addHeld.
func (p *Push) save(ctx context.Context, tx *store.Tx, d Deps, in PushInput, later map[string]bool) error {
	hold := later != nil
	if p.Before == nil {
		doc := p.Doc
		if hold {
			var err error
			if doc, err = p.holdBlockers(ctx, tx, doc, later); err != nil {
				return err
			}
		}
		// A new plan: the same checks and save as `plans create`.
		r, err := CreatePlan(ctx, tx, doc, p.Path, func(id string, _ bool) string {
			return "if this file is that plan, copy any edits in it elsewhere, rewrite it from SQLite, and make them again:\n  " +
				in.Discard(id) + "\n  If it's another plan, rename the file"
		})
		if err != nil {
			return err
		}
		p.Saved = r.Doc
		return in.Origin.set(ctx, tx, p.Saved.Plan.ID)
	}
	stored, err := tx.LoadByID(ctx, p.PlanID) // again: with --all, an earlier file may have changed it
	if err != nil {
		return err
	}
	doc, base, opts := &p.Doc, p.base, cache.Options{Resolve: in.Resolve}
	if p.noBase != "" {
		opts.NoBase, opts.Fresh = true, freshIDs(*doc, p.Src)
	}
	if doc.Plan.Slug != base.Plan.Slug {
		// The slug comes from the filename, which a push never renames; the base has the
		// slug as stored (renamed in SQLite since, say). Don't read the old filename as an edit.
		doc.Plan.Slug = base.Plan.Slug
	}
	unsaid := !mdplan.HasArtifacts(p.Src)
	if unsaid && p.noBase == "" && len(base.Artifacts) > 0 {
		return fmt.Errorf("%s: its ## Artifacts section is gone, and the plan had %d; put the section back (to take them all off the plan, keep only its header row)", p.Path, len(base.Artifacts))
	}
	var old *plan.Document
	if unsaid { // an older file, with no base to compare it with: it says nothing about its artifacts
		old = &base
	}
	all := MergeAll{Later: later}
	if later != nil {
		all.Hold = func(d plan.Document) (plan.Document, error) { return p.holdBlockers(ctx, tx, d, later) }
	}
	m, err := MergeMarkdown(ctx, tx, d, p.Path, doc, base, stored, old, opts, all)
	p.Res, p.Gone = m.Res, m.Gone
	if err != nil {
		return err
	}
	p.Saved = m.Saved
	return in.Origin.set(ctx, tx, p.Saved.Plan.ID) // a plan stored before gad recorded it
}

// failLines is why the file wasn't pushed, as lines for stderr, each after `gad: `.
func (p *Push) failLines(err error) []string {
	if !errors.Is(err, ErrConflicts) {
		return []string{err.Error()}
	}
	// Save nothing, write nothing, and say how to settle them.
	var out []string
	for _, c := range p.Res.Conflicts {
		out = append(out, fmt.Sprintf("%s: %s", p.Path, c))
	}
	why := ""
	if p.noBase != "" {
		why = fmt.Sprintf(" (%s %s, so every difference from SQLite is one)", p.Path, p.noBase)
	}
	return append(out, fmt.Sprintf("%s: %d conflict(s)%s; nothing was saved and no file was written. To settle every one:\n"+
		"  gad sync push %s --resolve=file   (the file's values)\n"+
		"  gad sync push %s --resolve=db     (SQLite's values; the file's other edits still save)\n"+
		"  add --dry-run to see what either would do; to mix, edit the file to the values you want, then --resolve=file",
		p.Path, len(p.Res.Conflicts), why, ShellArg(p.Path), ShellArg(p.Path)))
}

// Report is what a push says on stderr of what it settled, renamed and deleted, as whole lines.
func (p *Push) Report(resolve cache.Resolve) []string {
	var out []string
	for _, c := range p.Res.Conflicts {
		out = append(out, fmt.Sprintf("gad: %s: %s; settled with --resolve=%s", p.Path, c, resolve))
	}
	if p.Saved.Plan.Slug != p.Slug {
		out = append(out, fmt.Sprintf("gad: warning: %s: the plan's slug is %s, but the file is named %s.md; gad sync pull %s writes %s.md",
			p.Path, p.Saved.Plan.Slug, p.Slug, p.Saved.Plan.ID, p.Saved.Plan.Slug))
	}
	if p.Before != nil {
		for _, a := range p.Before.Artifacts {
			if i := slices.IndexFunc(p.Saved.Artifacts, func(x plan.Artifact) bool { return x.ID == a.ID }); i >= 0 && p.Saved.Artifacts[i].Slug != a.Slug {
				out = append(out, fmt.Sprintf("gad: warning: %s: %s (%s) is now %s; text that names it isn't rewritten", p.Path, a.Label(), a.Title, p.Saved.Artifacts[i].Label()))
			}
		}
	}
	for _, g := range p.Gone {
		if !HasID(p.Saved, g.ID) { // --resolve=db keeps a stored row the file lacks
			out = append(out, fmt.Sprintf("gad: %s: deleted %s", p.Path, g.Name))
		}
	}
	return out
}

// mergeBase is the plan as it was when the file was written, to tell the file's edits from changes
// made in SQLite since. hidden is the base beside the file, nil when there's none.
//
// When nothing says what that was, it returns the stored plan as its file would read, and why: then
// every difference is a conflict, since gad can't tell whose it is. Comparing with the file as it would
// read leaves out what markdown can't hold (a resolved time, say).
func mergeBase(ctx context.Context, tx *store.Tx, src []byte, hidden *BaseCopy, stored plan.Document, newID plan.IDGen) (base plan.Document, noBase string, err error) {
	version := mdplan.Version(src)
	switch {
	case hidden != nil && version == hidden.Version:
		return hidden.Doc, "", nil
	case hidden != nil && version == "" && !bytes.Contains(src, []byte("gad:plan:"+hidden.Doc.Plan.ID)):
		return hidden.Doc, "", nil // the title lost its comment in an edit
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
			return hidden.Doc, "", nil // newer work from another database, brought in by git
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

// BaseCopy is a hidden base: a plan as last pushed or pulled, and its version then ("" in a base from
// before gad wrote versions). The file is the plan document with a "version" key first.
type BaseCopy struct {
	Doc     plan.Document
	Version string
}

// BaseBytes adds the version to an encoded plan document.
func BaseBytes(doc []byte, version string) []byte {
	return append(fmt.Appendf(nil, "{\n  \"version\": %q,", version), bytes.TrimPrefix(doc, []byte("{"))...)
}

// ParseBase reads a hidden base copy's file, data, named path.
func ParseBase(path string, data []byte) (*BaseCopy, error) {
	var b BaseCopy
	var top map[string]json.RawMessage
	var err error
	if json.Unmarshal(data, &top) == nil && top["version"] != nil { // anything else is for Decode to report
		if err = json.Unmarshal(top["version"], &b.Version); err == nil {
			delete(top, "version")
			data, err = json.Marshal(top)
		}
	}
	if err == nil {
		b.Doc, err = plan.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w; to rewrite it from SQLite (losing the file's unpushed edits): gad sync pull <plan-id> --discard", path, err)
	}
	return &b, nil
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

// PullInput picks the plans gad sync pull writes: one, or with All, every plan of Repos (InRepo) still active.
type PullInput struct {
	ID    string
	All   bool
	Repos []string
}

// Pulled is a stored plan to write to its files, and its version.
type Pulled struct {
	Doc     plan.Document
	Version string
}

// PullOut is the plans to write, and with All, how many it left out as paused, completed or archived.
type PullOut struct {
	Plans  []Pulled
	Closed int
}

// PullPlans loads the plans a pull writes, with their versions, all from the same moment.
func PullPlans(ctx context.Context, tx *store.Tx, _ Deps, in PullInput) (PullOut, error) {
	var out PullOut
	ids := []string{in.ID}
	if in.All {
		list, err := tx.List(ctx)
		if err != nil {
			return out, err
		}
		ids = nil
		for _, p := range list {
			switch {
			case !store.InRepo(p.Repo, in.Repos):
			case !p.Status.Worked():
				out.Closed++
			default:
				ids = append(ids, p.ID)
			}
		}
	}
	for _, id := range ids {
		doc, err := LoadPlan(ctx, tx, id)
		if err != nil {
			return out, err
		}
		version, err := tx.PlanVersion(ctx, doc.Plan.ID)
		if err != nil {
			return out, err
		}
		out.Plans = append(out.Plans, Pulled{Doc: doc, Version: version})
	}
	return out, nil
}

// ShellArg is s as one argument of a command to paste into a shell: as it is when it's only letters, digits and
// /._-:=@%+, else in single quotes ("plans/team work/a.md" is 'plans/team work/a.md').
func ShellArg(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-:=@%+") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

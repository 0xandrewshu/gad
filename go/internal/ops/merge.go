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

// The merge of a plan's markdown into the stored plan, for `sync push`, `tasks finish --log`, a task's or a note's
// markdown, and `plans replace`.

// MergeAll is what push --all tells MergeMarkdown: the plans not saved yet, and what takes out the blockers that
// have to wait for them (the CLI's holdBlockers). The zero value for one plan.
type MergeAll struct {
	Later map[string]bool
	Hold  func(plan.Document) (plan.Document, error)
}

// Merged is what saving a plan's markdown did.
type Merged struct {
	Res   cache.Result
	Gone  []GoneRow // the rows that it deletes
	Saved plan.Document
}

// MergeMarkdown merges doc, a plan read from markdown that was written from base, into the stored plan, and saves it. It
// returns ErrConflicts, with the conflicts in Res, when both changed the same thing and opts settles nothing. With
// artifactsOf, doc's markdown says nothing about artifacts, and it has that plan's.
func MergeMarkdown(ctx context.Context, tx *store.Tx, d Deps, name string, doc *plan.Document, base, stored plan.Document, artifactsOf *plan.Document, opts cache.Options, all MergeAll) (m Merged, err error) {
	if err := adoptIDs(doc, base); err != nil {
		return m, err
	}
	mdplan.KeepWorkflow(doc, base)
	if artifactsOf != nil {
		doc.Artifacts = artifactsOfTasksIn(*doc, artifactsOf.Artifacts)
	}
	if err := resolveBlockerRefs(ctx, tx, doc, base, all.Later); err != nil {
		return m, err
	}
	if err := adoptWaits(ctx, tx, doc, base, stored); err != nil {
		return m, err
	}
	var draft []byte
	if draft, m.Gone, err = draftFor(*doc, base); err != nil {
		return m, err
	}
	if m.Res, err = cache.MergeWith(draft, &base, &stored, d.ids(), opts); err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if len(m.Res.Conflicts) > 0 && opts.Resolve == cache.ResolveNone {
		return m, ErrConflicts
	}
	mdplan.EnsureHeadings(&m.Res.Doc, d.ids())
	m.Res.Doc.SortNotes()
	m.Res.Doc.DeriveSlugs()
	if err := CheckSlugFree(ctx, tx, m.Res.Doc.Plan.ID, m.Res.Doc.Plan.Slug); err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if err := StartPushed(ctx, tx, *doc, base, m.Res.Doc); err != nil { // before the save, which could bring back an older start
		return m, fmt.Errorf("%s: %w", name, err)
	}
	save := m.Res.Doc
	if all.Hold != nil {
		if save, err = all.Hold(save); err != nil {
			return m, fmt.Errorf("%s: %w", name, err)
		}
	}
	r, err := tx.SaveByID(ctx, save)
	if err != nil {
		return m, fmt.Errorf("%s: %w", name, err)
	}
	if save.Plan.Tags != nil { // the file's **Tags** line, merged; a save leaves tags alone
		if r, err = WithTags(ctx, tx, r, save.Plan.Tags); err != nil {
			return m, fmt.Errorf("%s: %w", name, err)
		}
	}
	if save.Plan.Priority != "" { // and its **Priority** line
		if r, err = WithPriority(ctx, tx, r, save.Plan.Priority); err != nil {
			return m, fmt.Errorf("%s: %w", name, err)
		}
	}
	m.Saved = r.Doc
	return m, nil
}

// ErrConflicts is a push whose conflicts (in res) nothing settles.
var ErrConflicts = errors.New("conflicts")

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
		if id, ok := phaseBySlug[p.Slug]; ok && id != p.ID && !ids[id] && !HasID(base, p.ID) {
			swap[p.ID] = id
		}
	}
	for _, t := range doc.Tasks {
		if id, ok := taskBySlug[t.Slug]; ok && id != t.ID && !ids[id] && !HasID(base, t.ID) {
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
			w.BlockingTaskID, w.BlockingBlockerID = plan.NullID(FindSlug(on, "task", slug)), plan.NullID(FindSlug(on, "blocker", slug))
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
	b, err := encodeDoc(*doc)
	if err != nil {
		return err
	}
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

// GoneRow is a row a push deletes: its ID, and how stderr names it.
type GoneRow struct{ ID, Name string }

// waitText says what a wait is, for a message: "wait of 3.1 on B2".
func waitText(d plan.Document, w plan.Wait) string {
	name := func(id string) string {
		for _, b := range d.Blockers {
			if b.ID == id {
				return b.Slug
			}
		}
		return taskSlug(d, id)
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
func draftFor(doc plan.Document, base plan.Document) ([]byte, []GoneRow, error) {
	data, err := encodeDoc(doc)
	if err != nil {
		return nil, nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, nil, err
	}
	var gone []GoneRow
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
				gone = append(gone, GoneRow{id, name(i)})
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

// HasID reports whether any row of d has the ID.
func HasID(d plan.Document, id string) bool {
	return slices.ContainsFunc(d.Phases, func(p plan.Phase) bool { return p.ID == id }) ||
		slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }) ||
		slices.ContainsFunc(d.Notes, func(n plan.Note) bool { return n.ID == id }) ||
		slices.ContainsFunc(d.Blockers, func(b plan.Blocker) bool { return b.ID == id }) ||
		slices.ContainsFunc(d.Links, func(l plan.Link) bool { return l.ID == id }) ||
		slices.ContainsFunc(d.Artifacts, func(a plan.Artifact) bool { return a.ID == id })
}

// CheckNewQuestions checks each question and action of saved that's new or asks something else than before: an error
// when an agent files one that the user can't answer (RefuseQuestion), and a warning for the rest. An agent's new ones are
// then held for gad's reviewer (HoldForReview).
func CheckNewQuestions(ctx context.Context, tx *store.Tx, before *plan.Document, saved plan.Document) error {
	asked := map[string]plan.Blocker{}
	if before != nil {
		for _, b := range before.Blockers {
			asked[b.ID] = b
		}
	}
	var errs []string
	var filed []plan.Blocker
	for _, b := range saved.Blockers {
		was, ok := asked[b.ID]
		if !ok {
			filed = append(filed, b)
			if err := RefuseQuestion(tx, saved, b); err != nil {
				errs = append(errs, fmt.Sprintf("%s (%s): %v", b.Slug, b.Title, err))
				continue
			}
		}
		if !ok || was.Kind != b.Kind || !eqStr(was.Body, b.Body) {
			WarnQuestion(tx, saved, b)
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return HoldForReview(ctx, tx, saved.Plan.Slug, filed)
}

// HoldForReview has gad's reviewer read the open questions and actions among filed, which an agent has just filed on a
// plan, before the user is asked. It tells the agent. Without a server that
// has a reviewer they're asked at once, as are the user's own.
func HoldForReview(ctx context.Context, tx *store.Tx, slug string, filed []plan.Blocker) error {
	if tx.ForUser() {
		return nil
	}
	var ids, numbers []string
	for _, b := range filed {
		if b.Kind.OnUser() && b.ResolvedAt == nil && b.Outcome == nil {
			ids, numbers = append(ids, b.ID), append(numbers, b.Slug)
		}
	}
	held, err := tx.HoldForReview(ctx, ids...)
	if held {
		tx.Warn("%s %s: gad's reviewer reads what you filed before the user is asked, and may have it reworded. That takes a few minutes, "+
			"%d at most, and needs nothing from you. The tasks it holds up wait meanwhile. Don't tell the user that it's ready for them: "+
			"its step is \"checking\" until it is (gad blockers get %s:%s)",
			slug, strings.Join(numbers, ", "), int(store.FiledLimit.Minutes()), slug, numbers[0])
	}
	return err
}

// RefuseQuestion is why an agent can't file b: the user couldn't answer it as it's written. The user can, and gets
// warnings instead, and so can gad for them.
func RefuseQuestion(tx *store.Tx, doc plan.Document, b plan.Blocker) error {
	bad := mdplan.CheckQuestion(doc, b).Refuse
	if len(bad) == 0 || tx.ForUser() {
		return nil
	}
	return fmt.Errorf("the %s %s", whatAsked(b), strings.Join(bad, ", and "))
}

// whatAsked is what a blocker of the user is called in a message.
func whatAsked(b plan.Blocker) string {
	if b.Kind == plan.BlockerAction {
		return "action"
	}
	return "question"
}

// MergeSpliced saves src, the markdown of base with a change made in it, into the stored plan. Problems on and after line
// are reported by their line from there, and warnings only when base doesn't have them too.
func MergeSpliced(ctx context.Context, tx *store.Tx, d Deps, src []byte, line int, base, stored plan.Document) (Merged, error) {
	doc, warnings, err := mdplan.Parse(src, base.Plan.Slug, d.ids())
	reread, known, _ := mdplan.Parse(mdplan.Render(base), base.Plan.Slug, d.ids())
	for _, w := range warnings {
		if !slices.ContainsFunc(known, func(k mdplan.Warning) bool { return k.Message == w.Message }) {
			tx.Warn("%s", w.Message)
		}
	}
	var pe *mdplan.Error
	if errors.As(err, &pe) {
		var ps []string
		for _, p := range pe.Problems {
			if p.Line >= line {
				ps = append(ps, fmt.Sprintf("<stdin>:%d: %s", p.Line-line+1, p.Message))
			} else {
				ps = append(ps, p.Message)
			}
		}
		return Merged{}, errors.New(strings.Join(ps, "\n"))
	}
	if err != nil {
		return Merged{}, fmt.Errorf("<stdin>: %w", err)
	}
	keepUnedited(&doc, base, reread)
	m, err := MergeMarkdown(ctx, tx, d, "<stdin>", &doc, base, stored, nil, cache.Options{}, MergeAll{})
	if err == nil {
		if err := CheckNewQuestions(ctx, tx, &stored, m.Saved); err != nil {
			return Merged{}, fmt.Errorf("<stdin>: %w", err)
		}
	}
	return m, err
}

// keepUnedited undoes, in doc (base's markdown, edited and read back), what reading base's markdown back does to notes
// the edit left alone. A stored note can read back otherwise: a body that ends in a newline loses it, and an untitled
// note of two paragraphs reads back as two notes. reread is base's markdown read back unedited. A stored note that reads
// back in doc as in reread, followed by the same new notes (what reading it back split off), is the stored note again,
// without those.
func keepUnedited(doc *plan.Document, base, reread plan.Document) {
	stored := map[string]plan.Note{}
	for _, n := range base.Notes {
		stored[n.ID] = n
	}
	same := func(a, b plan.Note) bool { return a.Kind == b.Kind && a.Title == b.Title && a.Body == b.Body }
	// runs are d's stored notes as read back, each with the new notes that follow it, and the new notes before the first.
	type run struct {
		note  plan.Note
		after []plan.Note
	}
	runs := func(d plan.Document) (lead []plan.Note, out map[string]*run, order []*run) {
		out = map[string]*run{}
		var last *run
		for _, n := range d.Notes {
			switch _, ok := stored[n.ID]; {
			case ok:
				last = &run{note: n}
				out[n.ID] = last
				order = append(order, last)
			case last == nil:
				lead = append(lead, n)
			default:
				last.after = append(last.after, n)
			}
		}
		return lead, out, order
	}
	_, back, _ := runs(reread)
	lead, _, order := runs(*doc)
	notes := lead
	for _, r := range order {
		b, ok := back[r.note.ID]
		if ok && same(b.note, r.note) && len(b.after) <= len(r.after) &&
			slices.EqualFunc(b.after, r.after[:len(b.after)], same) {
			r.note, r.after = stored[r.note.ID], r.after[len(b.after):]
		}
		notes = append(append(notes, r.note), r.after...)
	}
	doc.Notes = notes
}

// ChangedNotes are the notes of after that before doesn't have, or has otherwise.
func ChangedNotes(before, after plan.Document, stamps map[string]store.Stamps) []plan.StoredNote {
	out := []plan.StoredNote{}
	for _, n := range after.Notes {
		i := slices.IndexFunc(before.Notes, func(o plan.Note) bool { return o.ID == n.ID })
		if i < 0 || before.Notes[i].Title != n.Title || before.Notes[i].Body != n.Body || before.Notes[i].Kind != n.Kind {
			out = append(out, StoredNote(n, stamps))
		}
	}
	return out
}

// CheckSlugFree fails unless no plan other than id has slug.
func CheckSlugFree(ctx context.Context, tx *store.Tx, id, slug string) error {
	other, err := tx.PlanIDBySlug(ctx, slug)
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && other == id):
		return nil
	case err != nil:
		return err
	}
	return fmt.Errorf("plans update: a plan with slug %s already exists (%s)", slug, other)
}

// WarnQuestion warns about a question or action that isn't written so that the user can answer it. It's saved anyway.
func WarnQuestion(tx *store.Tx, doc plan.Document, b plan.Blocker) {
	for _, msg := range QuestionWarnings(doc, b) {
		tx.Warn("%s %s", doc.Plan.Slug, msg)
	}
}

// QuestionWarnings are what mdplan.CheckQuestion finds, each starting with the number.
func QuestionWarnings(doc plan.Document, b plan.Blocker) []string {
	var out []string
	for _, p := range mdplan.CheckQuestion(doc, b).All() {
		out = append(out, fmt.Sprintf("%s: the %s %s", b.Slug, whatAsked(b), p))
	}
	return out
}

// FindSlug returns the ID of the row of table with the given slug in d, or "".
func FindSlug(d plan.Document, table, slug string) string {
	switch table {
	case "phase":
		for _, p := range d.Phases {
			if p.Slug == slug {
				return p.ID
			}
		}
	case "task":
		for _, t := range d.Tasks {
			if t.Slug == slug {
				return t.ID
			}
		}
	case "note":
		for _, n := range d.Notes {
			if n.Slug == slug {
				return n.ID
			}
		}
	case "blocker":
		for _, b := range d.Blockers {
			if b.Slug == slug {
				return b.ID
			}
		}
	case "artifact":
		for _, a := range d.Artifacts {
			if a.Slug == slug {
				return a.ID
			}
		}
	case "link":
		for _, l := range d.Links {
			if l.Slug == slug {
				return l.ID
			}
		}
	}
	return ""
}

// eqStr reports whether two optional strings are equal.
func eqStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// encodeDoc encodes doc as plan.Encode does.
func encodeDoc(doc plan.Document) ([]byte, error) {
	var b bytes.Buffer
	if err := plan.Encode(&b, doc); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return b.Bytes(), nil
}

package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"gad/internal/cache"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Markdown on stdin for `tasks` and `notes create` and `update`: one part of a plan, as its
// file has it, without the file. A part that's sent back says which version of the plan it was read from (mdplan/parts.go).
// Only what differs from that version is the agent's change, so two agents may change different fields of one task. When
// both changed the same one, nothing is saved, and the error has the part as it is now.

// markdownInput returns a command's stdin when it's markdown, or nil. Other input is left for the command to read.
func markdownInput(env *Env, arg string) ([]byte, error) {
	if arg != "" && arg != "-" {
		return nil, nil
	}
	data, err := io.ReadAll(env.Stdin)
	if err != nil {
		return nil, err
	}
	if mdplan.IsMarkdown(data) {
		return data, nil
	}
	env.Stdin = bytes.NewReader(data)
	return nil, nil
}

// readTaskParts makes a tasks input of one or more tasks sent as markdown.
func readTaskParts(data []byte) (bulkInput, error) {
	in := bulkInput{noun: "tasks", name: "<stdin>"}
	ps, err := mdplan.ParseTasks(data)
	if err != nil {
		return in, fmt.Errorf("<stdin>: %w", err)
	}
	in.parts, in.wrapped, in.list = ps, len(ps) > 1, len(ps) > 1
	seen := map[string]bool{}
	for i, p := range ps {
		in.items, in.ids = append(in.items, object{}), append(in.ids, p.ID)
		if p.ID != "" && seen[p.ID] {
			return in, in.itemErr(i, errors.New("the same task is given twice"))
		}
		seen[p.ID] = true
	}
	return in, nil
}

// staleHint ends an error about a part that can't be saved with the part as it is now.
func staleHint(now []byte) string {
	return "Nothing was saved. This is what's stored now; make your change in it, and send it back:\n\n" + strings.TrimRight(string(now), "\n")
}

var errNoVersion = errors.New("the first line has no version of the plan, so gad can't tell what you changed from what others changed since")

// baseOf is the plan as it was at the version that a part was read from.
func baseOf(ctx context.Context, tx *store.Tx, planID, version string) (plan.Document, error) {
	if version == "" {
		return plan.Document{}, errNoVersion
	}
	d, err := tx.PlanAtVersion(ctx, planID, version)
	if errors.Is(err, store.ErrNotFound) {
		return d, fmt.Errorf("this database has no version %s of the plan", version)
	}
	return d, err
}

// partError is err with the stored part after it.
func partError(err error, now []byte) error { return fmt.Errorf("%w. %s", err, staleHint(now)) }

// fieldsOf is a task's fields as its markdown has them, so that they compare with a part that was sent.
func fieldsOf(t plan.Task, d plan.Document) (map[string]string, error) {
	ps, err := mdplan.ParseTasks(mdplan.RenderTask(t, d, ""))
	if err != nil {
		return nil, fmt.Errorf("task %s can't be written as markdown, so change it with JSON: %w", t.Slug, err)
	}
	return ps[0].Fields, nil
}

// clearable are the fields of a task part that may be empty.
var clearable = append([]string{mdplan.FieldComments}, plan.FieldNames...)

// partObject turns the fields of a part, as they are to be, into a task's JSON.
func partObject(fields map[string]string) object {
	obj := object{}
	for f, v := range fields {
		raw, _ := json.Marshal(v)
		if v == "" && slices.Contains(clearable, f) {
			raw = []byte("null")
		}
		obj[f] = raw
	}
	return obj
}

// updatePart applies part i to its stored task: the fields that differ from the version it was read from.
func (b *batch) updatePart(i int) error {
	part := b.in.parts[i]
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.task(id)
	if err != nil {
		return err
	}
	version, err := b.tx.PlanVersion(b.ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	now := mdplan.RenderTask(doc.Tasks[k], *doc, version)
	baseDoc, err := baseOf(b.ctx, b.tx, doc.Plan.ID, part.Version)
	if err != nil {
		return partError(err, now)
	}
	at := slices.IndexFunc(baseDoc.Tasks, func(t plan.Task) bool { return t.ID == id })
	if at < 0 {
		return partError(fmt.Errorf("the plan had no such task at version %s", part.Version), now)
	}
	base, err := fieldsOf(baseDoc.Tasks[at], baseDoc)
	if err != nil {
		return err
	}
	stored, err := fieldsOf(doc.Tasks[k], *doc)
	if err != nil {
		return err
	}
	if _, ok := part.Fields[mdplan.FieldBlocks]; ok {
		return errors.New("**Blocks** is for a new task; here, put this one in **Waits on** of the tasks that wait for it")
	}
	set := map[string]string{}
	var changed, conflicts []string
	for _, f := range append([]string{mdplan.FieldSlug, mdplan.FieldTitle, mdplan.FieldStatus, mdplan.FieldPriority, mdplan.FieldComments, mdplan.FieldEntry}, plan.FieldNames...) {
		v, ok := part.Fields[f]
		switch {
		case !ok || v == base[f] || v == stored[f]:
		case stored[f] != base[f]:
			conflicts = append(conflicts, mdplan.PartLabel(f))
		default:
			set[f] = v
			changed = append(changed, mdplan.PartLabel(f))
		}
	}
	if len(conflicts) > 0 {
		return partError(fmt.Errorf("someone else changed %s too, since you read the task", strings.Join(conflicts, ", ")), now)
	}
	if v, ok := set[mdplan.FieldEntry]; ok {
		delete(set, mdplan.FieldEntry)
		if err := setEntry(doc, k, v, set); err != nil {
			return err
		}
	}
	b.items[id] = i
	if len(set) > 0 {
		b.in.items[i] = partObject(set)
		if err := b.update(i); err != nil {
			return err
		}
	}
	if v, ok := part.Fields[mdplan.FieldWaitsOn]; ok {
		did, err := b.setWaits(doc, id, v, base[mdplan.FieldWaitsOn])
		if err != nil {
			return err
		}
		if did {
			changed = append(changed, mdplan.PartLabel(mdplan.FieldWaitsOn))
		}
	}
	if len(changed) == 0 {
		changed = []string{"nothing"}
	}
	b.say(i, id, "changed "+strings.Join(changed, ", "))
	return nil
}

// setEntry changes the Task Breakdown entry of doc.Tasks[k] that is free text. One that is now only fields becomes those,
// in set.
func setEntry(doc *plan.Document, k int, text string, set map[string]string) error {
	n := mdplan.Entry(doc.Tasks[k], doc)
	if n == nil {
		return errors.New("**Entry** is for a task whose Task Breakdown entry has labels of its own; put the text of this one in **Design**, " +
			"**Relevant files**, **Unknowns / risks** or **Verification**")
	}
	n.Body = text
	if fields, ok := mdplan.SplitEntry(text); ok {
		n.Body = ""
		for j, f := range fields {
			if f != nil {
				set[plan.FieldNames[j]] = *f
			}
		}
	}
	return nil
}

// createPart adds part i as a new task of the phase.
func (b *batch) createPart(i int, phaseID string) (string, error) {
	part := b.in.parts[i]
	if part.ID != "" {
		return "", fmt.Errorf("its first line has the ID of a task, so it's one that's stored: change it with gad tasks update. For a new task, leave the comment out")
	}
	set := map[string]string{}
	for f, v := range part.Fields {
		if v != "" && f != mdplan.FieldWaitsOn && f != mdplan.FieldBlocks {
			set[f] = v
		}
	}
	if _, ok := set[mdplan.FieldEntry]; ok {
		return "", errors.New("**Entry** is for a task that's stored; put the text in **Design**, **Relevant files**, **Unknowns / risks** or **Verification**")
	}
	if plan.ValidTodoSlug(set[mdplan.FieldSlug]) {
		return "", errors.New(`a to-do is made with JSON: gad tasks create '{"kind": "todo", "plan_id": …, "title": …}'`)
	}
	obj := partObject(set)
	obj["phase_id"] = json.RawMessage(strconv.Quote(phaseID))
	if items, err := mdplan.WaitItems(part.Fields[mdplan.FieldBlocks]); err != nil {
		return "", err
	} else if len(items) > 0 {
		obj["blocks"], _ = json.Marshal(items)
	}
	if err := requiredFields(obj, plan.KindTask); err != nil {
		return "", errors.New("its heading has no title: ### Task 2.1 — <title>, or ### <title> for the phase's next number")
	}
	b.in.items[i] = obj
	return b.create(i)
}

// createdPart adds what a new task waits on, once every task is added.
func (b *batch) createdPart(i int, id string) error {
	for _, d := range b.docs {
		if slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }) {
			if _, err := b.setWaits(d, id, b.in.parts[i].Fields[mdplan.FieldWaitsOn], ""); err != nil {
				return err
			}
		}
	}
	b.say(i, id, "added")
	return nil
}

// say keeps what a part did, for stderr.
func (b *batch) say(i int, id, what string) {
	b.said = append(b.said, func() string {
		t := b.stored[id]
		s := fmt.Sprintf("task %s (%s): %s", t.Slug, t.Title, what)
		if b.in.parts[i].Fields[mdplan.FieldWaitsOn] != "" || b.in.parts[i].Fields[mdplan.FieldBlocks] != "" {
			var waits []string
			for _, d := range b.savedDocs {
				if d.Plan.ID == t.PlanID {
					for _, w := range mdplan.TaskWaits(t.Task, d) {
						waits = append(waits, w.Item)
					}
				}
			}
			if len(waits) > 0 {
				s += "; waits on " + strings.Join(waits, ", ")
			}
		}
		return s
	})
}

// setWaits changes what a task waits on from was, as it was read, to want. What others added since stays. It reports
// whether that changes anything.
func (b *batch) setWaits(doc *plan.Document, taskID, want, was string) (bool, error) {
	yours, err := mdplan.WaitItems(want)
	if err != nil {
		return false, err
	}
	base, err := mdplan.WaitItems(was)
	if err != nil {
		return false, err
	}
	own := doc.Plan.Slug + ":" // p:1.1 in plan p is 1.1
	for _, items := range [][]string{yours, base} {
		for i := range items {
			items[i] = strings.TrimPrefix(items[i], own)
			if isWaitDay(items[i]) { // 2026-12-20 is the blocker the cell shows as "Not before 2026-12-20"
				items[i] = strconv.Quote("Not before " + items[i])
			}
		}
	}
	t := doc.Tasks[slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == taskID })]
	rows := mdplan.TaskWaits(t, *doc)
	var named []string // each once: a day and its blocker's title, given both, are one wait
	for _, item := range yours {
		if !slices.Contains(named, item) {
			named = append(named, item)
		}
	}
	yours = named
	did := false
	for _, r := range rows {
		if name := strings.TrimPrefix(r.Item, own); slices.Contains(base, name) && !slices.Contains(yours, name) {
			doc.Blockers = slices.DeleteFunc(doc.Blockers, func(x plan.Blocker) bool { return x.ID == r.ID })
			doc.Waits = slices.DeleteFunc(doc.Waits, func(x plan.Wait) bool { return x.ID == r.ID })
			did = true
		}
	}
	for _, item := range yours {
		ref := item
		if slices.Contains(base, item) || slices.ContainsFunc(rows, func(r mdplan.WaitRow) bool { return strings.TrimPrefix(r.Item, own) == ref }) {
			continue
		}
		if err := b.addWait(doc, t, ref); err != nil {
			return false, fmt.Errorf("waits on %s: %w", item, err)
		}
		did = true
	}
	return did, nil
}

// addWait makes t wait on what item names, as mdplan.WaitItems reads it.
func (b *batch) addWait(doc *plan.Document, t plan.Task, item string) error {
	row := plan.Blocker{ID: b.newID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(t.ID), Kind: plan.BlockerTask}
	wait := plan.Wait{PlanID: doc.Plan.ID, TaskID: plan.NullID(t.ID)}
	planSlug, slug, elsewhere := plan.SplitTaskRef(item)
	switch title, err := strconv.Unquote(item); {
	case err == nil:
		if title = strings.TrimSpace(title); title == "" {
			return errors.New("the quotes are empty")
		}
		row.Kind, row.Title = plan.BlockerExternal, title
	case isWaitDay(item):
		row.Kind, row.Title = plan.BlockerExternal, "Not before "+item // a day is something outside gad
	default:
		on := *doc
		if elsewhere {
			d, err := b.tx.Load(b.ctx, planSlug)
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("there's no plan %s", planSlug)
			}
			if err != nil {
				return err
			}
			on = d
		} else {
			slug = item
		}
		task, blocker := findSlug(on, "task", slug), findSlug(on, "blocker", slug)
		switch {
		case task == t.ID:
			return errors.New("that's this task")
		case task != "":
			row.BlockingTaskID = plan.NullID(task)
			if elsewhere {
				row.BlockingTaskRef = &item
			}
		case blocker != "":
			if slices.ContainsFunc(doc.Waits, func(w plan.Wait) bool { return w.TaskID == wait.TaskID && w.On() == blocker }) {
				return nil // it did, and it's resolved
			}
			wait.ID, wait.BlockingBlockerID = plan.WaitID(t.ID, blocker), plan.NullID(blocker)
			if elsewhere {
				wait.BlockingRef = &item
			}
			doc.Waits = append(doc.Waits, wait)
			return nil
		default:
			return fmt.Errorf("plan %s has no task, question or action with that number", on.Plan.Slug)
		}
	}
	doc.Blockers = append(doc.Blockers, row)
	return nil
}

// isWaitDay says if a Waits on item is a day, which a task waits on as the blocker "Not before <day>".
func isWaitDay(item string) bool {
	_, _, elsewhere := plan.SplitTaskRef(item)
	return len(item) == len("2006-01-02") && strings.Count(item, "-") == 2 && !elsewhere
}

// runNotePart is `notes update` with a section or a note as markdown on stdin, or with add, `notes create`: text for the
// end of a section of the plan.
func runNotePart(env Env, dbPath string, dryRun bool, id string, data []byte, add bool) int {
	part, err := mdplan.ParseNote(data, add)
	if err != nil {
		return fail(env, "<stdin>: %v", err)
	}
	what := "note"
	switch {
	case add:
		what = "plan"
	case part.ID == "" && id == "":
		return fail(env, "<stdin>: which note? The first line has no ID. Read the section or the note with gad notes get <note> --markdown, and send that back with your changes")
	case id == "":
		id = part.ID
	case part.ID != "" && id != part.ID:
		return fail(env, "<stdin>: this is note %s, not %s", part.ID, id)
	}
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var before, saved plan.Document
	var notes []plan.StoredNote
	var out *bytes.Buffer
	err = transact(ctx, st, dryRun, func(tx *store.Tx) error {
		planID := id
		if !add {
			if planID, err = tx.NotePlanID(ctx, id); errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("note not found: %s", id)
			} else if err != nil {
				return err
			}
		}
		if before, err = txPlan(ctx, tx, planID); err != nil {
			return err
		}
		base, src, line := before, []byte(nil), 0
		var now []byte
		if add {
			src, line = mdplan.RenderAdding(before, part.Title, part.Text, env.newID)
		} else {
			version, err := tx.PlanVersion(ctx, planID)
			if err != nil {
				return err
			}
			has := func(d plan.Document) int {
				return slices.IndexFunc(d.Notes, func(n plan.Note) bool { return n.ID == id })
			}
			now = mdplan.RenderNote(before.Notes[has(before)], before, version)
			if base, err = baseOf(ctx, tx, planID, part.Version); err == nil && has(base) < 0 {
				err = fmt.Errorf("the plan had no such note at version %s", part.Version)
			}
			if err != nil {
				return fmt.Errorf("<stdin>: %w", partError(err, now))
			}
			src, line = mdplan.RenderWith(base, id, part.Text)
		}
		m, err := mergeSpliced(ctx, tx, env, src, line, base, before)
		if errors.Is(err, errConflicts) {
			return fmt.Errorf("<stdin>: %w", partError(errors.New("someone else changed the same text since you read it"), now))
		}
		if err != nil {
			return err
		}
		saved = m.saved
		stamps, err := tx.NoteStamps(ctx, planID)
		if err != nil {
			return err
		}
		notes = changedNotes(before, saved, stamps)
		out, err = encoded(encodeNotes(bulkInput{list: true}, notes))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintf(env.Stderr, "%s: %s\n", saved.Plan.Slug, changeSummary(before, saved)) //nolint:errcheck // stderr: nowhere left to report a failed write
	if code := writeSaved(env, out, !dryRun, seeNotes(notes)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// mergeSpliced saves src, the markdown of base with a change made in it, into the stored plan. Problems on and after line
// are reported by their line from there, and warnings only when base doesn't have them too.
func mergeSpliced(ctx context.Context, tx *store.Tx, env Env, src []byte, line int, base, stored plan.Document) (merged, error) {
	doc, warnings, err := mdplan.Parse(src, base.Plan.Slug, env.newID)
	_, known, _ := mdplan.Parse(mdplan.Render(base), base.Plan.Slug, env.newID)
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
		return merged{}, errors.New(strings.Join(ps, "\n"))
	}
	if err != nil {
		return merged{}, fmt.Errorf("<stdin>: %w", err)
	}
	m, err := mergeMarkdown(ctx, tx, env, "<stdin>", &doc, base, stored, nil, cache.Options{}, pushingAll{})
	if err == nil {
		warnNewQuestions(tx, &stored, m.saved)
	}
	return m, err
}

// changedNotes are the notes of after that before doesn't have, or has otherwise.
func changedNotes(before, after plan.Document, stamps map[string]store.Stamps) []plan.StoredNote {
	out := []plan.StoredNote{}
	for _, n := range after.Notes {
		i := slices.IndexFunc(before.Notes, func(o plan.Note) bool { return o.ID == n.ID })
		if i < 0 || before.Notes[i].Title != n.Title || before.Notes[i].Body != n.Body || before.Notes[i].Kind != n.Kind {
			out = append(out, storedNote(n, stamps))
		}
	}
	return out
}

// changeSummary says how many of what a save added, changed and deleted, for stderr.
func changeSummary(before, after plan.Document) string {
	var out []string
	count := func(one string, a, b plan.Document) {
		c, u, d := countChanges(&a, b)
		for _, x := range []struct {
			n    int
			what string
		}{{c, "added"}, {u, "changed"}, {d, "deleted"}} {
			if x.n > 0 {
				out = append(out, countOf(x.n, one)+" "+x.what)
			}
		}
	}
	head := func(d plan.Document) plan.Plan { d.Plan.Status = cmp.Or(d.Plan.Status, plan.PlanActive); return d.Plan }
	if a, b := head(before), head(after); a.Title != b.Title || !eqStr(a.Objective, b.Objective) {
		out = append(out, "the header changed")
	}
	count("phase", plan.Document{Phases: before.Phases}, plan.Document{Phases: after.Phases})
	count("task", plan.Document{Tasks: before.Tasks}, plan.Document{Tasks: after.Tasks})
	count("note", plan.Document{Notes: before.Notes}, plan.Document{Notes: after.Notes})
	count("blocker", plan.Document{Blockers: before.Blockers}, plan.Document{Blockers: after.Blockers})
	count("link", plan.Document{Links: before.Links}, plan.Document{Links: after.Links})
	count("artifact", plan.Document{Artifacts: before.Artifacts}, plan.Document{Artifacts: after.Artifacts})
	if len(out) == 0 {
		return "no changes"
	}
	return strings.Join(out, ", ")
}

// countOf is "1 task" or "2 tasks".
func countOf(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

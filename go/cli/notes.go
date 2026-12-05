package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The notes commands mirror the tasks commands (tasks.go, bulk.go): single and bulk create,
// update and delete, each applied in one store transaction, with the same input forms, errors
// and output shapes. `create` and `update` also take a section or a note as markdown (parts.go). A
// note created here goes last in its section; to reorder notes, send the section as markdown.

// noteFields are the keys a note item may have: a stored note's fields, as `notes get` prints them.
var noteFields = []string{"id", "plan_id", "task_id", "slug", "title", "kind", "body", "created_at", "updated_at"}

// runListNotes prints a plan's notes in plan order (by section, then their order in it).
func runListNotes(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only notes of this kind (section, header, workflow, task_list_intro, task_list, background, breakdown, log, additional, todos)")
	task := fs.String("task", "", "only notes about the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "notes list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.NoteKind(*kind).Valid() {
		return usageError(env, "notes list: %s", badNoteKind(*kind))
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var doc plan.Document
	var stamps map[string]store.Stamps
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		if doc, err = txPlan(ctx, tx, pos[0]); err != nil {
			return err
		}
		stamps, err = tx.NoteStamps(ctx, doc.Plan.ID)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	list := plan.NoteList{}
	for _, n := range doc.Notes {
		if (*kind == "" || string(n.Kind) == *kind) && (*task == "" || string(n.TaskID) == *task) {
			list.Notes = append(list.Notes, storedNote(n, stamps))
		}
	}
	return output(env, func(w io.Writer) error { return plan.EncodeNoteList(w, list) })
}

// runGetNote prints one note, or several as a note list, in argument order.
func runGetNote(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes get")
	dbPath := dbFlag(env, fs)
	markdown := markdownFlag(fs, "gad notes update")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "notes get: want one or more <note-id>")
	}
	in, err := idsInputFor(pos, "notes", "note")
	if err != nil {
		return fail(env, "%v", err)
	}
	st, code := openFor(env, *dbPath, "note", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var notes []plan.StoredNote
	var parts [][]byte
	err = st.View(ctx, func(tx *store.Tx) error {
		b := newNoteBatch(ctx, tx, env, in)
		for _, id := range pos {
			doc, i, err := b.note(id)
			if err != nil {
				return err
			}
			if *markdown {
				version, err := tx.PlanVersion(ctx, doc.Plan.ID)
				if err != nil {
					return err
				}
				parts = append(parts, mdplan.RenderNote(doc.Notes[i], *doc, version))
				continue
			}
			notes = append(notes, storedNote(doc.Notes[i], b.stamps[doc.Plan.ID]))
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if *markdown {
		return writeSaved(env, bytes.NewBuffer(bytes.Join(parts, []byte("\n"))), false, "")
	}
	return output(env, encodeNotes(in, notes))
}

// runCreateNote adds one note, or every note in a {"notes": […]} body, and prints them.
func runCreateNote(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "notes create: want at most one JSON object, or <plan> and markdown on stdin")
	}
	if planID := argAt(pos, 0); planID == "" || !looksLikeInput(planID) {
		md, err := markdownInput(&env, "")
		switch {
		case err != nil:
			return fail(env, "read stdin: %v", err)
		case md != nil && !plan.ValidID(planID):
			return fail(env, "which plan? gad notes create <plan> < text.md (plan %q not found)", planID)
		case md != nil:
			return runNotePart(env, *dbPath, *dryRun, planID, md, true)
		case plan.ValidID(planID):
			return fail(env, "with <plan>, gad notes create wants markdown on stdin, starting with the section's heading (## Work Log); JSON has its own plan_id")
		}
	}
	in, err := readItems(env, argAt(pos, 0), "notes", "note")
	if err != nil {
		return fail(env, "%v", err)
	}
	id := ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("plan_id")
	}
	return runNoteBatch(env, *dbPath, *dryRun, "plan", id, in, seeNotes, func(b *noteBatch) ([]plan.StoredNote, error) {
		ids := make([]string, len(in.items))
		for i := range in.items {
			id, err := b.create(i)
			if err != nil {
				return nil, in.itemErr(i, err)
			}
			ids[i] = id
		}
		if err := b.finish(); err != nil {
			return nil, err
		}
		return b.result(ids)
	})
}

// runUpdateNote changes the fields given for one note (`notes update <note-id> [json]`), or for
// every note in a body (`notes update [body]`), and prints them.
func runUpdateNote(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 2 {
		return usageError(env, "notes update: want <note-id> [json], or a body with several notes")
	}
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && plan.ValidID(pos[0]):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	md, err := markdownInput(&env, arg)
	if err != nil {
		return fail(env, "read stdin: %v", err)
	}
	if md != nil {
		return runNotePart(env, *dbPath, *dryRun, id, md, false)
	}
	in, err := readItems(env, arg, "notes", "note")
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "notes update: want <note-id> [json], or a body with several notes on stdin")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	switch {
	case in.wrapped && id != "":
		return usageError(env, "notes update: a body with several notes takes no <note-id>; each item has its id")
	case !in.wrapped && id == "":
		return usageError(env, "notes update: want <note-id> [json], or a body with several notes")
	case !in.wrapped:
		in.ids[0] = id
	}
	first := id
	if first == "" && len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runNoteBatch(env, *dbPath, *dryRun, "note", first, in, seeNotes, func(b *noteBatch) ([]plan.StoredNote, error) {
		for i := range in.items {
			if err := b.update(i); err != nil {
				return nil, in.itemErr(i, err)
			}
		}
		if err := b.finish(); err != nil {
			return nil, err
		}
		return b.result(in.ids)
	})
}

// runDeleteNote deletes the notes given as IDs, or in a body on stdin (`notes list` output works),
// and prints them as they were, so `notes create` can restore them.
func runDeleteNote(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	var in bulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", "notes", "note"); errors.Is(err, errNoInput) || (err == nil && !in.wrapped) {
			return usageError(env, "notes delete: want <note-id>…, or a body with a notes list on stdin")
		}
	} else {
		in, err = idsInputFor(pos, "notes", "note")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	first := ""
	if len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runNoteBatch(env, *dbPath, *dryRun, "note", first, in, func([]plan.StoredNote) string { return lostDeletes },
		func(b *noteBatch) ([]plan.StoredNote, error) {
			deleted := make([]plan.StoredNote, len(in.items))
			for i := range in.items {
				n, err := b.remove(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				deleted[i] = n
			}
			return deleted, b.finish()
		})
}

// runNoteBatch is runBatch for notes: fn runs on a noteBatch in one store.Update (store.DryRun
// with --dry-run), and the notes it returns are printed after the commit.
func runNoteBatch(env Env, dbPath string, dryRun bool, what, id string, in bulkInput,
	hint func([]plan.StoredNote) string, fn func(*noteBatch) ([]plan.StoredNote, error),
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var notes []plan.StoredNote
	var out *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		if notes, err = fn(newNoteBatch(ctx, tx, env, in)); err != nil {
			return err
		}
		out, err = encoded(encodeNotes(in, notes))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !dryRun, hint(notes)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// encodeNotes encodes one note as note.v1.json, or a list as notes.v1.json when in.list is set.
func encodeNotes(in bulkInput, notes []plan.StoredNote) func(io.Writer) error {
	if !in.list && len(notes) == 1 {
		return func(w io.Writer) error { return plan.EncodeNote(w, plan.NoteDocument{Note: notes[0]}) }
	}
	return func(w io.Writer) error { return plan.EncodeNoteList(w, plan.NoteList{Notes: notes}) }
}

// seeNotes is the hint after a saved create or update whose output couldn't be written.
func seeNotes(notes []plan.StoredNote) string {
	if len(notes) <= 5 {
		ids := make([]string, len(notes))
		for i, n := range notes {
			ids[i] = n.ID
		}
		return "to see the result: gad notes get " + strings.Join(ids, " ")
	}
	var plans []string
	for _, n := range notes {
		if !slices.Contains(plans, n.PlanID) {
			plans = append(plans, n.PlanID)
		}
	}
	return "to see the result: gad notes list <plan-id>, for plan " + strings.Join(plans, ", ")
}

func badNoteKind(k string) string {
	names := make([]string, len(plan.NoteKinds))
	for i, k := range plan.NoteKinds {
		names[i] = string(k)
	}
	return fmt.Sprintf("unknown kind %q (want %s)", k, strings.Join(names, ", "))
}

func storedNote(n plan.Note, stamps map[string]store.Stamps) plan.StoredNote {
	st := stamps[n.ID]
	return plan.StoredNote{Note: n, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}
}

// noteBatch applies note items to the plans they touch, inside one store transaction, like
// batch does for tasks: each plan is loaded once, edited by every item, and saved once.
type noteBatch struct {
	ctx    context.Context
	tx     *store.Tx
	in     bulkInput
	newID  func() string
	docs   map[string]*plan.Document
	stamps map[string]map[string]store.Stamps // by plan ID, then note ID: as stored when loaded
	order  []string
	claims []claim // creates that gave a slug, checked once every item has run
	stored map[string]plan.StoredNote
}

func newNoteBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput) *noteBatch {
	return &noteBatch{
		ctx: ctx, tx: tx, in: in, newID: env.newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{},
	}
}

func (b *noteBatch) plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := txPlan(b.ctx, b.tx, id)
	if err != nil {
		return nil, err
	}
	if b.stamps[id], err = b.tx.NoteStamps(b.ctx, id); err != nil {
		return nil, err
	}
	b.docs[id] = &d
	b.order = append(b.order, id)
	return &d, nil
}

// note returns the batch's copy of the plan holding a stored note, and the note's index in it.
func (b *noteBatch) note(id string) (*plan.Document, int, error) {
	planID, err := b.tx.NotePlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(planID); err == nil {
			for i, n := range d.Notes {
				if n.ID == id {
					return d, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("note not found: %s", id)
	}
	return nil, -1, err
}

func (b *noteBatch) lookupID(i int) (string, error) {
	id := b.in.ids[i]
	if !b.in.args && !plan.ValidID(id) {
		return "", badID(id)
	}
	return id, nil
}

// backstop checks item i against schema/notes-<op>.v1.json, after the Go checks.
func (b *noteBatch) backstop(i int, op string) error {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return checkItemSchema(obj, "notes", op)
}

// create adds item i as a new note, last in its section, and returns its ID.
func (b *noteBatch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(noteFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "kind"} {
		if _, ok := obj[f]; !ok {
			return "", fmt.Errorf("%s is required", f)
		}
	}
	planID, _, err := obj.str("plan_id")
	if err != nil {
		return "", err
	}
	if !plan.ValidID(planID) {
		return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
	}
	doc, err := b.plan(planID)
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("plan not found: %s", planID)
	}
	if err != nil {
		return "", err
	}
	n := plan.Note{PlanID: planID}
	if id, ok, err := obj.str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", badID(id)
		}
		if _, err := b.tx.NotePlanID(b.ctx, id); err == nil {
			return "", fmt.Errorf("note %s already exists; to change it: gad notes update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		n.ID = id
	} else {
		n.ID = b.newID()
	}
	if err := applyNoteFields(obj, *doc, &n); err != nil {
		return "", err
	}
	if err := ignoreSlug(obj); err != nil {
		return "", err
	}
	if err := b.backstop(i, opCreate); err != nil {
		return "", err
	}
	doc.Notes = append(doc.Notes, n)
	doc.SortNotes() // last of its kind
	return n.ID, nil
}

// update applies item i's fields to its stored note. id, plan_id, slug and created_at may only be
// sent equal to the stored value.
func (b *noteBatch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(noteFields...); err != nil {
		return err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.note(id)
	if err != nil {
		return err
	}
	n := &doc.Notes[k]
	st := b.stamps[n.PlanID][n.ID]
	if err := checkStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &n.ID}, {"plan_id", &n.PlanID}, {"slug", &n.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	oldKind := n.Kind
	if err := applyNoteFields(obj, *doc, n); err != nil {
		return err
	}
	if err := b.backstop(i, opUpdate); err != nil {
		return err
	}
	if n.Kind != oldKind {
		// Moved to another section: last there, like a new note.
		moved := *n
		doc.Notes = append(slices.Delete(doc.Notes, k, k+1), moved)
		doc.SortNotes()
	}
	return nil
}

// remove deletes item i's stored note and returns it as it was. A plan_id or task_id in the item
// must match; an updated_at turns on the stale-write check; other fields are ignored.
func (b *noteBatch) remove(i int) (plan.StoredNote, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(noteFields...); err != nil {
		return plan.StoredNote{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredNote{}, err
	}
	doc, k, err := b.note(id)
	if err != nil {
		return plan.StoredNote{}, err
	}
	n := doc.Notes[k]
	st := b.stamps[n.PlanID][n.ID]
	if err := checkStale(obj, st); err != nil {
		return plan.StoredNote{}, err
	}
	for _, f := range []struct{ key, stored string }{{"plan_id", n.PlanID}, {"task_id", string(n.TaskID)}} {
		got, ok, err := obj.nullable(f.key)
		if err != nil {
			return plan.StoredNote{}, err
		}
		if ok && (got == nil) != (f.stored == "") || ok && got != nil && *got != f.stored {
			return plan.StoredNote{}, fmt.Errorf("%s %s doesn't match the stored note's %s", f.key, plain(got), plain(nullIfEmpty(f.stored)))
		}
	}
	if err := b.backstop(i, opDelete); err != nil {
		return plan.StoredNote{}, err
	}
	doc.Notes = slices.Delete(doc.Notes, k, k+1)
	return plan.StoredNote{Note: n, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}, nil
}

// finish checks that slugs given on create are free, then saves each touched plan once, matching
// rows by ID only (a new note never takes over a deleted one's ID).
func (b *noteBatch) finish() error {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.docs[cl.planID]
		var slug string
		for _, n := range doc.Notes {
			if n.ID == cl.taskID {
				slug = n.Slug
			}
		}
		for _, n := range doc.Notes {
			if n.Slug == slug && n.ID != cl.taskID {
				return b.in.itemErr(cl.item, fmt.Errorf("slug %s is taken by note %s", slug, n.ID))
			}
		}
	}
	b.stored = map[string]plan.StoredNote{}
	for _, id := range b.order {
		res, err := b.tx.SaveByID(b.ctx, *b.docs[id])
		if err != nil {
			return err
		}
		stamps, err := b.tx.NoteStamps(b.ctx, id)
		if err != nil {
			return err
		}
		for _, n := range res.Doc.Notes {
			b.stored[n.ID] = storedNote(n, stamps)
		}
	}
	return nil
}

func (b *noteBatch) result(ids []string) ([]plan.StoredNote, error) {
	out := make([]plan.StoredNote, 0, len(ids))
	for _, id := range ids {
		n, ok := b.stored[id]
		if !ok {
			return nil, fmt.Errorf("note %s missing after save", id)
		}
		out = append(out, n)
	}
	return out, nil
}

// applyNoteFields sets task_id, title, kind and body from obj onto n, then checks the note as
// plan.Validate would, with messages for one item.
func applyNoteFields(obj object, doc plan.Document, n *plan.Note) error {
	if v, ok, err := obj.nullable("task_id"); err != nil {
		return err
	} else if ok {
		n.TaskID = ""
		if v != nil {
			if !slices.ContainsFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == *v }) {
				return fmt.Errorf("task_id %s is not a task of plan %s", *v, doc.Plan.ID)
			}
			n.TaskID = plan.NullID(*v)
		}
	}
	for _, f := range []struct {
		key string
		dst *string
	}{{"title", &n.Title}, {"body", &n.Body}} {
		if v, ok, err := obj.str(f.key); err != nil {
			return err
		} else if ok {
			*f.dst = v
		}
	}
	if k, ok, err := obj.str("kind"); err != nil {
		return err
	} else if ok {
		if !plan.NoteKind(k).Valid() {
			return errors.New(badNoteKind(k))
		}
		n.Kind = plan.NoteKind(k)
	}
	switch {
	case strings.Contains(n.Title, "\n"):
		return errors.New("title has a line break; a title is one heading line")
	case n.Kind == plan.NoteSection && n.Title == "":
		return errors.New("a section note needs a title (its ## heading)")
	case n.Title == "" && strings.TrimSpace(n.Body) == "":
		return errors.New("title and body are both empty")
	}
	return nil
}

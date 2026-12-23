package ops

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

// The notes commands' work on the database.

// noteFields are the keys a note item may have: a stored note's fields, as `notes get` prints them.
var noteFields = []string{"id", "plan_id", "task_id", "slug", "title", "kind", "body", "created_at", "updated_at"}

// BadNoteKind is the error message for a note kind that isn't one.
func BadNoteKind(k string) string {
	names := make([]string, len(plan.KeptNoteKinds))
	for i, k := range plan.KeptNoteKinds {
		names[i] = string(k)
	}
	if plan.NoteKind(k).Valid() {
		return fmt.Sprintf("kind %q isn't kept: a plan keeps text only in its Agent Instructions (instructions), Project "+
			"Background (background) and Work Log (log); for other text, %s", k, mdplan.NotesAreArtifacts)
	}
	return fmt.Sprintf("unknown kind %q (want %s)", k, strings.Join(names, ", "))
}

// NoteBatch applies note items to the plans they touch, inside one store transaction, like
// batch does for tasks: each plan is loaded once, edited by every item, and saved once.
type NoteBatch struct {
	ctx    context.Context
	tx     *store.Tx
	in     BulkInput
	newID  func() string
	docs   map[string]*plan.Document
	stamps map[string]map[string]store.Stamps // by plan ID, then note ID: as stored when loaded
	order  []string
	claims []claim // creates that gave a slug, checked once every item has run
	stored map[string]plan.StoredNote
}

// NewNoteBatch starts a batch of note items in tx; newID makes the IDs of what it adds.
func NewNoteBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string) *NoteBatch {
	return &NoteBatch{
		ctx: ctx, tx: tx, in: in, newID: newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{},
	}
}

func (b *NoteBatch) Plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := LoadPlan(b.ctx, b.tx, id)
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

// Note returns the batch's copy of the plan holding a stored note, and the note's index in it.
func (b *NoteBatch) Note(id string) (*plan.Document, int, error) {
	planID, err := b.tx.NotePlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.Plan(planID); err == nil {
			for i, n := range d.Notes {
				if n.ID == id {
					return d, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, notFound("note not found: %s", id)
	}
	return nil, -1, err
}

func (b *NoteBatch) LookupID(i int) (string, error) {
	id := b.in.IDs[i]
	if !b.in.Args && !plan.ValidID(id) {
		return "", BadID(id)
	}
	return id, nil
}

// backstop checks item i against schema/notes-<op>.v1.json, after the Go checks.
func (b *NoteBatch) Backstop(i int, op string) error {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return CheckItemSchema(obj, "notes", op)
}

// Create adds item i as a new note, last in its section, and returns its ID.
func (b *NoteBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(noteFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "kind"} {
		if _, ok := obj[f]; !ok {
			return "", fmt.Errorf("%s is required", f)
		}
	}
	planID, _, err := obj.Str("plan_id")
	if err != nil {
		return "", err
	}
	if !plan.ValidID(planID) {
		return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
	}
	doc, err := b.Plan(planID)
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("plan not found: %s", planID)
	}
	if err != nil {
		return "", err
	}
	n := plan.Note{PlanID: planID}
	if id, ok, err := obj.Str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", BadID(id)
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
	if err := IgnoreSlug(obj); err != nil {
		return "", err
	}
	if err := b.Backstop(i, OpCreate); err != nil {
		return "", err
	}
	doc.Notes = append(doc.Notes, n)
	doc.SortNotes() // last of its kind
	return n.ID, nil
}

// Update applies item i's fields to its stored note. id, plan_id, slug and created_at may only be
// sent equal to the stored value.
func (b *NoteBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(noteFields...); err != nil {
		return err
	}
	id, err := b.LookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.Note(id)
	if err != nil {
		return err
	}
	n := &doc.Notes[k]
	st := b.stamps[n.PlanID][n.ID]
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &n.ID}, {"plan_id", &n.PlanID}, {"slug", &n.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.Unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	oldKind := n.Kind
	if err := applyNoteFields(obj, *doc, n); err != nil {
		return err
	}
	if err := b.Backstop(i, OpUpdate); err != nil {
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

// Remove deletes item i's stored note and returns it as it was. A plan_id or task_id in the item
// must match; an updated_at turns on the stale-write check; other fields are ignored.
func (b *NoteBatch) Remove(i int) (plan.StoredNote, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(noteFields...); err != nil {
		return plan.StoredNote{}, err
	}
	id, err := b.LookupID(i)
	if err != nil {
		return plan.StoredNote{}, err
	}
	doc, k, err := b.Note(id)
	if err != nil {
		return plan.StoredNote{}, err
	}
	n := doc.Notes[k]
	st := b.stamps[n.PlanID][n.ID]
	if err := CheckStale(obj, st); err != nil {
		return plan.StoredNote{}, err
	}
	for _, f := range []struct{ key, stored string }{{"plan_id", n.PlanID}, {"task_id", string(n.TaskID)}} {
		got, ok, err := obj.Nullable(f.key)
		if err != nil {
			return plan.StoredNote{}, err
		}
		if ok && (got == nil) != (f.stored == "") || ok && got != nil && *got != f.stored {
			return plan.StoredNote{}, fmt.Errorf("%s %s doesn't match the stored note's %s", f.key, Plain(got), Plain(NullIfEmpty(f.stored)))
		}
	}
	if err := b.Backstop(i, OpDelete); err != nil {
		return plan.StoredNote{}, err
	}
	doc.Notes = slices.Delete(doc.Notes, k, k+1)
	return plan.StoredNote{Note: n, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}, nil
}

// Finish checks that slugs given on create are free, then saves each touched plan once, matching
// rows by ID only (a new note never takes over a deleted one's ID).
func (b *NoteBatch) Finish() error {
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
				return b.in.ItemErr(cl.item, fmt.Errorf("slug %s is taken by note %s", slug, n.ID))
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
			b.stored[n.ID] = StoredNote(n, stamps)
		}
		// A section is stored as one text, so a note added to it, or one of the notes it was read as, is that text now.
		for _, n := range b.docs[id].Notes {
			if _, ok := b.stored[n.ID]; !ok && (n.Kind == plan.NoteBackground || n.Kind == plan.NoteInstructions) {
				if st, ok := b.stored[plan.SectionNoteID(id, n.Kind)]; ok {
					b.stored[n.ID] = st
				}
			}
		}
	}
	return nil
}

// Result returns the notes with the given IDs, as saved.
func (b *NoteBatch) Result(ids []string) ([]plan.StoredNote, error) {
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
func applyNoteFields(obj Object, doc plan.Document, n *plan.Note) error {
	if v, ok, err := obj.Nullable("task_id"); err != nil {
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
		if v, ok, err := obj.Str(f.key); err != nil {
			return err
		} else if ok {
			*f.dst = v
		}
	}
	if k, ok, err := obj.Str("kind"); err != nil {
		return err
	} else if ok {
		if !plan.NoteKind(k).Kept() {
			return errors.New(BadNoteKind(k))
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

// EncodeNotes writes one note as note.v1.json, or a list as notes.v1.json when list is set.
func EncodeNotes(w io.Writer, notes []plan.StoredNote, list bool) error {
	if !list && len(notes) == 1 {
		return plan.EncodeNote(w, plan.NoteDocument{Note: notes[0]})
	}
	return plan.EncodeNoteList(w, plan.NoteList{Notes: notes})
}

// NotesListInput picks the notes `gad notes list` prints.
type NotesListInput struct {
	PlanID string
	Kind   string // only this kind
	Task   string // only notes about the task with this ID
}

// ListNotes returns a plan's notes in plan order (by section, then their order in it).
func ListNotes(ctx context.Context, tx *store.Tx, _ Deps, in NotesListInput) ([]plan.StoredNote, error) {
	doc, err := LoadPlan(ctx, tx, in.PlanID)
	if err != nil {
		return nil, err
	}
	stamps, err := tx.NoteStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	var out []plan.StoredNote
	for _, n := range doc.Notes {
		if (in.Kind == "" || string(n.Kind) == in.Kind) && (in.Task == "" || string(n.TaskID) == in.Task) {
			out = append(out, StoredNote(n, stamps))
		}
	}
	return out, nil
}

// GetNotes returns the notes with the given IDs.
func GetNotes(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) ([]plan.StoredNote, error) {
	b := NewNoteBatch(ctx, tx, BulkInput{}, nil)
	out := make([]plan.StoredNote, 0, len(in.IDs))
	for _, id := range in.IDs {
		doc, i, err := b.Note(id)
		if err != nil {
			return nil, err
		}
		out = append(out, StoredNote(doc.Notes[i], b.stamps[doc.Plan.ID]))
	}
	return out, nil
}

// NotesMarkdown returns the notes with the given IDs as markdown, to edit and send back to gad notes update.
func NotesMarkdown(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) ([]byte, error) {
	b := NewNoteBatch(ctx, tx, BulkInput{}, nil)
	var parts [][]byte
	for _, id := range in.IDs {
		doc, i, err := b.Note(id)
		if err != nil {
			return nil, err
		}
		version, err := tx.PlanVersion(ctx, doc.Plan.ID)
		if err != nil {
			return nil, err
		}
		parts = append(parts, mdplan.RenderNote(doc.Notes[i], *doc, version))
	}
	return bytes.Join(parts, []byte("\n")), nil
}

// CreateNotes adds every item of b's input as a new note, and saves.
func CreateNotes(b *NoteBatch) ([]plan.StoredNote, error) {
	ids := make([]string, len(b.in.Items))
	for i := range b.in.Items {
		id, err := b.Create(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	if err := b.Finish(); err != nil {
		return nil, err
	}
	return b.Result(ids)
}

// UpdateNotes applies every item of b's input to its stored note, and saves.
func UpdateNotes(b *NoteBatch) ([]plan.StoredNote, error) {
	for i := range b.in.Items {
		if err := b.Update(i); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	if err := b.Finish(); err != nil {
		return nil, err
	}
	return b.Result(b.in.IDs)
}

// DeleteNotes deletes every item's note, saves, and returns them as they were.
func DeleteNotes(b *NoteBatch) ([]plan.StoredNote, error) {
	deleted := make([]plan.StoredNote, len(b.in.Items))
	for i := range b.in.Items {
		n, err := b.Remove(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		deleted[i] = n
	}
	return deleted, b.Finish()
}

// NotePartInput is a section or a note sent as markdown: `notes update [<note>]`, or with Add, `notes create <plan>`,
// text for the end of a section.
type NotePartInput struct {
	ID   string // the note (from the text when ""), or with Add the plan
	Part mdplan.NotePart
	Add  bool
}

// ParseNotePart reads a markdown note or section, and checks it names the note id names ("" for any). name is how
// errors name the input.
func ParseNotePart(data []byte, id, name string, add bool) (NotePartInput, error) {
	part, err := mdplan.ParseNote(data, add)
	if err != nil {
		return NotePartInput{}, fmt.Errorf("%s: %w", name, err)
	}
	switch {
	case add:
	case part.Section != "" && id == "":
		return NotePartInput{}, fmt.Errorf("%s: which plan? A section sent by its name (## %s <!-- gad:section:%s -->) is set with gad plans update <plan> '{\"%s\": \"…\"}'", name, part.Title, part.Section, part.Section)
	case part.Section != "":
	case part.ID == "" && id == "" && part.Title != "" && mdplan.IsStandardSection(part.Title):
		return NotePartInput{}, fmt.Errorf("%s: which note? The first line has no ID. Of the sections, only Project Background and Agent Instructions are sent back whole (gad plans render <plan> --section %q gives them with their handle); set them with gad plans update <plan> '{\"background\": \"…\"}', change tasks with gad tasks update, and add a Work Log entry with gad log create <plan>", name, "Project Background")
	case part.ID == "" && id == "":
		return NotePartInput{}, fmt.Errorf("%s: which note? The first line has no ID. Read the section or the note with gad notes get <note> --markdown, and send that back with your changes", name)
	case id == "":
		id = part.ID
	case part.ID != "" && id != part.ID:
		return NotePartInput{}, fmt.Errorf("%s: this is note %s, not %s", name, part.ID, id)
	}
	return NotePartInput{ID: id, Part: part, Add: add}, nil
}

// NotePartOut is what a markdown note or section changed: the notes, and the line for stderr ("basic: 1 note changed").
type NotePartOut struct {
	Notes   []plan.StoredNote
	Summary string
}

// SaveNotePart merges a markdown note or section into its plan, as `notes update` and `notes create <plan>` do with
// markdown; name is how errors name the input, and newID makes the IDs of what it adds.
func SaveNotePart(ctx context.Context, tx *store.Tx, d Deps, in NotePartInput, name string, newID func() string) (NotePartOut, error) {
	id, part, add := in.ID, in.Part, in.Add
	planID := id
	var err error
	if part.Section != "" && !add {
		// A section by its name: id is its plan, or one of the plan's notes.
		if planID, err = tx.NotePlanID(ctx, id); errors.Is(err, store.ErrNotFound) {
			planID = id
		} else if err != nil {
			return NotePartOut{}, err
		}
	} else if !add {
		if planID, err = tx.NotePlanID(ctx, id); errors.Is(err, store.ErrNotFound) {
			return NotePartOut{}, notFound("note not found: %s", id)
		} else if err != nil {
			return NotePartOut{}, err
		}
	}
	before, err := LoadPlan(ctx, tx, planID)
	if err != nil {
		return NotePartOut{}, err
	}
	if i := slices.IndexFunc(before.Notes, func(n plan.Note) bool { return n.ID == id }); i >= 0 && before.Notes[i].Kind == plan.NoteWorkflow {
		return NotePartOut{}, fmt.Errorf("%s: note %s isn't shown any more: gad writes the Task Update Workflow itself, the same in every plan", name, id)
	}
	base, src, line := before, []byte(nil), 0
	var now []byte
	if add {
		src, line = mdplan.RenderAdding(before, part.Title, part.Text, newID)
	} else {
		version, err := tx.PlanVersion(ctx, planID)
		if err != nil {
			return NotePartOut{}, err
		}
		has := func(d plan.Document) int {
			return slices.IndexFunc(d.Notes, func(n plan.Note) bool { return n.ID == id })
		}
		key := id
		if part.Section != "" {
			key = mdplan.SectionKey(part.Section)
			now, _ = mdplan.RenderSection(before, part.Title, version)
			base, err = BaseOf(ctx, tx, planID, part.Version)
		} else {
			now = mdplan.RenderNote(before.Notes[has(before)], before, version)
			if base, err = BaseOf(ctx, tx, planID, part.Version); err == nil && has(base) < 0 {
				err = fmt.Errorf("the plan had no such note at version %s", part.Version)
			}
		}
		if err != nil {
			return NotePartOut{}, fmt.Errorf("%s: %w", name, PartError(err, now))
		}
		src, line = mdplan.RenderWith(base, key, part.Text)
	}
	m, err := MergeSpliced(ctx, tx, d, src, line, base, before)
	if errors.Is(err, ErrConflicts) {
		return NotePartOut{}, fmt.Errorf("%s: %w", name, PartError(errors.New("someone else changed the same text since you read it"), now))
	}
	if err != nil {
		return NotePartOut{}, err
	}
	stamps, err := tx.NoteStamps(ctx, planID)
	if err != nil {
		return NotePartOut{}, err
	}
	return NotePartOut{
		Notes:   ChangedNotes(before, m.Saved, stamps),
		Summary: m.Saved.Plan.Slug + ": " + ChangeSummary(before, m.Saved),
	}, nil
}

// LogItem reads the body of gad log create <plan>, {"task", "title", "body"}, as a notes create of one Work Log entry in
// plan planRef, for the notes' batch once its references are resolved. task is the task it's about (a number in the
// plan, a reference or an ID; null or left out for none), title its heading, and body its text, which is required.
func LogItem(planRef string, data []byte, name string) (BulkInput, error) {
	in := BulkInput{Noun: "notes", Name: name}
	obj, err := DecodeObject(data)
	if err != nil {
		return in, fmt.Errorf(`%s: %w (want {"task": "1.2", "body": "…"})`, name, err)
	}
	if err := obj.CheckKeys("task", "title", "body"); err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	if _, ok := obj["body"]; !ok {
		return in, fmt.Errorf(`%s: body is required: the entry's text, such as "- Tried the cache; too slow"`, name)
	}
	item := Object{"plan_id": jsonString(planRef), "kind": jsonString(string(plan.NoteLog)), "body": obj["body"]}
	if title, ok := obj["title"]; ok {
		item["title"] = title
	}
	if task, ok := obj["task"]; ok {
		item["task_id"] = task
	}
	in.Items, in.IDs = []Object{item}, []string{""}
	return in, nil
}

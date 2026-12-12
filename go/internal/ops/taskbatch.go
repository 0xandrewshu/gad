package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
	"gad/schema"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// The task commands' work on the database: `tasks create`, `update` and
// `delete`, as JSON or as markdown parts, applied to the plans they touch in one transaction.

// OpCreate, OpUpdate and OpDelete are the three bulk commands; each names its input schema, tasks-<op>.v1.json.
const (
	OpCreate = "create"
	OpUpdate = "update"
	OpDelete = "delete"
)

var itemSchemas struct {
	sync.Mutex
	m map[string]*jsonschema.Schema
}

// itemSchemaFor returns the compiled $defs/item of schema/<noun>-<op>.v1.json.
func itemSchemaFor(noun, op string) (*jsonschema.Schema, error) {
	itemSchemas.Lock()
	defer itemSchemas.Unlock()
	key := noun + "-" + op
	if s, ok := itemSchemas.m[key]; ok {
		return s, nil
	}
	s, err := schema.Compile(key + ".v1.json#/$defs/item")
	if err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	if itemSchemas.m == nil {
		itemSchemas.m = map[string]*jsonschema.Schema{}
	}
	itemSchemas.m[key] = s
	return s, nil
}

var schemaPrinter = message.NewPrinter(language.English)

// validateItem checks one item against its schema, and reports the first specific failure as
// "<field>: <what's wrong>" instead of the validator's whole tree.
func validateItem(s *jsonschema.Schema, raw json.RawMessage) error {
	v, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	err = s.Validate(v)
	var ve *jsonschema.ValidationError
	if !errors.As(err, &ve) {
		return err
	}
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	msg := ve.ErrorKind.LocalizedString(schemaPrinter)
	if len(ve.InstanceLocation) > 0 {
		msg = strings.Join(ve.InstanceLocation, "/") + ": " + msg
	}
	return errors.New(msg)
}

// TaskBatch applies task items to the plans they touch, inside one store transaction. Each plan is
// loaded once, edited by every item that touches it, and saved once by Finish.
type TaskBatch struct {
	ctx       context.Context
	tx        *store.Tx
	in        BulkInput
	newID     func() string
	docs      map[string]*plan.Document
	stamps    map[string]map[string]store.Stamps // by plan ID, then task ID: as stored when loaded
	order     []string                           // plan IDs, in the order items first touched them
	claims    []claim                            // items that set a slug, checked once every item has run
	stored    map[string]plan.StoredTask
	TakeOver  bool            // --take-over
	Said      []func() string // what each part did, for stderr once it's saved
	savedDocs []plan.Document
	itemOf    map[string]int // task ID -> the item that created or updated it, to blame for a save error
	// workedIn are the worked-in records items set (nil to clear), by task ID, written once the plan is saved, since a
	// change of status in the same save clears a stored one.
	workedIn map[string]*store.WorkedInRecord
}

type claim struct {
	item           int
	planID, taskID string
}

// NewTaskBatch starts a batch of task items in tx; newID makes the IDs of what it adds.
func NewTaskBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string) *TaskBatch {
	return &TaskBatch{
		ctx: ctx, tx: tx, in: in, newID: newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{}, itemOf: map[string]int{}, workedIn: map[string]*store.WorkedInRecord{},
	}
}

// plan returns the batch's copy of a plan, loading it on first use.
func (b *TaskBatch) plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := LoadPlan(b.ctx, b.tx, id)
	if err != nil {
		return nil, err
	}
	if b.stamps[id], err = b.tx.TaskStamps(b.ctx, id); err != nil {
		return nil, err
	}
	b.docs[id] = &d
	b.order = append(b.order, id)
	return &d, nil
}

// task returns the batch's copy of the plan holding a stored task, and the task's index in it. A
// task an earlier item deleted is not found.
func (b *TaskBatch) task(id string) (*plan.Document, int, error) {
	planID, err := b.tx.TaskPlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(planID); err == nil {
			for i, t := range d.Tasks {
				if t.ID == id {
					return d, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("task not found: %s", id)
	}
	return nil, -1, err
}

// taskFields are the keys a task item may have: a stored task's fields, as `tasks get` and
// `list` print them.
var taskFields = []string{
	"id", "plan_id", "phase_id", "slug", "title", "kind", "status", "priority", "comments",
	"design", "relevant_files", "unknowns", "verification", "created_at", "updated_at", "worked_in", // worked_in: see workedInItem
}

// CreateFields are the keys a create item may have: taskFields, and blocks, which isn't stored on
// the task but makes a blocker on each task it names.
var CreateFields = append(slices.Clone(taskFields), "blocks")

// ItemKind reads an item's kind: task when it's absent.
func ItemKind(obj Object) (plan.TaskKind, error) {
	k, ok, err := obj.Str("kind")
	if err != nil || !ok {
		return plan.KindTask, err
	}
	if !plan.TaskKind(k).Valid() {
		return "", badTaskKind(k)
	}
	return plan.TaskKind(k), nil
}

// RequiredFields checks that a create item has what its kind needs: a task or decision, phase_id and title;
// a todo, which has no phase, plan_id and title.
func RequiredFields(obj Object, kind plan.TaskKind) error {
	_, hasTitle := obj["title"]
	if kind == plan.KindTodo {
		if raw, ok := obj["phase_id"]; ok && strings.TrimSpace(string(raw)) != "null" {
			return errors.New("a todo has no phase: leave phase_id out or send null")
		}
		if _, hasPlan := obj["plan_id"]; !hasPlan || !hasTitle {
			return errors.New("plan_id and title are required for a todo")
		}
		return nil
	}
	if _, hasPhase := obj["phase_id"]; !hasPhase || !hasTitle {
		return errors.New("phase_id and title are required")
	}
	return nil
}

// CheckStale is the stale-write check: an item's updated_at, if given, must equal the stored one.
// It also checks that a given created_at is a timestamp.
func CheckStale(obj Object, st store.Stamps) error {
	if _, _, err := obj.Str("created_at"); err != nil {
		return err
	}
	got, ok, err := obj.Str("updated_at")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return st.Unchanged(got)
}

// Create adds item i as a new task, with the single-create defaults, and returns its ID. A
// created_at or updated_at in the item (as in `tasks delete` output) is ignored: gad sets them.
func (b *TaskBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(CreateFields...); err != nil {
		return "", err
	}
	kind, err := ItemKind(obj)
	if err != nil {
		return "", err
	}
	if err := RequiredFields(obj, kind); err != nil {
		return "", err
	}
	var planID string
	if kind == plan.KindTodo {
		if planID, _, err = obj.Str("plan_id"); err != nil {
			return "", err
		}
		if !plan.ValidID(planID) {
			return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
		}
	} else {
		phaseID, _, err := obj.Str("phase_id")
		if err != nil {
			return "", err
		}
		planID, err = b.tx.PhasePlanID(b.ctx, phaseID)
		if errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("phase not found: %s", phaseID)
		}
		if err != nil {
			return "", err
		}
		if got, ok, err := obj.Str("plan_id"); err != nil {
			return "", err
		} else if ok && got != planID {
			return "", fmt.Errorf("plan_id %s doesn't match phase %s, which is in plan %s", got, phaseID, planID)
		}
	}
	doc, err := b.plan(planID)
	if err != nil {
		return "", err
	}

	t := plan.Task{PlanID: planID, Kind: kind, Status: plan.StatusTodo, Priority: plan.PriorityMedium}
	if id, ok, err := obj.Str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", BadID(id)
		}
		if _, err := b.tx.TaskPlanID(b.ctx, id); err == nil {
			return "", fmt.Errorf("task %s already exists; to change it: gad tasks update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		t.ID = id
	} else {
		t.ID = b.newID()
	}
	if err := applyTaskFields(obj, *doc, &t); err != nil {
		return "", err
	}
	switch {
	case t.Slug == "" && kind == plan.KindTodo:
		t.Slug = nextTodoSlug(*doc)
	case t.Slug == "":
		// Counts the tasks earlier items added, so two new tasks in a phase get 1.3 and 1.4.
		t.Slug = plan.NextTaskSlug(*doc, doc.Phases[FindPhase(*doc, string(t.PhaseID))].Slug)
	default:
		b.claims = append(b.claims, claim{i, planID, t.ID})
	}
	if err := b.backstop(i, OpCreate); err != nil {
		return "", err
	}
	doc.Tasks = append(doc.Tasks, t)
	b.itemOf[t.ID] = i
	if t.Status == plan.StatusInProgress {
		if err := b.tx.StartRun(b.ctx, store.RunTask, t.ID, doc.Plan, false); err != nil {
			return "", err
		}
	}
	return t.ID, nil
}

// Block adds a blocker for each task that create item i's blocks names, holding it until the new
// task newID is done. They're tasks of the same plan, each named by slug, which may be one this
// body adds, or by ID; gad blockers create reaches other plans.
func (b *TaskBatch) Block(i int, newID string) error {
	raw, ok := b.in.Items[i]["blocks"]
	if !ok {
		return nil
	}
	var refs []string
	if err := json.Unmarshal(raw, &refs); err != nil { // create's schema check has run: it's a list of strings
		return fmt.Errorf("blocks: %w", err)
	}
	var doc *plan.Document
	for _, d := range b.docs {
		if slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == newID }) {
			doc = d
		}
	}
	held := map[string]bool{}
	for _, ref := range refs {
		slug := strings.TrimPrefix(ref, doc.Plan.Slug+":")
		at := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == ref || t.Slug == slug })
		switch {
		case at < 0:
			return fmt.Errorf("blocks: no task %s in plan %s (for a task in another plan: gad blockers create)", ref, doc.Plan.Slug)
		case doc.Tasks[at].ID == newID:
			return fmt.Errorf("blocks: %s is this task", ref)
		case held[doc.Tasks[at].ID]:
			return fmt.Errorf("blocks: %s is named twice", ref)
		}
		held[doc.Tasks[at].ID] = true
		doc.Blockers = append(doc.Blockers, plan.Blocker{
			ID: b.newID(), PlanID: doc.Plan.ID, TaskID: plan.NullID(doc.Tasks[at].ID),
			Kind: plan.BlockerTask, BlockingTaskID: plan.NullID(newID),
		})
	}
	return nil
}

func BadID(id string) error { return fmt.Errorf("id %q isn't a lowercase UUIDv7", id) }

// backstop checks item i against its schema, after the Go checks have passed, for single objects
// and bulk items alike. The Go checks cover everything the schema says, with clearer messages, so
// this should never fail; it's there in case the two drift apart.
func (b *TaskBatch) backstop(i int, op string) error {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		// A single update's id comes from the command line.
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return CheckItemSchema(obj, "tasks", op)
}

// CloneWith returns a copy of obj with key set to the raw JSON value.
func CloneWith(obj Object, key, raw string) Object {
	obj = maps.Clone(obj)
	obj[key] = json.RawMessage(raw)
	return obj
}

// CheckItemSchema validates obj against $defs/item of schema/<noun>-<op>.v1.json.
func CheckItemSchema(obj Object, noun, op string) error {
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	s, err := itemSchemaFor(noun, op)
	if err != nil {
		return err
	}
	if err := validateItem(s, raw); err != nil {
		return fmt.Errorf("doesn't match schema/%s-%s.v1.json: %w", noun, op, err)
	}
	return nil
}

// lookupID checks item i's id before it's looked up: an object's id must be a UUIDv7 (an ID given
// as an argument just isn't found).
func (b *TaskBatch) lookupID(i int) (string, error) {
	id := b.in.IDs[i]
	if !b.in.Args && !plan.ValidID(id) {
		return "", BadID(id)
	}
	return id, nil
}

// Update applies item i's fields to its stored task. id, plan_id and created_at may only be sent
// equal to the stored value.
func (b *TaskBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(taskFields...); err != nil {
		return err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.task(id)
	if err != nil {
		return err
	}
	b.itemOf[id] = i
	t := &doc.Tasks[k]
	st := b.stamps[t.PlanID][t.ID]
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	if err := obj.Unchanged("id", &t.ID); err != nil {
		return err
	}
	if err := obj.Unchanged("plan_id", &t.PlanID); err != nil {
		return err
	}
	if err := obj.Unchanged("created_at", &st.CreatedAt); err != nil {
		return err
	}
	if err := changeKind(obj, *doc, t); err != nil {
		return err
	}
	was, title := t.Status, t.Title
	if err := applyTaskFields(obj, *doc, t); err != nil {
		return err
	}
	doc.RenameHeading(*t, title)
	if err := b.workedInItem(obj, *t, st); err != nil {
		return err
	}
	// Saying that it's in progress is starting on it, also when it is already. A whole task as get prints it, with
	// created_at, only says what it was.
	_, says := obj["status"]
	_, whole := obj["created_at"]
	if says && t.Status == plan.StatusInProgress && (was != t.Status || !whole) {
		if err := LogStart(b.ctx, b.tx, store.RunTask, t.ID, doc.Plan, t.Slug, b.TakeOver); err != nil {
			return err
		}
	}
	if _, ok := obj["slug"]; ok {
		b.claims = append(b.claims, claim{i, t.PlanID, t.ID})
	}
	return b.backstop(i, OpUpdate)
}

// Remove deletes item i's stored task and returns it as it was. Any plan_id or phase_id the item
// gives must match the stored task, and an updated_at turns on the stale-write check; its other
// fields are ignored, so `tasks list` output works as a body.
func (b *TaskBatch) Remove(i int) (plan.StoredTask, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(taskFields...); err != nil {
		return plan.StoredTask{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredTask{}, err
	}
	doc, k, err := b.task(id)
	if err != nil {
		return plan.StoredTask{}, err
	}
	t := doc.Tasks[k]
	st := b.stamps[t.PlanID][t.ID]
	if err := CheckStale(obj, st); err != nil {
		return plan.StoredTask{}, err
	}
	for _, f := range []struct {
		key    string
		stored string
	}{{"plan_id", t.PlanID}, {"phase_id", string(t.PhaseID)}} {
		got, ok, err := obj.Nullable(f.key)
		if err != nil {
			return plan.StoredTask{}, err
		}
		if ok && (got == nil) != (f.stored == "") || ok && got != nil && *got != f.stored {
			return plan.StoredTask{}, fmt.Errorf("%s %s doesn't match the stored task's %s", f.key, Plain(got), Plain(NullIfEmpty(f.stored)))
		}
	}
	if err := b.backstop(i, OpDelete); err != nil {
		return plan.StoredTask{}, err
	}
	doc.Tasks = slices.Delete(doc.Tasks, k, k+1)
	return plan.StoredTask{Task: t, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, WorkedIn: st.WorkedIn}, nil
}

// Finish checks that no two tasks of a plan share a slug, now that every item has run (so two
// items may swap slugs), then saves each touched plan once. The stored tasks are in b.stored.
func (b *TaskBatch) Finish() error {
	// Blame the last item that took a clashing slug: with two items taking one slug, the second.
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.docs[cl.planID]
		var slug string
		for _, t := range doc.Tasks {
			if t.ID == cl.taskID {
				slug = t.Slug
			}
		}
		for _, t := range doc.Tasks {
			if t.Slug == slug && t.ID != cl.taskID {
				return b.in.ItemErr(cl.item, fmt.Errorf("slug %s is taken by task %s", slug, t.ID))
			}
		}
	}
	b.stored = map[string]plan.StoredTask{}
	for k, id := range b.order {
		if k > 0 {
			// An earlier plan's save may have changed this one's statuses (finishing a task unblocks one that waits on
			// it here): saving the statuses as loaded would put them back, or be refused.
			if err := b.keepStatuses(id); err != nil {
				return err
			}
		}
		res, err := b.tx.Save(b.ctx, *b.docs[id])
		var se *store.StatusError
		if errors.As(err, &se) {
			if i, ok := b.itemOf[se.TaskID]; ok { // name the input item, not the task's place in its plan
				return b.in.ItemErr(i, fmt.Errorf("%s: %s", se.Slug, se.Msg))
			}
		}
		if err != nil {
			return err
		}
		for _, t := range res.Doc.Tasks {
			if r, ok := b.workedIn[t.ID]; ok {
				if err := b.tx.RecordWorkedIn(b.ctx, t.PlanID, t.ID, r); err != nil {
					return b.in.ItemErr(b.itemOf[t.ID], fmt.Errorf("worked_in: %w", err))
				}
			}
		}
		stamps, err := b.tx.TaskStamps(b.ctx, id)
		if err != nil {
			return err
		}
		b.savedDocs = append(b.savedDocs, res.Doc)
		for _, t := range res.Doc.Tasks {
			b.stored[t.ID] = Stored(t, stamps)
		}
	}
	if len(b.order) > 1 {
		// A later plan's save can change an earlier one's tasks (finishing a task unblocks one that waits on it in
		// another plan): the results are each plan as the last save left it.
		b.savedDocs = b.savedDocs[:0]
		for _, id := range b.order {
			doc, err := b.tx.LoadByID(b.ctx, id)
			if err != nil {
				return err
			}
			stamps, err := b.tx.TaskStamps(b.ctx, id)
			if err != nil {
				return err
			}
			b.savedDocs = append(b.savedDocs, doc)
			for _, t := range doc.Tasks {
				b.stored[t.ID] = Stored(t, stamps)
			}
		}
	}
	return nil
}

// keepStatuses gives each task of plan id that no item set a status of the status it has in the transaction now.
func (b *TaskBatch) keepStatuses(id string) error {
	cur, err := b.tx.LoadByID(b.ctx, id)
	if err != nil {
		return err
	}
	now := map[string]plan.Status{}
	for _, t := range cur.Tasks {
		now[t.ID] = t.Status
	}
	doc := b.docs[id]
	for i := range doc.Tasks {
		t := &doc.Tasks[i]
		if j, ok := b.itemOf[t.ID]; ok && j < len(b.in.Items) {
			if _, set := b.in.Items[j]["status"]; set {
				continue
			}
		}
		if s, ok := now[t.ID]; ok {
			t.Status = s
		}
	}
	return nil
}

// badTaskKind is the error for a kind that no task has.
func badTaskKind(k string) error {
	if plan.TaskKind(k) == plan.KindDecision {
		return errors.New(plan.NoDecisions)
	}
	return fmt.Errorf("unknown kind %q (want task or todo)", k)
}

// changeKind changes a task's kind, when an update gives a new one. A todo that becomes a task
// needs a phase_id in the same update; its slug becomes the phase's next number unless
// the update gives one. A new todo loses its
// phase, and its slug becomes the next todo-<n> unless given.
func changeKind(obj Object, doc plan.Document, t *plan.Task) error {
	k, ok, err := obj.Str("kind")
	if err != nil || !ok || plan.TaskKind(k) == t.Kind.Or() {
		return err
	}
	kind := plan.TaskKind(k)
	if !kind.Valid() {
		return badTaskKind(k)
	}
	_, hasSlug := obj["slug"]
	switch {
	case kind.InTaskList():
		phaseID, ok, err := obj.Str("phase_id")
		if err != nil || !ok {
			return fmt.Errorf("to make a todo a %s, give its phase_id too", kind)
		}
		i := FindPhase(doc, phaseID)
		if i < 0 {
			return fmt.Errorf("phase_id %s is not a phase of plan %s", phaseID, doc.Plan.ID)
		}
		t.Kind, t.PhaseID = kind, plan.NullID(phaseID)
		if !hasSlug {
			t.Slug = plan.NextTaskSlug(doc, doc.Phases[i].Slug)
		}
	default:
		t.Kind, t.PhaseID = kind, ""
		if !hasSlug {
			t.Slug = nextTodoSlug(doc)
		}
	}
	return nil
}

// Plain shows an optional ID as it is, or null.
func Plain(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

// NullIfEmpty is s, or nil when it's empty.
func NullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Result returns the stored tasks with the given IDs, in order.
func (b *TaskBatch) Result(ids []string) ([]plan.StoredTask, error) {
	out := make([]plan.StoredTask, 0, len(ids))
	for _, id := range ids {
		t, ok := b.stored[id]
		if !ok {
			return nil, fmt.Errorf("task %s missing after save", id)
		}
		out = append(out, t)
	}
	return out, nil
}

// BadStatus is the error text for a status that no task has.
func BadStatus(s string) string {
	return fmt.Sprintf("unknown status %q (want todo, in_progress, completed, skipped, paused or blocked)", s)
}

// applyTaskFields sets the fields create and update share from obj onto t. It checks phases
// against doc, which holds t; slug clashes are checked by TaskBatch.Finish.
func applyTaskFields(obj Object, doc plan.Document, t *plan.Task) error {
	if t.Kind.Or() == plan.KindTodo {
		// A todo has no phase: phase_id may only be absent or null (checked by requiredFields on
		// create, and here on update).
		if v, ok, err := obj.Nullable("phase_id"); err != nil {
			return err
		} else if ok && v != nil {
			return errors.New("a todo has no phase: leave phase_id out or send null")
		}
	} else if phaseID, ok, err := obj.Str("phase_id"); err != nil {
		return err
	} else if ok {
		if FindPhase(doc, phaseID) < 0 {
			return fmt.Errorf("phase_id %s is not a phase of plan %s", phaseID, doc.Plan.ID)
		}
		t.PhaseID = plan.NullID(phaseID)
	}
	if slug, ok, err := obj.Str("slug"); err != nil {
		return err
	} else if ok {
		if t.Kind.Or() == plan.KindTodo && !plan.ValidTodoSlug(slug) {
			return fmt.Errorf("a todo's slug %q doesn't look like todo-1", slug)
		}
		if t.Kind.InTaskList() && !plan.ValidTaskSlug(slug) {
			return fmt.Errorf("slug %q doesn't look like 1.1 or 2B.3", slug)
		}
		t.Slug = slug // clashes are checked by TaskBatch.Finish, once every item has run
	}
	if title, ok, err := obj.Str("title"); err != nil {
		return err
	} else if ok {
		if title == "" {
			return errors.New("title is empty")
		}
		if strings.Contains(title, "\n") {
			return errors.New("title has a line break; a title is one line (put the rest in comments)")
		}
		t.Title = title
	}
	if s, ok, err := obj.Str("status"); err != nil {
		return err
	} else if ok {
		if !plan.Status(s).Valid() {
			return errors.New(BadStatus(s))
		}
		t.Status = plan.Status(s)
	}
	if p, ok, err := obj.Str("priority"); err != nil {
		return err
	} else if ok {
		if !plan.Priority(p).Valid() {
			return fmt.Errorf("unknown priority %q (want %s)", p, plan.PriorityNames)
		}
		t.Priority = plan.Priority(p)
	}
	if c, ok, err := obj.Nullable("comments"); err != nil {
		return err
	} else if ok {
		if c != nil && t.Kind.InTaskList() && strings.Contains(*c, "\n") {
			return errors.New("comments has a line break; a Task List cell is one line")
		}
		t.Comments = c
	}
	return applyBreakdownFields(obj, doc, t)
}

// applyBreakdownFields sets the Task Breakdown fields obj gives (null clears one).
func applyBreakdownFields(obj Object, doc plan.Document, t *plan.Task) error {
	ptrs := []**string{&t.Design, &t.RelevantFiles, &t.Unknowns, &t.Verification}
	for i, name := range plan.FieldNames {
		v, ok, err := obj.Nullable(name)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if v != nil {
			if strings.TrimSpace(*v) == "" {
				return fmt.Errorf("%s is empty; send null to clear it", name)
			}
			if t.Kind.Or() == plan.KindTodo {
				return fmt.Errorf("a todo has no Task Breakdown fields; %s is for tasks", name)
			}
			if err := mdplan.CheckField(*v); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			for _, n := range doc.Notes {
				if n.Kind == plan.NoteBreakdown && string(n.TaskID) == t.ID && strings.TrimSpace(n.Body) != "" {
					return fmt.Errorf("task %s's Task Breakdown entry is free text, not fields (note %s, %s): "+
						"edit that note with gad notes update, or empty its body first (gad notes update %s '{\"body\": \"\"}') "+
						"and then set the fields", t.Slug, n.Slug, n.ID, n.ID)
				}
			}
		}
		*ptrs[i] = v
	}
	return nil
}

// FindPhase returns the index of the phase with the given ID, or -1.
func FindPhase(doc plan.Document, id string) int {
	for i, ph := range doc.Phases {
		if ph.ID == id {
			return i
		}
	}
	return -1
}

// nextTodoSlug returns todo-<n+1>, where n is the highest to-do number in the plan.
func nextTodoSlug(doc plan.Document) string {
	max := 0
	for _, t := range doc.Tasks {
		if rest, ok := strings.CutPrefix(t.Slug, "todo-"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n > max {
				max = n
			}
		}
	}
	return fmt.Sprintf("todo-%d", max+1)
}

// staleHint ends an error about a part that can't be saved with the part as it is now.
func staleHint(now []byte) string {
	return "Nothing was saved. This is what's stored now; make your change in it, and send it back:\n\n" + strings.TrimRight(string(now), "\n")
}

var errNoVersion = errors.New("the first line has no version of the plan, so gad can't tell what you changed from what others changed since")

// BaseOf is the plan as it was at the version that a part was read from.
func BaseOf(ctx context.Context, tx *store.Tx, planID, version string) (plan.Document, error) {
	if version == "" {
		return plan.Document{}, errNoVersion
	}
	d, err := tx.PlanAtVersion(ctx, planID, version)
	if errors.Is(err, store.ErrNotFound) {
		return d, fmt.Errorf("this database has no version %s of the plan", version)
	}
	return d, err
}

// PartError is err with the stored part after it.
func PartError(err error, now []byte) error { return fmt.Errorf("%w. %s", err, staleHint(now)) }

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
func partObject(fields map[string]string) Object {
	obj := Object{}
	for f, v := range fields {
		raw, _ := json.Marshal(v)
		if v == "" && slices.Contains(clearable, f) {
			raw = []byte("null")
		}
		obj[f] = raw
	}
	return obj
}

// UpdatePart applies part i to its stored task: the fields that differ from the version it was read from.
func (b *TaskBatch) UpdatePart(i int) error {
	part := b.in.Parts[i]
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
	baseDoc, err := BaseOf(b.ctx, b.tx, doc.Plan.ID, part.Version)
	if err != nil {
		return PartError(err, now)
	}
	at := slices.IndexFunc(baseDoc.Tasks, func(t plan.Task) bool { return t.ID == id })
	if at < 0 {
		return PartError(fmt.Errorf("the plan had no such task at version %s", part.Version), now)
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
		return PartError(fmt.Errorf("someone else changed %s too, since you read the task", strings.Join(conflicts, ", ")), now)
	}
	if v, ok := set[mdplan.FieldEntry]; ok {
		delete(set, mdplan.FieldEntry)
		if err := setEntry(doc, k, v, set); err != nil {
			return err
		}
	}
	b.itemOf[id] = i
	if len(set) > 0 {
		b.in.Items[i] = partObject(set)
		if err := b.Update(i); err != nil {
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

// CreatePart adds part i as a new task of the phase.
func (b *TaskBatch) CreatePart(i int, phaseID string) (string, error) {
	part := b.in.Parts[i]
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
	if err := RequiredFields(obj, plan.KindTask); err != nil {
		return "", errors.New("its heading has no title: ### Task 2.1 — <title>, or ### <title> for the phase's next number")
	}
	b.in.Items[i] = obj
	return b.Create(i)
}

// CreatedPart adds what a new task waits on, once every task is added.
func (b *TaskBatch) CreatedPart(i int, id string) error {
	for _, d := range b.docs {
		if slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.ID == id }) {
			if _, err := b.setWaits(d, id, b.in.Parts[i].Fields[mdplan.FieldWaitsOn], ""); err != nil {
				return err
			}
		}
	}
	b.say(i, id, "added")
	return nil
}

// say keeps what a part did, for stderr.
func (b *TaskBatch) say(i int, id, what string) {
	b.Said = append(b.Said, func() string {
		t := b.stored[id]
		s := fmt.Sprintf("task %s (%s): %s", t.Slug, t.Title, what)
		if b.in.Parts[i].Fields[mdplan.FieldWaitsOn] != "" || b.in.Parts[i].Fields[mdplan.FieldBlocks] != "" {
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
func (b *TaskBatch) setWaits(doc *plan.Document, taskID, want, was string) (bool, error) {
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
func (b *TaskBatch) addWait(doc *plan.Document, t plan.Task, item string) error {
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
		task, blocker := FindSlug(on, "task", slug), FindSlug(on, "blocker", slug)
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

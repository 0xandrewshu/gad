package cli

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

// Bulk input for `tasks create`, `update` and `delete`: one object, as before, or a body of
// several items in the {"tasks": […]} wrapper (schema/tasks-<op>.v1.json).
// Every item is applied in one store transaction, all or nothing.

// bulkInput is a parsed tasks create, update or delete input.
type bulkInput struct {
	noun    string            // "tasks" or "notes": the wrapper key, and the name in item errors
	name    string            // the input's name, for errors: <stdin>, <argument> or <arguments>
	items   []object          // one per task, in input order
	ids     []string          // each item's id, "" when it has none (a create without one)
	wrapped bool              // the items came in the wrapper; output is a list
	list    bool              // print the result as a task list (wrapped, or several IDs as arguments)
	args    bool              // the items are task IDs given as arguments
	parts   []mdplan.TaskPart // tasks sent as markdown, one per item (parts.go); items are filled in from them
}

// itemErr describes the failure of item i, the same way for a single object and a bulk body:
// "<input>: tasks[i] (<id>): …", with null for an item without an id (a create). For IDs given as
// arguments the error stands alone ("task not found: <id>" names it already).
func (in bulkInput) itemErr(i int, err error) error {
	if in.args {
		return err
	}
	id := "null"
	if in.ids[i] != "" {
		id = in.ids[i]
	}
	return fmt.Errorf("%s: %s[%d] (%s): %w", in.name, in.noun, i, id, err)
}

// bulkOps are the three bulk commands; each names its input schema, tasks-<op>.v1.json.
const (
	opCreate = "create"
	opUpdate = "update"
	opDelete = "delete"
)

// readBulk reads the input of `tasks <op>`: one object (a task's fields, or `tasks get` output),
// or the wrapper. Either way each item then goes through the same checks (batch.create, update
// and remove), so a mistake gets the same message in both forms.
func readBulk(env Env, arg, op string) (bulkInput, error) {
	return readItems(env, arg, "tasks", "task")
}

// readItems reads one object (unwrapping {"<one>": {…}}, get's output) or the {"<noun>": […]}
// wrapper. It's readBulk for any noun.
func readItems(env Env, arg, noun, one string) (bulkInput, error) {
	data, name, err := readInput(env, arg)
	in := bulkInput{noun: noun, name: name}
	if err != nil {
		return in, err
	}
	if arg == "" && len(bytes.TrimSpace(data)) == 0 {
		return in, errNoInput
	}
	obj, err := decodeObject(data)
	if err != nil && jsonKind(data) == "an array" {
		return in, fmt.Errorf(`%s: %w. For several %s, wrap them: {"%s": [...]}`, name, err, noun, noun)
	}
	if err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	if _, wrapped := obj[noun]; !wrapped {
		obj, err := unwrapOne(obj, one)
		if err != nil {
			return in, fmt.Errorf("%s: %w", name, err)
		}
		id, _, _ := obj.str("id")
		in.items, in.ids = []object{obj}, []string{id}
		return in, env.refs.items(&in)
	}

	in.wrapped, in.list = true, true
	if err := obj.checkKeys(noun); err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(obj[noun], &raws); err != nil || raws == nil {
		return in, fmt.Errorf("%s: %s: want an array of objects", name, noun)
	}
	seen := map[string]int{}
	for i, raw := range raws {
		in.ids = append(in.ids, "")
		o, err := decodeObject(raw)
		if err != nil {
			return in, in.itemErr(i, err)
		}
		in.items = append(in.items, o)
		if id, ok, err := o.str("id"); err == nil && ok {
			in.ids[i] = id
		}
		if id := in.ids[i]; id != "" {
			if j, dup := seen[id]; dup {
				return in, in.itemErr(i, fmt.Errorf("id given twice (also %s[%d])", noun, j))
			}
			seen[id] = i
		}
	}
	return in, env.refs.items(&in)
}

// unwrapOne unwraps get output, {"task": {…}} or {"note": {…}}.
func unwrapOne(obj object, one string) (object, error) {
	if inner, ok := obj[one]; ok && len(obj) == 1 {
		var err error
		if obj, err = decodeObject(inner); err != nil {
			return nil, fmt.Errorf("%s: %w", one, err)
		}
	}
	return obj, nil
}

// errNoInput is returned by readBulk for an empty stdin: update and delete then print usage.
var errNoInput = errors.New("no input on stdin")

// idsInput makes a bulk input from task IDs given as arguments (`tasks get` and `delete`).
func idsInput(ids []string) (bulkInput, error) { return idsInputFor(ids, "tasks", "task") }

// idsInputFor is idsInput for any noun.
func idsInputFor(ids []string, noun, one string) (bulkInput, error) {
	in := bulkInput{noun: noun, name: "<arguments>", ids: ids, list: len(ids) > 1, args: true}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return in, fmt.Errorf("%s %s given twice", one, id)
		}
		seen[id] = true
		in.items = append(in.items, object{"id": json.RawMessage(fmt.Sprintf("%q", id))})
	}
	return in, nil
}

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

// batch applies task items to the plans they touch, inside one store transaction. Each plan is
// loaded once, edited by every item that touches it, and saved once by finish.
type batch struct {
	ctx       context.Context
	tx        *store.Tx
	in        bulkInput
	newID     func() string
	docs      map[string]*plan.Document
	stamps    map[string]map[string]store.Stamps // by plan ID, then task ID: as stored when loaded
	order     []string                           // plan IDs, in the order items first touched them
	claims    []claim                            // items that set a slug, checked once every item has run
	stored    map[string]plan.StoredTask
	takeOver  bool            // --take-over
	said      []func() string // what each part did, for stderr once it's saved
	savedDocs []plan.Document
	items     map[string]int // task ID -> the item that created or updated it, to blame for a save error
}

type claim struct {
	item           int
	planID, taskID string
}

func newBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput) *batch {
	return &batch{
		ctx: ctx, tx: tx, in: in, newID: env.newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{}, items: map[string]int{},
	}
}

// plan returns the batch's copy of a plan, loading it on first use.
func (b *batch) plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := txPlan(b.ctx, b.tx, id)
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
func (b *batch) task(id string) (*plan.Document, int, error) {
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
	"design", "relevant_files", "unknowns", "verification", "created_at", "updated_at", "worked_in", // worked_in: as printed; ignored
}

// createFields are the keys a create item may have: taskFields, and blocks, which isn't stored on
// the task but makes a blocker on each task it names.
var createFields = append(slices.Clone(taskFields), "blocks")

// itemKind reads an item's kind: task when it's absent.
func itemKind(obj object) (plan.TaskKind, error) {
	k, ok, err := obj.str("kind")
	if err != nil || !ok {
		return plan.KindTask, err
	}
	if !plan.TaskKind(k).Valid() {
		return "", badTaskKind(k)
	}
	return plan.TaskKind(k), nil
}

// requiredFields checks that a create item has what its kind needs: a task or decision, phase_id and title;
// a todo, which has no phase, plan_id and title.
func requiredFields(obj object, kind plan.TaskKind) error {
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

// checkStale is the stale-write check: an item's updated_at, if given, must equal the stored one.
// It also checks that a given created_at is a timestamp.
func checkStale(obj object, st store.Stamps) error {
	if _, _, err := obj.str("created_at"); err != nil {
		return err
	}
	got, ok, err := obj.str("updated_at")
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	return st.Unchanged(got)
}

// create adds item i as a new task, with the single-create defaults, and returns its ID. A
// created_at or updated_at in the item (as in `tasks delete` output) is ignored: gad sets them.
func (b *batch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(createFields...); err != nil {
		return "", err
	}
	kind, err := itemKind(obj)
	if err != nil {
		return "", err
	}
	if err := requiredFields(obj, kind); err != nil {
		return "", err
	}
	var planID string
	if kind == plan.KindTodo {
		if planID, _, err = obj.str("plan_id"); err != nil {
			return "", err
		}
		if !plan.ValidID(planID) {
			return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
		}
	} else {
		phaseID, _, err := obj.str("phase_id")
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
		if got, ok, err := obj.str("plan_id"); err != nil {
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
	if id, ok, err := obj.str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", badID(id)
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
		t.Slug = plan.NextTaskSlug(*doc, doc.Phases[findPhase(*doc, string(t.PhaseID))].Slug)
	default:
		b.claims = append(b.claims, claim{i, planID, t.ID})
	}
	if err := b.backstop(i, opCreate); err != nil {
		return "", err
	}
	doc.Tasks = append(doc.Tasks, t)
	b.items[t.ID] = i
	if t.Status == plan.StatusInProgress {
		if err := b.tx.StartRun(b.ctx, store.RunTask, t.ID, doc.Plan, false); err != nil {
			return "", err
		}
	}
	return t.ID, nil
}

// block adds a blocker for each task that create item i's blocks names, holding it until the new
// task newID is done. They're tasks of the same plan, each named by slug, which may be one this
// body adds, or by ID; gad blockers create reaches other plans.
func (b *batch) block(i int, newID string) error {
	raw, ok := b.in.items[i]["blocks"]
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

func badID(id string) error { return fmt.Errorf("id %q isn't a lowercase UUIDv7", id) }

// backstop checks item i against its schema, after the Go checks have passed, for single objects
// and bulk items alike. The Go checks cover everything the schema says, with clearer messages, so
// this should never fail; it's there in case the two drift apart.
func (b *batch) backstop(i int, op string) error {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		// A single update's id comes from the command line.
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return checkItemSchema(obj, "tasks", op)
}

// cloneWith returns a copy of obj with key set to the raw JSON value.
func cloneWith(obj object, key, raw string) object {
	obj = maps.Clone(obj)
	obj[key] = json.RawMessage(raw)
	return obj
}

// checkItemSchema validates obj against $defs/item of schema/<noun>-<op>.v1.json.
func checkItemSchema(obj object, noun, op string) error {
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
func (b *batch) lookupID(i int) (string, error) {
	id := b.in.ids[i]
	if !b.in.args && !plan.ValidID(id) {
		return "", badID(id)
	}
	return id, nil
}

// update applies item i's fields to its stored task. id, plan_id and created_at may only be sent
// equal to the stored value.
func (b *batch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(taskFields...); err != nil {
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
	b.items[id] = i
	t := &doc.Tasks[k]
	st := b.stamps[t.PlanID][t.ID]
	if err := checkStale(obj, st); err != nil {
		return err
	}
	if err := obj.unchanged("id", &t.ID); err != nil {
		return err
	}
	if err := obj.unchanged("plan_id", &t.PlanID); err != nil {
		return err
	}
	if err := obj.unchanged("created_at", &st.CreatedAt); err != nil {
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
	// Saying that it's in progress is starting on it, also when it is already. A whole task as get prints it, with
	// created_at, only says what it was.
	_, says := obj["status"]
	_, whole := obj["created_at"]
	if says && t.Status == plan.StatusInProgress && (was != t.Status || !whole) {
		if err := startRun(b.ctx, b.tx, store.RunTask, t.ID, doc.Plan, t.Slug, b.takeOver); err != nil {
			return err
		}
	}
	if _, ok := obj["slug"]; ok {
		b.claims = append(b.claims, claim{i, t.PlanID, t.ID})
	}
	return b.backstop(i, opUpdate)
}

// remove deletes item i's stored task and returns it as it was. Any plan_id or phase_id the item
// gives must match the stored task, and an updated_at turns on the stale-write check; its other
// fields are ignored, so `tasks list` output works as a body.
func (b *batch) remove(i int) (plan.StoredTask, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(taskFields...); err != nil {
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
	if err := checkStale(obj, st); err != nil {
		return plan.StoredTask{}, err
	}
	for _, f := range []struct {
		key    string
		stored string
	}{{"plan_id", t.PlanID}, {"phase_id", string(t.PhaseID)}} {
		got, ok, err := obj.nullable(f.key)
		if err != nil {
			return plan.StoredTask{}, err
		}
		if ok && (got == nil) != (f.stored == "") || ok && got != nil && *got != f.stored {
			return plan.StoredTask{}, fmt.Errorf("%s %s doesn't match the stored task's %s", f.key, plain(got), plain(nullIfEmpty(f.stored)))
		}
	}
	if err := b.backstop(i, opDelete); err != nil {
		return plan.StoredTask{}, err
	}
	doc.Tasks = slices.Delete(doc.Tasks, k, k+1)
	return plan.StoredTask{Task: t, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, WorkedIn: st.WorkedIn}, nil
}

// finish checks that no two tasks of a plan share a slug, now that every item has run (so two
// items may swap slugs), then saves each touched plan once. The stored tasks are in b.stored.
func (b *batch) finish() error {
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
				return b.in.itemErr(cl.item, fmt.Errorf("slug %s is taken by task %s", slug, t.ID))
			}
		}
	}
	b.stored = map[string]plan.StoredTask{}
	for _, id := range b.order {
		res, err := b.tx.Save(b.ctx, *b.docs[id])
		var se *store.StatusError
		if errors.As(err, &se) {
			if i, ok := b.items[se.TaskID]; ok { // name the input item, not the task's place in its plan
				return b.in.itemErr(i, fmt.Errorf("%s: %s", se.Slug, se.Msg))
			}
		}
		if err != nil {
			return err
		}
		stamps, err := b.tx.TaskStamps(b.ctx, id)
		if err != nil {
			return err
		}
		b.savedDocs = append(b.savedDocs, res.Doc)
		for _, t := range res.Doc.Tasks {
			b.stored[t.ID] = stored(t, stamps)
		}
	}
	return nil
}

// warnQuestion warns about a question that isn't written as a choice. It's saved anyway: the user can
// still answer it in words.
func warnQuestion(tx *store.Tx, doc plan.Document, b plan.Blocker) {
	for _, msg := range questionWarnings(doc, b) {
		tx.Warn("%s %s", doc.Plan.Slug, msg)
	}
}

func questionWarnings(doc plan.Document, b plan.Blocker) []string {
	var out []string
	if ps := mdplan.QuestionProblems(b); len(ps) > 0 {
		out = append(out, fmt.Sprintf("%s: the question %s. Write %s", b.Slug, strings.Join(ps, ", and "), mdplan.QuestionFormat))
	}
	if p := mdplan.NothingToApprove(doc, b); p != "" {
		out = append(out, b.Slug+": the question "+p)
	}
	return out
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
func changeKind(obj object, doc plan.Document, t *plan.Task) error {
	k, ok, err := obj.str("kind")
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
		phaseID, ok, err := obj.str("phase_id")
		if err != nil || !ok {
			return fmt.Errorf("to make a todo a %s, give its phase_id too", kind)
		}
		i := findPhase(doc, phaseID)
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

// plain shows an optional ID as it is, or null.
func plain(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// stored pairs a task with its row's timestamps.
func stored(t plan.Task, stamps map[string]store.Stamps) plan.StoredTask {
	st := stamps[t.ID]
	return plan.StoredTask{Task: t, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, WorkedIn: st.WorkedIn}
}

// result returns the stored tasks with the given IDs, in order.
func (b *batch) result(ids []string) ([]plan.StoredTask, error) {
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

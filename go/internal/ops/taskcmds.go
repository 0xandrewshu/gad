package ops

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// What `tasks create`, `update` and `delete` do with their input once it's read: the CLI on a database of its own, and a server for a client, parse the same bytes and run the same batch.

// ParseItems parses one object (a task's fields, or get output, unwrapping {"<one>": {...}}) or the {"<noun>": [...]}
// wrapper, named name in errors (<stdin>, <argument>). It resolves no references: ResolveItems does.
func ParseItems(data []byte, name, noun, one string) (BulkInput, error) {
	in := BulkInput{Noun: noun, Name: name}
	obj, err := DecodeObject(data)
	if err != nil && JSONKind(data) == "an array" {
		return in, fmt.Errorf(`%s: %w. For several %s, wrap them: {"%s": [...]}`, name, err, noun, noun)
	}
	if err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	if _, wrapped := obj[noun]; !wrapped {
		obj, err := UnwrapOne(obj, one)
		if err != nil {
			return in, fmt.Errorf("%s: %w", name, err)
		}
		id, _, _ := obj.Str("id")
		in.Items, in.IDs = []Object{obj}, []string{id}
		return in, nil
	}

	in.Wrapped, in.List = true, true
	if err := obj.CheckKeys(noun); err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	var raws []json.RawMessage
	if err := json.Unmarshal(obj[noun], &raws); err != nil || raws == nil {
		return in, fmt.Errorf("%s: %s: want an array of objects", name, noun)
	}
	seen := map[string]int{}
	for i, raw := range raws {
		in.IDs = append(in.IDs, "")
		o, err := DecodeObject(raw)
		if err != nil {
			return in, in.ItemErr(i, err)
		}
		in.Items = append(in.Items, o)
		if id, ok, err := o.Str("id"); err == nil && ok {
			in.IDs[i] = id
		}
		if id := in.IDs[i]; id != "" {
			if j, dup := seen[id]; dup {
				return in, in.ItemErr(i, fmt.Errorf("id given twice (also %s[%d])", noun, j))
			}
			seen[id] = i
		}
	}
	return in, nil
}

// UnwrapOne unwraps get output, {"task": {...}} or {"note": {...}}.
func UnwrapOne(obj Object, one string) (Object, error) {
	if inner, ok := obj[one]; ok && len(obj) == 1 {
		var err error
		if obj, err = DecodeObject(inner); err != nil {
			return nil, fmt.Errorf("%s: %w", one, err)
		}
	}
	return obj, nil
}

// ParseTaskParts makes a tasks input of one or more tasks sent as markdown.
func ParseTaskParts(data []byte) (BulkInput, error) {
	in := BulkInput{Noun: "tasks", Name: "<stdin>"}
	ps, err := mdplan.ParseTasks(data)
	if err != nil {
		return in, fmt.Errorf("<stdin>: %w", err)
	}
	in.Parts, in.Wrapped, in.List = ps, len(ps) > 1, len(ps) > 1
	seen := map[string]bool{}
	for i, p := range ps {
		in.Items, in.IDs = append(in.Items, Object{}), append(in.IDs, p.ID)
		if p.ID != "" && seen[p.ID] {
			return in, in.ItemErr(i, errors.New("the same task is given twice"))
		}
		seen[p.ID] = true
	}
	return in, nil
}

// CheckCreateOne is what a single create object must pass before the database is opened: its keys, its kind, and the
// fields that kind needs.
func CheckCreateOne(in BulkInput) error {
	if in.Wrapped {
		return nil
	}
	obj := in.Items[0]
	if err := obj.CheckKeys(CreateFields...); err != nil {
		return in.ItemErr(0, err)
	}
	kind, err := ItemKind(obj)
	if err == nil && kind.InTaskList() {
		_, _, err = obj.Str("phase_id")
	}
	if err == nil {
		err = RequiredFields(obj, kind)
	}
	if err != nil {
		return in.ItemErr(0, err)
	}
	return nil
}

// UpdateTarget reconciles the task an update names before its input (id; "" for none) with the input: a body with
// several tasks names each in its items and takes no id; one object or one task in markdown takes it (a markdown part
// may give it itself). It returns the first task's ID, to name a missing database by.
func UpdateTarget(in *BulkInput, id string) (string, error) {
	if in.Parts != nil {
		for i, p := range in.Parts {
			switch {
			case id != "" && len(in.Parts) == 1 && p.ID != "" && p.ID != id:
				return "", fmt.Errorf("<stdin>: this is task %s, not %s", p.ID, id)
			case id == "" && len(in.Parts) == 1 && p.ID != "":
				id = p.ID
			case p.ID == "" && (id == "" || len(in.Parts) > 1):
				return "", in.ItemErr(i, errors.New("which task? Its first line has no ID. Read the task with gad tasks get <task> --markdown, and send that back with your changes"))
			}
		}
	}
	return UpdateItems(in, id, "tasks", "task")
}

// UpdateItems reconciles the row an update names before its input (id; "" for none) with the input, for any noun: a
// body with several rows names each in its items and takes no id; one object takes it. It returns the first row's ID.
func UpdateItems(in *BulkInput, id, noun, one string) (string, error) {
	switch {
	case in.Wrapped && id != "":
		return "", errorOf(ErrUsage, "%s update: a body with several %s takes no <%s-id>; each item has its id", noun, noun, one)
	case !in.Wrapped && id == "":
		return "", errorOf(ErrUsage, "%s update: want <%s-id> [json], or a body with several %s", noun, one, noun)
	case !in.Wrapped:
		in.IDs[0] = id // an id in the object must equal it (it can't be updated)
	}
	if id == "" && len(in.IDs) > 0 {
		id = in.IDs[0]
	}
	return id, nil
}

// CreateTasks adds every item of b's input as a new task, then what each blocks, and saves.
func CreateTasks(b *TaskBatch) ([]plan.StoredTask, error) {
	ids := make([]string, len(b.in.Items))
	for i := range b.in.Items {
		id, err := b.Create(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	// After every item, so that one may name a task that a later one adds.
	for i, id := range ids {
		if err := b.Block(i, id); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	if err := b.Finish(); err != nil {
		return nil, err
	}
	return b.Result(ids)
}

// CreateTaskParts adds the tasks sent as markdown to the phase, then what each waits on and blocks, and saves.
func CreateTaskParts(b *TaskBatch, phaseID string) ([]plan.StoredTask, error) {
	ids := make([]string, len(b.in.Parts))
	for i := range b.in.Parts {
		id, err := b.CreatePart(i, phaseID)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	// After every task, so that one may name a task that a later one adds.
	for i, id := range ids {
		err := b.Block(i, id)
		if err == nil {
			err = b.CreatedPart(i, id)
		}
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	if err := b.Finish(); err != nil {
		return nil, err
	}
	return b.Result(ids)
}

// UpdateTasks applies every item of b's input, JSON or markdown, to its stored task, and saves.
func UpdateTasks(b *TaskBatch) ([]plan.StoredTask, error) {
	for i := range b.in.Items {
		update := b.Update
		if b.in.Parts != nil {
			update = b.UpdatePart
		}
		if err := update(i); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	if err := b.Finish(); err != nil {
		return nil, err
	}
	return b.Result(b.in.IDs)
}

// DeleteTasks deletes every item's task, and returns them as they were.
func DeleteTasks(b *TaskBatch) ([]plan.StoredTask, error) {
	deleted := make([]plan.StoredTask, len(b.in.Items))
	for i := range b.in.Items {
		t, err := b.Remove(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		deleted[i] = t
	}
	return deleted, b.Finish()
}

// SaidLines is what each markdown part did, once the batch is saved, for stderr.
func (b *TaskBatch) SaidLines() []string {
	out := make([]string, 0, len(b.Said))
	for _, say := range b.Said {
		out = append(out, say())
	}
	return out
}

// IDsInput makes a bulk input from IDs given as arguments (`tasks get` and `delete`), named <arguments> in errors.
func IDsInput(ids []string, noun, one string) (BulkInput, error) {
	in := BulkInput{Noun: noun, Name: "<arguments>", IDs: ids, List: len(ids) > 1, Args: true}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			return in, fmt.Errorf("%s %s given twice", one, id)
		}
		seen[id] = true
		in.Items = append(in.Items, Object{"id": json.RawMessage(fmt.Sprintf("%q", id))})
	}
	return in, nil
}

// MoveInput reads the moves of `tasks move`: one object for the task id names (its own id may only repeat it), or
// each item of a body.
func MoveInput(in *BulkInput, id string) ([]TaskMove, error) {
	if !in.Wrapped {
		if err := in.Items[0].Unchanged("id", &id); err != nil {
			return nil, in.ItemErr(0, err)
		}
		in.IDs[0] = id
		in.Items[0] = CloneWith(in.Items[0], "id", strconv.Quote(id))
	}
	moves := make([]TaskMove, len(in.Items))
	seen := map[string]bool{}
	for i, obj := range in.Items {
		m, err := MoveItem(obj)
		if err == nil && seen[m.ID] {
			err = errors.New("this task is moved by an earlier item too")
		}
		if err != nil {
			return nil, in.ItemErr(i, err)
		}
		seen[m.ID] = true
		moves[i] = m
	}
	return moves, nil
}

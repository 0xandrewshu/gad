package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gad/internal/mdplan"
)

// The input of the commands that create, update and delete rows: one
// object, or a body of several in the {"<noun>": [...]} wrapper, read by the CLI and applied here.

// BulkInput is a parsed tasks create, update or delete input.
type BulkInput struct {
	Noun    string            // "tasks" or "notes": the wrapper key, and the name in item errors
	Name    string            // the input's name, for errors: <stdin>, <argument> or <arguments>
	Items   []Object          // one per task, in input order
	IDs     []string          // each item's id, "" when it has none (a create without one)
	Wrapped bool              // the items came in the wrapper; output is a list
	List    bool              // print the result as a task list (wrapped, or several IDs as arguments)
	Args    bool              // the items are task IDs given as arguments
	Parts   []mdplan.TaskPart // tasks sent as markdown, one per item (TaskBatch.CreatePart, UpdatePart); Items are filled in from them
}

// ItemErr describes the failure of item i, the same way for a single object and a bulk body:
// "<input>: tasks[i] (<id>): …", with null for an item without an id (a create). For IDs given as
// arguments the error stands alone ("task not found: <id>" names it already).
func (in BulkInput) ItemErr(i int, err error) error {
	if in.Args {
		return err
	}
	id := "null"
	if in.IDs[i] != "" {
		id = in.IDs[i]
	}
	return fmt.Errorf("%s: %s[%d] (%s): %w", in.Name, in.Noun, i, id, err)
}

// Object is a JSON object decoded one level deep, for create and update inputs that name only
// some fields.
type Object map[string]json.RawMessage

// DecodeObject decodes a JSON object one level deep; anything else is an error naming what it is.
func DecodeObject(data []byte) (Object, error) {
	if k := JSONKind(data); k != "an object" {
		return nil, fmt.Errorf("want a JSON object, not %s", k)
	}
	var o Object
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return o, nil
}

// JSONKind names the kind of JSON value data holds, going by its first character, for errors.
func JSONKind(data []byte) string {
	t := bytes.TrimSpace(data)
	if len(t) == 0 {
		return "nothing"
	}
	switch t[0] {
	case '{':
		return "an object"
	case '[':
		return "an array"
	case '"':
		return "a string"
	case 'n':
		return "null"
	case 't', 'f':
		return "a boolean"
	default:
		return "a number"
	}
}

// CheckKeys reports the first key not in allowed, naming the fields that are.
func (o Object) CheckKeys(allowed ...string) error {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if !slices.Contains(allowed, k) {
			return fmt.Errorf("unknown field %q (want %s)", k, strings.Join(allowed, ", "))
		}
	}
	return nil
}

// Str reads a required string field. ok is false when the field is absent.
func (o Object) Str(key string) (v string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return "", false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", true, fmt.Errorf("%s: want a string", key)
	}
	return v, true, nil
}

// Nullable reads a string-or-null field. ok is false when the field is absent.
func (o Object) Nullable(key string) (v *string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, true, fmt.Errorf("%s: want a string or null", key)
	}
	return v, true, nil
}

// List returns the list of strings at key; ok is false when the key isn't there. null is an error, as for str.
func (o Object) List(key string) (v []string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return nil, true, fmt.Errorf("%s: want a list of strings", key)
	}
	return v, true, nil
}

// Unchanged checks that a field update may not change is absent or equal to the stored value, so
// a document read with get can be edited and sent back.
func (o Object) Unchanged(key string, stored *string) error {
	got, ok, err := o.Nullable(key)
	if !ok {
		return nil
	}
	if err == nil && eqStr(got, stored) {
		return nil
	}
	return fmt.Errorf("%s can't be updated (stored %s, got %s)", key, Show(stored), strings.TrimSpace(string(o[key])))
}

// Show writes an optional string quoted, or null, for errors.
func Show(s *string) string {
	if s == nil {
		return "null"
	}
	return fmt.Sprintf("%q", *s)
}

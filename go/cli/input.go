package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// readInput returns the JSON a create or update command was given: arg itself when it starts with
// "{" or "[", or stdin when arg is "" or "-". gad doesn't open files: anything else is an error
// that says to redirect it. name is for error messages.
func readInput(env Env, arg string) (data []byte, name string, err error) {
	switch t := strings.TrimSpace(arg); {
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
		return []byte(arg), "<argument>", nil
	case arg == "" || arg == "-":
		data, err = io.ReadAll(env.Stdin)
		return data, "<stdin>", err
	case strings.HasSuffix(arg, ".md"):
		return nil, arg, fmt.Errorf("%s: gad takes JSON or markdown on stdin, not a file: < %s (gad help markdown). To store a plan's file, or save its edits:\n  gad sync push %s", arg, arg, arg)
	default:
		return nil, arg, fmt.Errorf("%q isn't JSON: give JSON inline (starting with \"{\") or on stdin, e.g. < %s", arg, arg)
	}
}

// object is a JSON object decoded one level deep, for create and update inputs that name only
// some fields.
type object map[string]json.RawMessage

func decodeObject(data []byte) (object, error) {
	if k := jsonKind(data); k != "an object" {
		return nil, fmt.Errorf("want a JSON object, not %s", k)
	}
	var o object
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return o, nil
}

// jsonKind names the kind of JSON value data holds, going by its first character, for errors.
func jsonKind(data []byte) string {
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

// checkKeys reports the first key not in allowed, naming the fields that are.
func (o object) checkKeys(allowed ...string) error {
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

// str reads a required string field. ok is false when the field is absent.
func (o object) str(key string) (v string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return "", false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", true, fmt.Errorf("%s: want a string", key)
	}
	return v, true, nil
}

// nullable reads a string-or-null field. ok is false when the field is absent.
func (o object) nullable(key string) (v *string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, true, fmt.Errorf("%s: want a string or null", key)
	}
	return v, true, nil
}

// list returns the list of strings at key; ok is false when the key isn't there. null is an error, as for str.
func (o object) list(key string) (v []string, ok bool, err error) {
	raw, ok := o[key]
	if !ok {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &v); err != nil || v == nil {
		return nil, true, fmt.Errorf("%s: want a list of strings", key)
	}
	return v, true, nil
}

// unchanged checks that a field update may not change is absent or equal to the stored value, so
// a document read with get can be edited and sent back.
func (o object) unchanged(key string, stored *string) error {
	got, ok, err := o.nullable(key)
	if !ok {
		return nil
	}
	if err == nil && eqStr(got, stored) {
		return nil
	}
	return fmt.Errorf("%s can't be updated (stored %s, got %s)", key, show(stored), strings.TrimSpace(string(o[key])))
}

func eqStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func show(s *string) string {
	if s == nil {
		return "null"
	}
	return fmt.Sprintf("%q", *s)
}

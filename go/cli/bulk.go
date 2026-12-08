package cli

import (
	"bytes"
	"errors"

	"gad/internal/ops"
)

// Bulk input for `tasks create`, `update` and `delete`: one object, as before, or a body of
// several items in the {"tasks": […]} wrapper (schema/tasks-<op>.v1.json).
// Every item is applied in one store transaction, all or nothing.

// readBulk reads the input of `tasks <op>`: one object (a task's fields, or `tasks get` output),
// or the wrapper. Either way each item then goes through the same checks (ops.TaskBatch.Create, Update
// and Remove), so a mistake gets the same message in both forms.
func readBulk(env Env, arg, op string) (ops.BulkInput, error) {
	return readItems(env, arg, "tasks", "task")
}

// readItems reads one object (unwrapping {"<one>": {…}}, get's output) or the {"<noun>": […]}
// wrapper. It's readBulk for any noun.
func readItems(env Env, arg, noun, one string) (ops.BulkInput, error) {
	data, name, err := readInput(env, arg)
	in := ops.BulkInput{Noun: noun, Name: name}
	if err != nil {
		return in, err
	}
	if arg == "" && len(bytes.TrimSpace(data)) == 0 {
		return in, errNoInput
	}
	if in, err = ops.ParseItems(data, name, noun, one); err != nil {
		return in, err
	}
	return in, env.refs.items(&in)
}

// errNoInput is returned by readBulk for an empty stdin: update and delete then print usage.
var errNoInput = errors.New("no input on stdin")

// idsInput makes a bulk input from task IDs given as arguments (`tasks get` and `delete`).
func idsInput(ids []string) (ops.BulkInput, error) { return idsInputFor(ids, "tasks", "task") }

// idsInputFor is idsInput for any noun (ops.IDsInput).
func idsInputFor(ids []string, noun, one string) (ops.BulkInput, error) {
	return ops.IDsInput(ids, noun, one)
}

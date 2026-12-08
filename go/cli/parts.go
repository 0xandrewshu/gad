package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"gad/internal/mdplan"
	"gad/internal/ops"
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

// readTaskParts is ops.ParseTaskParts.
func readTaskParts(data []byte) (ops.BulkInput, error) { return ops.ParseTaskParts(data) }

// runNotePart is `notes update` with a section or a note as markdown on stdin, or with add, `notes create`: text for the
// runNotePart is `notes update` with a section or a note as markdown on stdin, or with add, `notes create`: text for the
// end of a section of the plan.
func runNotePart(env Env, dbPath string, dryRun bool, id string, data []byte, add bool) int {
	in, err := ops.ParseNotePart(data, id, "<stdin>", add)
	if err != nil {
		return fail(env, "%v", err)
	}
	what := "note"
	if add {
		what = "plan"
	}
	st, code := openFor(env, dbPath, what, in.ID)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res ops.NotePartOut
	var out *bytes.Buffer
	err = transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		if res, err = ops.SaveNotePart(ctx, tx, env.deps(), in, "<stdin>", env.newID); err != nil {
			return err
		}
		out, err = encoded(func(w io.Writer) error { return ops.EncodeNotes(w, res.Notes, true) })
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintln(env.Stderr, res.Summary) //nolint:errcheck // stderr: nowhere left to report a failed write
	if code := writeSaved(env, out, !dryRun, seeNotes(res.Notes)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

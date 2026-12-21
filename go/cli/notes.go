package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The notes commands mirror the tasks commands (tasks.go, bulk.go): single and bulk create,
// update and delete, each applied in one store transaction, with the same input forms, errors
// and output shapes. `create` and `update` also take a section or a note as markdown (parts.go). A
// note created here goes last in its section; to reorder notes, send the section as markdown.

// runListNotes prints a plan's notes in plan order (by section, then their order in it).
func runListNotes(env Env, args []string) int {
	fs := newFlagSet(env, "gad notes list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only notes of this kind (section, header, workflow, instructions, task_list_intro, task_list, background, breakdown, log, todos)")
	task := fs.String("task", "", "only notes about the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "notes list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.NoteKind(*kind).Valid() {
		return usageError(env, "notes list: %s", ops.BadNoteKind(*kind))
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/notes", query: url.Values{"kind": {*kind}, "task": {*task}}})
	}
	out, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.ListNotes, ops.NotesListInput{PlanID: pos[0], Kind: *kind, Task: *task})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeNoteList(w, plan.NoteList{Notes: out}) })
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
	if env.remoteFor(*dbPath) {
		q := url.Values{}
		if *markdown {
			q.Set("markdown", "1")
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/notes/" + joinRefs(pos), query: q})
	}
	if *markdown {
		md, code, ok := viewOp(env, *dbPath, "note", pos[0], ops.NotesMarkdown, ops.IDsGetInput{IDs: pos})
		if !ok {
			return code
		}
		return writeSaved(env, bytes.NewBuffer(md), false, "")
	}
	out, code, ok := viewOp(env, *dbPath, "note", pos[0], ops.GetNotes, ops.IDsGetInput{IDs: pos})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return ops.EncodeNotes(w, out, in.List) })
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
	remote := env.remoteFor(*dbPath)
	if planID := argAt(pos, 0); planID == "" || !looksLikeInput(planID) {
		md, err := markdownInput(&env, "")
		switch {
		case err != nil:
			return fail(env, "read stdin: %v", err)
		case md != nil && remote && planID != "":
			return env.callServer(call{
				method: http.MethodPost, path: "/api/v1/plans/" + url.PathEscape(planID) + "/notes", body: md, markdown: true, dryRun: *dryRun,
				hint: "to see the result: gad notes list " + planID,
			})
		case md != nil && !plan.ValidID(planID):
			return fail(env, "which plan? gad notes create <plan> < text.md (plan %q not found)", planID)
		case md != nil:
			return runNotePart(env, *dbPath, *dryRun, planID, md, true)
		case plan.ValidID(planID):
			return fail(env, "with <plan>, gad notes create wants markdown on stdin, starting with the section's heading (## Work Log); JSON has its own plan_id")
		}
	}
	if remote {
		return env.remoteCreate("notes", argAt(pos, 0), *dryRun)
	}
	in, err := readItems(env, argAt(pos, 0), "notes", "note")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	id := ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("plan_id")
	}
	return runNoteBatch(env, *dbPath, *dryRun, "plan", id, in, seeNotes, ops.CreateNotes)
}

// runUpdateNote changes the fields given for one note (`notes update <note-id> [json]`), or for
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
	remote := env.remoteFor(*dbPath)
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && (plan.ValidID(pos[0]) || remote && ops.IsRef("note", pos[0])):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	md, err := markdownInput(&env, arg)
	if err != nil {
		return fail(env, "read stdin: %v", err)
	}
	if remote && md != nil {
		path, hint := "/api/v1/notes", "to see the result: gad notes get <note-id>"
		if id != "" {
			path, hint = path+"/"+url.PathEscape(id), "to see the result: gad notes get "+id
		}
		return env.callServer(call{method: http.MethodPatch, path: path, body: md, markdown: true, dryRun: *dryRun, hint: hint})
	}
	if remote {
		return env.remoteUpdate(pos, "notes", "note", "note", *dryRun)
	}
	if md != nil {
		return runNotePart(env, *dbPath, *dryRun, id, md, false)
	}
	in, err := readItems(env, arg, "notes", "note")
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "notes update: want <note-id> [json], or a body with several notes on stdin")
	}
	if err != nil {
		return failInput(env, err, wantFields)
	}
	first, err := ops.UpdateItems(&in, id, "notes", "note")
	if err != nil {
		return failOp(env, err)
	}
	return runNoteBatch(env, *dbPath, *dryRun, "note", first, in, seeNotes, ops.UpdateNotes)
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
	if env.remoteFor(*dbPath) {
		return env.remoteDelete(pos, "notes", "note", *dryRun)
	}
	var in ops.BulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", "notes", "note"); errors.Is(err, errNoInput) || (err == nil && !in.Wrapped) {
			return usageError(env, "notes delete: want <note-id>…, or a body with a notes list on stdin")
		}
	} else {
		in, err = idsInputFor(pos, "notes", "note")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	first := ""
	if len(in.IDs) > 0 {
		first = in.IDs[0]
	}
	return runNoteBatch(env, *dbPath, *dryRun, "note", first, in, func([]plan.StoredNote) string { return lostDeletes }, ops.DeleteNotes)
}

// runNoteBatch is runBatch for notes: fn runs on a noteBatch in one store.Update (store.DryRun
// with --dry-run), and the notes it returns are printed after the commit.
func runNoteBatch(env Env, dbPath string, dryRun bool, what, id string, in ops.BulkInput,
	hint func([]plan.StoredNote) string, fn func(*ops.NoteBatch) ([]plan.StoredNote, error),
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
		if notes, err = fn(ops.NewNoteBatch(ctx, tx, in, env.newID)); err != nil {
			return err
		}
		out, err = encoded(func(w io.Writer) error { return ops.EncodeNotes(w, notes, in.List) })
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

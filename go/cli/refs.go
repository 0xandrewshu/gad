package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The blockers and links commands
// mirror the notes commands: single and bulk create, update and delete, each applied in one
// store transaction, with the same input forms, errors and output shapes. A blocker or link
// belongs to one plan, so each batch edits the plans it touches and saves each once; the store's
// 🚫 sync runs on that save and reports what it moved on stderr.

// refsCommand runs a blockers or links batch: fn runs in one store.Update (store.DryRun with
// --dry-run), and what it encodes is printed after the commit.
func refsCommand(env Env, dbPath string, dryRun bool, what, id, hint string, fn func(context.Context, *store.Tx) (func(io.Writer) error, error)) int {
	return refsCommandHint(env, dbPath, dryRun, what, id, &hint, fn)
}

// refsCommandHint is refsCommand with a hint that fn may set, once it knows what the hint should name.
func refsCommandHint(env Env, dbPath string, dryRun bool, what, id string, hint *string, fn func(context.Context, *store.Tx) (func(io.Writer) error, error)) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) error {
		enc, err := fn(ctx, tx)
		if err != nil {
			return err
		}
		out, err = encoded(enc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !dryRun, *hint); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// updateArgs reads `<noun> update <id> [json]` or `<noun> update [body]`.
func updateArgs(env Env, pos []string, noun, one string) (ops.BulkInput, string, int) {
	usage := fmt.Sprintf("%s update: want <%s-id> [json], or a body with several %s", noun, one, noun)
	if len(pos) > 2 {
		return ops.BulkInput{}, "", usageError(env, "%s", usage)
	}
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && (plan.ValidID(pos[0]) || env.refs != nil && env.refs.remote() && ops.IsRef(one, pos[0])):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	if env.refs != nil {
		env.refs.item = id
	}
	in, err := readItems(env, arg, noun, one)
	if errors.Is(err, errNoInput) && id == "" {
		return in, "", usageError(env, "%s on stdin", usage)
	}
	if err != nil {
		return in, "", failInput(env, err, wantFields)
	}
	id, err = ops.UpdateItems(&in, id, noun, one)
	if err != nil {
		return in, "", failOp(env, err)
	}
	return in, id, ExitOK
}

// deleteArgs reads `<noun> delete <id>…` or a body on stdin.
func deleteArgs(env Env, pos []string, noun, one string) (ops.BulkInput, string, int) {
	var in ops.BulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", noun, one); errors.Is(err, errNoInput) || (err == nil && !in.Wrapped) {
			return in, "", usageError(env, "%s delete: want <%s-id>…, or a body with a %s list on stdin", noun, one, noun)
		}
	} else {
		in, err = idsInputFor(pos, noun, one)
	}
	if err != nil {
		return in, "", fail(env, "%v", err)
	}
	first := ""
	if len(in.IDs) > 0 {
		first = in.IDs[0]
	}
	return in, first, ExitOK
}

// ---- blockers --------------------------------------------------------------------------------

// runListBlockers prints a plan's blockers, or every plan's with no plan ID, oldest first.
// --kind user --open is the "waiting on me" list: user means every kind that waits on the user.
func runListBlockers(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only blockers of this kind (task, user_question, user_action, external), or user for all that wait on the user")
	open := fs.Bool("open", false, "only open blockers (not resolved; a blocking task not yet ✅ or ⏩)")
	task := fs.String("task", "", "only the blockers of the task with this ID")
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "blockers list: want at most one <plan-id>")
	}
	if len(pos) == 1 && *allRepos {
		return usageError(env, "blockers list: --all-repos is for listing across plans; drop it, or the <plan-id>")
	}
	if *kind != "" && *kind != ops.KindOnUser && !plan.BlockerKind(*kind).Valid() {
		return usageError(env, "blockers list: %v", ops.BadKind(plan.BlockerKinds, *kind))
	}
	in := ops.BlockersListInput{PlanID: argAt(pos, 0), Kind: *kind, Open: *open, Task: *task}
	if env.remoteFor(*dbPath) {
		q := url.Values{"kind": {*kind}, "task": {*task}}
		if *open {
			q.Set("open", "1")
		}
		path := "/api/v1/blockers"
		if len(pos) == 1 {
			path = "/api/v1/plans/" + url.PathEscape(pos[0]) + "/blockers"
		} else {
			q["repo"] = env.repoNames(*allRepos)
		}
		return env.callServer(call{method: http.MethodGet, path: path, query: q})
	}
	if len(pos) == 0 {
		// Every plan's: no database means no blockers, as `plans list` prints no plans.
		if ok, code := hasDatabase(env, *dbPath); code != ExitOK {
			return code
		} else if !ok {
			return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, nil, true) })
		}
		in.Repos = env.repoNames(*allRepos)
	}
	out, code, ok := viewOp(env, *dbPath, "plan", argAt(pos, 0), ops.ListBlockers, in)
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, out, true) })
}

// runGetBlocker prints one blocker, or several as a list, in argument order.
func runGetBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "blockers get: want one or more <blocker-id>")
	}
	in, err := idsInputFor(pos, "blockers", "blocker")
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.remoteGet("blockers", pos)
	}
	out, code, ok := viewOp(env, *dbPath, "blocker", pos[0], ops.GetBlockers, ops.IDsGetInput{IDs: pos})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, out, in.List) })
}

// blockerBatch runs fn on a blocker batch of in, and prints the blockers it returns.
func blockerBatch(env Env, dbPath string, dryRun bool, what, id, hint string, in ops.BulkInput, fn func(*ops.BlockerBatch) ([]plan.StoredBlocker, error)) int {
	return refsCommand(env, dbPath, dryRun, what, id, hint, func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
		out, err := fn(ops.NewBlockerBatch(ctx, tx, in, env.newID, env.change != nil && env.change.Session == humanSession))
		if err != nil {
			return nil, err
		}
		return func(w io.Writer) error { return plan.EncodeBlockers(w, out, in.List) }, nil
	})
}

// runCreateBlocker adds one blocker, or every blocker in a {"blockers": […]} body, and prints them.
func runCreateBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "blockers create: want at most one JSON object")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteCreate("blockers", argAt(pos, 0), *dryRun)
	}
	in, err := readItems(env, argAt(pos, 0), "blockers", "blocker")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	if len(in.Items) > 0 {
		if _, ok := in.Items[0]["request_id"]; ok {
			return createRequestBlockers(env, *dbPath, *dryRun, in)
		}
	}
	id := ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("task_id")
		if held, _, _ := in.Items[0].List("holds"); id == "" && len(held) > 0 {
			id = held[0]
		}
	}
	return blockerBatch(env, *dbPath, *dryRun, "task", id, "to see the result: gad blockers list <plan-id>", in, ops.CreateBlockers)
}

// runUpdateBlocker changes the fields given. Sending an outcome clears the blocker (resolved_at:
// now) and adds a Work Log entry for its task; resolved_at: null opens it again.
func runUpdateBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteUpdate(pos, "blockers", "blocker", "blocker", *dryRun)
	}
	in, id, code := updateArgs(env, pos, "blockers", "blocker")
	if code != ExitOK {
		return code
	}
	return blockerBatch(env, *dbPath, *dryRun, "blocker", id, "to see the result: gad blockers get "+id, in, ops.UpdateBlockers)
}

// runDeleteBlocker deletes blockers and prints them as they were, so `blockers create` can
// restore them.
func runDeleteBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteDelete(pos, "blockers", "blocker", *dryRun)
	}
	in, first, code := deleteArgs(env, pos, "blockers", "blocker")
	if code != ExitOK {
		return code
	}
	return blockerBatch(env, *dbPath, *dryRun, "blocker", first, lostDeletes, in, ops.DeleteBlockers)
}

// ---- links -----------------------------------------------------------------------------------

// runListLinks prints the links a plan starts, then the related links other plans start to it.
func runListLinks(env Env, args []string) int {
	fs := newFlagSet(env, "gad links list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only links of this kind (origin, related, replaced_by)")
	task := fs.String("task", "", "only links from or to the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "links list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.LinkKind(*kind).Valid() {
		return usageError(env, "links list: %v", ops.BadKind(plan.LinkKinds, *kind))
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/links", query: url.Values{"kind": {*kind}, "task": {*task}}})
	}
	out, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.ListLinks, ops.LinksListInput{PlanID: pos[0], Kind: *kind, Task: *task})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeLinks(w, out, true) })
}

// runGetLink prints one link, or several as a list, in argument order.
func runGetLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "links get: want one or more <link-id>")
	}
	in, err := idsInputFor(pos, "links", "link")
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.remoteGet("links", pos)
	}
	out, code, ok := viewOp(env, *dbPath, "link", pos[0], ops.GetLinks, ops.IDsGetInput{IDs: pos})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeLinks(w, out, in.List) })
}

// linkBatch runs fn on a link batch of in, and prints the links it returns.
func linkBatch(env Env, dbPath string, dryRun bool, what, id, hint string, in ops.BulkInput, fn func(*ops.LinkBatch) ([]plan.StoredLink, error)) int {
	return refsCommand(env, dbPath, dryRun, what, id, hint, func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
		out, err := fn(ops.NewLinkBatch(ctx, tx, in, env.newID))
		if err != nil {
			return nil, err
		}
		return func(w io.Writer) error { return plan.EncodeLinks(w, out, in.List) }, nil
	})
}

// runCreateLink adds one link, or every link in a {"links": […]} body, and prints them.
func runCreateLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "links create: want at most one JSON object")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteCreate("links", argAt(pos, 0), *dryRun)
	}
	in, err := readItems(env, argAt(pos, 0), "links", "link")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	id := ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("plan_id")
	}
	return linkBatch(env, *dbPath, *dryRun, "plan", id, "to see the result: gad links list <plan-id>", in, ops.CreateLinks)
}

// runUpdateLink changes the fields given for one link or a body of them.
func runUpdateLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteUpdate(pos, "links", "link", "link", *dryRun)
	}
	in, id, code := updateArgs(env, pos, "links", "link")
	if code != ExitOK {
		return code
	}
	return linkBatch(env, *dbPath, *dryRun, "link", id, "to see the result: gad links get "+id, in, ops.UpdateLinks)
}

// runDeleteLink deletes links and prints them as they were.
func runDeleteLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteDelete(pos, "links", "link", *dryRun)
	}
	in, first, code := deleteArgs(env, pos, "links", "link")
	if code != ExitOK {
		return code
	}
	return linkBatch(env, *dbPath, *dryRun, "link", first, lostDeletes, in, ops.DeleteLinks)
}

// createRequestBlockers files questions or actions on a request: every item names it, with request_id ("16", "r16" or
// its ID). It prints the request, with its blockers.
func createRequestBlockers(env Env, dbPath string, dryRun bool, in ops.BulkInput) int {
	first, _, _ := in.Items[0].Str("request_id")
	return refsCommand(env, dbPath, dryRun, "request", first, "to see it: gad requests get "+first,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var r store.Request
			for i, obj := range in.Items {
				if err := obj.CheckKeys("request_id", "kind", "title", "body", "priority"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				ref, ok, err := obj.Str("request_id")
				if err != nil || !ok || ref == "" {
					return nil, in.ItemErr(i, errors.Join(err, errors.New("request_id is required in each, or in none")))
				}
				var b store.NewRequestBlocker
				kind, _, err := obj.Str("kind")
				if err != nil {
					return nil, in.ItemErr(i, err)
				}
				b.Kind = plan.BlockerKind(kind)
				if b.Title, _, err = obj.Str("title"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				if b.Body, _, err = obj.Nullable("body"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				priority, _, err := obj.Str("priority")
				if err != nil {
					return nil, in.ItemErr(i, err)
				}
				b.Priority = plan.Priority(priority)
				asked := plan.Blocker{Kind: b.Kind, Title: b.Title, Body: b.Body}
				if err := ops.RefuseQuestion(tx, plan.Document{}, asked); err != nil {
					return nil, in.ItemErr(i, err)
				}
				made, err := tx.AddRequestBlocker(ctx, ref, b)
				if err != nil {
					return nil, in.ItemErr(i, err)
				}
				asked.Slug = made.Slug
				for _, msg := range ops.QuestionWarnings(plan.Document{}, asked) {
					tx.Warn("request %s: %s", ref, msg)
				}
				if r.ID != "" && made.RequestID != r.ID { // the output is the one request
					return nil, in.ItemErr(i, fmt.Errorf("request %s isn't request %s, which the first item names: one request at a time", ref, r.Slug))
				}
				if r, err = tx.Request(ctx, made.RequestID); err != nil {
					return nil, err
				}
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

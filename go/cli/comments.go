package cli

import (
	"context"
	"io"
	"net/http"
	"net/url"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The comments commands list, post, edit and delete what
// the user and agents write to each other. They look like the other nouns' commands, but a comment isn't
// part of a plan document: the store saves each one by itself.

// runListComments prints a plan's comments, oldest first.
func runListComments(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments list")
	dbPath := dbFlag(env, fs)
	request := fs.String("request", "", "list a request's conversation, by its number")
	blocker := fs.String("blocker", "", "list one question's or action's thread, as <plan>:B2")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if *blocker != "" {
		if len(pos) != 0 || *request != "" {
			return usageError(env, "comments list: --blocker lists one thread, and takes no <plan-id> or --request")
		}
		if env.remoteFor(*dbPath) {
			return env.callServer(call{method: http.MethodGet, path: "/api/v1/blockers/" + url.PathEscape(*blocker) + "/comments"})
		}
		out, code, ok := viewOp(env, *dbPath, "blocker", *blocker, ops.ListBlockerComments, ops.BlockerCommentsInput{Ref: *blocker})
		if !ok {
			return code
		}
		return output(env, func(w io.Writer) error { return plan.EncodeComments(w, out, true) })
	}
	if *request != "" {
		if len(pos) != 0 {
			return usageError(env, "comments list: --request takes no <plan-id>")
		}
		if env.remoteFor(*dbPath) {
			return fail(env, "comments list --request reads the local database: run it on the machine that has it")
		}
		out, code, ok := viewOp(env, *dbPath, "request", *request, func(ctx context.Context, tx *store.Tx, d ops.Deps, ref string) ([]plan.Comment, error) {
			return ops.ListRequestComments(ctx, tx, d, ref)
		}, *request)
		if !ok {
			return code
		}
		return output(env, func(w io.Writer) error { return plan.EncodeComments(w, out, true) })
	}
	if len(pos) != 1 {
		return usageError(env, "comments list: want exactly one <plan-id>")
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/comments"})
	}
	out, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.ListComments, ops.PlanGetInput{ID: pos[0]})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeComments(w, out, true) })
}

// runGetComment prints one comment, or several as a list, in argument order.
func runGetComment(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "comments get: want one or more <comment-id>")
	}
	in, err := idsInputFor(pos, "comments", "comment")
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		return env.remoteGet("comments", pos)
	}
	out, code, ok := viewOp(env, *dbPath, "comment", pos[0], ops.GetComments, ops.IDsGetInput{IDs: pos})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeComments(w, out, in.List) })
}

// runCreateComment posts one comment, or every one in a {"comments": […]} body, and prints them.
func runCreateComment(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "comments create: want at most one JSON object")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteCreate("comments", argAt(pos, 0), *dryRun)
	}
	in, err := readItems(env, argAt(pos, 0), "comments", "comment")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	// What a missing database doesn't have: the first thing the first comment names.
	what, id := "task", ""
	if len(in.Items) > 0 {
		if v, _, _ := in.Items[0].Str("request_id"); v != "" {
			what, id = "request", v
		}
		for _, k := range []string{"task", "blocker"} {
			if v, _, _ := in.Items[0].Str(k + "_id"); id == "" && v != "" {
				what, id = k, v
			}
		}
		if v, _, _ := in.Items[0].Str("parent_id"); id == "" {
			what, id = "comment", v
		}
	}
	return refsCommand(env, *dbPath, *dryRun, what, id, "to see the result: gad comments list <plan-id>",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			out, err := ops.CreateComments(ctx, tx, in, env.poster())
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, out, in.List) }, nil
		})
}

// runUpdateComment changes what one comment says, or each one in a body of them.
func runUpdateComment(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteUpdate(pos, "comments", "comment", "comment", *dryRun)
	}
	in, id, code := updateArgs(env, pos, "comments", "comment")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "comment", id, "to see the result: gad comments get "+id,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			out, err := ops.UpdateComments(ctx, tx, in)
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, out, in.List) }, nil
		})
}

// runDeleteComment deletes comments with their replies, and prints all of them as they were.
func runDeleteComment(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteDelete(pos, "comments", "comment", *dryRun)
	}
	in, first, code := deleteArgs(env, pos, "comments", "comment")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "comment", first, lostDeletes,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			deleted, err := ops.DeleteComments(ctx, tx, in)
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, deleted, in.List) }, nil
		})
}

// poster is who the command posts a comment as, and where.
func (env Env) poster() ops.Poster { return posterOf(env, env.change) }

// posterOf is who a change by by posts a comment as, and where.
func posterOf(env Env, by *store.Change) ops.Poster {
	p := ops.Poster{Repo: env.repoAt(".").Name}
	if by != nil {
		p.Actor, p.Agent, p.Session, p.Host, p.Cwd = by.Actor, by.Agent, by.Session, by.Host, by.Cwd
	}
	return p
}

// postedBy fills in who posts a comment, and where.
func postedBy(env Env, by *store.Change, c *plan.Comment) { posterOf(env, by).Fill(c) }

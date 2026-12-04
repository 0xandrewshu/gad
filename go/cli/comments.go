package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"gad/internal/plan"
	"gad/internal/store"
)

// The comments commands list, post, edit and delete what
// the user and agents write to each other. They look like the other nouns' commands, but a comment isn't
// part of a plan document: the store saves each one by itself.

// commentFields are the keys a comment item may have: a stored comment's fields.
var commentFields = []string{
	"id", "plan_id", "task_id", "blocker_id", "parent_id", "kind", "verdict", "body",
	"actor", "agent", "session", "host", "repo", "cwd", "started_at", "created_at", "updated_at",
}

// postedFields are the ones gad fills in. create takes them only with an id, to restore a deleted comment.
var postedFields = []string{"kind", "verdict", "actor", "agent", "session", "host", "repo", "cwd", "started_at"}

// runListComments prints a plan's comments, oldest first.
func runListComments(env Env, args []string) int {
	fs := newFlagSet(env, "gad comments list")
	dbPath := dbFlag(env, fs)
	task := fs.String("task", "", "only comments on the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "comments list: want exactly one <plan-id>")
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out []plan.Comment
	err := st.View(ctx, func(tx *store.Tx) error {
		if _, err := txPlan(ctx, tx, pos[0]); err != nil {
			return err
		}
		all, err := tx.Comments(ctx, pos[0])
		for _, c := range all {
			if *task == "" || string(c.TaskID) == *task {
				out = append(out, c)
			}
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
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
	st, code := openFor(env, *dbPath, "comment", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out []plan.Comment
	err = st.View(ctx, func(tx *store.Tx) error {
		for _, id := range pos {
			c, err := tx.Comment(ctx, id)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeComments(w, out, in.list) })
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
	in, err := readItems(env, argAt(pos, 0), "comments", "comment")
	if err != nil {
		return fail(env, "%v", err)
	}
	// What a missing database doesn't have: the first thing the first comment names.
	what, id := "task", ""
	if len(in.items) > 0 {
		for _, k := range []string{"task", "blocker"} {
			if v, _, _ := in.items[0].str(k + "_id"); id == "" && v != "" {
				what, id = k, v
			}
		}
		if v, _, _ := in.items[0].str("parent_id"); id == "" {
			what, id = "comment", v
		}
	}
	return refsCommand(env, *dbPath, *dryRun, what, id, "to see the result: gad comments list <plan-id>",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			out := make([]plan.Comment, len(in.items))
			for i, obj := range in.items {
				c, err := newComment(env, obj)
				if err == nil {
					c, err = tx.AddComment(ctx, c)
				}
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				out[i] = c
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, out, in.list) }, nil
		})
}

// newComment is the comment a create item describes. gad fills in who posts it and where, unless the item
// has an id and says so itself: then it's a deleted comment, put back as it was.
func newComment(env Env, obj object) (plan.Comment, error) {
	var c plan.Comment
	if err := obj.checkKeys(commentFields...); err != nil {
		return c, err
	}
	if _, ok := obj["body"]; !ok {
		return c, errors.New("body is required")
	}
	var hasID bool
	var err error
	if c.ID, hasID, err = obj.str("id"); err != nil {
		return c, err
	}
	if hasID && !plan.ValidID(c.ID) {
		return c, badID(c.ID)
	}
	for _, f := range postedFields {
		if _, ok := obj[f]; ok && !hasID {
			return c, fmt.Errorf("leave %s out: gad fills it in (it's taken only with the id of a deleted comment, to restore it)", f)
		}
	}
	if c.PlanID, _, err = obj.str("plan_id"); err != nil {
		return c, err
	}
	if c.Body, _, err = obj.str("body"); err != nil {
		return c, err
	}
	for f, to := range map[string]*plan.NullID{"task_id": &c.TaskID, "blocker_id": &c.BlockerID, "parent_id": &c.ParentID} {
		v, _, err := obj.nullable(f)
		if err != nil {
			return c, err
		}
		if v != nil && !plan.ValidID(*v) {
			return c, fmt.Errorf("%s %q isn't a lowercase UUIDv7", f, *v)
		}
		if v != nil {
			*to = plan.NullID(*v)
		}
	}
	c.Kind = plan.CommentPlain
	if k, ok, err := obj.str("kind"); err != nil {
		return c, err
	} else if ok {
		if c.Kind = plan.CommentKind(k); !c.Kind.Valid() {
			return c, badKind(plan.CommentKinds, k)
		}
	}
	for f, to := range map[string]**string{"verdict": &c.Verdict, "started_at": &c.StartedAt} {
		if *to, _, err = obj.nullable(f); err != nil {
			return c, err
		}
	}
	var restored bool
	if c.Actor, restored, err = obj.str("actor"); err != nil {
		return c, err
	}
	if restored {
		for f, to := range map[string]**string{"agent": &c.Agent, "session": &c.Session, "host": &c.Host, "repo": &c.Repo, "cwd": &c.Cwd} {
			if *to, _, err = obj.nullable(f); err != nil {
				return c, err
			}
		}
	} else {
		postedBy(env, env.change, &c)
	}
	return c, checkItemSchema(obj, "comments", opCreate)
}

// postedBy fills in who posts a comment, and where.
func postedBy(env Env, by *store.Change, c *plan.Comment) {
	known := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	if by != nil {
		c.Actor, c.Agent, c.Session, c.Host, c.Cwd = by.Actor, known(by.Agent), known(by.Session), known(by.Host), known(by.Cwd)
		if c.Agent != nil && (c.Actor == "" || c.Actor == "unknown") {
			c.Actor = "agent" // the page shows it, and "unknown" would say less than gad knows
		}
	}
	c.Repo = known(env.repoAt(".").Name)
}

// storedComment finds the comment item i names, and makes the checks that update and delete share.
func storedComment(ctx context.Context, tx *store.Tx, in bulkInput, i int, op string) (plan.Comment, error) {
	obj, id := in.items[i], in.ids[i]
	if err := obj.checkKeys(commentFields...); err != nil {
		return plan.Comment{}, err
	}
	if !in.args && !plan.ValidID(id) {
		return plan.Comment{}, badID(id)
	}
	c, err := tx.Comment(ctx, id)
	if err != nil {
		return c, err
	}
	if err := checkStale(obj, store.Stamps{CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}); err != nil {
		return c, err
	}
	if err := obj.unchanged("plan_id", &c.PlanID); err != nil {
		return c, err
	}
	if _, ok := obj["id"]; !ok {
		obj = cloneWith(obj, "id", strconv.Quote(id))
	}
	return c, checkItemSchema(obj, "comments", op)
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
	in, id, code := updateArgs(env, pos, "comments", "comment")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "comment", id, "to see the result: gad comments get "+id,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			out := make([]plan.Comment, len(in.items))
			for i := range in.items {
				c, err := updateComment(ctx, tx, in, i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				out[i] = c
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, out, in.list) }, nil
		})
}

func updateComment(ctx context.Context, tx *store.Tx, in bulkInput, i int) (plan.Comment, error) {
	c, err := storedComment(ctx, tx, in, i, opUpdate)
	if err != nil {
		return c, err
	}
	obj, kind := in.items[i], string(c.Kind)
	id := func(n plan.NullID) *string {
		if n == "" {
			return nil
		}
		s := string(n)
		return &s
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{
		{"id", &c.ID},
		{"task_id", id(c.TaskID)},
		{"blocker_id", id(c.BlockerID)},
		{"parent_id", id(c.ParentID)},
		{"kind", &kind},
		{"verdict", c.Verdict},
		{"actor", &c.Actor},
		{"agent", c.Agent},
		{"session", c.Session},
		{"host", c.Host},
		{"repo", c.Repo},
		{"cwd", c.Cwd},
		{"started_at", c.StartedAt},
		{"created_at", &c.CreatedAt},
	} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			return c, err
		}
	}
	body, ok, err := obj.str("body")
	if err != nil || !ok {
		return c, err
	}
	return tx.EditComment(ctx, c.ID, body)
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
	in, first, code := deleteArgs(env, pos, "comments", "comment")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "comment", first, lostDeletes,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			for i := range in.items {
				if _, err := storedComment(ctx, tx, in, i, opDelete); err != nil {
					return nil, in.itemErr(i, err)
				}
			}
			deleted, err := tx.DeleteComments(ctx, in.ids)
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeComments(w, deleted, in.list) }, nil
		})
}

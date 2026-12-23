package ops

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"gad/internal/plan"
	"gad/internal/store"
)

// The comments commands' work on the database.

// commentFields are the keys a comment item may have: a stored comment's fields.
var commentFields = []string{
	"id", "plan_id", "blocker_id", "parent_id", "kind", "verdict", "body",
	"actor", "agent", "session", "host", "repo", "cwd", "started_at", "created_at", "updated_at",
}

// postedFields are the ones gad fills in. create takes them only with an id, to restore a deleted comment.
var postedFields = []string{"kind", "verdict", "actor", "agent", "session", "host", "repo", "cwd", "started_at"}

// newComment is the comment a create item describes. gad fills in who posts it and where, unless the item
// has an id and says so itself: then it's a deleted comment, put back as it was.
func newComment(obj Object, by Poster) (plan.Comment, error) {
	var c plan.Comment
	if err := obj.CheckKeys(commentFields...); err != nil {
		return c, err
	}
	if _, ok := obj["body"]; !ok {
		return c, errors.New("body is required")
	}
	var hasID bool
	var err error
	if c.ID, hasID, err = obj.Str("id"); err != nil {
		return c, err
	}
	if hasID && !plan.ValidID(c.ID) {
		return c, BadID(c.ID)
	}
	for _, f := range postedFields {
		if _, ok := obj[f]; ok && !hasID {
			return c, fmt.Errorf("leave %s out: gad fills it in (it's taken only with the id of a deleted comment, to restore it)", f)
		}
	}
	pid, _, err := obj.Nullable("plan_id") // null on a request's comment, as comments delete prints it
	if err != nil {
		return c, err
	}
	if pid != nil {
		c.PlanID = plan.NullID(*pid)
	}
	if c.Body, _, err = obj.Str("body"); err != nil {
		return c, err
	}
	for f, to := range map[string]*plan.NullID{"blocker_id": &c.BlockerID, "parent_id": &c.ParentID} {
		v, _, err := obj.Nullable(f)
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
	if k, ok, err := obj.Str("kind"); err != nil {
		return c, err
	} else if ok {
		// A Conversation entry is gad's: only the restore of one that comments delete printed brings it back.
		if c.Kind = plan.CommentKind(k); !c.Kind.Valid() && (!hasID || !c.Kind.Entry()) {
			return c, BadKind(plan.CommentKinds, k)
		}
	}
	for f, to := range map[string]**string{"verdict": &c.Verdict, "started_at": &c.StartedAt} {
		if *to, _, err = obj.Nullable(f); err != nil {
			return c, err
		}
	}
	var restored bool
	if c.Actor, restored, err = obj.Str("actor"); err != nil {
		return c, err
	}
	if restored {
		for f, to := range map[string]**string{"agent": &c.Agent, "session": &c.Session, "host": &c.Host, "repo": &c.Repo, "cwd": &c.Cwd} {
			if *to, _, err = obj.Nullable(f); err != nil {
				return c, err
			}
		}
	} else {
		by.Fill(&c)
	}
	return c, CheckItemSchema(obj, "comments", OpCreate)
}

// Poster is who posts a comment, and where: a command's provenance, or what a client says of its own.
type Poster struct {
	Actor, Agent, Session, Host, Cwd, Repo string
}

// Fill fills in who posts c, and where.
func (by Poster) Fill(c *plan.Comment) {
	known := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	c.Actor, c.Agent, c.Session, c.Host, c.Cwd, c.Repo = by.Actor, known(by.Agent), known(by.Session), known(by.Host), known(by.Cwd), known(by.Repo)
	if c.Agent != nil && (c.Actor == "" || c.Actor == "unknown") {
		c.Actor = "agent" // the page shows it, and "unknown" would say less than gad knows
	}
}

// storedComment finds the comment item i names, and makes the checks that update and delete share.
func storedComment(ctx context.Context, tx *store.Tx, in BulkInput, i int, op string) (plan.Comment, error) {
	obj, id := in.Items[i], in.IDs[i]
	if err := obj.CheckKeys(commentFields...); err != nil {
		return plan.Comment{}, err
	}
	if !in.Args && !plan.ValidID(id) {
		return plan.Comment{}, BadID(id)
	}
	c, err := tx.Comment(ctx, id)
	if err != nil {
		return c, err
	}
	if err := CheckStale(obj, store.Stamps{CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}); err != nil {
		return c, err
	}
	var stored *string // none on a request's comment
	if c.PlanID != "" {
		stored = new(string(c.PlanID))
	}
	if err := obj.Unchanged("plan_id", stored); err != nil {
		return c, err
	}
	if _, ok := obj["id"]; !ok {
		obj = CloneWith(obj, "id", strconv.Quote(id))
	}
	return c, CheckItemSchema(obj, "comments", op)
}

func updateComment(ctx context.Context, tx *store.Tx, in BulkInput, i int) (plan.Comment, error) {
	c, err := storedComment(ctx, tx, in, i, OpUpdate)
	if err != nil {
		return c, err
	}
	obj, kind := in.Items[i], string(c.Kind)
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
		if err := obj.Unchanged(f.key, f.stored); err != nil {
			return c, err
		}
	}
	body, ok, err := obj.Str("body")
	if err != nil || !ok {
		return c, err
	}
	return tx.EditComment(ctx, c.ID, body)
}

// ListComments returns a plan's comments, oldest first.
func ListComments(ctx context.Context, tx *store.Tx, _ Deps, in PlanGetInput) ([]plan.Comment, error) {
	if _, err := LoadPlan(ctx, tx, in.ID); err != nil {
		return nil, err
	}
	return tx.Comments(ctx, in.ID)
}

// BlockerCommentsInput names one question or action: <plan>:B2, or its ID.
type BlockerCommentsInput struct{ Ref string }

// ListBlockerComments returns one question's or action's thread, oldest first: the comments ListComments gives for
// its plan that are on it, replies included.
func ListBlockerComments(ctx context.Context, tx *store.Tx, _ Deps, in BlockerCommentsInput) ([]plan.Comment, error) {
	id, err := InTx(ctx, tx).Item("blocker", in.Ref, "")
	if err != nil {
		return nil, err
	}
	return tx.BlockerComments(ctx, id)
}

// GetComments returns the comments with the given IDs.
func GetComments(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) ([]plan.Comment, error) {
	out := make([]plan.Comment, 0, len(in.IDs))
	for _, id := range in.IDs {
		c, err := tx.Comment(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// CreateComments posts every item of in, by by, and returns them as stored.
func CreateComments(ctx context.Context, tx *store.Tx, in BulkInput, by Poster) ([]plan.Comment, error) {
	out := make([]plan.Comment, len(in.Items))
	for i, obj := range in.Items {
		var c plan.Comment
		var err error
		if _, ok := obj["request_id"]; ok {
			c, err = requestComment(ctx, tx, obj)
		} else if c, err = newComment(obj, by); err == nil {
			c, err = tx.AddComment(ctx, c)
		}
		if err != nil {
			return nil, in.ItemErr(i, err)
		}
		out[i] = c
	}
	return out, nil
}

// requestComment posts a message on a request's conversation: with parent_id, an answer to that message; without it, a
// message of the user's own. A message with no parent is what an agent is woken for, so only the user (ForUser) writes
// one: an agent that wrote one would be waking itself.
func requestComment(ctx context.Context, tx *store.Tx, obj Object) (plan.Comment, error) {
	if err := obj.CheckKeys("request_id", "parent_id", "body"); err != nil {
		return plan.Comment{}, fmt.Errorf("a comment on a request takes request_id, body and parent_id only: %w", err)
	}
	ref, _, err := obj.Str("request_id")
	if err != nil {
		return plan.Comment{}, err
	}
	body, _, err := obj.Str("body")
	if err != nil {
		return plan.Comment{}, err
	}
	parent, _, err := obj.Str("parent_id")
	if err != nil {
		return plan.Comment{}, err
	}
	if parent == "" {
		if !tx.ForUser() {
			return plan.Comment{}, errors.New("an agent answers a message of the conversation: give parent_id, the message's ID (gad comments list --request <number>)")
		}
		return tx.AddRequestComment(ctx, ref, body)
	}
	if !plan.ValidID(parent) {
		return plan.Comment{}, fmt.Errorf("parent_id %q isn't a lowercase UUIDv7", parent)
	}
	return tx.AnswerRequestComment(ctx, ref, parent, body)
}

// ListRequestComments returns a request's conversation, oldest first.
func ListRequestComments(ctx context.Context, tx *store.Tx, _ Deps, ref string) ([]plan.Comment, error) {
	r, err := tx.Request(ctx, ref)
	if err != nil {
		return nil, err
	}
	return tx.RequestComments(ctx, r.ID)
}

// UpdateComments changes what each item's comment says, and returns them as stored.
func UpdateComments(ctx context.Context, tx *store.Tx, in BulkInput) ([]plan.Comment, error) {
	out := make([]plan.Comment, len(in.Items))
	for i := range in.Items {
		c, err := updateComment(ctx, tx, in, i)
		if err != nil {
			return nil, in.ItemErr(i, err)
		}
		out[i] = c
	}
	return out, nil
}

// DeleteComments deletes each item's comment with its replies, and returns all of them as they were.
func DeleteComments(ctx context.Context, tx *store.Tx, in BulkInput) ([]plan.Comment, error) {
	for i := range in.Items {
		if _, err := storedComment(ctx, tx, in, i, OpDelete); err != nil {
			return nil, in.ItemErr(i, err)
		}
	}
	return tx.DeleteComments(ctx, in.IDs)
}

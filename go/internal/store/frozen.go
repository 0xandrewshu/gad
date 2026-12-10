package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
)

// A question or an action keeps the words it was filed with, so that what it's judged against can't drift. One that's
// no longer right is replaced: a new one takes over, and the old one stays, closed. What would let one go (dropping or
// replacing it, or freeing what it holds up) is the user's to decide once they've written on it; deleting it is theirs
// always. Everything that saves a plan comes through here, so the CLI, the API and a pushed file are held alike.

// AllowBlockerChange lets this transaction drop, replace or free the tasks of these questions and actions, though the
// user has written on them: they said so, or the blocker is only moving.
func (t *Tx) AllowBlockerChange(ids ...string) {
	if t.allowed == nil {
		t.allowed = map[string]bool{}
	}
	for _, id := range ids {
		t.allowed[id] = true
	}
}

// forUser reports whether the user makes this change themselves, or gad does what they asked it to.
func (t *Tx) forUser() bool {
	return t.by.Session == "human" || t.by.Actor == "user" || t.by.Actor == "gad"
}

// Theirs reports whether the user wrote the comment, on the page or from a shell of their own.
func Theirs(c plan.Comment) bool {
	return c.Actor == "user" || c.Session != nil && *c.Session == "human"
}

// mayLetGo reports whether this change may drop or replace the question or action, or free what it holds up. stored is
// its outcome as saved.
func (t *Tx) mayLetGo(ctx context.Context, planID, id, stored string) (bool, error) {
	if t.forUser() || t.allowed[id] {
		return true, nil
	}
	cs, err := t.Comments(ctx, planID)
	if err != nil {
		return false, err
	}
	// "Request changes:" asks for a new question, but only when it's the user who said it: an agent can write the same
	// words as an outcome.
	if strings.HasPrefix(stored, plan.MarkChanges) {
		return slices.ContainsFunc(cs, func(c plan.Comment) bool {
			return string(c.BlockerID) == id && c.Body == stored && Theirs(c)
		}), nil
	}
	if stored != "" {
		return false, nil
	}
	return !slices.ContainsFunc(cs, func(c plan.Comment) bool {
		return string(c.BlockerID) == id && (c.Kind == plan.CommentAnswer || c.Kind == plan.CommentSendBack || Theirs(c))
	}), nil
}

// keepReply puts a reply that an agent clears or writes over into the thread, when it isn't there yet, so that it
// still counts as written by the user (mayLetGo).
func (t *Tx) keepReply(ctx context.Context, planID, id, reply string) error {
	if t.forUser() || reply == "" || strings.HasPrefix(reply, plan.MarkDropped) {
		return nil
	}
	cs, err := t.Comments(ctx, planID)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(cs, func(c plan.Comment) bool { return string(c.BlockerID) == id && c.Body == reply }) {
		return nil
	}
	kind := plan.CommentAnswer
	if plan.IsSendBack(reply) {
		kind = plan.CommentSendBack
	}
	_, err = t.AddComment(ctx, plan.Comment{
		BlockerID: plan.NullID(id), Kind: kind, Body: reply,
		Actor: t.by.Actor, Agent: nonEmpty(t.by.Agent), Session: nonEmpty(t.by.Session), Host: nonEmpty(t.by.Host), Cwd: nonEmpty(t.by.Cwd),
	})
	return err
}

const (
	howToChange = "answer in its thread (gad comments create); if it's no longer right, ask the user, and once they agree, " +
		"replace it (gad blockers create, with replaces)"
	theirsToDecide = "the user has replied or commented on it, so ask them in its thread; once they say so, send user_asked " +
		"with their words (gad blockers update, or create with replaces)"
)

// sameWords reports whether two texts differ at most in how they're spaced at the ends, which markdown doesn't keep.
func sameWords(a, b string) bool {
	trim := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return trim(a) == trim(b)
}

// frozenAs refuses new words or another kind for the stored question or action st, and returns the words to save.
func frozenAs(st docBlocker, title string, kind plan.BlockerKind, b plan.Blocker) (string, *string, error) {
	body := b.Body
	if st.Title != title && strings.Join(strings.Fields(st.Title), " ") != strings.Join(strings.Fields(title), " ") ||
		st.Kind != string(kind) || st.Body.Valid && (body == nil || !sameWords(st.Body.String, *body)) {
		return "", nil, fmt.Errorf("its title, body and kind stay as filed: %s", howToChange)
	}
	if st.Body.Valid { // a body can be added to one that has none
		body = &st.Body.String
	}
	return st.Title, body, nil
}

// keepWaits refuses to free a task that waits on an open question or action, when that isn't this change's to do.
func (t *Tx) keepWaits(ctx context.Context, blockerID string) error {
	b, err := t.q.GetBlockerByID(ctx, blockerID)
	if errors.Is(err, sql.ErrNoRows) { // deleted in this save, which was checked on its own
		return nil
	}
	if err != nil {
		return err
	}
	if !onUser(b.Kind) || b.ResolvedAt.Valid {
		return nil
	}
	ok, err := t.mayLetGo(ctx, b.PlanID.String, b.ID, b.Outcome.String)
	if err != nil || ok {
		return err
	}
	return fmt.Errorf("blocker %s can't stop holding up a task: %s", b.Slug, theirsToDecide)
}

// ReplaceQuestion closes the open question or action old of a plan as replaced by next, a new one of the same plan,
// which takes over what waits on old and what old waits on.
func (t *Tx) ReplaceQuestion(ctx context.Context, planID, old, next, why string) error {
	docs := movePlans{ctx: ctx, tx: t, docs: map[string]*plan.Document{}}
	doc, err := docs.plan(planID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == old })
	j := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == next })
	if i < 0 || j < 0 {
		return fmt.Errorf("replaces: the question or action it replaces must be in the same plan, %s", doc.Plan.Slug)
	}
	b, to := &doc.Blockers[i], doc.Blockers[j]
	switch {
	case !b.Kind.OnUser() || !to.Kind.OnUser():
		return fmt.Errorf("replaces is for a question or an action")
	case b.ResolvedAt != nil:
		return fmt.Errorf("replaces: %s is closed; open it again first", b.Slug)
	case to.ResolvedAt != nil:
		return fmt.Errorf("replaces: the new one has to be open, so that what waits on %s still waits: leave out its outcome and resolved_at", b.Slug)
	}
	stored := ""
	if b.Outcome != nil {
		stored = *b.Outcome
	}
	if ok, err := t.mayLetGo(ctx, doc.Plan.ID, old, stored); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("replaces: %s: %s", b.Slug, theirsToDecide)
	}
	t.AllowBlockerChange(old)

	rows, err := t.q.ListWaitsOnBlocker(ctx, old)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := docs.plan(r.PlanID); err != nil {
			return err
		}
	}
	for _, d := range docs.docs {
		for k := range d.Waits {
			w := &d.Waits[k]
			if string(w.BlockingBlockerID) == old && string(w.BlockerID) != next {
				*w = plan.Wait{ID: plan.WaitID(string(w.TaskID+w.BlockerID), next), PlanID: w.PlanID, TaskID: w.TaskID, BlockerID: w.BlockerID, BlockingBlockerID: plan.NullID(next)}
			}
			if string(w.BlockerID) == old && w.On() != next {
				*w = plan.Wait{ID: plan.WaitID(next, w.On()), PlanID: w.PlanID, BlockerID: plan.NullID(next), BlockingTaskID: w.BlockingTaskID, BlockingBlockerID: w.BlockingBlockerID}
			}
		}
		// The new one may already hold the same task, or wait on the same thing.
		seen := map[string]bool{}
		d.Waits = slices.DeleteFunc(d.Waits, func(w plan.Wait) bool {
			again := seen[w.ID]
			seen[w.ID] = true
			return again
		})
	}
	now, outcome := t.Now(), fmt.Sprintf("%s replaced by %s: %s", plan.MarkDropped, to.Slug, why)
	b.ResolvedAt, b.Outcome = &now, &outcome
	was, title := b.Slug, b.Title
	for _, pid := range docs.order {
		if _, err := t.SaveByID(ctx, *docs.docs[pid]); err != nil {
			return fmt.Errorf("%s: %w", docs.docs[pid].Plan.Slug, err)
		}
	}
	_, err = t.AddComment(ctx, plan.Comment{
		BlockerID: plan.NullID(next), Kind: plan.CommentPlain, Body: fmt.Sprintf("Replaces %s (%s): %s", was, title, why),
		Actor: t.by.Actor, Agent: nonEmpty(t.by.Agent), Session: nonEmpty(t.by.Session), Host: nonEmpty(t.by.Host), Cwd: nonEmpty(t.by.Cwd),
	})
	return err
}

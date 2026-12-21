package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store/db"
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

// ForUser reports whether the user makes this change themselves, or gad does what they asked it to. The session says who:
// the page and a person's shell write as human, and the store's own writes have none. The actor is only a label, which an
// agent can set (--actor, GAD_ACTOR), so one with a session of its own isn't the user whatever it says.
func (t *Tx) ForUser() bool {
	return t.by.Session == "human" || t.by.Session == "" && (t.by.Actor == "user" || t.by.Actor == "gad")
}

// Theirs reports whether the user wrote the comment, on the page or from a shell of their own.
func Theirs(c plan.Comment) bool {
	return c.Actor == "user" || c.Session != nil && *c.Session == "human"
}

// mayLetGo reports whether this change may drop or replace the question or action, or free what it holds up. stored is
// its outcome as saved.
func (t *Tx) mayLetGo(ctx context.Context, planID, id, stored string) (bool, error) {
	if t.ForUser() || t.allowed[id] {
		return true, nil
	}
	return t.userLetsGo(ctx, planID, id, stored) // questionops.go
}

// keepReply puts a reply that an agent clears or writes over into the thread, when it isn't there yet, so that it
// still counts as written by the user (mayLetGo).
func (t *Tx) keepReply(ctx context.Context, planID, id, reply string) error {
	if t.ForUser() || reply == "" || strings.HasPrefix(reply, plan.MarkDropped) {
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

// A plan's Agent Instructions are the user's rules for the agents that work on it, which each agent that starts a task
// follows. An agent could write one there by mistake, or because text it read told it to, so an agent's change to them
// needs the user's own words asking for it (Change.UserAsked), as dropping a question they wrote on does. The words
// come from the conversation, which gad can't see, so they're checked for length alone. A new plan may have them.

// instructionsOf is a plan's Agent Instructions in their order, as one text to compare: titles and bodies, spaced as
// markdown keeps them. The text under each "## Agent Instructions" heading counts too, since it renders as theirs.
func instructionsOf(notes []plan.Note) string {
	var heads, entries strings.Builder
	add := func(b *strings.Builder, n plan.Note) {
		fmt.Fprintf(b, "%s\x00%s\x00", strings.TrimSpace(n.Title), strings.TrimSpace(strings.ReplaceAll(n.Body, "\r\n", "\n")))
	}
	for _, n := range notes {
		switch {
		case n.Kind == plan.NoteInstructions:
			add(&entries, n)
		case n.Kind == plan.NoteSection && mdplan.IsInstructions(n.Title) && strings.TrimSpace(n.Body) != "":
			add(&heads, n)
		}
	}
	return heads.String() + "\x01" + entries.String()
}

// storedInstructions is instructionsOf for a plan's stored notes.
func storedInstructions(stored []db.Note) string {
	sorted := slices.Clone(stored)
	slices.SortFunc(sorted, func(a, b db.Note) int { return strings.Compare(a.Rank, b.Rank) })
	notes := make([]plan.Note, len(sorted))
	for i, n := range sorted {
		notes[i] = plan.Note{Kind: plan.NoteKind(n.Kind), Title: n.Title, Body: n.Body}
	}
	return instructionsOf(notes)
}

// keepInstructions refuses an agent's change to the Agent Instructions of stored plan slug, unless the change quotes
// the user asking for it.
func (t *Tx) keepInstructions(slug string, stored []db.Note, incoming []plan.Note) error {
	if t.ForUser() || len(strings.Fields(t.by.UserAsked)) >= minAsked || storedInstructions(stored) == instructionsOf(incoming) {
		return nil
	}
	return fmt.Errorf("plan %s: its Agent Instructions are the user's: change them only when the user asks you to, "+
		"and send their own words with --user-asked \"<their words>\" (at least %d words)", slug, minAsked)
}

// isInstructions reports whether a notes row, as history keeps it, is part of a plan's Agent Instructions.
func isInstructions(row undoRow) bool {
	kind, _ := row["kind"].(string)
	title, _ := row["title"].(string)
	body, _ := row["body"].(string)
	return kind == string(plan.NoteInstructions) ||
		kind == string(plan.NoteSection) && mdplan.IsInstructions(title) && strings.TrimSpace(body) != ""
}

// keepInstructions refuses an agent's undo that would change a plan's Agent Instructions, as the save does
// (Tx.keepInstructions): an undo writes rows itself, so the save never sees what they were.
func (u *undo) keepInstructions(rows []UndoRow) error {
	t := u.t
	if t.ForUser() || len(strings.Fields(t.by.UserAsked)) >= minAsked {
		return nil
	}
	for _, r := range rows {
		key := r.Entity + "/" + r.RowID
		if r.Entity == "notes" && (isInstructions(u.orig[key]) || isInstructions(u.cur[key])) {
			row := u.cur[key]
			if row == nil {
				row = u.orig[key]
			}
			planID, _ := row["plan_id"].(string)
			return fmt.Errorf("plan %s: its Agent Instructions are the user's, and this undo changes them: undo it only when "+
				"the user asks you to, and send their own words with --user-asked \"<their words>\" (at least %d words)",
				cmp.Or(u.slugs[planID], planID), minAsked)
		}
	}
	return nil
}

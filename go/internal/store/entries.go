package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Undone is the change that took back a change: when, and by whom.
type Undone struct {
	At    string
	Actor string
}

// UndoneOf says, of each change in ids, whether it's taken back now. An undo that was undone in turn leaves the
// change in effect, unless that was undone too, and so on. A change that's in effect, or isn't there, isn't in the map.
func (t *Tx) UndoneOf(ctx context.Context, ids []string) (map[string]Undone, error) {
	out := map[string]Undone{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := t.q.ListChangesByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if !r.UndoneBy.Valid {
			continue
		}
		if r.UndoUndoneBy.Valid { // its undo was undone: whether that stands goes on down the chain (undoneBy)
			c, err := t.q.GetChange(ctx, r.ID)
			if err != nil {
				return nil, err
			}
			if by, err := t.undoneBy(ctx, c); err != nil || by == "" {
				if err != nil {
					return nil, err
				}
				continue
			}
		}
		out[r.ID] = Undone{At: r.UndoneAt.String, Actor: r.UndoneActor.String}
	}
	return out, nil
}

// BlockerChange is a recorded write that changed what a question or action says to the user: its outcome, or
// whether it's closed. Other writes to it (its status kept in step, its updated_at) aren't one.
type BlockerChange struct {
	BlockerID string
	ChangeID  string
	Actor     string
	Command   string // the command that made it: "blockers update", or "serve" for the page and its agents
	RequestID string // the request whose check made it; "" for none
	CreatedAt string
	What      string // dropped, closed, reopened, answered (an outcome set) or cleared (an outcome taken away)
	Outcome   string // the outcome after it; "" for none
}

// BlockerChanges are the changes to some of a plan's blockers, oldest first: what each question's Conversation shows of what was changed elsewhere.
func (t *Tx) BlockerChanges(ctx context.Context, planID string, ids []string) ([]BlockerChange, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := t.q.ListBlockerHistory(ctx, db.ListBlockerHistoryParams{PlanID: planID, Ids: ids})
	if err != nil {
		return nil, err
	}
	type state struct {
		Outcome    *string `json:"outcome"`
		ResolvedAt *string `json:"resolved_at"`
	}
	var out []BlockerChange
	before := map[string]state{}
	for _, r := range rows {
		var now state
		if err := json.Unmarshal([]byte(r.Row), &now); err != nil {
			return nil, fmt.Errorf("change %s: blocker %s: %w", r.ChangeID, r.RowID, err)
		}
		was, seen := before[r.RowID]
		before[r.RowID] = now
		if !seen || r.Op != "update" {
			continue
		}
		c := BlockerChange{BlockerID: r.RowID, ChangeID: r.ChangeID, Actor: r.Actor, Command: r.Command, RequestID: r.RequestID.String, CreatedAt: r.CreatedAt}
		if now.Outcome != nil {
			c.Outcome = *now.Outcome
		}
		switch {
		case was.ResolvedAt == nil && now.ResolvedAt != nil && strings.HasPrefix(c.Outcome, plan.MarkDropped):
			c.What = "dropped"
		case was.ResolvedAt == nil && now.ResolvedAt != nil:
			c.What = "closed"
		case was.ResolvedAt != nil && now.ResolvedAt == nil:
			c.What = "reopened"
		case now.Outcome == nil && was.Outcome != nil:
			c.What = "cleared"
		case now.Outcome != nil && (was.Outcome == nil || *was.Outcome != *now.Outcome):
			c.What = "answered"
		default:
			continue
		}
		out = append(out, c)
	}
	return out, nil
}

// FirstTitles are the titles that some of a plan's blockers were filed with, by their IDs, from the history.
func (t *Tx) FirstTitles(ctx context.Context, planID string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := t.q.ListBlockerHistory(ctx, db.ListBlockerHistoryParams{PlanID: planID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if _, ok := out[r.RowID]; ok {
			continue
		}
		var b struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(r.Row), &b); err != nil {
			return nil, fmt.Errorf("change %s: blocker %s: %w", r.ChangeID, r.RowID, err)
		}
		out[r.RowID] = b.Title
	}
	return out, nil
}

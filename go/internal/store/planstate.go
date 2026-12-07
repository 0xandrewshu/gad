package store

import (
	"context"
	"time"
)

// What the Plans page shows of each plan besides its header.

// PlanState is what's going on in one plan.
type PlanState struct {
	Workspaces []PlanWorkspace // where agents worked on it, the latest first
	Yours      []Yours         // the open questions and actions that wait on the user now
	AgentAt    string          // when an agent last saved to it, if that was in the window PlanStates was given; else ""
}

// PlanWorkspace is a workspace that worked on a plan, and when it last did.
type PlanWorkspace struct{ ID, LastAt string }

// Yours is an open question or action whose turn it is.
type Yours struct{ Slug, Kind, Title string }

// PlanStates returns the state of each plan that has any, by plan ID. An agent's save counts when it's at most window old.
func (t *Tx) PlanStates(ctx context.Context, now time.Time, window time.Duration) (map[string]*PlanState, error) {
	out := map[string]*PlanState{}
	get := func(id string) *PlanState {
		if out[id] == nil {
			out[id] = &PlanState{}
		}
		return out[id]
	}
	ws, err := t.q.ListPlanWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	for _, w := range ws {
		if w.PlanID.Valid && w.WorkspaceID.Valid {
			s := get(w.PlanID.String)
			s.Workspaces = append(s.Workspaces, PlanWorkspace{w.WorkspaceID.String, w.LastAt})
		}
	}
	yours, err := t.q.ListYours(ctx)
	if err != nil {
		return nil, err
	}
	for _, y := range yours {
		if !y.PlanID.Valid {
			continue // a request's: the Inbox lists those on their own
		}
		s := get(y.PlanID.String)
		s.Yours = append(s.Yours, Yours{y.Slug, y.Kind, y.Title})
	}
	saves, err := t.q.ListAgentSaves(ctx, now.Add(-window).UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	for _, a := range saves {
		get(a.PlanID).AgentAt = a.LastAt
	}
	return out, nil
}

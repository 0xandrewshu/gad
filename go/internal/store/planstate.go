package store

import "context"

// What the Plans page shows of each plan besides its header.

// PlanState is what's going on in one plan.
type PlanState struct {
	Workspaces []PlanWorkspace // where agents worked on it, the latest first
	Yours      []Yours         // the open questions and actions that wait on the user now
}

// PlanWorkspace is a workspace that worked on a plan, and when it last did.
type PlanWorkspace struct{ ID, LastAt string }

// Yours is an open question or action whose turn it is.
type Yours struct{ Slug, Kind, Title, Priority string }

// BlockerRows is how many rows the Blockers page has for each plan that has any, by plan ID.
func (t *Tx) BlockerRows(ctx context.Context) (map[string]int, error) {
	rows, err := t.q.CountBlockerRowsByPlan(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.PlanID] = int(r.N)
	}
	return out, nil
}

// PlanStates returns the state of each plan that has any, by plan ID.
func (t *Tx) PlanStates(ctx context.Context) (map[string]*PlanState, error) {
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
			continue // a request's: the Blockers page lists those on their own
		}
		s := get(y.PlanID.String)
		s.Yours = append(s.Yours, Yours{y.Slug, y.Kind, y.Title, y.Priority})
	}
	return out, nil
}

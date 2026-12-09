package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// The machines on the web page: the Machines view, and the machine on each
// workspace, task in progress and activity entry.

// machineNames names every machine, by ID.
func machineNames(ctx context.Context, tx *store.Tx) (map[string]plan.Machine, error) {
	rows, err := tx.Machines(ctx)
	out := make(map[string]plan.Machine, len(rows))
	for _, m := range rows {
		out[m.ID] = plan.Machine{ID: m.ID, Name: m.Title}
	}
	return out, err
}

// workspacesByID reads every workspace, by ID, and every machine's name, by ID.
func workspacesByID(ctx context.Context, tx *store.Tx) (map[string]store.Workspace, map[string]plan.Machine, error) {
	ws, err := tx.Workspaces(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]store.Workspace, len(ws))
	for _, w := range ws {
		byID[w.ID] = w
	}
	machines, err := machineNames(ctx, tx)
	return byID, machines, err
}

// listedWorkspaces are a plan's workspaces as the page shows them, each with its machine.
func listedWorkspaces(pws []store.PlanWorkspace, byID map[string]store.Workspace, machines map[string]plan.Machine) []ListedWorkspace {
	out := []ListedWorkspace{}
	for _, pw := range pws {
		w, ok := byID[pw.ID]
		if !ok {
			continue
		}
		l := ListedWorkspace{Slug: w.Slug, Host: w.Host, Directory: w.Directory, Branch: w.Branch, LastAt: pw.LastAt}
		if w.MachineID != nil {
			if m, ok := machines[*w.MachineID]; ok {
				l.Machine = &m
			}
		}
		out = append(out, l)
	}
	return out
}

// planWorkspaces are the workspaces that worked on one plan, the latest first.
func planWorkspaces(ctx context.Context, tx *store.Tx, now time.Time, planID string) ([]ListedWorkspace, error) {
	states, err := tx.PlanStates(ctx, now, agentWindow)
	if err != nil {
		return nil, err
	}
	byID, machines, err := workspacesByID(ctx, tx)
	if err != nil || states[planID] == nil {
		return []ListedWorkspace{}, err
	}
	return listedWorkspaces(states[planID].Workspaces, byID, machines), nil
}

// Machines is GET /api/machines: every machine that has run gad against this database, by name.
type Machines struct {
	Machines []PageMachine `json:"machines"`
}

// PageMachine is a machine as the Machines view shows it.
type PageMachine struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Slug       string  `json:"slug"`
	Host       string  `json:"host"`         // the hostname it was first seen with
	ThisServer bool    `json:"this_server"`  // the machine this server runs on
	JoinedAt   *string `json:"joined_at"`    // when it last joined; null if it never did (this server, or before servers)
	LastSeenAt *string `json:"last_seen_at"` // when it last wrote here
	RevokedAt  *string `json:"revoked_at"`   // when its token was stopped; null while it may run commands
	PolledAt   *string `json:"polled_at"`    // when its client daemon last asked for work; null if it never did
	Polling    bool    `json:"polling"`      // the daemon asked within the last minute, so it can run agents
	// Workspaces are its checkouts that gad has seen, the latest used first.
	Workspaces []MachineWorkspace `json:"workspaces"`
	// InProgress are the tasks last started on it that still are in progress.
	InProgress []MachineTask `json:"in_progress"`
}

// MachineWorkspace is a checkout on a machine.
type MachineWorkspace struct {
	Slug       string  `json:"slug"`
	Repo       string  `json:"repo"`
	Directory  string  `json:"directory"`
	Branch     *string `json:"branch"`
	LastUsedAt *string `json:"last_used_at"`
}

// MachineTask is a task in progress on a machine.
type MachineTask struct {
	Plan      string  `json:"plan"` // the plan's slug
	PlanTitle string  `json:"plan_title"`
	Task      string  `json:"task"` // the task's number, such as 2.2
	Title     string  `json:"title"`
	StartedAt string  `json:"started_at"`
	Branch    *string `json:"branch"`
}

// getMachines is GET /api/machines.
func (c Config) getMachines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := Machines{Machines: []PageMachine{}}
	err := c.Store.View(ctx, func(tx *store.Tx) error {
		rows, err := tx.Machines(ctx)
		if err != nil {
			return err
		}
		ws, err := tx.Workspaces(ctx)
		if err != nil {
			return err
		}
		docs := map[string]*plan.Document{}
		stamps := map[string]map[string]store.Stamps{}
		byMachine := map[string]*PageMachine{}
		for _, m := range rows {
			out.Machines = append(out.Machines, PageMachine{
				ID: m.ID, Name: m.Title, Slug: m.Slug, Host: m.Host, ThisServer: c.Machine != nil && m.ID == c.Machine(),
				JoinedAt: m.JoinedAt, LastSeenAt: m.LastSeenAt, RevokedAt: m.RevokedAt,
				Workspaces: []MachineWorkspace{}, InProgress: []MachineTask{}, PolledAt: m.PolledAt,
				Polling: m.RevokedAt == nil && polledSince(m.PolledAt, c.Now().Add(-store.DaemonSilence)),
			})
		}
		for i := range out.Machines {
			byMachine[out.Machines[i].ID] = &out.Machines[i]
		}
		for _, w := range ws {
			if w.MachineID == nil || byMachine[*w.MachineID] == nil {
				continue
			}
			m := byMachine[*w.MachineID]
			m.Workspaces = append(m.Workspaces, MachineWorkspace{w.Slug, w.Repo, w.Directory, w.Branch, w.LastUsedAt})
			for _, ref := range w.InProgress {
				t, ok, err := taskInProgress(ctx, tx, ref, docs, stamps)
				if err != nil {
					return err
				}
				if ok {
					m.InProgress = append(m.InProgress, t)
				}
			}
		}
		for i := range out.Machines {
			m := &out.Machines[i]
			slices.SortStableFunc(m.Workspaces, func(a, b MachineWorkspace) int { return strings.Compare(deref(b.LastUsedAt), deref(a.LastUsedAt)) })
			slices.SortStableFunc(m.InProgress, func(a, b MachineTask) int { return strings.Compare(b.StartedAt, a.StartedAt) })
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, out)
}

// polledSince reports whether a daemon's last poll, if any, is after since.
func polledSince(polled *string, since time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, deref(polled))
	return err == nil && at.After(since)
}

// taskInProgress reads a task in progress named "<plan>:<task>", as Workspace.InProgress names it, with when and on
// what branch it was started. docs and stamps keep the plans read so far.
func taskInProgress(ctx context.Context, tx *store.Tx, ref string, docs map[string]*plan.Document, stamps map[string]map[string]store.Stamps) (MachineTask, bool, error) {
	slug, num, ok := strings.Cut(ref, ":")
	if !ok {
		return MachineTask{}, false, nil
	}
	doc := docs[slug]
	if doc == nil {
		d, err := tx.Load(ctx, slug)
		if err != nil {
			return MachineTask{}, false, nil //nolint:nilerr // deleted since: nothing in progress there
		}
		doc = &d
		docs[slug] = doc
		if stamps[slug], err = tx.TaskStamps(ctx, d.Plan.ID); err != nil {
			return MachineTask{}, false, err
		}
	}
	i := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == num })
	if i < 0 {
		return MachineTask{}, false, nil
	}
	t := MachineTask{Plan: slug, PlanTitle: doc.Plan.Title, Task: num, Title: doc.Tasks[i].Title}
	if w := stamps[slug][doc.Tasks[i].ID].WorkedIn; w != nil {
		t.StartedAt, t.Branch = w.At, w.Branch
	}
	return t, true, nil
}

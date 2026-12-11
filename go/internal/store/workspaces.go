package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// A workspace is where gad was run: one branch, checked out in one directory of one machine
//. The first change made there adds it,
// and nothing deletes it, since the history points at it.

// Place is the checkout a change is made in. The zero Place is outside any git repo.
type Place struct {
	Host      string
	Repo      string // as plans.repo: "github.com/acme/shop"
	Directory string // the checkout's root, home written as ~
	Branch    string // "" on a detached HEAD
	Commit    string // the commit checked out, in full; "" before the first one
}

// place asks for the checkout the change is made in.
func (c Change) place() Place {
	if c.Place == nil {
		return Place{}
	}
	return c.Place()
}

// Workspace is a workspaces row, with what its changes say about it.
type Workspace struct {
	ID         string  `json:"id"`
	Slug       string  `json:"slug"`
	Host       string  `json:"host"`       // the hostname it was first used with
	MachineID  *string `json:"machine_id"` // the machine it's on; nil only in a database no gad with machines has written
	Repo       string  `json:"repo"`
	Directory  string  `json:"directory"`
	Branch     *string `json:"branch"`
	LastUsedAt *string `json:"last_used_at"` // when its newest change was made
	LastCommit *string `json:"last_commit"`  // the commit of that change
	// InProgress are the tasks that were last started there and still are in progress, as "<plan>:<task>".
	InProgress []string `json:"in_progress"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
}

// Workspaces returns every workspace, by slug.
func (t *Tx) Workspaces(ctx context.Context) ([]Workspace, error) {
	rows, err := t.q.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	started, err := t.startedIn(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Workspace, 0, len(rows))
	for _, r := range rows {
		w := Workspace{
			ID: r.ID, Slug: r.Slug, Host: r.Host, MachineID: strPtr(r.MachineID), Repo: r.Repo, Directory: r.Directory, Branch: strPtr(r.Branch),
			LastUsedAt: nonEmpty(r.LastUsedAt), LastCommit: nonEmpty(r.LastCommit), InProgress: []string{},
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		w.InProgress = append(w.InProgress, started[r.ID]...)
		out = append(out, w)
	}
	return out, nil
}

// startedIn lists the tasks in progress in active plans by the ID of the workspace they were started in.
func (t *Tx) startedIn(ctx context.Context) (map[string][]string, error) {
	tasks, err := t.q.ListInProgress(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(tasks, func(a, b db.ListInProgressRow) int {
		return cmp.Or(strings.Compare(a.PlanSlug, b.PlanSlug), plan.CompareSlugs(a.Slug, b.Slug))
	})
	out := map[string][]string{}
	for _, tk := range tasks {
		history, err := t.q.ListTaskStatuses(ctx, db.ListTaskStatusesParams{PlanID: tk.PlanID, RowID: tk.ID})
		if err != nil {
			return nil, err
		}
		// The change that last moved it to in progress; a later edit of its text isn't a start.
		workspace, before := "", ""
		for _, h := range history {
			if h.Status == string(plan.StatusInProgress) && before != h.Status {
				workspace = h.WorkspaceID.String
			}
			before = h.Status
		}
		if workspace != "" {
			out[workspace] = append(out[workspace], tk.PlanSlug+":"+tk.Slug)
		}
	}
	return out, nil
}

// WorkspaceChanges returns every change made in one workspace, in any plan, and their items, oldest first
// (`gad changes list --workspace`).
func (t *Tx) WorkspaceChanges(ctx context.Context, id string) ([]ChangeRow, []ChangeItem, error) {
	cs, err := t.q.ListChangesByWorkspace(ctx, nullStr(&id))
	if err != nil {
		return nil, nil, err
	}
	is, err := t.q.ListChangeItemsByWorkspace(ctx, nullStr(&id))
	if err != nil {
		return nil, nil, err
	}
	changes, err := t.changeRows(ctx, cs)
	if err != nil {
		return nil, nil, err
	}
	return changes, changeItems(is), nil
}

// workspaceID finds the workspace of a place on machine m, and adds it at the first change made there. It's NULL outside
// a git repo. The transaction has the write lock, so two first writes at once can't both add it. A new hostname on one
// machine is the same workspace; one hostname on two machines is two.
func (t *Tx) workspaceID(ctx context.Context, p Place, m *Machine, newID plan.IDGen) (sql.NullString, error) {
	if p.Repo == "" {
		return sql.NullString{}, nil
	}
	machine, err := t.machine(ctx, m)
	if err != nil {
		return sql.NullString{}, err
	}
	return t.placeWorkspace(ctx, p, machine, newID)
}

// placeWorkspace finds the workspace of a place on a machine, or adds it.
func (t *Tx) placeWorkspace(ctx context.Context, p Place, machine machineRef, newID plan.IDGen) (sql.NullString, error) {
	id, err := t.q.FindWorkspace(ctx, db.FindWorkspaceParams{
		Repo: p.Repo, Directory: p.Directory, Branch: p.Branch, MachineID: machine.id, Host: p.Host,
	})
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return sql.NullString{String: id, Valid: err == nil}, err
	}
	name := machine.slug // a workspace made before machines keeps its hostname's slug
	if name == "" {
		name = p.Host
	}
	slug := workspaceSlug(name, p.Directory, p.Branch)
	for base, n := slug, 2; ; n++ {
		taken, err := t.q.WorkspaceSlugTaken(ctx, slug)
		if err != nil {
			return sql.NullString{}, err
		}
		if !taken {
			break
		}
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	id = newID()
	return sql.NullString{String: id, Valid: true}, t.q.InsertWorkspace(ctx, db.InsertWorkspaceParams{
		ID: id, Slug: slug, Host: p.Host, MachineID: machine.id, Repo: p.Repo, Directory: p.Directory, Branch: nullStr(nonEmpty(p.Branch)),
		CreatedAt: t.now, UpdatedAt: t.now,
	})
}

var notSlug = regexp.MustCompile(`[^a-z0-9_-]+`)

// workspaceSlug is a workspace's short name, before a number is added because another one has it.
func workspaceSlug(host, dir, branch string) string {
	if branch == "" {
		branch = "detached"
	}
	parts := []string{host, dir, branch}
	for i, p := range parts {
		p = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(p), "-"), "-")
		if p == "" {
			p = "x" // nothing left, such as the home directory itself ("~")
		}
		parts[i] = p
	}
	return strings.Join(parts, "_")
}

// workedIn says, for each task of a plan that's completed or in progress, where the change that last gave it that status
// was made. A later edit of its text isn't a finish or a start. A task stored with that status, by a plan's import, a copy
// or the baseline, was finished or started where gad didn't see it: it gets no branch or commit, which would be the
// store's and not the work's.
func (t *Tx) workedIn(ctx context.Context, planID string) (map[string]*plan.WorkedIn, error) {
	rows, err := t.q.ListPlanTaskStatuses(ctx, planID)
	if err != nil {
		return nil, err
	}
	last := map[string]string{} // status, by task
	out := map[string]*plan.WorkedIn{}
	for _, r := range rows {
		before, seen := last[r.RowID]
		last[r.RowID] = r.Status
		if r.Status == before && seen {
			continue
		}
		delete(out, r.RowID)
		if r.Status != string(plan.StatusCompleted) && r.Status != string(plan.StatusInProgress) {
			continue
		}
		w := &plan.WorkedIn{At: r.CreatedAt, Session: r.Session, Host: r.Host, Directory: r.Directory}
		if r.MachineID != "" {
			w.Machine = &plan.Machine{ID: r.MachineID, Name: r.MachineTitle}
		}
		if seen {
			w.Branch, w.Commit = strPtr(r.Branch), nonEmpty(r.CommitHash)
		}
		out[r.RowID] = w
	}
	// Where someone recorded the task was worked wins: it's said of the status the task has, which a change of status
	// clears.
	recorded, err := t.q.ListPlanWorkedInRecords(ctx, planID)
	if err != nil {
		return nil, err
	}
	for _, r := range recorded {
		w := &plan.WorkedIn{At: r.WorkedAt, Host: r.Host, Directory: r.Directory, Branch: strPtr(r.Branch), Recorded: true}
		if r.MachineID != "" {
			w.Machine = &plan.Machine{ID: r.MachineID, Name: r.MachineTitle}
		}
		out[r.ID] = w
	}
	return out, nil
}

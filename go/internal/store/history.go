package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// History (the changes tables in migrations/): every Update records one changes row for the command and one
// change_items row per row it created, updated or deleted. Triggers copy each row write into
// change_pending (cascades included); recordChange turns those into the change.

// Change says who is writing and with which command; Update records it on each change.
type Change struct {
	Actor   string // --actor or $GAD_ACTOR; "unknown" when empty
	Command string // "tasks update"

	// Where the command ran; each is NULL when empty. The store's own changes
	// ("baseline", "outside gad") leave them all empty.
	Agent   string // $AI_AGENT
	Host    string // the hostname
	User    string // $USER
	Cwd     string // the working directory, home written as ~
	Session string // --session, $GAD_SESSION or $CLAUDE_CODE_SESSION_ID

	// UserAsked is --user-asked: the user's own words asking for this change, which an agent's change to a plan's
	// Agent Instructions needs (keepInstructions). Not recorded.
	UserAsked string

	// Machine is the computer it's made on (machines.go); nil for none.
	Machine *Machine

	// Place finds the checkout it's made in. An Update asks for it each time, since the branch and commit
	// can change while `gad serve` runs. Nil for none.
	Place func() Place
}

// Version returns a text that differs after any write to the stored plans, by any process. It's cheap
// enough to ask for every second or two.
func (s *Store) Version(ctx context.Context) (string, error) {
	return db.New(s.db).DataVersion(ctx)
}

// startHistory runs before an Update's work. If no change is recorded yet, it records every
// stored row as one "baseline" change, so history covers rows written before history existed.
// Otherwise it records any writes made outside gad since the last change as their own change.
func (t *Tx) startHistory(ctx context.Context, newID plan.IDGen) error {
	found, err := t.q.AnyChange(ctx)
	if err != nil {
		return err
	}
	if found {
		return t.recordChange(ctx, Change{Actor: "unknown", Command: CommandOutside}, newID)
	}
	if err := t.q.ClearPending(ctx); err != nil {
		return err
	}
	for _, stage := range []func(context.Context) error{t.q.StageAllPlans, t.q.StageAllPhases, t.q.StageAllTasks, t.q.StageAllPlanSections, t.q.StageAllWorkLog, t.q.StageAllBlockers, t.q.StageAllBlockerWaits, t.q.StageAllComments, t.q.StageAllLinks, t.q.StageAllArtifacts, t.q.StageAllArtifactTasks} {
		if err := stage(ctx); err != nil {
			return err
		}
	}
	return t.recordChange(ctx, Change{Actor: "gad", Command: CommandBaseline}, newID)
}

// pending is one staged row write.
type pending struct {
	entity, planID, rowID, op, row string
}

// recordChange turns the writes staged since startHistory (or the last recordChange) into one
// change, then clears them. Several writes to one row become one item: its last state, with op
// create if the change inserted it, delete if it removed it, else update. A row inserted and
// deleted in the same change leaves no item. A change with no items isn't recorded.
func (t *Tx) recordChange(ctx context.Context, c Change, newID plan.IDGen) error {
	staged, err := t.q.ListPending(ctx)
	if err != nil {
		return err
	}
	var order []string
	items := map[string]*pending{}
	for _, r := range staged {
		p := pending{entity: r.Entity, planID: r.PlanID, rowID: r.RowID, op: r.Op, row: r.Row}
		key := p.entity + "/" + p.rowID
		prev, ok := items[key]
		switch {
		case !ok:
			order = append(order, key)
			items[key] = &p
		case prev == nil: // inserted and deleted already: this is as if it were the first
			items[key] = &p
		case prev.op == "create" && p.op == "delete":
			items[key] = nil
		case prev.op == "create" || prev.op == "delete" && p.op == "create":
			// Still a create (or a delete then re-insert: the row is back, changed).
			op := "create"
			if prev.op == "delete" {
				op = "update"
			}
			p.op = op
			items[key] = &p
		default:
			items[key] = &p
		}
	}
	if err := t.q.ClearPending(ctx); err != nil {
		return err
	}
	var keep []*pending
	for _, k := range order {
		if items[k] != nil {
			keep = append(keep, items[k])
		}
	}
	if len(keep) == 0 {
		return nil
	}
	for _, p := range keep {
		if !slices.Contains(t.planIDs, p.planID) {
			t.planIDs = append(t.planIDs, p.planID)
		}
	}
	actor := c.Actor
	if actor == "" {
		actor = "unknown"
	}
	place := t.place
	if c.Place == nil {
		place = Place{} // the store's own, or written outside gad
	}
	machine, err := t.machine(ctx, c.Machine)
	if err != nil {
		return err
	}
	workspace, err := t.workspaceID(ctx, place, c.Machine, newID)
	if err != nil {
		return err
	}
	changeID := t.changeID
	if changeID == "" {
		changeID = newID()
	}
	if err := t.q.InsertChange(ctx, db.InsertChangeParams{
		ID: changeID, Actor: actor, Command: c.Command,
		Agent: nullStr(nonEmpty(c.Agent)), Host: nullStr(nonEmpty(c.Host)), User: nullStr(nonEmpty(c.User)),
		Cwd: nullStr(nonEmpty(c.Cwd)), Session: nullStr(nonEmpty(c.Session)), CreatedAt: t.now,
		WorkspaceID: workspace, CommitHash: nullStr(nonEmpty(place.Commit)), RequestID: nullID(t.request),
		MachineID: machine.id,
	}); err != nil {
		return err
	}
	for _, p := range keep {
		if err := t.q.InsertChangeItem(ctx, db.InsertChangeItemParams{
			ID: newID(), ChangeID: changeID, PlanID: p.planID, Entity: p.entity,
			RowID: p.rowID, Op: p.op, Row: p.row, CreatedAt: t.now,
		}); err != nil {
			return err
		}
	}
	for _, id := range t.undoes {
		if err := t.q.SetUndoneBy(ctx, db.SetUndoneByParams{UndoneBy: nullID(changeID), ID: id}); err != nil {
			return err
		}
	}
	return nil
}

// ChangeItem is a change_items row, with its row decoded.
type ChangeItem struct {
	ID        string          `json:"id"`
	ChangeID  string          `json:"change_id"`
	PlanID    string          `json:"plan_id"`
	Entity    string          `json:"entity"`
	RowID     string          `json:"row_id"`
	Op        string          `json:"op"`
	Row       json.RawMessage `json:"row"`
	CreatedAt string          `json:"created_at"`
}

// ChangeRow is a changes row.
type ChangeRow struct {
	ID      string `json:"id"`
	Actor   string `json:"actor"`
	Command string `json:"command"`
	// Where the change was made, left out when NULL: changes recorded before these columns existed,
	// and the store's own ("baseline", "outside gad").
	Agent     *string `json:"agent,omitempty"`
	Host      *string `json:"host,omitempty"`
	User      *string `json:"user,omitempty"`
	Cwd       *string `json:"cwd,omitempty"`
	Session   *string `json:"session,omitempty"`
	CreatedAt string  `json:"created_at"`
	// The checkout it was made in, also left out when NULL: outside a git repo, or in history from before workspaces.
	WorkspaceID  *string `json:"workspace_id,omitempty"`
	WorkspaceRef *string `json:"workspace_ref,omitempty"` // the workspace's slug
	CommitHash   *string `json:"commit_hash,omitempty"`
	// The machine it was made on, left out when NULL: the store's own, and those before machines with no host.
	MachineID  *string `json:"machine_id,omitempty"`
	MachineRef *string `json:"machine_ref,omitempty"` // the machine's slug now
	// The change that undid this one, left out when none did. If that one is undone too, this one is in effect again.
	UndoneBy *string `json:"undone_by,omitempty"`
	// The request it was made for, left out when none: an undo, or what gad changed for a request.
	RequestID *string `json:"request_id,omitempty"`
}

// changeRow converts a changes row. slugs has the workspaces' slugs, by ID, and machineSlugs the machines'.
func changeRow(c db.Change, slugs, machineSlugs map[string]string) ChangeRow {
	r := ChangeRow{
		ID: c.ID, Actor: c.Actor, Command: c.Command,
		Agent: strPtr(c.Agent), Host: strPtr(c.Host), User: strPtr(c.User), Cwd: strPtr(c.Cwd), Session: strPtr(c.Session),
		CreatedAt: c.CreatedAt, WorkspaceID: strPtr(c.WorkspaceID), CommitHash: strPtr(c.CommitHash),
		UndoneBy: strPtr(c.UndoneBy), RequestID: strPtr(c.RequestID), MachineID: strPtr(c.MachineID),
	}
	if s, ok := machineSlugs[c.MachineID.String]; ok {
		r.MachineRef = &s
	}
	if s, ok := slugs[c.WorkspaceID.String]; ok {
		r.WorkspaceRef = &s
	}
	return r
}

// changeRows converts changes rows, with the slug of each one's workspace.
func (t *Tx) changeRows(ctx context.Context, cs []db.Change) ([]ChangeRow, error) {
	all, err := t.q.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	machines, err := t.q.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	slugs := make(map[string]string, len(all))
	for _, w := range all {
		slugs[w.ID] = w.Slug
	}
	machineSlugs := make(map[string]string, len(machines))
	for _, m := range machines {
		machineSlugs[m.ID] = m.Slug
	}
	out := make([]ChangeRow, 0, len(cs))
	for _, c := range cs {
		out = append(out, changeRow(c, slugs, machineSlugs))
	}
	return out, nil
}

// changeItems converts change_items rows.
func changeItems(is []db.ChangeItem) []ChangeItem {
	items := make([]ChangeItem, 0, len(is))
	for _, i := range is {
		items = append(items, ChangeItem{
			ID: i.ID, ChangeID: i.ChangeID, PlanID: i.PlanID, Entity: i.Entity, RowID: i.RowID,
			Op: i.Op, Row: json.RawMessage(i.Row), CreatedAt: i.CreatedAt,
		})
	}
	return items
}

// SessionChanges returns every change one session made, in any plan, and their items, oldest
// first (`gad changes list --session`).
func (t *Tx) SessionChanges(ctx context.Context, session string) ([]ChangeRow, []ChangeItem, error) {
	cs, err := t.q.ListChangesBySession(ctx, sql.NullString{String: session, Valid: true})
	if err != nil {
		return nil, nil, err
	}
	is, err := t.q.ListChangeItemsBySession(ctx, sql.NullString{String: session, Valid: true})
	if err != nil {
		return nil, nil, err
	}
	changes, err := t.changeRows(ctx, cs)
	if err != nil {
		return nil, nil, err
	}
	return changes, changeItems(is), nil
}

// Changes returns the changes that touched a plan and their items for that plan, oldest first.
// It works for a deleted plan too: history outlives it.
func (t *Tx) Changes(ctx context.Context, planID string) ([]ChangeRow, []ChangeItem, error) {
	cs, err := t.q.ListChangesByPlan(ctx, planID)
	if err != nil {
		return nil, nil, err
	}
	is, err := t.q.ListChangeItemsByPlan(ctx, planID)
	if err != nil {
		return nil, nil, err
	}
	changes, err := t.changeRows(ctx, cs)
	if err != nil {
		return nil, nil, err
	}
	return changes, changeItems(is), nil
}

// PlanAsOf rebuilds a plan as it was right after the given change, from its change items. It's
// ErrNotFound if the change isn't recorded, or the plan didn't exist then.
func (t *Tx) PlanAsOf(ctx context.Context, planID, changeID string) (plan.Document, error) {
	if _, err := t.q.GetChange(ctx, changeID); errors.Is(err, sql.ErrNoRows) {
		return plan.Document{}, notFound{"change", changeID}
	} else if err != nil {
		return plan.Document{}, err
	}
	items, err := t.q.ListChangeItemsUpTo(ctx, db.ListChangeItemsUpToParams{PlanID: planID, ChangeID: changeID})
	if err != nil {
		return plan.Document{}, err
	}
	// The last item for each row is its state then; a delete means it was gone.
	var order []string
	last := map[string]db.ChangeItem{}
	for _, it := range items {
		k := it.Entity + "/" + it.RowID
		if _, ok := last[k]; !ok {
			order = append(order, k)
		}
		last[k] = it
	}
	var (
		p         *db.Plan
		phases    []db.Phase
		tasks     []db.Task
		notes     []noteRow
		blockers  []db.Blocker
		waits     []db.BlockerWait
		links     []db.Link
		artifacts []db.Artifact
		ties      []db.ArtifactTask
	)
	for _, k := range order {
		it := last[k]
		if it.Op == "delete" {
			continue
		}
		var m map[string]any // text columns are strings; links.orphan is a number
		if err := json.Unmarshal([]byte(it.Row), &m); err != nil {
			return plan.Document{}, fmt.Errorf("change item %s: %w", it.ID, err)
		}
		s := func(c string) string { v, _ := m[c].(string); return v }
		ns := func(c string) sql.NullString {
			v, ok := m[c].(string)
			return sql.NullString{String: v, Valid: ok}
		}
		n := func(c string) int64 { v, _ := m[c].(float64); return int64(v) }
		switch it.Entity {
		case "plans":
			// Rows recorded before plans had a status have none; plans were all active then.
			p = &db.Plan{
				ID: s("id"), Slug: s("slug"), Title: s("title"), Objective: ns("objective"), CreatedAt: ns("created_at"),
				Status: cmp.Or(s("status"), string(plan.PlanActive)), Tags: ns("tags"),
				Priority: cmp.Or(s("priority"), string(plan.PriorityMedium)), UpdatedAt: s("updated_at"),
			}
		case "phases":
			phases = append(phases, db.Phase{ID: s("id"), PlanID: s("plan_id"), Slug: s("slug"), Title: s("title"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at")})
		case "tasks":
			tasks = append(tasks, db.Task{
				ID: s("id"), PlanID: s("plan_id"), PhaseID: ns("phase_id"), Slug: s("slug"), Title: s("title"),
				Kind: s("kind"), Status: s("status"), Priority: s("priority"), Comments: ns("comments"),
				Design: ns("design"), RelevantFiles: ns("relevant_files"), Unknowns: ns("unknowns"),
				Verification: ns("verification"), Rank: ns("rank"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "notes": // before the release that gave the sections columns; the upgrade recorded each one's delete
			notes = append(notes, noteRow{
				ID: s("id"), PlanID: s("plan_id"), TaskID: ns("task_id"), Slug: s("slug"), Title: s("title"),
				Kind: s("kind"), Body: s("body"), Rank: s("rank"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "plan_sections":
			text := ns("body")
			switch s("field") {
			case string(plan.NoteBackground):
				notes = append(notes, sectionRows(s("plan_id"), text, sql.NullString{})...)
			case string(plan.NoteInstructions):
				notes = append(notes, sectionRows(s("plan_id"), sql.NullString{}, text)...)
			}
		case "work_log":
			notes = append(notes, logRow(db.WorkLog{
				ID: s("id"), PlanID: s("plan_id"), TaskID: ns("task_id"), Slug: s("slug"), Title: s("title"),
				Body: s("body"), Rank: s("rank"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			}))
		case "blockers":
			blockers = append(blockers, db.Blocker{
				ID: s("id"), PlanID: ns("plan_id"), RequestID: ns("request_id"), WatchedTaskID: ns("watched_task_id"),
				Slug: s("slug"), Title: s("title"), Kind: s("kind"), Body: ns("body"), RelevantFiles: ns("relevant_files"), Outcome: ns("outcome"),
				ResolvedAt: ns("resolved_at"), Priority: cmp.Or(s("priority"), string(plan.PriorityMedium)), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "blocker_waits":
			waits = append(waits, db.BlockerWait{
				ID: s("id"), PlanID: s("plan_id"), TaskID: ns("task_id"), WaitingBlockerID: ns("waiting_blocker_id"),
				BlockerID: s("blocker_id"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "links":
			links = append(links, db.Link{
				ID: s("id"), PlanID: s("plan_id"), FromTaskID: ns("from_task_id"), ToPlanID: ns("to_plan_id"),
				ToTaskID: ns("to_task_id"), Slug: s("slug"), Title: s("title"), Kind: s("kind"), Orphan: n("orphan"),
				ToRef: ns("to_ref"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "artifacts":
			artifacts = append(artifacts, db.Artifact{
				ID: s("id"), PlanID: ns("plan_id"), Text: ns("text"), Slug: s("slug"), Title: s("title"), Kind: s("kind"),
				Target: s("target"), CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		case "artifact_tasks":
			ties = append(ties, db.ArtifactTask{
				ID: s("id"), PlanID: s("plan_id"), ArtifactID: s("artifact_id"), TaskID: s("task_id"),
				CreatedAt: s("created_at"), UpdatedAt: s("updated_at"),
			})
		}
	}
	if p == nil {
		return plan.Document{}, notFound{"plan", planID}
	}
	d := buildDoc(*p, phases, tasks, notes, blockers, waits, links, artifacts, ties)
	if err := fillRefs(ctx, t.q, &d); err != nil {
		return d, err
	}
	docSlugs(&d)
	return d, nil
}

// PlanVersion returns a plan's updated_at, which a markdown file carries as the version it was
// written from.
func (t *Tx) PlanVersion(ctx context.Context, planID string) (string, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", notFound{"plan", planID}
	}
	return p.UpdatedAt, err
}

// PlanAtVersion returns a plan as it was when its updated_at was version, or ErrNotFound if this
// database never had that version (a file from another database, say).
//
// It looks for the change made at that time, since history doesn't record a plans row when only its
// updated_at moves. Targets in other plans are named as they were then too, so they match the file's.
func (t *Tx) PlanAtVersion(ctx context.Context, planID, version string) (plan.Document, error) {
	changes, err := t.q.ListChangesByPlan(ctx, planID)
	if err != nil {
		return plan.Document{}, err
	}
	changeID := ""
	for _, c := range changes {
		if c.CreatedAt == version {
			changeID = c.ID // the last one: writes made outside gad are recorded just before, at the same time
		}
	}
	if changeID == "" {
		// The version now, if nothing has changed the plan since before history was kept.
		if now, err := t.PlanVersion(ctx, planID); err != nil || now != version {
			return plan.Document{}, cmp.Or(err, error(notFound{"plan version", version}))
		}
		return t.LoadByID(ctx, planID)
	}
	d, err := t.PlanAsOf(ctx, planID, changeID)
	if err != nil {
		return plan.Document{}, err
	}
	if err := t.refsAsOf(ctx, &d, changeID); err != nil {
		return d, err
	}
	docSlugs(&d) // from the names then
	return d, nil
}

// refsAsOf renames d's targets in other plans to what they were called right after a change, and gives a blocker on
// a task there the task's status then. A target with no history then keeps the name and status it has.
func (t *Tx) refsAsOf(ctx context.Context, d *plan.Document, changeID string) error {
	plans := map[string]plan.Document{}
	at := func(planID string) (plan.Document, error) {
		if p, ok := plans[planID]; ok {
			return p, nil
		}
		p, err := t.PlanAsOf(ctx, planID, changeID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return p, err
		}
		plans[planID] = p
		return p, nil
	}
	taskRef := func(taskID string, ref **string, status **plan.Status) error {
		planID, err := t.TaskPlanID(ctx, taskID)
		if errors.Is(err, ErrNotFound) || planID == d.Plan.ID {
			return nil
		}
		if err != nil {
			return err
		}
		p, err := at(planID)
		if err != nil {
			return err
		}
		for _, tk := range p.Tasks {
			if tk.ID == taskID {
				s, st := plan.TaskRef(p.Plan.Slug, tk.Slug), tk.Status
				*ref = &s
				if status != nil {
					*status = &st
				}
			}
		}
		return nil
	}
	for i := range d.Blockers {
		if b := &d.Blockers[i]; b.BlockingTaskID != "" {
			if err := taskRef(string(b.BlockingTaskID), &b.BlockingTaskRef, &b.BlockingTaskStatus); err != nil {
				return err
			}
		}
	}
	for i := range d.Links {
		l := &d.Links[i]
		switch {
		case l.Orphan || l.ToPlanID == "" || string(l.ToPlanID) == d.Plan.ID:
		case l.ToTaskID != "":
			if err := taskRef(string(l.ToTaskID), &l.ToRef, nil); err != nil {
				return err
			}
		default:
			p, err := at(string(l.ToPlanID))
			if err != nil {
				return err
			}
			if p.Plan.Slug != "" {
				l.ToRef = &p.Plan.Slug
			}
		}
	}
	return nil
}

// nonEmpty is s, or nil when it's empty: an empty provenance field is stored as NULL.
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

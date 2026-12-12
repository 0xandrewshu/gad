package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// The activity list: the history as
// entries, newest first. An entry is what one session did to one plan within a short time.

const (
	entryGap  = time.Minute // a session's changes to a plan, each within this of the next, are one entry
	answerGap = time.Hour   // the same for the user's answer to one question, saved again and again
)

// ActivityGroup is an entry before its rows are read: the changes it's made of, newest first.
type ActivityGroup struct {
	PlanID  string
	Changes []ChangeRow
	// Undone counts the changes that were undone and still are.
	Undone int
}

// ActivityPlan names the plan of an entry. A deleted one is named as it last was.
type ActivityPlan struct {
	ID      string
	Slug    string
	Title   string
	Repo    string
	Tags    []string // its tags now, or when it was deleted
	Deleted bool
}

// ActivityRow is what an entry did to one row, all its changes together. Before is nil for a row it added, and
// After for one it deleted.
type ActivityRow struct {
	Entity, ID    string
	Before, After map[string]any
}

// ActivityFilter picks the changes to list. An empty field leaves nothing out.
type ActivityFilter struct {
	Plan string // a slug
	Repo string
	User *bool // only the user's changes, or only the others
	// Only the plans with any of Tags, when there are some, and none of NotTags, as gad
	// plans list --tag and --not-tag pick them.
	Tags, NotTags []string
}

// tagged is whether the filter's tags let a plan through.
func (f ActivityFilter) tagged(p ActivityPlan) bool {
	hasAny := func(of []string) bool {
		return slices.ContainsFunc(p.Tags, func(t string) bool { return slices.Contains(of, t) })
	}
	return (len(f.Tags) == 0 || hasAny(f.Tags)) && !hasAny(f.NotTags)
}

// Activity reads the activity list in one transaction.
type Activity struct {
	t     *Tx
	plans map[string]ActivityPlan
	tasks map[string]map[string]plan.Task // a plan's tasks by ID, with only what names them
	rows  map[string]ChangeRow
}

// Activity starts reading the activity list.
func (t *Tx) Activity(ctx context.Context) (*Activity, error) {
	a := &Activity{t: t, plans: map[string]ActivityPlan{}, tasks: map[string]map[string]plan.Task{}, rows: map[string]ChangeRow{}}
	ps, err := t.q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		a.plans[p.ID] = ActivityPlan{ID: p.ID, Slug: p.Slug, Title: p.Title, Repo: p.Repo.String, Tags: planTags(p.Tags)}
	}
	return a, nil
}

// Groups returns every entry that f picks, newest first. It reads no rows of plans.
func (a *Activity) Groups(ctx context.Context, f ActivityFilter) ([]ActivityGroup, error) {
	cs, err := a.t.q.ListChangesNewest(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.t.changeRows(ctx, cs)
	if err != nil {
		return nil, err
	}
	pairs, err := a.t.q.ListChangePlans(ctx)
	if err != nil {
		return nil, err
	}
	planIDs := map[string][]string{}
	for _, p := range pairs {
		planIDs[p.ChangeID] = append(planIDs[p.ChangeID], p.PlanID)
	}
	for _, r := range rows {
		a.rows[r.ID] = r
	}
	var out []*ActivityGroup
	open := map[string]*ActivityGroup{} // the latest entry of each session in each plan
	for _, r := range rows {
		user := r.ByUser()
		if f.User != nil && *f.User != user {
			continue
		}
		at, err := time.Parse(time.RFC3339, r.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("change %s: %w", r.ID, err)
		}
		for _, id := range planIDs[r.ID] {
			p, err := a.Plan(ctx, id)
			if err != nil {
				return nil, err
			}
			if f.Plan != "" && p.Slug != f.Plan || f.Repo != "" && p.Repo != f.Repo || !f.tagged(p) {
				continue
			}
			key := r.Actor + "\x00" + id
			if r.Session != nil {
				key += "\x00" + *r.Session
			}
			if r.MachineID != nil { // GAD_SESSION=human on two machines is two people's edits, or two desks'
				key += "\x00" + *r.MachineID
			}
			g := open[key]
			join := g != nil && r.Session != nil && r.Command != CommandUndo && g.Changes[0].Command != CommandUndo
			if join {
				last := g.Changes[len(g.Changes)-1]
				lastAt, err := time.Parse(time.RFC3339, last.CreatedAt)
				if err != nil {
					return nil, fmt.Errorf("change %s: %w", last.ID, err)
				}
				gap := lastAt.Sub(at)
				join = gap <= entryGap
				if !join && user && gap <= answerGap {
					if join, err = a.sameAnswer(ctx, id, last, r); err != nil {
						return nil, err
					}
				}
			}
			if !join {
				g = &ActivityGroup{PlanID: id}
				open[key] = g
				out = append(out, g)
			}
			g.Changes = append(g.Changes, r)
			if a.undone(r) {
				g.Undone++
			}
		}
	}
	groups := make([]ActivityGroup, 0, len(out))
	for _, g := range out {
		groups = append(groups, *g)
	}
	return groups, nil
}

// ByUser reports whether the user made the change: on the page, or with GAD_SESSION=human.
func (r ChangeRow) ByUser() bool {
	return r.Actor == "user" || r.Session != nil && *r.Session == "human"
}

// Commands that a change can have which aren't just an edit.
const (
	CommandBaseline = "baseline"     // the first change of all: every row that was stored before history was kept
	CommandUndo     = "changes undo" // it undid others
	CommandOutside  = "outside gad"  // writes that something made to the database without gad, found at the next command
)

// undone reports whether a change was undone, and that undo wasn't.
func (a *Activity) undone(r ChangeRow) bool {
	out := false
	for r.UndoneBy != nil {
		out = !out
		next, ok := a.rows[*r.UndoneBy]
		if !ok {
			break
		}
		r = next
	}
	return out
}

// sameAnswer reports whether two of the user's changes both only wrote one and the same question.
func (a *Activity) sameAnswer(ctx context.Context, planID string, x, y ChangeRow) (bool, error) {
	var ids [2]string
	for i, r := range []ChangeRow{x, y} {
		items, err := a.t.q.ListPlanChangeItems(ctx, db.ListPlanChangeItemsParams{PlanID: planID, ChangeID: r.ID})
		if err != nil {
			return false, err
		}
		for _, it := range items {
			row, err := decodeRow(it)
			if err != nil {
				return false, err
			}
			id := ""
			switch it.Entity {
			case "blockers":
				if row["kind"] != string(plan.BlockerQuestion) {
					continue
				}
				id = it.RowID
			case "comments":
				id, _ = row["blocker_id"].(string)
			default:
				continue // a task that the answer freed
			}
			if ids[i] != "" && ids[i] != id {
				return false, nil
			}
			ids[i] = id
		}
	}
	return ids[0] != "" && ids[0] == ids[1], nil
}

func decodeRow(it db.ChangeItem) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(it.Row), &m); err != nil {
		return nil, fmt.Errorf("change item %s: %w", it.ID, err)
	}
	return m, nil
}

// Plan names a plan, also one that was deleted.
func (a *Activity) Plan(ctx context.Context, id string) (ActivityPlan, error) {
	if p, ok := a.plans[id]; ok {
		return p, nil
	}
	p := ActivityPlan{ID: id, Deleted: true}
	row, err := a.before(ctx, id, id, lastID)
	if err != nil {
		return p, err
	}
	p.Slug, _ = row["slug"].(string)
	p.Title, _ = row["title"].(string)
	p.Repo, _ = row["repo"].(string)
	if tags, ok := row["tags"].(string); ok {
		p.Tags = planTags(sql.NullString{String: tags, Valid: true})
	}
	a.plans[id] = p
	return p, nil
}

// lastID sorts after every change's ID.
const lastID = "~"

// before returns a row as it was before a change, or as it was when it was deleted. It's nil when the history
// has nothing earlier of it.
func (a *Activity) before(ctx context.Context, planID, rowID, changeID string) (map[string]any, error) {
	it, err := a.t.q.GetRowBefore(ctx, db.GetRowBeforeParams{PlanID: planID, RowID: rowID, ChangeID: changeID})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeRow(it)
}

// Rows reads what an entry did, in the order it first wrote each row. A row that ends as it started is left out.
func (a *Activity) Rows(ctx context.Context, g ActivityGroup) ([]ActivityRow, error) {
	var out []*ActivityRow
	seen := map[string]*ActivityRow{}
	for _, c := range slices.Backward(g.Changes) {
		items, err := a.t.q.ListPlanChangeItems(ctx, db.ListPlanChangeItemsParams{PlanID: g.PlanID, ChangeID: c.ID})
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			row, err := decodeRow(it)
			if err != nil {
				return nil, err
			}
			r := seen[it.Entity+it.RowID]
			if r == nil {
				r = &ActivityRow{Entity: it.Entity, ID: it.RowID}
				if it.Op != "create" {
					if r.Before, err = a.before(ctx, g.PlanID, it.RowID, c.ID); err != nil {
						return nil, err
					}
					if r.Before == nil {
						r.Before = row // nothing earlier is known, so nothing shows as changed
					}
				}
				seen[it.Entity+it.RowID] = r
				out = append(out, r)
			}
			r.After = row
			if it.Op == "delete" {
				r.After = nil
			}
		}
	}
	rows := make([]ActivityRow, 0, len(out))
	for _, r := range out {
		if r.Before != nil || r.After != nil {
			rows = append(rows, *r)
		}
	}
	return rows, nil
}

// Task names a task of a plan, or any of its other rows, also one that was deleted: its ID, number, title and kind.
func (a *Activity) Task(ctx context.Context, planID, id string) (plan.Task, error) {
	tasks, ok := a.tasks[planID]
	if !ok {
		tasks = map[string]plan.Task{}
		rows, err := a.t.q.ListTasksByPlan(ctx, planID)
		if err != nil {
			return plan.Task{}, err
		}
		for _, r := range rows {
			tasks[r.ID] = plan.Task{ID: r.ID, Slug: r.Slug, Title: r.Title, Kind: plan.TaskKind(r.Kind)}
		}
		a.tasks[planID] = tasks
	}
	if t, ok := tasks[id]; ok {
		return t, nil
	}
	row, err := a.before(ctx, planID, id, lastID)
	if err != nil {
		return plan.Task{}, err
	}
	if w, _ := row["watched_task_id"].(string); w != "" && w != id { // a blocker that waits on a task: the task
		t, err := a.Task(ctx, planID, w)
		tasks[id] = t
		return t, err
	}
	t := plan.Task{ID: id}
	t.Slug, _ = row["slug"].(string)
	t.Title, _ = row["title"].(string)
	kind, _ := row["kind"].(string)
	t.Kind = plan.TaskKind(kind)
	tasks[id] = t
	return t, nil
}

// Undid returns the changes that an undo took back, newest first, as entries of one plan.
func (a *Activity) Undid(planID, changeID string) ActivityGroup {
	g := ActivityGroup{PlanID: planID}
	for _, r := range a.rows {
		if r.UndoneBy != nil && *r.UndoneBy == changeID {
			g.Changes = append(g.Changes, r)
		}
	}
	slices.SortFunc(g.Changes, func(x, y ChangeRow) int { return cmp.Compare(y.ID, x.ID) })
	return g
}

// Names finds tasks of one plan, for activity.Describe.
func (a *Activity) Names(ctx context.Context, planID string) func(id string) (plan.Task, error) {
	return func(id string) (plan.Task, error) { return a.Task(ctx, planID, id) }
}

// WorkspacePlaces returns where each workspace is, by its ID. They have no commit: a change has its own.
func (t *Tx) WorkspacePlaces(ctx context.Context) (map[string]Place, error) {
	rows, err := t.q.ListWorkspaces(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Place, len(rows))
	for _, r := range rows {
		out[r.ID] = Place{Host: r.Host, Repo: r.Repo, Directory: r.Directory, Branch: r.Branch.String}
	}
	return out, nil
}

// Wrote returns the entries that wrote any of these kinds of rows: the history's entities, and "questions" for
// decisions. Reading every entry's rows to find the few of one kind is slow.
func (a *Activity) Wrote(ctx context.Context, groups []ActivityGroup, kinds ...string) ([]ActivityGroup, error) {
	rows, err := a.t.q.ListChangeEntities(ctx)
	if err != nil {
		return nil, err
	}
	wrote := map[[2]string]bool{}
	for _, r := range rows {
		if slices.Contains(kinds, r.Wrote) {
			wrote[[2]string{r.PlanID, r.ChangeID}] = true
		}
	}
	var out []ActivityGroup
	for _, g := range groups {
		if slices.ContainsFunc(g.Changes, func(c ChangeRow) bool { return wrote[[2]string{g.PlanID, c.ID}] }) {
			out = append(out, g)
		}
	}
	return out, nil
}

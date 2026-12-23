package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Undo takes back what some changes did, and leaves later work alone. It works on the rows in the history:
// each column that a change set goes back, if it still has the change's value. The research behind it is

// UndoResolve says what an undo does about later work that's in the way.
type UndoResolve string

const (
	UndoStop  UndoResolve = ""      // save nothing, and return the conflicts as an UndoError
	UndoLater UndoResolve = "later" // keep the later work, and undo everything else
	UndoOld   UndoResolve = "old"   // put the old text back over later edits; later rows still stop it
)

// UndoConflict is later work that's in the way of an undo.
type UndoConflict struct {
	Entity string `json:"entity"`
	RowID  string `json:"row_id"`
	Ref    string `json:"ref"`             // the row as people name it: "plan-b:1.2"
	Field  string `json:"field,omitempty"` // the column that was edited since; "" when it's about the whole row
	Why    string `json:"why"`
	Old    any    `json:"old,omitempty"` // what the undo would put back
	Now    any    `json:"now,omitempty"`
}

func (c UndoConflict) String() string {
	s := c.Ref
	if c.Field != "" {
		s += " " + c.Field
	}
	return s + ": " + c.Why
}

// UndoError is an undo that later work is in the way of. Nothing is saved.
type UndoError struct{ Conflicts []UndoConflict }

func (e *UndoError) Error() string {
	return fmt.Sprintf("later work is in the way, in %d places", len(e.Conflicts))
}

// UndoRow is a row that an undo put back, removed or returned.
type UndoRow struct {
	Entity string   `json:"entity"`
	RowID  string   `json:"row_id"`
	PlanID string   `json:"plan_id"`
	Ref    string   `json:"ref"`
	Op     string   `json:"op"`               // update, delete (the change had added it) or create (it had deleted it)
	Fields []string `json:"fields,omitempty"` // op update: the columns that went back
	Was    string   `json:"was,omitempty"`    // a task's old number, when another one has it now
}

// UndoStarted is a task that was started or finished after the changes that were undone. Its code may rest
// on them: an undo doesn't touch code.
type UndoStarted struct {
	Ref        string  `json:"ref"`
	Title      string  `json:"title"`
	Status     string  `json:"status"`
	ChangeID   string  `json:"change_id"`
	CommitHash *string `json:"commit_hash,omitempty"`
}

// UndoResult is what an undo did.
type UndoResult struct {
	ChangeID string         `json:"change_id"` // the undo itself, which can be undone too
	Undone   []string       `json:"undone"`    // the changes it undid, newest first
	Rows     []UndoRow      `json:"rows"`
	Kept     []UndoConflict `json:"kept"` // the later work that was in the way, and that resolve settled
	Started  []UndoStarted  `json:"started"`
	Request  string         `json:"request,omitempty"` // the number of the request it's saved as; see UndoRequest
}

type undoRow = map[string]any

// undoItem is a change item with its row decoded.
type undoItem struct {
	id, change, key, op string
	row                 undoRow
}

// undoTables are the tables with history, each after those it points at.
var undoTables = []string{"plans", "plan_sections", "phases", "tasks", "work_log", "blockers", "blocker_waits", "links", "artifacts", "artifact_tasks", "comments"}

// undoRefs are the columns that point at another row, by table. (Every table's plan_id is added below.)
var undoRefs = map[string]map[string]string{
	"plans":          {},
	"phases":         {},
	"tasks":          {"phase_id": "phases"},
	"plan_sections":  {},
	"work_log":       {"task_id": "tasks"},
	"blockers":       {"watched_task_id": "tasks"},
	"blocker_waits":  {"task_id": "tasks", "waiting_blocker_id": "blockers", "blocker_id": "blockers"},
	"links":          {"from_task_id": "tasks", "to_plan_id": "plans", "to_task_id": "tasks"},
	"artifacts":      {},
	"artifact_tasks": {"artifact_id": "artifacts", "task_id": "tasks"},
	"comments":       {"blocker_id": "blockers", "parent_id": "comments"},
}

func init() {
	for t, refs := range undoRefs {
		if t != "plans" {
			refs["plan_id"] = "plans"
		}
	}
}

// restorers write a row as JSON to each table, adding or replacing it.
func restorers(q *db.Queries) map[string]func(context.Context, string) error {
	return map[string]func(context.Context, string) error{
		"plans": q.RestorePlan, "phases": q.RestorePhase, "tasks": q.RestoreTask, "work_log": q.RestoreWorkLog, "blockers": q.RestoreBlocker,
		"plan_sections": q.RestorePlanSection,
		"blocker_waits": q.RestoreBlockerWait, "links": q.RestoreLink, "artifacts": q.RestoreArtifact, "artifact_tasks": q.RestoreArtifactTask, "comments": q.RestoreComment,
	}
}

func deleters(q *db.Queries) map[string]func(context.Context, string) error {
	return map[string]func(context.Context, string) error{
		"plans":  func(ctx context.Context, id string) error { _, err := q.DeletePlan(ctx, id); return err },
		"phases": q.DeletePhase, "tasks": q.DeleteTask, "work_log": q.DeleteWorkLog, "blockers": q.DeleteBlocker,
		"plan_sections": q.ClearPlanSection,
		"blocker_waits": q.DeleteBlockerWait, "links": q.DeleteLink, "artifacts": q.DeleteArtifact, "artifact_tasks": q.DeleteArtifactTask, "comments": q.DeleteComment,
	}
}

// undo is one undo being worked out. Rows are keyed "<table>/<id>".
type undo struct {
	t       *Tx
	resolve UndoResolve
	hist    map[string][]undoItem // each row's items, oldest first, for every row of the plans involved
	orig    map[string]undoRow    // the rows as stored
	cur     map[string]undoRow    // the rows as they will be
	slugs   map[string]string     // plan ID -> slug
	was     map[string]string     // a returning task -> its old number, when that's taken
	hosts   map[string]any        // hostname -> its machine's ID, or nil (hostMachine)

	conflicts []UndoConflict
	hard      bool // one of them can't be settled by the resolve that was given
}

// Undo undoes the changes with the given IDs, in one go and newest first whatever their order. A conflict
// with later work that resolve doesn't settle is an *UndoError, and the caller's transaction must roll back.
func (t *Tx) Undo(ctx context.Context, ids []string, resolve UndoResolve) (UndoResult, error) {
	res := UndoResult{Rows: []UndoRow{}, Kept: []UndoConflict{}, Started: []UndoStarted{}}
	// The history has to be up to date, also in a DryRun, which doesn't start it.
	if err := t.startHistory(ctx, t.newID); err != nil {
		return res, err
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	slices.Reverse(ids)
	if err := t.canUndo(ctx, ids); err != nil {
		return res, err
	}
	u := &undo{
		t: t, resolve: resolve, hist: map[string][]undoItem{}, orig: map[string]undoRow{}, cur: map[string]undoRow{},
		slugs: map[string]string{}, was: map[string]string{},
	}
	if err := u.load(ctx, ids); err != nil {
		return res, err
	}
	for _, id := range ids {
		u.reverse(id)
	}
	if err := u.checkRefs(ctx); err != nil {
		return res, err
	}
	if err := u.renumber(ctx); err != nil {
		return res, err
	}
	if u.hard || (len(u.conflicts) > 0 && resolve == UndoStop) {
		return res, &UndoError{u.conflicts}
	}
	res.Rows = u.changed()
	if len(res.Rows) == 0 {
		return res, errors.New("nothing to undo: later work already replaced all of it")
	}
	if err := u.keepInstructions(res.Rows); err != nil {
		return res, err
	}
	if err := u.write(ctx); err != nil {
		return res, err
	}
	res.Undone = ids
	res.Kept = append(res.Kept, u.conflicts...)
	var err error
	if res.Started, err = u.started(ctx, ids); err != nil {
		return res, err
	}
	t.undoes, t.changeID = ids, t.newID()
	res.ChangeID = t.changeID
	return res, nil
}

// canUndo refuses the history's own start, and a change that's undone already. One whose undo is undone
// here too isn't: it's in effect again by then.
func (t *Tx) canUndo(ctx context.Context, ids []string) error {
	for _, id := range ids {
		c, err := t.q.GetChange(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound{"change", id}
		}
		if err != nil {
			return err
		}
		if c.Command == "baseline" {
			return fmt.Errorf("change %s is the start of the history, with everything that was stored before it: it can't be undone", id)
		}
		if old, err := t.q.ChangeHasEntity(ctx, db.ChangeHasEntityParams{ChangeID: id, Entity: "notes"}); err != nil {
			return err
		} else if old {
			return fmt.Errorf("change %s changed a plan's sections before gad kept them as Project Background, Agent "+
				"Instructions and the Work Log, which changed their shape: it can't be undone. Make the change again by hand", id)
		}
		if by, err := t.undoneBy(ctx, c); err != nil {
			return err
		} else if by != "" && !slices.Contains(ids, by) {
			return fmt.Errorf("change %s is undone already, by change %s; undo that one to have it back", id, by)
		}
	}
	return nil
}

// undoneBy is the change that undid c, or "" when c is in effect: none did, or that one was undone itself.
func (t *Tx) undoneBy(ctx context.Context, c db.Change) (string, error) {
	if !c.UndoneBy.Valid {
		return "", nil
	}
	by, err := t.q.GetChange(ctx, c.UndoneBy.String)
	if err != nil {
		return "", err
	}
	if again, err := t.undoneBy(ctx, by); err != nil || again != "" {
		return "", err
	}
	return by.ID, nil
}

// InEffect keeps the changes that can be undone together: those that aren't undone, and those that only
// another one of them undid.
func (t *Tx) InEffect(ctx context.Context, ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		c, err := t.q.GetChange(ctx, id)
		if err != nil {
			return nil, err
		}
		if by, err := t.undoneBy(ctx, c); err != nil {
			return nil, err
		} else if by == "" || slices.Contains(ids, by) {
			out = append(out, id)
		}
	}
	return out, nil
}

// SessionUndoable are the changes of a session that are in effect, in one plan or ("") in every plan.
func (t *Tx) SessionUndoable(ctx context.Context, session, planID string) ([]string, error) {
	changes, items, err := t.SessionChanges(ctx, session)
	if err != nil {
		return nil, err
	}
	in := map[string]bool{}
	for _, i := range items {
		if planID == "" || i.PlanID == planID {
			in[i.ChangeID] = true
		}
	}
	var ids []string
	for _, c := range changes {
		if in[c.ID] {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("session %s has no changes there", session)
	}
	if ids, err = t.InEffect(ctx, ids); err == nil && len(ids) == 0 {
		err = fmt.Errorf("everything that session %s changed there is undone already", session)
	}
	return ids, err
}

// hostMachine is the machine that the upgrade to machines gave a hostname, as an undo row's value: nil for none.
func (u *undo) hostMachine(ctx context.Context, host any) (any, error) {
	h, _ := host.(string)
	if h == "" {
		return nil, nil
	}
	if id, ok := u.hosts[h]; ok {
		return id, nil
	}
	m, err := u.t.q.FindMachineByHost(ctx, h)
	var id any
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return nil, err
	default:
		id = m.ID
	}
	if u.hosts == nil {
		u.hosts = map[string]any{}
	}
	u.hosts[h] = id
	return id, nil
}

// load reads the history of every plan that the changes' rows were ever in: a task may have moved.
func (u *undo) load(ctx context.Context, ids []string) error {
	var todo []string
	rows := map[string]bool{} // the changes' own rows
	for _, id := range ids {
		is, err := u.t.q.ListChangeItemsByChange(ctx, id)
		if err != nil {
			return err
		}
		for _, i := range is {
			rows[i.Entity+"/"+i.RowID] = true
			todo = append(todo, i.PlanID)
		}
	}
	seenPlan, seenItem := map[string]bool{}, map[string]bool{}
	for len(todo) > 0 {
		p := todo[0]
		todo = todo[1:]
		if seenPlan[p] {
			continue
		}
		seenPlan[p] = true
		is, err := u.t.q.ListRowHistoryByPlan(ctx, p)
		if err != nil {
			return err
		}
		for _, i := range is {
			key := i.Entity + "/" + i.RowID
			if rows[key] {
				todo = append(todo, i.PlanID)
			}
			if seenItem[i.ID] {
				continue
			}
			seenItem[i.ID] = true
			if i.Entity == "notes" { // from before the sections had columns: such a change can't be undone (canUndo)
				continue
			}
			it := undoItem{id: i.ID, change: i.ChangeID, key: key, op: i.Op}
			if err := json.Unmarshal([]byte(i.Row), &it.row); err != nil {
				return fmt.Errorf("change item %s: %w", i.ID, err)
			}
			// Recorded before these columns existed, when they had one value.
			if i.Entity == "plans" && it.row["status"] == nil {
				it.row["status"] = string(plan.PlanActive)
			}
			if i.Entity == "tasks" && it.row["kind"] == nil {
				it.row["kind"] = string(plan.KindTask)
			}
			if (i.Entity == "plans" || i.Entity == "blockers") && it.row["priority"] == nil { // recorded before priorities
				it.row["priority"] = string(plan.PriorityMedium)
			}
			if _, ok := it.row["machine_id"]; i.Entity == "comments" && !ok {
				// Recorded before machines, whose upgrade gave each live comment the machine of its host: a comment an undo brings
				// back whole, such as one deleted then, gets the same. A newer snapshot keeps the machine_id it has.
				id, err := u.hostMachine(ctx, it.row["host"])
				if err != nil {
					return err
				}
				if id != nil {
					it.row["machine_id"] = id
				}
			}
			u.hist[key] = append(u.hist[key], it)
		}
	}
	for key, h := range u.hist {
		if last := h[len(h)-1]; last.op != "delete" {
			u.orig[key], u.cur[key] = last.row, maps.Clone(last.row)
		}
		if e, id := splitKey(key); e == "plans" {
			u.slugs[id], _ = h[len(h)-1].row["slug"].(string)
		}
	}
	return nil
}

// reverse takes back what one change did to each row, in cur.
func (u *undo) reverse(change string) {
	for _, key := range sortedKeys(u.hist) {
		h := u.hist[key]
		n := slices.IndexFunc(h, func(i undoItem) bool { return i.change == change })
		if n < 0 {
			continue
		}
		it := h[n]
		var before undoRow // nil when the row wasn't there
		if n > 0 && h[n-1].op != "delete" {
			before = h[n-1].row
		}
		entity, _ := splitKey(key)
		now, there := u.cur[key]
		switch {
		case it.op == "delete":
			if !there {
				row := before // and not the item's, which a cascade may have changed first
				if row == nil {
					row = it.row
				}
				u.cur[key] = maps.Clone(row)
			}
		case before == nil: // the change added it
			if !there {
				continue
			}
			keep := false
			for _, c := range sortedKeys(it.row) {
				if c == "updated_at" || reflect.DeepEqual(now[c], it.row[c]) || derived(entity, c, now[c], it.row[c]) {
					continue
				}
				u.conflict(key, c, "edited since it was added", nil, now[c])
				keep = keep || u.resolve != UndoOld
			}
			if !keep {
				delete(u.cur, key)
			}
		case !there:
			u.conflict(key, "", "deleted since", nil, nil)
		default:
			for _, c := range sortedKeys(it.row) {
				old, known := before[c]
				if c == "updated_at" || !known || reflect.DeepEqual(old, it.row[c]) || reflect.DeepEqual(now[c], old) {
					continue // the change didn't set it, or it's back already
				}
				switch {
				case reflect.DeepEqual(now[c], it.row[c]):
					now[c] = old
				case derived(entity, c, old, it.row[c]): // gad works it out again
				default:
					u.conflict(key, c, "edited since", old, now[c])
					if u.resolve == UndoOld {
						now[c] = old
					}
				}
			}
		}
	}
}

// derived reports whether gad sets a column by itself: a status it moved to or from blocked, the order of
// rows, and the names it makes up.
func derived(entity, column string, a, b any) bool {
	switch column {
	case "status":
		return entity == "tasks" && (a == string(plan.StatusBlocked) || b == string(plan.StatusBlocked))
	case "rank":
		return true
	case "slug":
		return entity == "work_log" || entity == "blockers" || entity == "links"
	}
	return false
}

func (u *undo) conflict(key, field, why string, old, now any) {
	e, id := splitKey(key)
	u.conflicts = append(u.conflicts, UndoConflict{Entity: e, RowID: id, Ref: u.ref(key), Field: field, Why: why, Old: old, Now: now})
}

// checkRefs looks for rows that would point at nothing. With UndoLater it settles them by leaving rows as
// they're stored, until none is left: that always ends, since every row as stored is fine.
func (u *undo) checkRefs(ctx context.Context) error {
	for again := true; again; {
		again = false
		// settle leaves a row as it's stored.
		settle := func(key string) {
			if u.resolve != UndoLater {
				u.hard = u.hard || u.resolve == UndoOld
				return
			}
			again = true
			if o, ok := u.orig[key]; ok {
				u.cur[key] = maps.Clone(o)
			} else {
				delete(u.cur, key)
			}
		}
		for _, key := range sortedKeys(u.cur) {
			entity, _ := splitKey(key)
			for _, c := range sortedKeys(undoRefs[entity]) {
				id, _ := u.cur[key][c].(string)
				if id == "" {
					continue
				}
				target := undoRefs[entity][c] + "/" + id
				if ok, err := u.exists(ctx, target); err != nil {
					return err
				} else if ok {
					continue
				}
				if _, stored := u.orig[target]; stored {
					u.conflict(target, "", "needed since by "+u.ref(key), nil, nil)
					settle(target)
				} else {
					u.conflict(key, "", "can't come back: "+u.ref(target)+" was deleted since", nil, nil)
					settle(key)
				}
				break
			}
		}
		// Blockers, waits and links of plans that the changes didn't touch.
		for _, key := range sortedKeys(u.orig) {
			if _, ok := u.cur[key]; ok {
				continue
			}
			by, err := u.neededBy(ctx, key)
			if err != nil {
				return err
			}
			if by != "" {
				u.conflict(key, "", "needed since by "+by, nil, nil)
				settle(key)
			}
		}
	}
	return nil
}

// exists reports whether a row will be there. One of a plan that the changes didn't touch is as stored.
func (u *undo) exists(ctx context.Context, key string) (bool, error) {
	if _, known := u.hist[key]; known {
		_, ok := u.cur[key]
		return ok, nil
	}
	e, id := splitKey(key)
	var err error
	switch e {
	case "plans":
		_, err = u.t.q.GetPlanByID(ctx, id)
	case "tasks":
		_, err = u.t.q.GetTaskByID(ctx, id)
	case "blockers":
		_, err = u.t.q.GetBlockerByID(ctx, id)
	default:
		return false, nil // only plans, tasks and blockers are pointed at from another plan
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// neededBy names a blocker, a wait or a link of another plan that points at a task, a blocker or a plan, or "".
func (u *undo) neededBy(ctx context.Context, key string) (string, error) {
	e, id := splitKey(key)
	name := func(entity, rowID, planID, slug string) (string, error) {
		if _, known := u.hist[entity+"/"+rowID]; known {
			return "", nil // checked with the rows
		}
		p, err := u.t.q.GetPlanByID(ctx, planID)
		return strings.TrimSuffix(entity, "s") + " " + plan.TaskRef(p.Slug, slug), err
	}
	if e == "tasks" {
		bs, err := u.t.q.ListBlockersByWatchedTask(ctx, id)
		if err != nil {
			return "", err
		}
		for _, b := range bs {
			if s, err := name("blockers", b.ID, b.PlanID.String, b.Slug); s != "" || err != nil {
				return s, err
			}
		}
	}
	if e == "tasks" || e == "blockers" {
		list := u.t.q.ListWaitsOnTask
		if e == "blockers" {
			list = u.t.q.ListWaitsOnBlocker
		}
		ws, err := list(ctx, id)
		if err != nil {
			return "", err
		}
		for _, w := range ws {
			if _, known := u.hist["blocker_waits/"+w.ID]; known {
				continue // checked with the rows
			}
			ref, err := refName(ctx, u.t.q, w.TaskID.String+w.WaitingBlockerID.String)
			return "the wait of " + ref, err
		}
	}
	if e == "tasks" || e == "plans" {
		list := u.t.q.ListLinksToPlan
		if e == "tasks" {
			list = u.t.q.ListLinksToTask
		}
		ls, err := list(ctx, nullID(id))
		if err != nil {
			return "", err
		}
		for _, l := range ls {
			if s, err := name("links", l.ID, l.PlanID, l.Slug); s != "" || err != nil {
				return s, err
			}
		}
	}
	return "", nil
}

// renumber gives a returning task the next free number, when another task has its own. Any other number or
// name that's taken now stops the undo: the user has to rename one of the two.
func (u *undo) renumber(ctx context.Context) error {
	taken := map[string]string{} // "<table>/<plan>/<slug>" -> key
	at := func(key, slug string) string {
		e, _ := splitKey(key)
		return fmt.Sprintf("%s/%v/%s", e, u.cur[key]["plan_id"], slug)
	}
	slugOf := func(key string) string { s, _ := u.cur[key]["slug"].(string); return s }
	var returning []string
	for _, key := range sortedKeys(u.cur) {
		e, id := splitKey(key)
		switch e {
		case "plans":
			p, err := u.t.q.GetPlanBySlug(ctx, slugOf(key))
			if errors.Is(err, sql.ErrNoRows) || (err == nil && p.ID == id) {
				continue
			}
			if err != nil {
				return err
			}
			if o, known := u.cur["plans/"+p.ID]; known && o["slug"] != slugOf(key) {
				continue // that one gets another name here
			}
			if _, known := u.hist["plans/"+p.ID]; known && u.cur["plans/"+p.ID] == nil {
				continue
			}
			u.conflict(key, "slug", "another plan has this name now", slugOf(key), nil)
			u.hard = true
		case "phases", "tasks":
			if _, stored := u.orig[key]; !stored && e == "tasks" {
				returning = append(returning, key)
				continue
			}
			if by, ok := taken[at(key, slugOf(key))]; ok {
				u.conflict(key, "slug", "its number is taken now, by "+by, slugOf(key), nil)
				u.hard = true
			}
			taken[at(key, slugOf(key))] = key
		}
	}
	for _, key := range returning {
		old := slugOf(key)
		head := old[:strings.LastIndexAny(old, ".-")+1] // "1." of 1.2, "todo-" of todo-3
		first := 0
		_, _ = fmt.Sscanf(old[len(head):], "%d", &first) // 2 of 1.2 and of 1.2B
		slug := old
		for n := first + 1; taken[at(key, slug)] != ""; n++ {
			slug = fmt.Sprintf("%s%d", head, n)
		}
		if slug != old {
			u.cur[key]["slug"], u.was[key] = slug, old
		}
		taken[at(key, slug)] = key
	}
	return nil
}

// changed lists the rows that will be different, by table and then by name.
func (u *undo) changed() []UndoRow {
	out := []UndoRow{}
	for _, table := range undoTables {
		for _, key := range sortedKeys(u.hist) {
			e, id := splitKey(key)
			o, stored := u.orig[key]
			c, stays := u.cur[key]
			if e != table || (!stored && !stays) || (stored && stays && reflect.DeepEqual(o, c)) {
				continue
			}
			r := UndoRow{Entity: e, RowID: id, Ref: u.ref(key), Op: "update", Was: u.was[key]}
			row := c
			switch {
			case !stays:
				r.Op, row = "delete", o
			case !stored:
				r.Op = "create"
			default:
				for _, col := range sortedKeys(c) {
					if !reflect.DeepEqual(o[col], c[col]) {
						r.Fields = append(r.Fields, col)
					}
				}
			}
			r.PlanID, _ = row["plan_id"].(string)
			if e == "plans" {
				r.PlanID = id
			}
			out = append(out, r)
		}
	}
	return out
}

// write saves cur: rows that are added or changed first, each after those it points at, and then the
// deletes, so that no delete takes along a row that stays.
func (u *undo) write(ctx context.Context) error {
	restore, remove := restorers(u.t.q), deleters(u.t.q)
	save := func(key string, row undoRow) error {
		e, _ := splitKey(key)
		b, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if err := restore[e](ctx, string(b)); err != nil {
			return fmt.Errorf("%s: %w", u.ref(key), err)
		}
		return nil
	}
	rows := u.changed()
	place := func(row undoRow, e string) string { return fmt.Sprintf("%s/%v/%v", e, row["plan_id"], row["slug"]) }

	// A name can't be used twice, not even halfway. So a row that gives up one that another gets has a made-up one
	// until it's written or deleted below.
	wanted := map[string]bool{}
	for _, r := range rows {
		if c, ok := u.cur[r.Entity+"/"+r.RowID]; ok && c["slug"] != nil {
			wanted[place(c, r.Entity)] = true
		}
	}
	for _, r := range rows {
		key := r.Entity + "/" + r.RowID
		o, stored := u.orig[key]
		c, stays := u.cur[key]
		if !stored || o["slug"] == nil || !wanted[place(o, r.Entity)] || (stays && place(c, r.Entity) == place(o, r.Entity)) {
			continue
		}
		tmp := maps.Clone(o)
		tmp["slug"] = "undo-" + r.RowID
		if err := save(key, tmp); err != nil {
			return err
		}
	}
	// gad names notes, blockers and links again when it saves the plan, so one whose name is taken gets any.
	used := map[string]string{}
	for key, o := range u.orig {
		if c, stays := u.cur[key]; stays && reflect.DeepEqual(c, o) {
			e, _ := splitKey(key)
			used[place(o, e)] = key
		}
	}
	plans := map[string]bool{}
	for _, r := range rows {
		plans[r.PlanID] = true
		key := r.Entity + "/" + r.RowID
		c, stays := u.cur[key]
		if !stays {
			continue
		}
		if o, ok := u.orig[key]; ok && r.Entity != "plans" {
			id, _ := o["plan_id"].(string)
			plans[id] = true // it moves back from there
		}
		if c["slug"] != nil && derived(r.Entity, "slug", nil, nil) {
			if _, ok := used[place(c, r.Entity)]; ok {
				c["slug"] = "undo-" + r.RowID
			}
			used[place(c, r.Entity)] = key
		}
		c["updated_at"] = u.t.now
		if err := save(key, c); err != nil {
			return err
		}
	}
	for _, r := range slices.Backward(rows) {
		if r.Op == "delete" {
			if err := remove[r.Entity](ctx, r.RowID); err != nil {
				return fmt.Errorf("%s: %w", r.Ref, err)
			}
		}
	}

	// The same checks as any save, and what gad works out: names, order and blocked statuses.
	for _, id := range sortedKeys(plans) {
		doc, err := u.t.LoadByID(ctx, id)
		if errors.Is(err, ErrNotFound) {
			delete(plans, id)
			continue
		}
		if err != nil {
			return err
		}
		if _, err := u.t.SaveByID(ctx, doc); err != nil {
			return fmt.Errorf("the plan %s wouldn't be valid: %w", doc.Plan.Slug, err)
		}
	}
	if err := u.block(ctx, rows, plans); err != nil {
		return err
	}
	return u.t.touch(ctx, plans)
}

// block marks a todo task blocked when the undo opened something it waits on. Saving the plan doesn't: it
// only looks at the blockers it writes.
func (u *undo) block(ctx context.Context, rows []UndoRow, plans map[string]bool) error {
	var waiting []string
	for _, r := range rows {
		switch {
		case r.Op == "delete":
		case r.Entity == "blocker_waits":
			if id, _ := u.cur["blocker_waits/"+r.RowID]["task_id"].(string); id != "" {
				waiting = append(waiting, id)
			}
		case r.Entity == "blockers":
			ws, err := u.t.q.ListWaitsOnBlocker(ctx, r.RowID)
			if err != nil {
				return err
			}
			for _, w := range ws {
				if w.TaskID.Valid {
					waiting = append(waiting, w.TaskID.String)
				}
			}
		case r.Entity == "tasks":
			ws, err := u.t.q.ListWaitsOnTask(ctx, r.RowID)
			if err != nil {
				return err
			}
			for _, w := range ws {
				if w.TaskID.Valid {
					waiting = append(waiting, w.TaskID.String)
				}
			}
		}
	}
	slices.Sort(waiting)
	for _, id := range slices.Compact(waiting) {
		tk, err := u.t.q.GetTaskByID(ctx, id)
		if err != nil {
			return err
		}
		if tk.Status != string(plan.StatusTodo) {
			continue
		}
		open, err := u.t.q.ListOpenBlockersOfTasks(ctx, tk.PlanID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(open, func(b db.OpenBlocker) bool { return b.TaskID.String == id }) {
			continue
		}
		if err := u.t.q.SetTaskStatus(ctx, db.SetTaskStatusParams{Status: string(plan.StatusBlocked), UpdatedAt: u.t.now, ID: id}); err != nil {
			return err
		}
		plans[tk.PlanID] = true
		u.t.warnf("%s: %s → %s: the undo opened something it waits on", u.t.name(ctx, tk), plan.StatusTodo.Symbol(), plan.StatusBlocked.Symbol())
	}
	return nil
}

// started lists the tasks that were started or finished after the oldest of the changes, by other changes.
func (u *undo) started(ctx context.Context, ids []string) ([]UndoStarted, error) {
	out := []UndoStarted{}
	oldest := ids[len(ids)-1]
	for _, key := range sortedKeys(u.hist) {
		c, stays := u.cur[key]
		if e, _ := splitKey(key); e != "tasks" || !stays {
			continue
		}
		var last *UndoStarted
		var was any
		for _, it := range u.hist[key] {
			s := it.row["status"]
			if it.change > oldest && !slices.Contains(ids, it.change) && it.op != "delete" && s != was &&
				(s == string(plan.StatusInProgress) || s == string(plan.StatusCompleted)) {
				last = &UndoStarted{Ref: u.ref(key), Status: fmt.Sprint(s), ChangeID: it.change}
				last.Title, _ = c["title"].(string)
			}
			was = s
		}
		if last == nil || last.Status != c["status"] { // it was put back since
			continue
		}
		ch, err := u.t.q.GetChange(ctx, last.ChangeID)
		if err != nil {
			return nil, err
		}
		last.CommitHash = strPtr(ch.CommitHash)
		out = append(out, *last)
	}
	slices.SortStableFunc(out, func(a, b UndoStarted) int { return cmp.Compare(a.Ref, b.Ref) })
	return out, nil
}

// ref is a row as people name it: "plan-b:1.2" for a task, "comment on plan-b:1.2", "note plan-b:log_task_1.2".
func (u *undo) ref(key string) string {
	e, id := splitKey(key)
	row := u.cur[key]
	if row == nil {
		row = u.orig[key]
	}
	if h := u.hist[key]; row == nil && len(h) > 0 {
		row = h[len(h)-1].row
	}
	if row == nil {
		return strings.TrimSuffix(e, "s") + " " + id
	}
	s := func(c string) string { v, _ := row[c].(string); return v }
	switch e {
	case "plans":
		return "plan " + s("slug")
	case "tasks":
		return plan.TaskRef(u.slugs[s("plan_id")], s("slug"))
	case "comments":
		return "comment on " + u.ref("blockers/"+s("blocker_id"))
	case "blocker_waits":
		if s("task_id") != "" {
			return "the wait of " + u.ref("tasks/"+s("task_id")) + " on " + u.ref("blockers/"+s("blocker_id"))
		}
		return "the wait of " + u.ref("blockers/"+s("waiting_blocker_id")) + " on " + u.ref("blockers/"+s("blocker_id"))
	case "artifact_tasks":
		return u.ref("artifacts/"+s("artifact_id")) + " for " + u.ref("tasks/"+s("task_id"))
	case "plan_sections":
		return "section " + plan.TaskRef(u.slugs[s("plan_id")], s("field"))
	case "work_log":
		return "Work Log entry " + plan.TaskRef(u.slugs[s("plan_id")], s("slug"))
	}
	return strings.TrimSuffix(e, "s") + " " + plan.TaskRef(u.slugs[s("plan_id")], s("slug"))
}

func splitKey(key string) (entity, id string) {
	entity, id, _ = strings.Cut(key, "/")
	return entity, id
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

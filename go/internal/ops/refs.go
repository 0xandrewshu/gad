package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// Slug references: a plan by its slug, anything in a plan as <plan-slug>:<slug>, or a
// bare slug where the plan is known. The CLI resolves them against its database before a command runs; a server, the
// ones a client sends as they were typed.

// errNoDB is a lookup's read when there's no database: every lookup misses.
var errNoDB = errors.New("no database")

// nounTables maps a body's noun to its table, and itemFields its fields that hold references.
var (
	nounTables = map[string]string{"plans": "plan", "phases": "phase", "tasks": "task", "notes": "note", "blockers": "blocker", "links": "link", "artifacts": "artifact", "comments": "comment"}
	itemFields = map[string][][2]string{ // field, table
		"phases":   {},
		"tasks":    {{"phase_id", "phase"}},
		"notes":    {{"task_id", "task"}},
		"blockers": {{"task_id", "task"}, {"blocking_task_id", "task"}, {"replaces", "blocker"}},
		"comments": {{"task_id", "task"}, {"blocker_id", "blocker"}},
		"links":    {{"from_task_id", "task"}, {"to_task_id", "task"}, {"to_plan_id", "plan"}},
	}
)

// slugShapes tells, for a positional argument with no plan, a bare slug of the table (refused, with
// a hint) from anything else (left for the command to report as it always has).
var slugShapes = map[string]func(string) bool{
	"phase":    plan.ValidPhaseSlug,
	"task":     func(s string) bool { return plan.ValidTaskSlug(s) || plan.ValidTodoSlug(s) },
	"artifact": plan.ValidArtifactSlug,
	"comment":  func(string) bool { return false }, // named by ID only
	"note":     plan.ValidDerivedSlug, "blocker": func(s string) bool { return plan.ValidDerivedSlug(s) || plan.ValidUserSlug(s) }, "link": plan.ValidDerivedSlug,
}

// planSlugRe is the shape of a plan slug worth looking up: a file name without .md.
var planSlugRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// IsRef reports whether v has the shape of a reference to a row of table: a plan slug, a
// <plan-slug>:<slug>, or a bare slug of the table. Anything else (an ID, or text that's neither)
// is left for the command to check as it always has.
func IsRef(table, v string) bool {
	if plan.ValidID(v) {
		return false
	}
	if table == "plan" {
		return planSlugRe.MatchString(v)
	}
	if p, s, full := strings.Cut(v, ":"); full {
		// A derived slug may hold a colon itself (task_1.2_plan-b:1.1).
		return planSlugRe.MatchString(p) && slugShapes[table](s) || slugShapes[table](v)
	}
	return slugShapes[table](v)
}

// ResolveItems resolves the references in a body's items in place: each item's plan_id, its id (the
// full form, unless plan_id is beside it), and the fields itemFields names. A bare slug in a
// field means the item's own plan: its plan_id, else the plan of a row it names by ID or full
// reference (its id, then its fields). item is the ID an update names before its JSON, whose plan a bare slug in a
// single object means; open opens the lookup, only when some reference needs one.
func ResolveItems(in *BulkInput, item string, open func() (*Lookup, error)) error {
	table, ok := nounTables[in.Noun]
	if !ok {
		return nil
	}
	fields := itemFields[in.Noun]
	tableOf := map[string]string{"plan_id": "plan", "id": table}
	for _, f := range fields {
		tableOf[f[0]] = f[1]
	}
	needs := func(o Object, key string) bool {
		v, ok, err := o.Str(key)
		return err == nil && ok && IsRef(tableOf[key], v)
	}
	any := false
	for _, o := range in.Items {
		for _, key := range listFields[in.Noun] {
			ids, _, _ := o.List(key)
			any = any || slices.ContainsFunc(ids, isWaitRef)
		}
		for key := range tableOf {
			any = any || needs(o, key)
		}
	}
	if !any {
		return nil
	}
	lk, err := open()
	if err != nil {
		return fmt.Errorf("%s: %w", in.Name, err)
	}
	defer lk.Close()
	for i, o := range in.Items {
		set := func(key, id string) { o[key] = jsonString(id) }
		ctx := ""
		if v, ok, _ := o.Str("plan_id"); ok && plan.ValidID(v) {
			ctx = v
		} else if needs(o, "plan_id") {
			id, err := lk.Item("plan", v, "")
			if err != nil {
				return in.ItemErr(i, fmt.Errorf("plan_id: %w", err))
			}
			set("plan_id", id)
			ctx = id
		}
		if needs(o, "id") {
			v, _, _ := o.Str("id")
			id, err := lk.Item(table, v, ctx)
			if err != nil {
				return in.ItemErr(i, fmt.Errorf("id: %w", err))
			}
			set("id", id)
			in.IDs[i] = id
		}
		if ctx == "" {
			// The item's plan, from the first row it names that needs no plan to find.
			if item != "" && !in.Wrapped {
				if ctx, err = lk.PlanOf(table, item); err != nil {
					ctx = "" // the command reports it
				}
			}
			candidates := append([][2]string{{"id", table}}, fields...)
			if ctx != "" {
				candidates = nil
			}
			for _, f := range candidates {
				v, ok, _ := o.Str(f[0])
				if !ok || v == "" || (!plan.ValidID(v) && !strings.Contains(v, ":")) {
					continue
				}
				if ctx, err = lk.PlanOf(f[1], v); err == nil && ctx != "" {
					break
				}
			}
		}
		for _, f := range fields {
			if !needs(o, f[0]) {
				continue
			}
			v, _, _ := o.Str(f[0])
			id, err := lk.Item(f[1], v, ctx)
			if err != nil {
				return in.ItemErr(i, fmt.Errorf("%s: %w", f[0], err))
			}
			set(f[0], id)
		}
		for _, key := range listFields[in.Noun] {
			ids, ok, err := o.List(key)
			if err != nil || !ok {
				continue // the command reports it
			}
			for k, v := range ids {
				if !isWaitRef(v) {
					continue
				}
				table := "task"
				if _, slug, full := strings.Cut(v, ":"); plan.ValidBlockerNumber(v) || full && plan.ValidBlockerNumber(slug) {
					table = "blocker"
				}
				at := ctx
				if p, _, full := strings.Cut(v, ":"); at == "" && full {
					if at, err = lk.PlanID(p); err != nil {
						return in.ItemErr(i, fmt.Errorf("%s: %w", key, err))
					}
					ctx = at // a bare number after it is in the same plan
				}
				if ids[k], err = lk.Item(table, v, at); err != nil && key == "waits_on" && table == "task" {
					// A question that was in the Task List has a number like a task's.
					if id, blockerErr := lk.Item("blocker", v, at); blockerErr == nil {
						ids[k], err = id, nil
					}
				}
				if err != nil {
					return in.ItemErr(i, fmt.Errorf("%s: %w", key, err))
				}
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			o[key] = raw
		}
	}
	// Two references to one row, such as its ID and plan:number, are the same item twice, which ParseItems can't tell.
	seen := map[string]int{}
	for i, id := range in.IDs {
		if id == "" {
			continue
		}
		if j, dup := seen[id]; dup {
			return in.ItemErr(i, fmt.Errorf("id given twice (also %s[%d])", in.Noun, j))
		}
		seen[id] = i
	}
	return nil
}

// listFields are the fields that hold a list of references to tasks and blockers.
var listFields = map[string][]string{"blockers": {"holds", "waits_on"}}

func isWaitRef(v string) bool { return IsRef("task", v) || IsRef("blocker", v) }

// Lookup reads the database for one resolution pass, loading each plan at most once. The CLI runs each read in a
// transaction of its own; a server, in the one it serves a call in (InTx).
type Lookup struct {
	read  func(func(context.Context, *store.Tx) error) error // nil: there's no database, and every lookup misses
	close func()
	docs  map[string]plan.Document
}

// NewLookup makes a Lookup that reads with view, and close to call when it's done (either may be nil).
func NewLookup(view func(func(context.Context, *store.Tx) error) error, close func()) *Lookup {
	return &Lookup{read: view, close: close, docs: map[string]plan.Document{}}
}

// InTx makes a Lookup that reads in tx.
func InTx(ctx context.Context, tx *store.Tx) *Lookup {
	return NewLookup(func(fn func(context.Context, *store.Tx) error) error { return fn(ctx, tx) }, nil)
}

// Close lets go of what the lookup holds.
func (lk *Lookup) Close() {
	if lk != nil && lk.close != nil {
		lk.close()
	}
}

// view runs fn in a read transaction; errNoDB when there's no database.
func (lk *Lookup) view(fn func(context.Context, *store.Tx) error) error {
	if lk.read == nil {
		return errNoDB
	}
	return lk.read(fn)
}

// PlanID resolves a plan reference: an ID, or a plan's slug.
func (lk *Lookup) PlanID(ref string) (string, error) {
	if plan.ValidID(ref) {
		return ref, nil
	}
	var id string
	err := lk.view(func(ctx context.Context, tx *store.Tx) (err error) {
		id, err = tx.PlanIDBySlug(ctx, ref)
		return err
	})
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNoDB) {
		return "", RefNotFound("plan not found: " + ref)
	}
	return id, err
}

// Doc loads a plan by ID, once.
func (lk *Lookup) Doc(planID string) (plan.Document, error) {
	if d, ok := lk.docs[planID]; ok {
		return d, nil
	}
	var d plan.Document
	err := lk.view(func(ctx context.Context, tx *store.Tx) (err error) {
		d, err = tx.LoadByID(ctx, planID)
		return err
	})
	if err != nil {
		return d, err
	}
	lk.docs[planID] = d
	return d, nil
}

// Item resolves a reference to a row of table: an ID, <plan-slug>:<slug>, or a bare slug in the
// plan ctx (an ID; "" when no plan is known, which refuses a bare slug). For table "plan", ref is
// an ID or a plan slug.
func (lk *Lookup) Item(table, ref, ctx string) (string, error) {
	if plan.ValidID(ref) {
		return ref, nil
	}
	if table == "plan" {
		return lk.PlanID(ref)
	}
	planRef, slug, full := strings.Cut(ref, ":")
	if !full {
		if ctx == "" {
			return "", fmt.Errorf("%s: want an ID or <plan-slug>:%s (the plan isn't known here)", ref, ref)
		}
		slug = ref
	} else {
		pid, err := lk.PlanID(planRef)
		var nf RefNotFound
		switch {
		case err == nil:
			ctx = pid
		case errors.As(err, &nf) && ctx != "" && slugShapes[table] != nil && slugShapes[table](ref):
			// A bare derived slug with a colon of its own, task_1.2_plan-b:1.1: its text before
			// the colon isn't a plan, so it's a slug in the known plan.
			slug = ref
		default:
			return "", err
		}
	}
	d, err := lk.Doc(ctx)
	if err != nil {
		return "", fmt.Errorf("%s: %w", ref, err)
	}
	if id := FindSlug(d, table, slug); id != "" {
		return id, nil
	}
	if table == "task" && FindSlug(d, "blocker", slug) != "" {
		return "", RefNotFound(fmt.Sprintf("no task %s in plan %s: %s is a blocker, see gad blockers get %s:%s", slug, d.Plan.Slug, slug, d.Plan.Slug, slug))
	}
	return "", RefNotFound(fmt.Sprintf("no %s %s in plan %s", table, slug, d.Plan.Slug))
}

// RefNotFound is a reference that names nothing stored. It is ErrNotFound.
type RefNotFound string

func (e RefNotFound) Error() string { return string(e) }

// Unwrap makes it ErrNotFound.
func (e RefNotFound) Unwrap() error { return ErrNotFound }

// PlanOf returns the plan of a row named by ID or full reference ("" if it can't be found).
func (lk *Lookup) PlanOf(table, ref string) (string, error) {
	if !plan.ValidID(ref) {
		if table == "plan" {
			return lk.PlanID(ref)
		}
		planRef, _, _ := strings.Cut(ref, ":")
		return lk.PlanID(planRef)
	}
	var id string
	err := lk.view(func(ctx context.Context, tx *store.Tx) (err error) {
		switch table {
		case "plan":
			id = ref
		case "phase":
			id, err = tx.PhasePlanID(ctx, ref)
		case "task":
			id, err = tx.TaskPlanID(ctx, ref)
		case "note":
			id, err = tx.NotePlanID(ctx, ref)
		case "blocker":
			id, err = tx.BlockerPlanID(ctx, ref)
		case "link":
			id, err = tx.LinkPlanID(ctx, ref)
		case "artifact":
			id, err = tx.ArtifactPlanID(ctx, ref)
		}
		return err
	})
	return id, err
}

// jsonString encodes s as a JSON string.
func jsonString(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

// Ref resolves a reference given as a command's positional argument to a row of table, as the CLI does before the
// command runs: an ID, or anything else that isn't a reference's shape, is left as it is, for the command to check; so
// is a reference to nothing stored, which the command then reports. A row of a plan needs the plan: <plan-slug>:<slug>.
func (lk *Lookup) Ref(table, ref string) (string, error) {
	if !IsRef(table, ref) {
		return ref, nil
	}
	if table != "plan" && !strings.Contains(ref, ":") {
		return "", fmt.Errorf("%s: want an ID or <plan-slug>:%s (the plan isn't known here)", ref, ref)
	}
	id, err := lk.Item(table, ref, "")
	var nf RefNotFound
	if errors.As(err, &nf) {
		return ref, nil
	}
	return id, err
}

// RunRef resolves the argument of `runs start`, as Ref does: a task, or a question by its number (p:B1). A question
// that was in the Task List has a number like a task's, so a task reference that names nothing is tried as one.
func (lk *Lookup) RunRef(ref string) (string, error) {
	table := "task"
	if _, slug, _ := strings.Cut(ref, ":"); plan.ValidBlockerNumber(slug) {
		table = "blocker"
	}
	if !IsRef(table, ref) {
		return ref, nil
	}
	if !strings.Contains(ref, ":") {
		return "", fmt.Errorf("%s: want an ID or <plan-slug>:%s (the plan isn't known here)", ref, ref)
	}
	id, err := lk.Item(table, ref, "")
	var nf RefNotFound
	if errors.As(err, &nf) {
		id, err = lk.Item("blocker", ref, "")
	}
	if errors.As(err, &nf) {
		return ref, nil
	}
	return id, err
}

// FlagRef resolves a flag's reference to a row of table in the plan planID (--phase 2, --task 1.2), as the CLI does:
// an ID, or anything else that isn't a reference's shape, is left as it is.
func (lk *Lookup) FlagRef(flag, table, ref, planID string) (string, error) {
	if !IsRef(table, ref) {
		return ref, nil
	}
	id, err := lk.Item(table, ref, planID)
	if err != nil {
		return "", fmt.Errorf("--%s: %w", flag, err)
	}
	return id, nil
}

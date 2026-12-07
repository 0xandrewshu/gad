package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// Slug references. Wherever a
// command takes an ID it also takes a reference: a plan by its slug, anything in a plan as
// <plan-slug>:<slug> (2026-12-01-demo:1.2). Where the plan is already known (a body item's
// plan_id, a --task or --phase flag on a command that names the plan), a bare slug (1.2) works
// too. References are resolved to IDs against the database as it is before the command changes
// anything, so the rest of gad only ever sees IDs; output always carries IDs.

// resolver turns references into IDs for one command. Run makes it; dbFlag points it at --db.
type resolver struct {
	env  Env
	db   *string
	item string // the ID that an update names before its JSON, whose plan a bare slug in the JSON means
}

// posTables names the table each command's positional arguments refer to. An update's first
// argument is the item; anything that looks like JSON is input, never a reference.
var posTables = map[string]string{
	"gad plans get": "plan", "gad plans update": "plan", "gad plans delete": "plan", "gad plans render": "plan", "gad plans replace": "plan", "gad plans search": "plan", "gad plans files": "plan",
	"gad phases list": "plan", "gad phases get": "phase", "gad phases update": "phase", "gad phases delete": "phase",
	"gad plans copy": "plan", "gad tasks list": "plan", "gad tasks next": "plan", "gad tasks get": "task", "gad tasks update": "task", "gad tasks delete": "task", "gad tasks move": "task", "gad tasks start": "task", "gad tasks finish": "task", "gad tasks check": "task", "gad tasks create": "phase", // for markdown on stdin
	"gad notes list": "plan", "gad notes get": "note", "gad notes update": "note", "gad notes delete": "note", "gad notes create": "plan",
	"gad blockers list": "plan", "gad blockers get": "blocker", "gad blockers update": "blocker", "gad blockers delete": "blocker",
	"gad links list": "plan", "gad links get": "link", "gad links update": "link", "gad links delete": "link",
	"gad artifacts list": "plan", "gad artifacts get": "artifact", "gad artifacts update": "artifact", "gad artifacts delete": "artifact",
	"gad comments list": "plan", "gad changes list": "plan", "gad changes undo": "plan", "gad sync pull": "plan",
	"gad runs list": "plan", "gad runs start": "task", // or a question: see positional
	"gad requests list": "plan",
}

// flagTables names the table of each flag that takes an item in the command's plan.
var flagTables = map[string]string{"task": "task", "phase": "phase"}

// nounTables maps a body's noun to its table, and itemFields its fields that hold references.
var (
	nounTables = map[string]string{"plans": "plan", "phases": "phase", "tasks": "task", "notes": "note", "blockers": "blocker", "links": "link", "artifacts": "artifact", "comments": "comment"}
	itemFields = map[string][][2]string{ // field, table
		"phases":   {},
		"tasks":    {{"phase_id", "phase"}},
		"notes":    {{"task_id", "task"}},
		"blockers": {{"task_id", "task"}, {"blocking_task_id", "task"}},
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

// isRef reports whether v has the shape of a reference to a row of table: a plan slug, a
// <plan-slug>:<slug>, or a bare slug of the table. Anything else (an ID, or text that's neither)
// is left for the command to check as it always has.
func isRef(table, v string) bool {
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

// parseFlags is parseFlags, then resolves the command's positional references and its --task and
// --phase flags to IDs.
func (env Env) parseFlags(fs *flag.FlagSet, args []string) (pos []string, code int, done bool) {
	pos, code, done = parseFlags(fs, args)
	if done || env.refs == nil {
		return pos, code, done
	}
	if err := env.refs.positional(fs, pos); err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "gad: %v\n", err)
		return nil, ExitError, true
	}
	return pos, code, done
}

// looksLikeInput reports whether a positional argument is JSON input (inline or "-" for stdin)
// rather than a reference.
func looksLikeInput(a string) bool {
	t := strings.TrimSpace(a)
	return a == "-" || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")
}

// positional resolves pos in place for the command fs runs, then its --task and --phase flags.
func (r *resolver) positional(fs *flag.FlagSet, pos []string) error {
	table, ok := posTables[fs.Name()]
	if !ok || fs.Name() == "gad sync pull" && fs.Lookup("all").Value.String() == "true" { // --all [dir]: no plan is named
		return nil
	}
	if strings.HasSuffix(fs.Name(), " update") || fs.Name() == "gad plans render" || fs.Name() == "gad plans replace" || fs.Name() == "gad plans copy" {
		pos = pos[:min(len(pos), 1)] // the rest is JSON input
	}
	if fs.Name() == "gad plans search" {
		pos = pos[:max(0, len(pos)-1)] // the last is the text
	}
	var lk *lookup
	defer func() { lk.close() }()
	planID := ""
	for i, a := range pos {
		if _, slug, _ := strings.Cut(a, ":"); fs.Name() == "gad runs start" && plan.ValidBlockerNumber(slug) {
			table = "blocker"
		}
		if table == "plan" && plan.ValidID(a) {
			planID = a
		}
		if looksLikeInput(a) || !isRef(table, a) {
			continue // an ID, input, or neither: the command checks it as it always has
		}
		if _, _, ok := requestArtifactRef(a); ok && table == "artifact" {
			continue // a request's (r16:note-1), even when a plan is called r16: the command reads it
		}
		if table != "plan" && !strings.Contains(a, ":") {
			return fmt.Errorf("%s: want an ID or <plan-slug>:%s (the plan isn't known here)", a, a)
		}
		if lk == nil {
			var err error
			if lk, err = r.open(); err != nil {
				return err
			}
		}
		id, err := lk.item(table, a, "")
		var nf notFound
		if errors.As(err, &nf) && fs.Name() == "gad runs start" {
			id, err = lk.item("blocker", a, "") // a question that was in the Task List has a number like a task's
		}
		if errors.As(err, &nf) {
			continue // left as given: the command reports it after its own checks, naming it
		}
		if err != nil {
			return err
		}
		pos[i] = id
		if table == "plan" {
			planID = id
		}
	}
	for name, t := range flagTables {
		f := fs.Lookup(name)
		if f == nil || !isRef(t, f.Value.String()) {
			continue
		}
		if lk == nil {
			var err error
			if lk, err = r.open(); err != nil {
				return err
			}
		}
		id, err := lk.item(t, f.Value.String(), planID)
		if err != nil {
			return fmt.Errorf("--%s: %w", name, err)
		}
		if err := fs.Set(name, id); err != nil {
			return err
		}
	}
	return nil
}

// items resolves the references in a body's items in place: each item's plan_id, its id (the
// full form, unless plan_id is beside it), and the fields itemFields names. A bare slug in a
// field means the item's own plan: its plan_id, else the plan of a row it names by ID or full
// reference (its id, then its fields).
func (r *resolver) items(in *bulkInput) error {
	table, ok := nounTables[in.noun]
	if !ok || r == nil {
		return nil
	}
	fields := itemFields[in.noun]
	tableOf := map[string]string{"plan_id": "plan", "id": table}
	for _, f := range fields {
		tableOf[f[0]] = f[1]
	}
	needs := func(o object, key string) bool {
		v, ok, err := o.str(key)
		return err == nil && ok && isRef(tableOf[key], v)
	}
	any := false
	for _, o := range in.items {
		for _, key := range listFields[in.noun] {
			ids, _, _ := o.list(key)
			any = any || slices.ContainsFunc(ids, isWaitRef)
		}
		for key := range tableOf {
			any = any || needs(o, key)
		}
	}
	if !any {
		return nil
	}
	lk, err := r.open()
	if err != nil {
		return fmt.Errorf("%s: %w", in.name, err)
	}
	defer lk.close()
	for i, o := range in.items {
		set := func(key, id string) { o[key] = jsonString(id) }
		ctx := ""
		if v, ok, _ := o.str("plan_id"); ok && plan.ValidID(v) {
			ctx = v
		} else if needs(o, "plan_id") {
			id, err := lk.item("plan", v, "")
			if err != nil {
				return in.itemErr(i, fmt.Errorf("plan_id: %w", err))
			}
			set("plan_id", id)
			ctx = id
		}
		if needs(o, "id") {
			v, _, _ := o.str("id")
			id, err := lk.item(table, v, ctx)
			if err != nil {
				return in.itemErr(i, fmt.Errorf("id: %w", err))
			}
			set("id", id)
			in.ids[i] = id
		}
		if ctx == "" {
			// The item's plan, from the first row it names that needs no plan to find.
			if r.item != "" && !in.wrapped {
				if ctx, err = lk.planOf(table, r.item); err != nil {
					ctx = "" // the command reports it
				}
			}
			candidates := append([][2]string{{"id", table}}, fields...)
			if ctx != "" {
				candidates = nil
			}
			for _, f := range candidates {
				v, ok, _ := o.str(f[0])
				if !ok || v == "" || (!plan.ValidID(v) && !strings.Contains(v, ":")) {
					continue
				}
				if ctx, err = lk.planOf(f[1], v); err == nil && ctx != "" {
					break
				}
			}
		}
		for _, f := range fields {
			if !needs(o, f[0]) {
				continue
			}
			v, _, _ := o.str(f[0])
			id, err := lk.item(f[1], v, ctx)
			if err != nil {
				return in.itemErr(i, fmt.Errorf("%s: %w", f[0], err))
			}
			set(f[0], id)
		}
		for _, key := range listFields[in.noun] {
			ids, ok, err := o.list(key)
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
					if at, err = lk.planID(p); err != nil {
						return in.itemErr(i, fmt.Errorf("%s: %w", key, err))
					}
					ctx = at // a bare number after it is in the same plan
				}
				if ids[k], err = lk.item(table, v, at); err != nil && key == "waits_on" && table == "task" {
					// A question that was in the Task List has a number like a task's.
					if id, blockerErr := lk.item("blocker", v, at); blockerErr == nil {
						ids[k], err = id, nil
					}
				}
				if err != nil {
					return in.itemErr(i, fmt.Errorf("%s: %w", key, err))
				}
			}
			raw, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			o[key] = raw
		}
	}
	return nil
}

// listFields are the fields that hold a list of references to tasks and blockers.
var listFields = map[string][]string{"blockers": {"holds", "waits_on"}}

func isWaitRef(v string) bool { return isRef("task", v) || isRef("blocker", v) }

// lookup reads the database for one resolution pass, loading each plan at most once.
type lookup struct {
	st   *store.Store
	docs map[string]plan.Document
}

// open opens the database for a lookup.
func (r *resolver) open() (*lookup, error) {
	path := defaultDB(r.env)
	if r.db != nil {
		path = *r.db
	}
	st, err := openExisting(r.env, path)
	if errors.Is(err, errNoDB) {
		return &lookup{docs: map[string]plan.Document{}}, nil // nothing is stored: every lookup misses
	}
	if err != nil {
		return nil, err
	}
	return &lookup{st: st, docs: map[string]plan.Document{}}, nil
}

func (lk *lookup) close() {
	if lk != nil && lk.st != nil {
		_ = lk.st.Close()
	}
}

// view runs fn in a read transaction; errNoDB when there's no database.
func (lk *lookup) view(fn func(context.Context, *store.Tx) error) error {
	if lk.st == nil {
		return errNoDB
	}
	ctx := context.Background()
	return lk.st.View(ctx, func(tx *store.Tx) error { return fn(ctx, tx) })
}

// planID resolves a plan reference: an ID, or a plan's slug.
func (lk *lookup) planID(ref string) (string, error) {
	if plan.ValidID(ref) {
		return ref, nil
	}
	var id string
	err := lk.view(func(ctx context.Context, tx *store.Tx) (err error) {
		id, err = tx.PlanIDBySlug(ctx, ref)
		return err
	})
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, errNoDB) {
		return "", notFound("plan not found: " + ref)
	}
	return id, err
}

// doc loads a plan by ID, once.
func (lk *lookup) doc(planID string) (plan.Document, error) {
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

// item resolves a reference to a row of table: an ID, <plan-slug>:<slug>, or a bare slug in the
// plan ctx (an ID; "" when no plan is known, which refuses a bare slug). For table "plan", ref is
// an ID or a plan slug.
func (lk *lookup) item(table, ref, ctx string) (string, error) {
	if plan.ValidID(ref) {
		return ref, nil
	}
	if table == "plan" {
		return lk.planID(ref)
	}
	planRef, slug, full := strings.Cut(ref, ":")
	if !full {
		if ctx == "" {
			return "", fmt.Errorf("%s: want an ID or <plan-slug>:%s (the plan isn't known here)", ref, ref)
		}
		slug = ref
	} else {
		pid, err := lk.planID(planRef)
		var nf notFound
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
	d, err := lk.doc(ctx)
	if err != nil {
		return "", fmt.Errorf("%s: %w", ref, err)
	}
	if id := findSlug(d, table, slug); id != "" {
		return id, nil
	}
	if table == "task" && findSlug(d, "blocker", slug) != "" {
		return "", notFound(fmt.Sprintf("no task %s in plan %s: %s is a blocker, see gad blockers get %s:%s", slug, d.Plan.Slug, slug, d.Plan.Slug, slug))
	}
	return "", notFound(fmt.Sprintf("no %s %s in plan %s", table, slug, d.Plan.Slug))
}

// notFound is a reference that names nothing stored.
type notFound string

func (e notFound) Error() string { return string(e) }

// findSlug returns the ID of the row of table with the given slug in d, or "".
func findSlug(d plan.Document, table, slug string) string {
	switch table {
	case "phase":
		for _, p := range d.Phases {
			if p.Slug == slug {
				return p.ID
			}
		}
	case "task":
		for _, t := range d.Tasks {
			if t.Slug == slug {
				return t.ID
			}
		}
	case "note":
		for _, n := range d.Notes {
			if n.Slug == slug {
				return n.ID
			}
		}
	case "blocker":
		for _, b := range d.Blockers {
			if b.Slug == slug {
				return b.ID
			}
		}
	case "artifact":
		for _, a := range d.Artifacts {
			if a.Slug == slug {
				return a.ID
			}
		}
	case "link":
		for _, l := range d.Links {
			if l.Slug == slug {
				return l.ID
			}
		}
	}
	return ""
}

// planOf returns the plan of a row named by ID or full reference ("" if it can't be found).
func (lk *lookup) planOf(table, ref string) (string, error) {
	if !plan.ValidID(ref) {
		if table == "plan" {
			return lk.planID(ref)
		}
		planRef, _, _ := strings.Cut(ref, ":")
		return lk.planID(planRef)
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

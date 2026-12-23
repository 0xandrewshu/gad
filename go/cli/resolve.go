package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"gad/internal/ops"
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
	"gad plans get": "plan", "gad plans update": "plan", "gad plans delete": "plan", "gad plans render": "plan", "gad plans replace": "plan", "gad plans search": "plan", "gad plans files": "plan", "gad plans tag": "plan",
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
	if !ok || r.remote() || // the server resolves them
		fs.Name() == "gad sync pull" && fs.Lookup("all").Value.String() == "true" { // --all [dir]: no plan is named
		return nil
	}
	if strings.HasSuffix(fs.Name(), " update") || fs.Name() == "gad plans render" || fs.Name() == "gad plans replace" || fs.Name() == "gad plans copy" || fs.Name() == "gad plans tag" {
		pos = pos[:min(len(pos), 1)] // the rest is JSON input, or tags
	}
	if fs.Name() == "gad plans search" {
		pos = pos[:max(0, len(pos)-1)] // the last is the text
	}
	var lk *ops.Lookup
	defer func() { lk.Close() }()
	planID := ""
	for i, a := range pos {
		if _, slug, _ := strings.Cut(a, ":"); fs.Name() == "gad runs start" && plan.ValidBlockerNumber(slug) {
			table = "blocker"
		}
		if fs.Name() == "gad notes update" && !strings.Contains(a, ":") && ops.IsRef("plan", a) {
			table = "plan" // a section sent by its name goes to its plan: a note's ref has the plan before a colon
		}
		if table == "plan" && plan.ValidID(a) {
			planID = a
		}
		if looksLikeInput(a) || !ops.IsRef(table, a) {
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
		id, err := lk.Item(table, a, "")
		var nf ops.RefNotFound
		if errors.As(err, &nf) && fs.Name() == "gad runs start" {
			id, err = lk.Item("blocker", a, "") // a question that was in the Task List has a number like a task's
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
	if strings.HasSuffix(fs.Name(), " update") && len(pos) > 0 && !looksLikeInput(pos[0]) {
		r.item = pos[0] // whose plan a bare number in the JSON is in
	}
	for name, t := range flagTables {
		f := fs.Lookup(name)
		if f == nil || !ops.IsRef(t, f.Value.String()) {
			continue
		}
		if lk == nil {
			var err error
			if lk, err = r.open(); err != nil {
				return err
			}
		}
		id, err := lk.Item(t, f.Value.String(), planID)
		if err != nil {
			return fmt.Errorf("--%s: %w", name, err)
		}
		if err := fs.Set(name, id); err != nil {
			return err
		}
	}
	return nil
}

// items resolves the references in a body's items in place (ops.ResolveItems). With a server in effect the server
// resolves them.
func (r *resolver) items(in *ops.BulkInput) error {
	if r == nil || r.remote() {
		return nil
	}
	return ops.ResolveItems(in, r.item, r.open)
}

// remote reports whether the command goes to a server: one is in effect, and --db doesn't name a database.
func (r *resolver) remote() bool {
	path := defaultDB(r.env)
	if r.db != nil {
		path = *r.db
	}
	return r.env.remoteFor(path)
}

// open opens the database for a lookup.
func (r *resolver) open() (*ops.Lookup, error) {
	path := defaultDB(r.env)
	if r.db != nil {
		path = *r.db
	}
	st, err := openExisting(r.env, path)
	if errors.Is(err, errNoDB) {
		return ops.NewLookup(nil, nil), nil // nothing is stored: every lookup misses
	}
	if err != nil {
		return nil, err
	}
	view := func(fn func(context.Context, *store.Tx) error) error {
		ctx := context.Background()
		return st.View(ctx, func(tx *store.Tx) error { return fn(ctx, tx) })
	}
	return ops.NewLookup(view, func() { _ = st.Close() }), nil
}

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gad/api"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// `gad requests`: ask an agent to close, archive, combine or spin off plans, as the Plans page
// does. An agent checks a request and gad makes the changes it proposes; these commands make, show and
// cancel one.

// runListRequests prints every request, by number: those about one plan, or the open ones.
func runListRequests(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests list")
	dbPath := dbFlag(env, fs)
	open := fs.Bool("open", false, "only the requests under way: not done or dropped, and not failed or waiting with drafts")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "requests list: want at most one <plan>")
	}
	out := []store.Request{}
	err := readOnly(env, *dbPath, func(ctx context.Context, tx *store.Tx) error {
		if len(pos) == 1 {
			if _, err := ops.LoadPlan(ctx, tx, pos[0]); err != nil {
				return err
			}
		}
		all, err := tx.Requests(ctx)
		for _, r := range all {
			if *open && !r.Holds() || len(pos) == 1 && !slices.ContainsFunc(r.Plans, func(p store.RequestPlan) bool { return p.PlanID == pos[0] }) {
				continue
			}
			out = append(out, r)
		}
		return err
	})
	switch {
	case errors.Is(err, errNoDB) && len(pos) == 0: // no database yet means no requests
	case errors.Is(err, errNoDB):
		return fail(env, "plan not found: %s (no database at %s)", pos[0], *dbPath)
	case err != nil:
		return fail(env, "%v", err)
	}
	return output(env, encodeIndented(map[string]any{"requests": out}))
}

// runGetRequest prints one request, by its number or ID.
func runGetRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "requests get: want one <number>, such as 12")
	}
	var r store.Request
	err := readOnly(env, *dbPath, func(ctx context.Context, tx *store.Tx) (err error) {
		r, err = tx.Request(ctx, pos[0])
		return err
	})
	if errors.Is(err, errNoDB) {
		return fail(env, "request not found: %s (no database at %s)", pos[0], *dbPath)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, encodeIndented(map[string]any{"request": r}))
}

// requestFields are the keys of create's input (schema/request.v1.json, $defs/create).
var requestFields = []string{"kind", "action", "plans", "tasks", "title", "body", "check_only", "new_title", "folders", "priority"}

// runCreateRequest stores a request, queued for an agent to check.
func runCreateRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "requests create: want one JSON object, inline or on stdin")
	}
	data, _, err := readInput(env, argAt(pos, 0))
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	in, plans, tasks, err := decodeRequest(data)
	if err != nil {
		return fail(env, "requests create: %v", err)
	}
	first := "(none)"
	if len(plans) > 0 {
		first = plans[0]
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", first, "to see it: gad requests list --open",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			for _, ref := range plans {
				doc, err := txPlanRef(ctx, tx, ref)
				if err != nil {
					return nil, err
				}
				if err := env.readable(ctx, tx, in.Kind, doc.Plan.ID); err != nil {
					return nil, err
				}
				in.Plans = append(in.Plans, doc.Plan.ID)
				if len(in.Plans) > 1 {
					continue
				}
				for _, t := range tasks {
					id, err := requestTask(doc, t)
					if err != nil {
						return nil, err
					}
					in.Tasks = append(in.Tasks, id)
				}
			}
			r, err := tx.CreateRequest(ctx, in)
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// decodeRequest reads create's input: the request, and the plans and tasks as given, to resolve.
func decodeRequest(data []byte) (in store.NewRequest, plans, tasks []string, err error) {
	o, err := ops.DecodeObject(data)
	if err != nil {
		return in, nil, nil, err
	}
	if err := o.CheckKeys(requestFields...); err != nil {
		return in, nil, nil, err
	}
	if in.Kind, _, err = o.Str("kind"); err != nil {
		return in, nil, nil, err
	}
	if in.Action, _, err = o.Nullable("action"); err != nil {
		return in, nil, nil, err
	}
	if in.Kind == "" && in.Action != nil {
		in.Kind = store.KindOfAction(*in.Action)
	}
	if plans, _, err = o.List("plans"); err != nil {
		return in, nil, nil, err
	}
	if tasks, _, err = o.List("tasks"); err != nil {
		return in, nil, nil, err
	}
	if in.Title, _, err = o.Str("title"); err != nil {
		return in, nil, nil, err
	}
	if in.Body, _, err = o.Nullable("body"); err != nil {
		return in, nil, nil, err
	}
	if in.NewTitle, _, err = o.Nullable("new_title"); err != nil {
		return in, nil, nil, err
	}
	if raw, ok := o["check_only"]; ok {
		if err := json.Unmarshal(raw, &in.CheckOnly); err != nil {
			return in, nil, nil, errors.New("check_only: want true or false")
		}
	}
	if in.Priority, _, err = priorityOf(o, "requests create"); err != nil {
		return in, nil, nil, err
	}
	folders, _, err := o.List("folders")
	if err != nil {
		return in, nil, nil, err
	}
	for _, f := range folders {
		folder, err := api.Folder(f)
		if err != nil {
			return in, nil, nil, err
		}
		in.Folders = append(in.Folders, folder)
	}
	return in, plans, tasks, nil
}

// priorityOf reads the "priority" of an input, if it has one.
func priorityOf(o ops.Object, name string) (plan.Priority, bool, error) {
	p, ok, err := o.Str("priority")
	if err != nil || !ok {
		return "", false, err
	}
	return plan.Priority(p), true, ops.CheckPriority(p, name)
}

// requestUpdate is update's input (schema/request.v1.json, $defs/update): the priorities to set, the request's ("" for
// none) and its blockers', by number or ID.
type requestUpdate struct {
	priority plan.Priority
	blockers []blockerPriority
}

type blockerPriority struct {
	ref      string
	priority plan.Priority
}

// runUpdateRequest changes a request's priority, open or finished, and its blockers' while it's open. Nothing else of a
// request changes by hand.
func runUpdateRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, "requests update: want <number> and one JSON object, inline or on stdin")
	}
	data, _, err := readInput(env, argAt(pos, 1))
	if err != nil {
		return failInput(env, err, wantFields)
	}
	in, err := decodeRequestUpdate(data)
	if err != nil {
		return failOp(env, err)
	}
	return refsCommand(env, *dbPath, *dryRun, "request", pos[0], "to see it: gad requests get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			r, err := tx.Request(ctx, pos[0])
			if err != nil {
				return nil, err
			}
			if in.priority != "" {
				if _, err := tx.SetRequestPriority(ctx, r, in.priority); err != nil {
					return nil, err
				}
			}
			if len(in.blockers) > 0 && !store.OpenRequest(r.Status) {
				return nil, fmt.Errorf("request %s is %s, so its blockers stay as they are", r.Slug, r.Status)
			}
			for i, b := range in.blockers {
				k := slices.IndexFunc(r.Blockers, func(x store.RequestBlocker) bool { return x.Slug == b.ref || x.ID == b.ref })
				if k < 0 {
					return nil, fmt.Errorf("blockers[%d]: request %s has no blocker %s", i, r.Slug, b.ref)
				}
				if _, err := tx.SetBlockerPriority(ctx, r.Blockers[k].ID, b.priority); err != nil {
					return nil, err
				}
			}
			if r, err = tx.Request(ctx, r.ID); err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

func decodeRequestUpdate(data []byte) (in requestUpdate, err error) {
	const name = "requests update"
	o, err := ops.DecodeObject(data)
	if err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	if err := o.CheckKeys("priority", "blockers"); err != nil {
		return in, fmt.Errorf("%s: %w", name, err)
	}
	if in.priority, _, err = priorityOf(o, name); err != nil {
		return in, err
	}
	if raw, ok := o["blockers"]; ok {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return in, fmt.Errorf(`%s: blockers: want [{"slug": "B1", "priority": "high"}]`, name)
		}
		for i, item := range items {
			at := fmt.Sprintf("%s: blockers[%d]", name, i)
			b, err := ops.DecodeObject(item)
			if err != nil {
				return in, fmt.Errorf("%s: %w", at, err)
			}
			if err := b.CheckKeys("slug", "id", "priority"); err != nil {
				return in, fmt.Errorf("%s: %w", at, err)
			}
			ref, ok, err := b.Str("slug")
			if err == nil && !ok {
				ref, ok, err = b.Str("id")
			}
			if err != nil {
				return in, fmt.Errorf("%s: %w", at, err)
			}
			if !ok {
				return in, fmt.Errorf(`%s: want its "slug" ("B1") or "id"`, at)
			}
			p, ok, err := priorityOf(b, at)
			if err != nil {
				return in, err
			}
			if !ok {
				return in, fmt.Errorf(`%s: want its "priority": %s`, at, plan.PriorityNames)
			}
			in.blockers = append(in.blockers, blockerPriority{ref, p})
		}
	}
	if in.priority == "" && len(in.blockers) == 0 {
		return in, ops.Usage(name + `: give "priority", "blockers" or both`)
	}
	return in, nil
}

// txPlanRef loads a plan by its slug or ID.
func txPlanRef(ctx context.Context, tx *store.Tx, ref string) (plan.Document, error) {
	if !plan.ValidID(ref) {
		id, err := tx.PlanIDBySlug(ctx, ref)
		if errors.Is(err, store.ErrNotFound) {
			return plan.Document{}, fmt.Errorf("plan not found: %s", ref)
		}
		if err != nil {
			return plan.Document{}, err
		}
		ref = id
	}
	return ops.LoadPlan(ctx, tx, ref)
}

// requestTask finds a task of the plan to spin off, by its ID, its number, or <plan>:<number>.
func requestTask(doc plan.Document, ref string) (string, error) {
	if p, n, ok := strings.Cut(ref, ":"); ok {
		if p != doc.Plan.Slug && p != doc.Plan.ID {
			return "", fmt.Errorf("task %s isn't in plan %s", ref, doc.Plan.Slug)
		}
		ref = n
	}
	for _, t := range doc.Tasks {
		if t.ID == ref || t.Slug == ref {
			return t.ID, nil
		}
	}
	return "", fmt.Errorf("task not found: %s:%s", doc.Plan.Slug, ref)
}

// runCancelRequest takes back a request that isn't finished. What gad changed for it already stays: to put that back, undo.
func runCancelRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests cancel")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "requests cancel: want one <number>, such as 12")
	}
	return refsCommand(env, *dbPath, *dryRun, "request", pos[0], "to see it: gad requests get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			r, err := tx.CancelRequest(ctx, pos[0])
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// readOnly runs fn in a read transaction of the database at dbPath; errNoDB when there's none.
func readOnly(env Env, dbPath string, fn func(context.Context, *store.Tx) error) error {
	st, err := openExisting(env, dbPath)
	if err != nil {
		return err
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	return st.View(ctx, func(tx *store.Tx) error { return fn(ctx, tx) })
}

// readable refuses an update or an archive of a plan of another repo that has no checkout on this machine: gad serve
// here couldn't check it. A request in words goes ahead, and the agent says what it can't read.
func (env Env) readable(ctx context.Context, tx *store.Tx, kind, planID string) error {
	if kind != store.RequestUpdate && kind != store.RequestArchive {
		return nil
	}
	origin, err := tx.PlanOrigin(ctx, planID)
	if err != nil || origin.Repo == nil {
		return err
	}
	if env.Getwd != nil {
		// A plan first stored before its repo had a remote has the folder name.
		if wd, err := env.Getwd(); err == nil {
			if r := env.repoAt(wd); r.Name == *origin.Repo || r.Folder == *origin.Repo {
				return nil
			}
		}
	}
	if env.checkoutOf()(ctx, tx, origin) == "" {
		return fmt.Errorf("plan %s is of %s, which has no checkout on this machine: check it out, or ask where it is", origin.Slug, *origin.Repo)
	}
	return nil
}

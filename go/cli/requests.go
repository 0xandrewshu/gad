package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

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
	open := fs.Bool("open", false, "only the requests that aren't finished: queued, checking or waiting")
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
			if _, err := txPlan(ctx, tx, pos[0]); err != nil {
				return err
			}
		}
		all, err := tx.Requests(ctx)
		for _, r := range all {
			if *open && !store.OpenRequest(r.Status) || len(pos) == 1 && !slices.ContainsFunc(r.Plans, func(p store.RequestPlan) bool { return p.PlanID == pos[0] }) {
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
var requestFields = []string{"kind", "plans", "tasks", "title", "body", "check_only", "new_title"}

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
		return fail(env, "%v", err)
	}
	in, plans, tasks, err := decodeRequest(data)
	if err != nil {
		return fail(env, "requests create: %v", err)
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", plans[0], "to see it: gad requests list --open",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			for _, ref := range plans {
				doc, err := txPlanRef(ctx, tx, ref)
				if err != nil {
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
	o, err := decodeObject(data)
	if err != nil {
		return in, nil, nil, err
	}
	if err := o.checkKeys(requestFields...); err != nil {
		return in, nil, nil, err
	}
	var ok bool
	if in.Kind, ok, err = o.str("kind"); err != nil || !ok {
		return in, nil, nil, errors.Join(err, fmt.Errorf("kind is required: %s", strings.Join(store.RequestKinds, ", ")))
	}
	if plans, ok, err = o.list("plans"); err != nil || !ok || len(plans) == 0 {
		return in, nil, nil, errors.Join(err, errors.New("plans is required: the plan, or the plans to combine, by slug or ID"))
	}
	if tasks, _, err = o.list("tasks"); err != nil {
		return in, nil, nil, err
	}
	if in.Title, _, err = o.str("title"); err != nil {
		return in, nil, nil, err
	}
	if in.Body, _, err = o.nullable("body"); err != nil {
		return in, nil, nil, err
	}
	if in.NewTitle, _, err = o.nullable("new_title"); err != nil {
		return in, nil, nil, err
	}
	if raw, ok := o["check_only"]; ok {
		if err := json.Unmarshal(raw, &in.CheckOnly); err != nil {
			return in, nil, nil, errors.New("check_only: want true or false")
		}
	}
	return in, plans, tasks, nil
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
	return txPlan(ctx, tx, ref)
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
			r, err := tx.SetRequestStatus(ctx, pos[0], store.RequestCancelled, "")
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

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"gad/internal/ops"
	"gad/internal/store"
)

// The commands on a request that the page's buttons are: propose changes for the user to apply or discard, apply or
// discard them, reopen or retry a request, and take a plan off it. Each calls the store as the page's handler does.

// requestRef reads `<command> <number> [json]` and returns the number and the JSON object, if any.
func requestRef(env Env, name string, pos []string, takesJSON bool) (ref string, obj ops.Object, code int) {
	if len(pos) < 1 || len(pos) > 2 || len(pos) == 2 && !takesJSON {
		return "", nil, usageError(env, "%s: want one <number>, such as 12%s", name, map[bool]string{true: ", and a JSON object", false: ""}[takesJSON])
	}
	obj = ops.Object{}
	if takesJSON {
		data, _, err := readInput(env, argAt(pos, 1))
		if err != nil {
			return "", nil, failInput(env, err, `{"updated_at": "…"} as gad requests get prints it, inline or on stdin`)
		}
		if obj, err = ops.DecodeObject(data); err != nil {
			return "", nil, fail(env, "%s: %v", name, err)
		}
	}
	return pos[0], obj, ExitOK
}

// stampOf reads updated_at from obj: what the user's page shows, and a refusal if it moved. Empty when not given.
func stampOf(obj ops.Object, name string) (string, error) {
	if err := obj.CheckKeys("updated_at"); err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	v, _, err := obj.Str("updated_at")
	return v, err
}

// runApplyRequest carries out the changes a draft proposes. It is the user's act: an agent's session is refused, since an
// agent that applied its own proposal would make the proposal meaningless.
func runApplyRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests apply")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	ref, obj, code := requestRef(env, "requests apply", pos, true)
	if code != ExitOK {
		return code
	}
	at, err := stampOf(obj, "requests apply")
	if err != nil {
		return fail(env, "%v", err)
	}
	return refsCommand(env, *dbPath, *dryRun, "request", ref, "to see it: gad requests get "+ref,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			if !tx.ForUser() {
				return nil, errors.New("applying a proposal is the user's: they apply it on the page, or run this as themselves (GAD_SESSION=human in a shell with no agent in it)")
			}
			req, err := tx.Request(ctx, ref)
			if err != nil {
				return nil, err
			}
			if !req.Drafted() {
				return nil, fmt.Errorf("request %s is %s, with no drafts to apply", req.Slug, req.Status)
			}
			if err := (store.Stamps{UpdatedAt: req.UpdatedAt}).Unchanged(at); err != nil {
				return nil, fmt.Errorf("requests apply: updated_at: %w (read it again with gad requests get %s)", err, req.Slug)
			}
			r, err := tx.CarryOut(ctx, req.ID)
			if errors.Is(err, store.ErrPlansChanged) {
				return nil, errors.New("the plans changed since the check, so nothing was applied: check it again (gad requests retry)")
			}
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// runDiscardRequest drops a draft's changes, as they were when updated_at was read.
func runDiscardRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests discard")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	ref, obj, code := requestRef(env, "requests discard", pos, true)
	if code != ExitOK {
		return code
	}
	at, err := stampOf(obj, "requests discard")
	if err != nil {
		return fail(env, "%v", err)
	}
	return refsCommand(env, *dbPath, *dryRun, "request", ref, "to see it: gad requests get "+ref,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			req, err := tx.Request(ctx, ref)
			if err != nil {
				return nil, err
			}
			if req.Drafted() {
				if err := (store.Stamps{UpdatedAt: req.UpdatedAt}).Unchanged(at); err != nil {
					return nil, fmt.Errorf("requests discard: updated_at: %w (read it again with gad requests get %s)", err, req.Slug)
				}
			}
			r, err := tx.DiscardDrafts(ctx, req.ID)
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// simpleRequestCommand runs a store call on one request, as the page's button does, and prints the request.
func simpleRequestCommand(env Env, name string, args []string, fn func(*store.Tx, context.Context, string) (store.Request, error)) int {
	fs := newFlagSet(env, name)
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "%s: want one <number>, such as 12", strings.TrimPrefix(name, "gad "))
	}
	return refsCommand(env, *dbPath, *dryRun, "request", pos[0], "to see it: gad requests get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			r, err := fn(tx, ctx, pos[0])
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

func runReopenRequest(env Env, args []string) int {
	return simpleRequestCommand(env, "gad requests reopen", args, (*store.Tx).ReopenRequest)
}

func runRetryRequest(env Env, args []string) int {
	return simpleRequestCommand(env, "gad requests retry", args, (*store.Tx).RetryRequest)
}

// runUnlinkRequest takes a plan off a request.
func runUnlinkRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests unlink")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		return usageError(env, "requests unlink: want one <number> and one <plan>")
	}
	return refsCommand(env, *dbPath, *dryRun, "request", pos[0], "to see it: gad requests get "+pos[0],
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			r, err := tx.RemoveRequestPlan(ctx, pos[0], pos[1])
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// runProposeRequest keeps a list of changes for the user to apply or discard, as a draft request. Where the user's words
// asked for a change, the agent makes it itself; this is for the rest.
func runProposeRequest(env Env, args []string) int {
	fs := newFlagSet(env, "gad requests propose")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	const want = `a JSON object, inline or on stdin: {"changes": [...]}`
	if len(pos) > 1 {
		return usageError(env, "requests propose: want "+want)
	}
	data, _, err := readInput(env, argAt(pos, 0))
	if err != nil {
		return failInput(env, err, want)
	}
	in, err := decodePropose(string(data))
	if err != nil {
		return fail(env, "%v", err)
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", "", "to see it: gad requests list",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			for i, c := range in.Changes {
				for _, slug := range in.reliedOn(c) {
					if _, ok := in.Versions[slug]; !ok {
						return nil, fmt.Errorf("requests propose: changes[%d] (%s): it relies on plan %s: give its updated_at from before you read it (gad plans list), "+
							`"versions": {"%s": "<updated_at>"}, since it may have changed while you worked`, i, c.Op, slug, slug)
					}
				}
			}
			versions := map[string]string{}
			for _, slug := range in.plans() {
				id, err := tx.PlanIDBySlug(ctx, slug)
				if errors.Is(err, store.ErrNotFound) {
					return nil, fmt.Errorf("requests propose: plan not found: %s", slug)
				}
				if err != nil {
					return nil, err
				}
				if versions[id], err = tx.PlanVersion(ctx, id); err != nil {
					return nil, err
				}
				if v, ok := in.Versions[slug]; ok {
					versions[id] = v // as the agent read it: if it moved since, Apply asks for a check again
				}
			}
			body := strings.TrimSpace(in.Body)
			if body == "" {
				body = fmt.Sprintf("%d proposed by an agent.", len(in.Changes))
			}
			r, err := tx.ProposeDraft(ctx, store.Draft{Title: in.Title, Body: body, Changes: in.Changes, Versions: versions})
			if err != nil {
				return nil, err
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

type proposal struct {
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Changes  []store.Proposed  `json:"changes"`
	Versions map[string]string `json:"versions"`
}

func decodePropose(raw string) (proposal, error) {
	var in proposal
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, fmt.Errorf("requests propose: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return in, errors.New("requests propose: there's more after the JSON object: give one object, with every change in changes")
	}
	if len(in.Changes) == 0 {
		return in, errors.New("requests propose: give changes, a list of what to propose")
	}
	for i, c := range in.Changes {
		if !store.ValidOp(c.Op) {
			return in, fmt.Errorf("requests propose: changes[%d]: op %q isn't one of the changes a reply can list", i, c.Op)
		}
		if len(in.planOf(c)) == 0 {
			return in, fmt.Errorf("requests propose: changes[%d] (%s): name the plan it's about (plan, or question, as <plan>:<number>)", i, c.Op)
		}
		if c.Priority != "" || c.Op == "task_priority" {
			if _, err := store.ProposedPriority(c.Priority, c.Op != "task_priority"); err != nil {
				return in, fmt.Errorf("requests propose: changes[%d] (%s): %w", i, c.Op, err)
			}
		}
	}
	if strings.TrimSpace(in.Title) == "" {
		in.Title = fmt.Sprintf("Proposed by an agent: %d %s", len(in.Changes), map[bool]string{true: "change", false: "changes"}[len(in.Changes) == 1])
	}
	return in, nil
}

// planOf is the slugs of the plans a change is about.
func (in proposal) planOf(c store.Proposed) []string {
	var out []string
	for _, s := range []string{c.Plan, c.ToPlan} {
		if s != "" {
			out = append(out, s)
		}
	}
	if q, _, ok := strings.Cut(c.Question, ":"); ok && q != "" {
		out = append(out, q)
	}
	if a, _, ok := strings.Cut(c.Answer, ":"); ok && a != "" {
		out = append(out, a)
	}
	return out
}

// reliedOn is the slugs of the plans that relies_on names, as <plan>:<number or section>. A number or a section alone is in
// a plan the change is about, so it names those.
func (in proposal) reliedOn(c store.Proposed) []string {
	var out []string
	for _, ref := range c.ReliesOn {
		if s, _, ok := strings.Cut(strings.TrimSpace(ref), ":"); ok && s != "" {
			out = append(out, s)
		} else if s != "" {
			out = append(out, in.planOf(c)...)
		}
	}
	return out
}

// plans is the slugs of every plan the changes are about or rely on (relies_on), sorted. A relied-on plan counts as one
// they're about: when it moves after the proposal, Apply asks for a check again.
func (in proposal) plans() []string {
	seen := map[string]bool{}
	for _, c := range in.Changes {
		for _, s := range in.planOf(c) {
			seen[s] = true
		}
		for _, s := range in.reliedOn(c) {
			seen[s] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

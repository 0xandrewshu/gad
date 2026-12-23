package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The plans, changes and workspaces endpoints.

// v1PlanRoutes adds them to mux.
func (c Config) v1PlanRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/plans", c.v1ListPlans)
	mux.HandleFunc("GET /api/v1/search", c.v1SearchPlans)
	mux.HandleFunc("GET /api/v1/plans/{plan}/markdown", c.v1RenderPlan)
	mux.HandleFunc("GET /api/v1/changes", c.v1ListChanges)
	mux.HandleFunc("GET /api/v1/workspaces", c.v1Workspaces)
	mux.HandleFunc("GET /api/v1/workspaces/{refs}", c.v1Workspaces)
	mux.HandleFunc("POST /api/v1/plans", c.v1CreatePlan)
	mux.HandleFunc("PATCH /api/v1/plans/{plan}", c.v1UpdatePlan)
	mux.HandleFunc("POST /api/v1/plans/{plan}/replace", c.v1ReplaceText)
	mux.HandleFunc("POST /api/v1/changes/undo", c.v1UndoChanges)
}

// form parses a call's query, answering a bad one; it reports whether to go on.
func form(w http.ResponseWriter, r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return false
	}
	return true
}

// stderrLine adds a line the command prints on stderr to the answer, if there is one.
func stderrLine(w http.ResponseWriter, line string) {
	if line != "" {
		w.Header().Add(StderrHeader, strconv.Quote(line))
	}
}

// GET /api/v1/plans?status=&stale_days=&stale=1&repo=…&tag=…&not_tag=…&priority=…&review=: gad plans list. The client sends the repos to keep (its cwd's,
// or none with --all-repos) and the stale threshold of its config.
func (c Config) v1ListPlans(w http.ResponseWriter, r *http.Request) {
	if !form(w, r) {
		return
	}
	days, err := strconv.Atoi(r.Form.Get("stale_days"))
	if err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: "stale_days: want a number of days", Exit: 2})
		return
	}
	in := ops.PlansListInput{
		Repos: r.Form["repo"], Status: r.Form.Get("status"), StaleDays: days, StaleOnly: r.Form.Get("stale") == "1",
		Tags: r.Form["tag"], NotTags: r.Form["not_tag"], Priorities: r.Form["priority"], Review: r.Form.Get("review"),
	}
	if err := ops.CheckReviewFilter(in.Review, "review"); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	viewV1(c, w, r, func(*ops.Lookup) (ops.PlansListInput, error) { return in, nil }, ops.ListPlans,
		func(out io.Writer, res ops.PlansListOut) error {
			stderrLine(w, res.Note)
			return plan.EncodeList(out, res.List)
		})
}

// GET /api/v1/search?q=&plan=&plan_status=&limit=&repo=…: gad plans search.
func (c Config) v1SearchPlans(w http.ResponseWriter, r *http.Request) {
	if !form(w, r) {
		return
	}
	limit, err := strconv.Atoi(r.Form.Get("limit"))
	if err != nil || limit < 0 {
		writeValue(w, http.StatusBadRequest, V1Error{Error: "limit: want 0 or more", Exit: 2})
		return
	}
	in := ops.SearchInput{Text: r.Form.Get("q"), PlanStatus: r.Form.Get("plan_status"), Repos: r.Form["repo"], Limit: limit}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.SearchInput, error) {
		if p := r.Form.Get("plan"); p != "" {
			// One that names no plan stays as given, for the search's own message.
			if id, err := lk.Ref("plan", p); err == nil {
				p = id
			} else if !errors.Is(err, ops.ErrNotFound) {
				return in, err
			}
			in.IDs = []string{p}
		}
		return in, nil
	}, ops.SearchPlans,
		func(out io.Writer, f ops.Found) error {
			stderrLine(w, f.LimitNote(limit))
			return encodeJSON(out, f)
		})
}

// GET /api/v1/plans/{plan}/markdown?section=&as_of=<change>: gad plans render, for a stored plan.
func (c Config) v1RenderPlan(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	if asOf := r.FormValue("as_of"); asOf != "" {
		w.Header().Set(AsOfHeader, asOf)
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.RenderInput, error) {
		id, err := lk.Ref("plan", r.PathValue("plan"))
		return ops.RenderInput{ID: id, Section: r.FormValue("section"), AsOf: r.FormValue("as_of")}, err
	}, ops.RenderPlan, func(out io.Writer, md []byte) error { _, err := out.Write(md); return err })
}

// GET /api/v1/changes?plan=&session=&workspace=&machine=&branch=&commit=&agent=&host=&user=: gad changes list. A
// session given, even "", is --session.
func (c Config) v1ListChanges(w http.ResponseWriter, r *http.Request) {
	if !form(w, r) {
		return
	}
	f := r.Form
	_, bySession := f["session"]
	in := ops.ChangesInput{
		PlanID: f.Get("plan"), Session: f.Get("session"), BySession: bySession, Workspace: f.Get("workspace"),
		Machine: f.Get("machine"), Branch: f.Get("branch"), Commit: f.Get("commit"), Agent: f.Get("agent"),
		Host: f.Get("host"), User: f.Get("user"),
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.ChangesInput, error) {
		err := planID(lk, &in.PlanID) // before in is returned: Go doesn't order a variable's read against a call in one return
		return in, err
	}, ops.ListChanges,
		func(out io.Writer, l ops.ChangeList) error { return encodeJSON(out, l) })
}

// GET /api/v1/workspaces?repo=…, or /api/v1/workspaces/{refs}, joined with commas: gad workspaces list and get. A
// workspace comes without exists, which only its machine can look at: the client adds it.
func (c Config) v1Workspaces(w http.ResponseWriter, r *http.Request) {
	if !form(w, r) {
		return
	}
	refs := refList(r, "refs")
	in := ops.WorkspacesInput{Refs: refs, Repos: r.Form["repo"]}
	viewV1(c, w, r, func(*ops.Lookup) (ops.WorkspacesInput, error) { return in, nil }, ops.Workspaces,
		func(out io.Writer, ws []store.Workspace) error {
			if len(refs) == 1 {
				return encodeJSON(out, map[string]any{"workspace": ws[0]})
			}
			if ws == nil {
				ws = []store.Workspace{}
			}
			return encodeJSON(out, map[string]any{"workspaces": ws})
		})
}

// POST /api/v1/plans?from=markdown|title|document: gad plans create. The client sends the whole new plan document, made
// from what it was given (markdown, a header object or a document to fill in), which needs no database; from says
// which, for the hints and the summary. The plan is from the repo, branch and checkout Gad-Where names.
func (c Config) v1CreatePlan(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, _ *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		from := r.FormValue("from")
		name := inputName(r)
		if from == "markdown" {
			name = "<stdin>"
		}
		doc, err := plan.Decode(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		where, _ := WhereOf(r)
		in := ops.NewPlanInput{
			Doc: doc, Name: name, From: from, DryRun: r.FormValue("dry_run") == "1",
			Origin: ops.Origin{Repo: where.Repo, Branch: where.Branch, Directory: where.Directory},
		}
		res, err := ops.CreateNewPlan(ctx, tx, c.deps(), in)
		if err != nil {
			return nil, err
		}
		return []string{res.Summary}, plan.Encode(out, res.Doc)
	})
}

// PATCH /api/v1/plans/{plan}: gad plans update, with a whole plan document or header fields.
func (c Config) v1UpdatePlan(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		id, err := lk.Ref("plan", r.PathValue("plan"))
		if err != nil {
			return nil, err
		}
		res, err := ops.UpdatePlan(ctx, tx, c.deps(), ops.UpdatePlanInput{ID: id, Data: body, Name: inputName(r)})
		if err != nil {
			return nil, err
		}
		var stderr []string
		if res.Summary != "" {
			stderr = []string{res.Summary}
		}
		return stderr, plan.Encode(out, res.Doc)
	})
}

// POST /api/v1/plans/{plan}/replace?all=1, with {"old": …, "new": …}: gad plans replace.
func (c Config) v1ReplaceText(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
		id, err := lk.Ref("plan", r.PathValue("plan"))
		if err != nil {
			return nil, err
		}
		old, text, err := ops.ParseReplace(body, inputName(r))
		if err != nil {
			return nil, err
		}
		in := ops.ReplaceInput{PlanID: id, Old: old, New: text, All: r.FormValue("all") == "1", DryRun: r.FormValue("dry_run") == "1"}
		res, err := ops.ReplaceText(ctx, tx, c.deps(), in)
		if err != nil {
			return nil, err
		}
		return []string{res.Summary}, encodeJSON(out, res.Replaced)
	})
}

// POST /api/v1/changes/undo?change=…&of_session=&plan=&request=&resolve=: gad changes undo. What it undid goes on
// stderr after the output, as the command prints it.
func (c Config) v1UndoChanges(w http.ResponseWriter, r *http.Request) {
	c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, _ *ops.Lookup, _ []byte, out *bytes.Buffer) ([]string, error) {
		if err := r.ParseForm(); err != nil {
			return nil, ops.Usage(err.Error())
		}
		f := r.Form
		in := ops.UndoInput{IDs: f["change"], Session: f.Get("of_session"), Plan: f.Get("plan"), Request: f.Get("request"), Resolve: store.UndoResolve(f.Get("resolve"))}
		if err := planID(ops.InTx(ctx, tx), &in.Plan); err != nil {
			return nil, err
		}
		res, err := ops.UndoChanges(ctx, tx, c.deps(), in)
		if err != nil {
			return nil, err
		}
		return []string{strings.TrimSuffix(ops.UndoSummary(res, f.Get("dry_run") == "1"), "\n")}, encodeJSON(out, res)
	})
}

// planID resolves a plan reference in place. An ID stays as it is, so a deleted plan's history can still be read.
func planID(lk *ops.Lookup, ref *string) (err error) {
	if *ref != "" && !plan.ValidID(*ref) {
		*ref, err = lk.Ref("plan", *ref)
	}
	return err
}

package api

import (
	"errors"
	"net/http"
	"strings"

	"gad/internal/store"
)

// POST /api/undo: the Activity page's Undo, for one entry or a whole session. With dry_run it
// says what would change, or what's in the way, and saves nothing. Each undo is saved as a request of kind undo, done in the
// same transaction. When later work is in the way, nothing is saved, and the page gives the command for an agent.

// UndoInput is the body: the changes of the entries to undo, or a session's, in one plan or ("") in every plan.
type UndoInput struct {
	Changes []string `json:"changes"`
	Session string   `json:"session"`
	Plan    string   `json:"plan"`  // with session: the plan's slug
	Title   string   `json:"title"` // the request's, such as "Undo: Deleted 3.3 Show older replies"
	DryRun  bool     `json:"dry_run"`
}

// Undone is the answer. Result is nil when later work is in the way, and Conflicts lists it. Request is the undo's request,
// and nil in a dry run.
type Undone struct {
	Result    *store.UndoResult    `json:"result"`
	Conflicts []store.UndoConflict `json:"conflicts"`
	Command   string               `json:"command"` // the same undo as a gad command
	Request   *store.Request       `json:"request"`
	CanAsk    bool                 `json:"can_ask"` // an agent can be asked to undo it, when later work is in the way
}

// canAsk says whether gad serve can start an agent to undo: Claude Code is installed, and gad knows the checkout.
func (c Config) canAsk() bool {
	return c.Agents != nil && c.Agents.Runner.Installed() && c.Agents.Dir != ""
}

// askUndo is POST /api/undo/ask: {"changes", "title"}. Later work is in the way, so an agent is asked to undo them,
// with a request of kind undo.
func (c Config) askUndo(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Changes []string `json:"changes"`
		Title   string   `json:"title"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if len(in.Changes) == 0 {
		writeError(w, http.StatusBadRequest, "want changes")
		return
	}
	if !c.canAsk() {
		writeError(w, http.StatusConflict, "no agent can be started here: run the command in the dialog instead")
		return
	}
	var made store.Request
	err := c.Store.Update(r.Context(), func(tx *store.Tx) (err error) {
		if made, err = tx.AskUndo(r.Context(), in.Changes, strings.TrimSpace(in.Title)); err != nil {
			return refuse(http.StatusConflict, "%v", err)
		}
		return nil
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusCreated, map[string]any{"request": made})
}

func (c Config) undo(w http.ResponseWriter, r *http.Request) {
	var in UndoInput
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if (len(in.Changes) == 0) == (in.Session == "") {
		writeError(w, http.StatusBadRequest, "want changes, or a session")
		return
	}
	out := Undone{Conflicts: []store.UndoConflict{}, Command: undoCommand(in), CanAsk: c.canAsk()}
	run := c.Store.Update
	if in.DryRun {
		run = c.Store.DryRun
	}
	err := run(r.Context(), func(tx *store.Tx) error {
		ids := in.Changes
		if in.Session != "" {
			planID := ""
			if in.Plan != "" {
				id, err := tx.PlanIDBySlug(r.Context(), in.Plan)
				if errors.Is(err, store.ErrNotFound) {
					return refuse(http.StatusNotFound, "no plan %q", in.Plan)
				}
				if err != nil {
					return err
				}
				planID = id
			}
			var err error
			if ids, err = tx.SessionUndoable(r.Context(), in.Session, planID); err != nil {
				return refuse(http.StatusConflict, "%v", err)
			}
		}
		res, req, err := tx.UndoRequest(r.Context(), ids, store.UndoStop, strings.TrimSpace(in.Title))
		var conflicts *store.UndoError
		if errors.As(err, &conflicts) {
			out.Conflicts = conflicts.Conflicts
			if in.DryRun {
				return nil
			}
			return refuse(http.StatusConflict, "%v", err)
		}
		if err != nil {
			return refuse(http.StatusConflict, "%v", err)
		}
		out.Result = &res
		if !in.DryRun {
			out.Request = &req
		}
		return nil
	})
	var no refusal
	switch {
	case errors.As(err, &no) && no.status == http.StatusConflict:
		writeValue(w, no.status, struct {
			Error string `json:"error"`
			Undone
		}{no.msg, out})
	case err != nil:
		writeRefusal(w, err, Page{})
	default:
		if in.DryRun && out.Result != nil {
			out.Result.ChangeID, out.Result.Request = "", "" // rolled back
		}
		writeValue(w, http.StatusOK, out)
	}
}

// undoCommand is the undo as a gad command, for an agent to run when later work is in the way.
func undoCommand(in UndoInput) string {
	if in.Session != "" {
		return strings.TrimSpace("gad changes undo " + in.Plan + " --of-session " + in.Session)
	}
	return "gad changes undo " + strings.Join(in.Changes, " ")
}

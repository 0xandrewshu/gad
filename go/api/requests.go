package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Requests on the page. A check's questions are issues: comments on the request, which
// the user answers as they click, as in the Blockers tab. Once every issue has an answer, "Submit to agent" checks again.

// RequestPage is a request with what was said on it.
type RequestPage struct {
	Request  store.Request          `json:"request"`
	Comments []plan.Comment         `json:"comments"` // oldest first: checks, issues, answers and steps
	Issues   []store.Issue          `json:"issues"`   // the blockers, as the page showed them first
	Blockers []store.RequestBlocker `json:"blockers"`
	Open     int                    `json:"open"`       // issues without an answer
	Changes  []string               `json:"changes"`    // what gad changed for it that's still in effect: what Undo takes back
	UndoneBy string                 `json:"undone_by"`  // the request whose undo took it back, or ""
	UndoAsk  string                 `json:"undo_asked"` // an open request to undo it, or ""
	// The Request tab.
	Counts    RequestCounts  `json:"counts"`
	Lead      string         `json:"lead"`
	Messages  []Message      `json:"messages"` // newest first
	Groups    []BlockerGroup `json:"groups"`
	Artifacts []PageArtifact `json:"artifacts"`
}

// ListedRequest is a request in the list, with how many issues it has and how many are open.
type ListedRequest struct {
	store.Request
	Issues       int    `json:"issues"`
	Open         int    `json:"open"`
	OpenBlockers int    `json:"open_blockers"` // the ones not settled yet, whoever's turn it is, as on GET /api/plans; 0 once it's finished
	UndoneBy     string `json:"undone_by"`     // the request whose undo took it back, or ""
}

// listRequests is GET /api/requests: every request, by number, with its issues counted.
func (c Config) listRequests(w http.ResponseWriter, r *http.Request) {
	all := []ListedRequest{}
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		rs, err := tx.Requests(r.Context())
		if err != nil {
			return err
		}
		for _, x := range rs {
			l := ListedRequest{Request: x}
			if x.Status == store.StatusDone {
				if l.UndoneBy, err = tx.UndoneBy(r.Context(), x.ID); err != nil {
					return err
				}
			}
			if store.OpenRequest(x.Status) {
				blockers, err := tx.RequestBlockers(r.Context(), x.ID) // its issues are its blockers
				if err != nil {
					return err
				}
				for _, b := range blockers {
					if b.Open() {
						l.OpenBlockers++
					}
					if x.Status == store.StatusReview {
						continue
					}
					l.Issues++
					if b.Status == store.StatusOpen { // not one sent back: that's with an agent
						l.Open++
					}
				}
			}
			all = append(all, l)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string]any{"requests": all})
}

// createRequest is POST /api/requests: {"kind", "plans", "tasks", "body", "check_only", "new_title", "folders", "priority"}, with plans by slug
// and tasks by number, as the Plans page's dialogs make them. One request: the page sends one for each plan to close.
func (c Config) createRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string        `json:"kind"` // "" for the kind of the action
		Action    *string       `json:"action"`
		Title     string        `json:"title"`
		Plans     []string      `json:"plans"`
		Tasks     []string      `json:"tasks"`
		Body      *string       `json:"body"`
		CheckOnly bool          `json:"check_only"`
		NewTitle  *string       `json:"new_title"`
		Folders   []string      `json:"folders"`
		Priority  plan.Priority `json:"priority"` // "" for medium
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if in.Priority != "" {
		if err := checkPriority(in.Priority); err != nil {
			writeRefusal(w, err, Page{})
			return
		}
	}
	var made store.Request
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		n := store.NewRequest{Kind: in.Kind, Title: strings.TrimSpace(in.Title), Action: in.Action, CheckOnly: in.CheckOnly, NewTitle: in.NewTitle, Priority: in.Priority}
		for _, f := range in.Folders {
			folder, err := Folder(f)
			if err != nil {
				return refuse(http.StatusBadRequest, "%v", err)
			}
			n.Folders = append(n.Folders, folder)
		}
		if in.Body != nil && strings.TrimSpace(*in.Body) != "" {
			b := strings.TrimSpace(*in.Body)
			n.Body = &b
		}
		if n.Kind == "" && n.Action != nil {
			n.Kind = store.KindOfAction(*n.Action)
		}
		for i, slug := range in.Plans {
			id, err := tx.PlanIDBySlug(r.Context(), slug)
			if errors.Is(err, store.ErrNotFound) {
				return refuse(http.StatusNotFound, "no plan %s", slug)
			}
			if err != nil {
				return err
			}
			n.Plans = append(n.Plans, id)
			if err := c.readable(r.Context(), tx, n.Kind, id); err != nil {
				return err
			}
			if i > 0 || len(in.Tasks) == 0 {
				continue
			}
			doc, err := tx.LoadByID(r.Context(), id)
			if err != nil {
				return err
			}
			for _, t := range in.Tasks {
				i := slices.IndexFunc(doc.Tasks, func(x plan.Task) bool { return x.Slug == t })
				if i < 0 {
					return refuse(http.StatusNotFound, "no task %s:%s", slug, t)
				}
				n.Tasks = append(n.Tasks, doc.Tasks[i].ID)
			}
		}
		var err error
		if made, err = tx.CreateRequest(r.Context(), n); err != nil {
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

// requestIn is the body of a request's action: the request's updated_at as the page showed it, which apply and discard
// require, so they act on the drafts the user saw and not on ones a later check put in their place.
type requestIn struct {
	UpdatedAt string `json:"updated_at"`
}

// requestAction is POST /api/requests/{number}/cancel, /reopen, /retry ("Try again"), /apply, /discard or /plans/{plan}/remove.
func (c Config) requestAction(do func(*store.Tx, *http.Request, requestIn) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in requestIn
		if err := readBody(w, r, &in); err != nil {
			writeRefusal(w, err, Page{})
			return
		}
		var p RequestPage
		err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
			var refused refusal
			if err := do(tx, r, in); errors.Is(err, store.ErrNotFound) {
				return refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
			} else if errors.As(err, &refused) {
				return err
			} else if err != nil {
				return refuse(http.StatusConflict, "%v", err)
			}
			var err error
			p, err = requestPage(r, tx)
			return err
		})
		if err != nil {
			writeRefusal(w, err, Page{})
			return
		}
		writeValue(w, http.StatusOK, p)
	}
}

func reopenRequest(tx *store.Tx, r *http.Request, _ requestIn) error {
	_, err := tx.ReopenRequest(r.Context(), r.PathValue("number"))
	return err
}

// cancelRequest drops a request. One that holds drafts is dropped only as the page showed it, as discard does: a check may
// have drafted them since, and the user was never asked about losing them.
func cancelRequest(tx *store.Tx, r *http.Request, in requestIn) error {
	req, err := tx.Request(r.Context(), r.PathValue("number"))
	if err != nil {
		return err
	}
	if req.HoldsDrafts() {
		if err := unchanged(req.UpdatedAt, in.UpdatedAt, "request"); err != nil {
			return err
		}
	}
	_, err = tx.CancelRequest(r.Context(), req.ID)
	return err
}

// removeRequestPlan takes a plan off a request.
func removeRequestPlan(tx *store.Tx, r *http.Request, _ requestIn) error {
	// A request that isn't there is a 404; a plan it isn't about is not.
	if _, err := tx.Request(r.Context(), r.PathValue("number")); err != nil {
		return err
	}
	_, err := tx.RemoveRequestPlan(r.Context(), r.PathValue("number"), r.PathValue("plan"))
	return err
}

// applyDrafts carries out a draft's changes. When its plans changed since the check, nothing changes, and the page
// offers to check it again (retry).
func applyDrafts(tx *store.Tx, r *http.Request, in requestIn) error {
	req, err := tx.Request(r.Context(), r.PathValue("number"))
	if err != nil {
		return err
	}
	if !req.Drafted() {
		return fmt.Errorf("request %s is %s, with no drafts to apply", req.Slug, req.Status)
	}
	if err := unchanged(req.UpdatedAt, in.UpdatedAt, "request"); err != nil {
		return err
	}
	_, err = tx.CarryOut(r.Context(), req.ID)
	if errors.Is(err, store.ErrPlansChanged) {
		return errors.New("the plans changed since the check, so nothing was applied: check it again")
	}
	return err
}

// discardDrafts drops a draft's changes, those the page showed.
func discardDrafts(tx *store.Tx, r *http.Request, in requestIn) error {
	req, err := tx.Request(r.Context(), r.PathValue("number"))
	if err != nil {
		return err
	}
	if req.Drafted() {
		if err := unchanged(req.UpdatedAt, in.UpdatedAt, "request"); err != nil {
			return err
		}
	}
	_, err = tx.DiscardDrafts(r.Context(), req.ID)
	return err
}

func retryRequest(tx *store.Tx, r *http.Request, _ requestIn) error {
	_, err := tx.RetryRequest(r.Context(), r.PathValue("number"))
	return err
}

// getRequest is GET /api/requests/{number}.
func (c Config) getRequest(w http.ResponseWriter, r *http.Request) {
	var p RequestPage
	err := c.Store.View(r.Context(), func(tx *store.Tx) (err error) { p, err = requestPage(r, tx); return err })
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, p)
}

func requestPage(r *http.Request, tx *store.Tx) (RequestPage, error) {
	var p RequestPage
	var err error
	if p.Request, err = tx.Request(r.Context(), r.PathValue("number")); errors.Is(err, store.ErrNotFound) {
		return p, refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
	} else if err != nil {
		return p, err
	}
	if p.Comments, err = tx.RequestComments(r.Context(), p.Request.ID); err != nil {
		return p, err
	}
	if p.Issues, err = tx.Issues(r.Context(), p.Request.ID); err != nil {
		return p, err
	}
	if p.Blockers, err = tx.RequestBlockers(r.Context(), p.Request.ID); err != nil {
		return p, err
	}
	if p.Issues == nil {
		p.Issues = []store.Issue{}
	}
	for _, x := range p.Issues {
		if x.Status == store.StatusOpen {
			p.Open++
		}
	}
	if p.Changes, err = tx.RequestChanges(r.Context(), p.Request.ID); err != nil {
		p.Changes = []string{} // it changed nothing, or that's undone
	}
	if p.UndoneBy, err = tx.UndoneBy(r.Context(), p.Request.ID); err != nil {
		return p, err
	}
	asked, err := tx.UndoAsked(r.Context())
	if err != nil {
		return p, err
	}
	for _, id := range p.Changes {
		if n := asked[id]; n != "" {
			p.UndoAsk = n
		}
	}
	return p, fillPage(r.Context(), tx, &p)
}

// optionRe is an option of an issue, as readCheck writes it: "- A: Close anyway".
var optionRe = regexp.MustCompile(`(?m)^- ([A-Za-z0-9]+): (.+)$`)

// answerIssue is POST /api/requests/{number}/blockers/{id}/answer (or the older .../issues/{id}/answer), with an option's
// key and a comment, or either: it's saved as "A: Close anyway. <comment>", as an answer in the Blockers tab is. An action
// takes the comment alone, as what the user did. Answering again changes the answer.
func (c Config) answerIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Option  string `json:"option"`
		Comment string `json:"comment"`
	}
	c.requestWrite(w, r, &in, func(tx *store.Tx, req store.Request, b store.RequestBlocker) error {
		body := strings.Join(strings.Fields(in.Comment), " ")
		if in.Option != "" {
			body = ""
			for _, m := range optionRe.FindAllStringSubmatch(deref(b.Body), -1) {
				if m[1] == in.Option {
					body = strings.TrimSpace(m[1] + ": " + strings.TrimSuffix(m[2], ".") + ". " + strings.Join(strings.Fields(in.Comment), " "))
				}
			}
			if body == "" {
				return refuse(http.StatusBadRequest, "%s has no option %q", b.Slug, in.Option)
			}
		}
		_, err := tx.AnswerRequestBlocker(r.Context(), req.ID, b.ID, body)
		return err
	})
}

// sendBackRequestBlocker is POST /api/requests/{number}/blockers/{id}/send_back, with what to clarify or change, or
// with other, what to do instead of deciding it ("Something else instead"): the blocker goes to the agent at the next
// check.
func (c Config) sendBackRequestBlocker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Comment string `json:"comment"`
		Other   bool   `json:"other"`
	}
	c.requestWrite(w, r, &in, func(tx *store.Tx, req store.Request, b store.RequestBlocker) error {
		body := in.Comment
		if in.Other {
			line, _, err := mdplan.OtherLine(body)
			if err != nil {
				return refuse(http.StatusBadRequest, "%s", err)
			}
			body = line
		}
		_, err := tx.SendBackRequestBlocker(r.Context(), req.ID, b.ID, body)
		return err
	})
}

// commentRequestBlocker is POST /api/requests/{number}/blockers/{id}/comments: a comment on a request's blocker, or a
// reply to one on it.
func (c Config) commentRequestBlocker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body     string `json:"body"`
		ParentID string `json:"parent_id"`
	}
	c.requestWrite(w, r, &in, func(tx *store.Tx, req store.Request, b store.RequestBlocker) error {
		said := c.User
		said.BlockerID, said.ParentID, said.Kind, said.Body = plan.NullID(b.ID), plan.NullID(in.ParentID), plan.CommentPlain, strings.TrimSpace(in.Body)
		if said.Body == "" {
			return refuse(http.StatusBadRequest, "write a comment")
		}
		_, err := tx.AddComment(r.Context(), said)
		return err
	})
}

// requestWrite reads the body into in, finds the request and its blocker {id} (an ID or B2), runs fn, and answers with the
// request's page. A refusal of the store's is a conflict.
func (c Config) requestWrite(w http.ResponseWriter, r *http.Request, in any, fn func(*store.Tx, store.Request, store.RequestBlocker) error) {
	if err := readBody(w, r, in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	var p RequestPage
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		req, err := tx.Request(r.Context(), r.PathValue("number"))
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
		}
		if err != nil {
			return err
		}
		b, err := tx.RequestBlocker(r.Context(), req.ID, r.PathValue("id"))
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "request %s has no blocker %s", req.Slug, r.PathValue("id"))
		}
		if err != nil {
			return err
		}
		if err := fn(tx, req, b); err != nil {
			var why refusal
			if errors.As(err, &why) {
				return err
			}
			return refuse(http.StatusConflict, "%v", err)
		}
		p, err = requestPage(r, tx)
		return err
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, p)
}

// submitRequest is POST /api/requests/{number}/submit: "Submit to agent", once every issue has an answer.
func (c Config) submitRequest(w http.ResponseWriter, r *http.Request) {
	if err := readBody(w, r, &struct{}{}); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	var p RequestPage
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		if _, err := tx.ResubmitRequest(r.Context(), r.PathValue("number")); errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
		} else if err != nil {
			return refuse(http.StatusConflict, "%v", err)
		}
		var err error
		p, err = requestPage(r, tx)
		return err
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, p)
}

// readable refuses an update or an archive of a plan whose repo has no checkout on this machine: no agent here could
// check it. A request in words goes ahead, and the agent says what it can't read.
func (c Config) readable(ctx context.Context, tx *store.Tx, kind, planID string) error {
	if kind != store.RequestUpdate && kind != store.RequestArchive || c.Agents == nil || !c.Agents.reads() {
		return nil
	}
	origin, err := tx.PlanOrigin(ctx, planID)
	if err != nil {
		return err
	}
	if origin.Repo != nil && c.Agents.checkout(ctx, tx, origin) == "" {
		return refuse(http.StatusConflict, "plan %s is of %s, which has no checkout on this machine: check it out, or run gad serve where it is", origin.Slug, *origin.Repo)
	}
	return nil
}

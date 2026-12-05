package api

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// Requests on the page. A check's questions are issues: comments on the request, which
// the user answers as they click, as in the Blockers tab. Once every issue has an answer, "Submit to agent" checks again.

// RequestPage is a request with what was said on it.
type RequestPage struct {
	Request  store.Request  `json:"request"`
	Comments []plan.Comment `json:"comments"` // oldest first: checks, issues, answers and steps
	Issues   []store.Issue  `json:"issues"`
	Open     int            `json:"open"`       // issues without an answer
	Changes  []string       `json:"changes"`    // what gad changed for it that's still in effect: what Undo takes back
	UndoneBy string         `json:"undone_by"`  // the request whose undo took it back, or ""
	UndoAsk  string         `json:"undo_asked"` // an open request to undo it, or ""
}

// ListedRequest is a request in the list, with how many issues it has and how many are open.
type ListedRequest struct {
	store.Request
	Issues   int    `json:"issues"`
	Open     int    `json:"open"`
	UndoneBy string `json:"undone_by"` // the request whose undo took it back, or ""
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
			if x.Status == store.RequestDone {
				if l.UndoneBy, err = tx.UndoneBy(r.Context(), x.ID); err != nil {
					return err
				}
			}
			if x.Status == store.RequestWaiting {
				issues, err := tx.Issues(r.Context(), x.ID)
				if err != nil {
					return err
				}
				l.Issues = len(issues)
				for _, i := range issues {
					if i.Answer == nil {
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

// createRequest is POST /api/requests: {"kind", "plans", "tasks", "body", "check_only", "new_title"}, with plans by slug
// and tasks by number, as the Plans page's dialogs make them. One request: the page sends one for each plan to close.
func (c Config) createRequest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Kind      string   `json:"kind"`
		Plans     []string `json:"plans"`
		Tasks     []string `json:"tasks"`
		Body      *string  `json:"body"`
		CheckOnly bool     `json:"check_only"`
		NewTitle  *string  `json:"new_title"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	var made store.Request
	err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
		n := store.NewRequest{Kind: in.Kind, CheckOnly: in.CheckOnly, NewTitle: in.NewTitle}
		if in.Body != nil && strings.TrimSpace(*in.Body) != "" {
			b := strings.TrimSpace(*in.Body)
			n.Body = &b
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

// requestAction is POST /api/requests/{number}/cancel or /retry ("Try again").
func (c Config) requestAction(do func(*store.Tx, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readBody(w, r, &struct{}{}); err != nil {
			writeRefusal(w, err, Page{})
			return
		}
		var p RequestPage
		err := c.Store.Update(r.Context(), func(tx *store.Tx) error {
			if err := do(tx, r); errors.Is(err, store.ErrNotFound) {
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
}

func cancelRequest(tx *store.Tx, r *http.Request) error {
	_, err := tx.SetRequestStatus(r.Context(), r.PathValue("number"), store.RequestCancelled, "")
	return err
}

func retryRequest(tx *store.Tx, r *http.Request) error {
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
	if p.Issues == nil {
		p.Issues = []store.Issue{}
	}
	for _, x := range p.Issues {
		if x.Answer == nil {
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
	for _, id := range p.Changes {
		if n := asked[id]; n != "" {
			p.UndoAsk = n
		}
	}
	return p, err
}

// optionRe is an option of an issue, as readCheck writes it: "- A: Close anyway".
var optionRe = regexp.MustCompile(`(?m)^- ([A-Za-z0-9]+): (.+)$`)

// answerIssue is POST /api/requests/{number}/issues/{id}/answer, with an option's key and a comment, or either: it's saved
// as "A: Close anyway. <comment>", as an answer in the Blockers tab is. Answering again changes the answer.
func (c Config) answerIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Option  string `json:"option"`
		Comment string `json:"comment"`
	}
	if err := readBody(w, r, &in); err != nil {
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
		issues, err := tx.Issues(r.Context(), req.ID)
		if err != nil {
			return err
		}
		var body string
		for _, x := range issues {
			if x.ID != r.PathValue("id") {
				continue
			}
			comment := strings.Join(strings.Fields(in.Comment), " ")
			if in.Option == "" {
				body = comment
				break
			}
			for _, m := range optionRe.FindAllStringSubmatch(x.Body, -1) {
				if m[1] == in.Option {
					body = strings.TrimSpace(m[1] + ": " + strings.TrimSuffix(m[2], ".") + ". " + comment)
				}
			}
			if body == "" {
				return refuse(http.StatusBadRequest, "issue has no option %q", in.Option)
			}
		}
		if _, err := tx.AnswerIssue(r.Context(), req.ID, r.PathValue("id"), body); errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "%v", err)
		} else if err != nil {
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

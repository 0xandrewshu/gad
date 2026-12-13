package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The page's writes: the user's answers to what a plan waits on. Each one checks and saves in one
// transaction, and answers with the plan as it is then, so the page needs no second request.

const maxBody = 64 << 10

// refusal is an answer that isn't saved. One that's a conflict (409) is sent with the plan as it is
// now, since the page showed something else.
type refusal struct {
	status int
	msg    string
}

func (r refusal) Error() string { return r.msg }

func refuse(status int, format string, a ...any) error {
	return refusal{status, fmt.Sprintf(format, a...)}
}

// answerQuestion is POST /api/plans/{slug}/questions/{number}/answer. option is an option's key,
// mdplan.OptionNew, OptionClarify, OptionOther or OptionReset, or "" when the question has no options; updated_at is
// the question's, as read. started has the numbers of the tasks that rely on the saved answer and that the
// user knows have started: an answer isn't replaced under any other, since its agent isn't told.
func (c Config) answerQuestion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Option    string   `json:"option"`
		Note      string   `json:"note"`
		UpdatedAt string   `json:"updated_at"`
		Started   []string `json:"started"`
	}
	c.save(w, r, &in, func(tx *store.Tx, doc *plan.Document, page mdplan.Page) error {
		number := r.PathValue("number")
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind == plan.BlockerQuestion })
		if i < 0 {
			return refuse(http.StatusNotFound, "plan %s has no question %s", doc.Plan.Slug, number)
		}
		q, shown := &doc.Blockers[i], findTask(page, number)
		before := *q
		if err := unchanged(shown.Question.UpdatedAt, in.UpdatedAt, "question"); err != nil {
			return err
		}
		// What it's about may not exist yet, but it can be unclear already, or not needed ("Something else instead").
		if len(shown.WaitsOn) > 0 && in.Option != mdplan.OptionClarify && in.Option != mdplan.OptionOther && (in.Option != mdplan.OptionReset || !q.SentBack()) {
			return refuse(http.StatusConflict, "%s can't be answered yet: it waits on something else", number)
		}
		if q.Dropped() {
			return refuse(http.StatusConflict, "%s was dropped, so there's nothing to answer", number)
		}
		if q.ResolvedAt != nil {
			for _, held := range shown.Question.Holds {
				s := findTask(page, held).Status
				if (s == plan.StatusInProgress || s == plan.StatusCompleted) && !slices.Contains(in.Started, held) {
					return refuse(http.StatusConflict, "Task %s relies on the answer you saved, and has started since this page showed it", held)
				}
			}
		}
		// Saving an open one blocks the tasks it holds up again, but for those that have started.
		q.Outcome, q.ResolvedAt = nil, nil
		if in.Option != mdplan.OptionReset {
			answer, _, err := shown.Question.AnswerLine(in.Option, in.Note)
			if err != nil {
				return refuse(http.StatusBadRequest, "%s", err)
			}
			q.Outcome = &answer
		}
		after := *q
		if _, err := tx.SaveByID(r.Context(), *doc); err != nil {
			return err
		}
		// The reply isn't sent yet: nothing works on it until the user sends it.
		if after.Outcome != nil {
			if err := tx.SetBlockerState(r.Context(), after.ID, store.StatusReady, ""); err != nil {
				return err
			}
		}
		if err := tx.RecordAnswer(r.Context(), before, after, c.User); err != nil {
			return err
		}
		// An agent at work on it has the old answer. This is before the commit, so that it can't stop one that's
		// started on the new answer.
		c.Agents.halt(doc.Plan.ID, after.ID, true)
		return nil
	}, nil)
}

// resolveBlocker is POST /api/plans/{slug}/blockers/{id}/outcome, for what only the user can do: an
// action with no options. With reset, it takes back that it's done, until a task that waited on it has started.
func (c Config) resolveBlocker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Outcome   string `json:"outcome"`
		UpdatedAt string `json:"updated_at"`
		Reset     bool   `json:"reset"`
		Other     bool   `json:"other"` // "Something else instead": outcome is the note, what to do instead of the action
	}
	c.save(w, r, &in, func(tx *store.Tx, doc *plan.Document, page mdplan.Page) error {
		id := r.PathValue("id")
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id && b.Kind == plan.BlockerAction })
		if i < 0 {
			return refuse(http.StatusNotFound, "plan %s has no blocker %s that waits on you", doc.Plan.Slug, id)
		}
		stamps, err := tx.BlockerStamps(r.Context(), doc.Plan.ID)
		if err != nil {
			return err
		}
		if err := unchanged(stamps[id].UpdatedAt, in.UpdatedAt, "blocker"); err != nil {
			return err
		}
		b := &doc.Blockers[i]
		if in.Reset {
			c.Agents.halt(doc.Plan.ID, b.ID, true)
			return reopenAction(r.Context(), tx, *doc, page, *b)
		}
		if b.ResolvedAt != nil {
			return refuse(http.StatusConflict, "this was already answered")
		}
		outcome := strings.Join(strings.Fields(in.Outcome), " ")
		kind := plan.CommentAnswer
		if in.Other {
			if outcome, _, err = mdplan.OtherLine(outcome); err != nil {
				return refuse(http.StatusBadRequest, "%s", err)
			}
			kind = plan.CommentSendBack
		} else if outcome == "" {
			return refuse(http.StatusBadRequest, "write an answer")
		}
		b.Outcome = &outcome
		if _, err = tx.SaveByID(r.Context(), *doc); err != nil {
			return err
		}
		if err := tx.SetBlockerState(r.Context(), id, store.StatusReady, ""); err != nil {
			return err
		}
		said := c.User
		said.BlockerID, said.Kind, said.Body = plan.NullID(id), kind, outcome
		_, err = tx.AddComment(r.Context(), said)
		return err
	}, nil)
}

// commentBlocker is POST /api/plans/{slug}/blockers/{id}/comments: a comment on a question (by its ID or B2), an
// action or an external blocker. It answers nothing, so it needs no updated_at, and a closed plan takes it too.
func (c Config) commentBlocker(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	slug, id := r.PathValue("slug"), r.PathValue("id")
	origin, err := c.origin(r.Context(), slug) // not in the transaction, which another read would wait for
	if errors.Is(err, store.ErrNotFound) {
		err = refuse(http.StatusNotFound, "no plan %q", slug)
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	var page Page
	// The page is built before the comment is committed: a failure there saves nothing, so trying again adds it once.
	err = c.Store.Update(r.Context(), func(tx *store.Tx) error {
		doc, _, err := tx.LoadUpdated(r.Context(), slug)
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "no plan %q", slug)
		}
		if err != nil {
			return err
		}
		i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool {
			return b.Kind != plan.BlockerTask && (b.ID == id || b.Kind == plan.BlockerQuestion && b.Slug == id)
		})
		if i < 0 {
			return refuse(http.StatusNotFound, "plan %s has no blocker %s that takes comments", slug, id)
		}
		said := c.User
		said.BlockerID, said.Kind, said.Body = plan.NullID(doc.Blockers[i].ID), plan.CommentPlain, strings.TrimSpace(in.Body)
		if said.Body == "" {
			return refuse(http.StatusBadRequest, "write a comment")
		}
		if _, err = tx.AddComment(r.Context(), said); err != nil {
			return err
		}
		page, err = c.pageIn(r.Context(), tx, slug, origin)
		return err
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, page)
}

func reopenAction(ctx context.Context, tx *store.Tx, doc plan.Document, page mdplan.Page, b plan.Blocker) error {
	if b.Outcome == nil || b.Dropped() {
		return refuse(http.StatusConflict, "this isn't done, so there's nothing to take back")
	}
	a := page.Actions[slices.IndexFunc(page.Actions, func(a mdplan.PageAction) bool { return a.ID == b.ID })]
	for _, held := range a.Holds {
		if s := findTask(page, held).Status; s == plan.StatusInProgress || s == plan.StatusCompleted {
			return refuse(http.StatusConflict, "Task %s waited for this, and has started", held)
		}
	}
	comments, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	if err := tx.ReopenAction(ctx, doc, b.ID); err != nil {
		return err
	}
	// What the user wrote with it goes too, how it went or what to do instead, as with a question, unless someone has
	// replied.
	for _, c := range comments {
		if string(c.BlockerID) == b.ID && c.ParentID == "" && (c.Kind == plan.CommentAnswer || c.Kind == plan.CommentSendBack) && b.Outcome != nil && c.Body == *b.Outcome &&
			!slices.ContainsFunc(comments, func(r plan.Comment) bool { return string(r.ParentID) == c.ID }) {
			if _, err := tx.DeleteComments(ctx, []string{c.ID}); err != nil {
				return err
			}
		}
	}
	return nil
}

// requestAgent is POST /api/plans/{slug}/blockers/{id}/request, for a blocker outside the plan. The user
// can't settle it, so option (OptionCheck, OptionClarify or OptionNew) becomes a task for an agent.
// Another option changes that task until an agent starts on it, and OptionReset deletes it. updated_at is
// the blocker's, as read, and request_updated_at its request's, or "" when there was none.
func (c Config) requestAgent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Option    string `json:"option"`
		Note      string `json:"note"`
		UpdatedAt string `json:"updated_at"`
		RequestAt string `json:"request_updated_at"`
	}
	c.save(w, r, &in, func(tx *store.Tx, doc *plan.Document, page mdplan.Page) error {
		id := r.PathValue("id")
		var on *mdplan.PageWaitOn
		phase := plan.NullID("")
		for _, t := range pageTasks(page) {
			for _, w := range t.WaitsOn {
				if w.ID == id && w.Task == "" && !w.Yours {
					on = &w
					if i := slices.IndexFunc(doc.Tasks, func(d plan.Task) bool { return d.Slug == t.Slug }); i >= 0 {
						phase = doc.Tasks[i].PhaseID
					}
				}
			}
		}
		if on == nil {
			return refuse(http.StatusNotFound, "plan %s has no open blocker %s outside it", doc.Plan.Slug, id)
		}
		if err := unchanged(on.UpdatedAt, in.UpdatedAt, "blocker"); err != nil {
			return err
		}
		at := -1
		if q := on.Request; q != nil && q.Status != plan.StatusCompleted {
			if q.Status != plan.StatusTodo {
				return refuse(http.StatusConflict, "an agent has started on this, as %s", q.Task)
			}
			at = slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == q.Task })
		}
		stored := ""
		if on.Request != nil {
			stored = on.Request.UpdatedAt
		}
		if in.RequestAt != stored {
			return refuse(http.StatusConflict, "what you asked an agent about this changed since this page showed it")
		}
		if in.Option == mdplan.OptionReset {
			if at < 0 {
				return nil
			}
			gone := doc.Tasks[at].ID
			doc.Tasks = slices.Delete(doc.Tasks, at, at+1)
			doc.Notes = slices.DeleteFunc(doc.Notes, func(n plan.Note) bool { return string(n.TaskID) == gone })
			_, err := tx.SaveByID(r.Context(), *doc)
			return err
		}

		var held []string
		for _, t := range pageTasks(page) {
			if slices.ContainsFunc(t.WaitsOn, func(w mdplan.PageWaitOn) bool { return w.Kind == on.Kind && w.Text == on.Text }) {
				held = append(held, fmt.Sprintf("Task %s (%s)", t.Slug, t.Title))
			}
		}
		title, design, err := mdplan.RequestTask(doc.Plan.Slug, on.Text, in.Option, in.Note, held)
		if err != nil {
			return refuse(http.StatusBadRequest, "%s", err)
		}
		if at < 0 {
			ph := slices.IndexFunc(doc.Phases, func(p plan.Phase) bool { return p.ID == string(phase) })
			if ph < 0 { // what waits on it is a question, not a task: the task goes in the last phase
				if ph = len(doc.Phases) - 1; ph < 0 {
					return refuse(http.StatusConflict, "plan %s has no phase to put a task in: add one first (gad phases create --help)", doc.Plan.Slug)
				}
				phase = plan.NullID(doc.Phases[ph].ID)
			}
			doc.Tasks = append(doc.Tasks, plan.Task{
				ID: plan.NewID(), PlanID: doc.Plan.ID, PhaseID: phase, Slug: plan.NextTaskSlug(*doc, doc.Phases[ph].Slug),
				Kind: plan.KindTask, Status: plan.StatusTodo, Priority: plan.PriorityHigh,
			})
			at = len(doc.Tasks) - 1
		}
		t := &doc.Tasks[at]
		old := "Task " + t.Slug + " — " + t.Title
		t.Title, t.Design = title, &design
		for i := range doc.Notes { // the heading of its Task Breakdown entry
			if n := &doc.Notes[i]; string(n.TaskID) == t.ID && n.Title == old {
				n.Title = "Task " + t.Slug + " — " + title
			}
		}
		_, err = tx.SaveByID(r.Context(), *doc)
		return err
	}, nil)
}

func unchanged(stored, read, what string) error {
	if read == "" {
		return refuse(http.StatusBadRequest, "updated_at is required")
	}
	if (store.Stamps{UpdatedAt: stored}).Unchanged(read) != nil {
		return refuse(http.StatusConflict, "the %s changed since this page showed it", what)
	}
	return nil
}

// pageTasks are the tasks of a page, and then its questions.
func pageTasks(p mdplan.Page) []mdplan.PageTask {
	var out []mdplan.PageTask
	for _, ph := range p.Phases {
		out = append(out, ph.Tasks...)
	}
	return append(out, p.Questions...)
}

func findTask(p mdplan.Page, number string) mdplan.PageTask {
	for _, t := range pageTasks(p) {
		if t.Slug == number {
			return t
		}
	}
	return mdplan.PageTask{}
}

// save reads the body into in, runs fn on the plan in a transaction, and sends the plan's page as it
// is afterwards. Nothing is saved if fn returns an error. fn's document and page are the ones from before,
// and saved is as in change.
func (c Config) save(w http.ResponseWriter, r *http.Request, in any, fn func(*store.Tx, *plan.Document, mdplan.Page) error, saved func()) {
	if err := readBody(w, r, in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	if page, err := c.change(r.Context(), r.PathValue("slug"), fn, saved); err != nil {
		writeRefusal(w, err, page)
	} else {
		writeValue(w, http.StatusOK, page)
	}
}

// change is the transaction of save. It refuses a plan that's closed. saved, if given, runs after the commit and before the page is put
// together, so that the page has the agents it starts or stops.
func (c Config) change(ctx context.Context, slug string, fn func(*store.Tx, *plan.Document, mdplan.Page) error, saved func()) (Page, error) {
	origin, err := c.origin(ctx, slug) // not in the transaction, which another read would wait for
	if err != nil {
		return Page{}, err
	}
	var page mdplan.Page
	var doc plan.Document
	var dir, inserted string
	var paused *string
	var next *PageNext
	started := []PageStarted{}
	var away elsewhere
	err = c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		doc, page, err = c.loadPage(ctx, tx, slug, origin)
		if errors.Is(err, store.ErrNotFound) {
			return refuse(http.StatusNotFound, "no plan %q", slug)
		}
		if err != nil {
			return err
		}
		if next, err = nextPlan(ctx, tx, doc); err != nil {
			return err
		}
		// Before fn, which can refuse with a conflict: that response has the page as it is, with these.
		dir = c.Agents.checkout(ctx, tx, origin)
		if inserted, origin.UpdatedAt, err = tx.PlanTimes(ctx, doc.Plan.ID); err != nil {
			return err
		}
		if paused, err = pausedAt(ctx, tx, doc.Plan.ID, doc.Plan.Status, origin.UpdatedAt); err != nil {
			return err
		}
		if err := refuseClosed(doc.Plan); err != nil {
			return err
		}
		if err := fn(tx, &doc, page); err != nil {
			return err
		}
		if _, page, err = c.loadPage(ctx, tx, slug, origin); err != nil {
			return err
		}
		if _, origin.UpdatedAt, err = tx.PlanTimes(ctx, doc.Plan.ID); err != nil { // fn's change
			return err
		}
		if paused, err = pausedAt(ctx, tx, doc.Plan.ID, page.Status, origin.UpdatedAt); err != nil { // page has fn's status
			return err
		}
		if away, err = c.elsewhere(ctx, tx, doc, origin); err != nil {
			return err
		}
		started, err = c.Agents.startedOn(ctx, tx, doc)
		return err
	})
	if err == nil && saved != nil {
		saved()
	}
	p := newPage(page, away.on(c.Agents, c.Agents.page(doc, origin, dir)), started, next, doc, origin, inserted)
	p.PausedAt, p.Reviews = paused, withReplies(away.work, planReplies(doc, page))
	return p, err
}

func writeRefusal(w http.ResponseWriter, err error, page Page) {
	var r refusal
	switch {
	case errors.Is(err, store.ErrUpgraded):
		writeError(w, http.StatusServiceUnavailable, "A newer gad has upgraded the database, so this gad serve can't save to it. "+
			"If it doesn't restart by itself within 10 minutes, restart it")
	case !errors.As(err, &r):
		writeError(w, http.StatusInternalServerError, err.Error())
	case r.status == http.StatusConflict:
		writeValue(w, r.status, struct {
			Error string `json:"error"`
			Page  Page   `json:"page"`
		}{r.msg, page})
	default:
		writeError(w, r.status, r.msg)
	}
}

// readBody decodes a JSON body. Another site can't send application/json without the browser asking
// this server first, which is one more reason to take nothing else.
func readBody(w http.ResponseWriter, r *http.Request, in any) error {
	return readBodyOf(w, r, in, maxBody)
}

// readBodyOf is readBody with another limit, in bytes.
func readBodyOf(w http.ResponseWriter, r *http.Request, in any, most int64) error {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		return refuse(http.StatusUnsupportedMediaType, "the body must be application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, most))
	dec.DisallowUnknownFields()
	err := dec.Decode(in)
	if err == nil {
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return nil
		} else if err == nil {
			err = errors.New("more than one JSON value")
		}
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return refuse(http.StatusRequestEntityTooLarge, "the answer is too long: at most %d KB", most>>10)
	}
	return refuse(http.StatusBadRequest, "invalid body: %v", err)
}

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Requests (migration 00012): the user, or an agent, asks to close, archive, combine or spin off
// plans. An agent that can only read checks it, and gad makes the changes it proposes. Requests outlive their plans, and
// have no history of their own.

// Request kinds. Undo is made by an undo, not by CreateRequest.
const (
	RequestClose   = "close"
	RequestArchive = "archive"
	RequestCombine = "combine"
	RequestSpinOff = "spin_off"
	RequestUndo    = "undo"
)

// RequestKinds are the kinds that CreateRequest makes.
var RequestKinds = []string{RequestClose, RequestArchive, RequestCombine, RequestSpinOff}

// Request statuses. The first three are open.
const (
	RequestQueued    = "queued"    // waits for an agent to check it
	RequestChecking  = "checking"  // an agent is checking it
	RequestWaiting   = "waiting"   // an issue waits for the user's answer
	RequestDone      = "done"      // gad made the changes
	RequestChecked   = "checked"   // done, for a request that only checks
	RequestFailed    = "failed"    // see its error
	RequestCancelled = "cancelled" // the user, or an agent, took it back
)

// RequestStatuses are all of them, open first.
var RequestStatuses = []string{RequestQueued, RequestChecking, RequestWaiting, RequestDone, RequestChecked, RequestFailed, RequestCancelled}

// OpenRequest reports whether a status is one of a request that isn't finished.
func OpenRequest(status string) bool {
	return status == RequestQueued || status == RequestChecking || status == RequestWaiting
}

// Request is a request, as gad requests prints it (schema/request.v1.json).
type Request struct {
	ID           string          `json:"id"`
	Slug         string          `json:"slug"` // its number: "12"
	Title        string          `json:"title"`
	Kind         string          `json:"kind"`
	Status       string          `json:"status"`
	Body         *string         `json:"body"`
	CheckOnly    bool            `json:"check_only"`
	NewTitle     *string         `json:"new_title"`
	UndoOfID     *string         `json:"undo_of_id"`
	Proposal     json.RawMessage `json:"proposal"`
	Error        *string         `json:"error"`
	Actor        string          `json:"actor"`
	Session      *string         `json:"session"`
	CheckSession *string         `json:"check_session"`
	FinishedAt   *string         `json:"finished_at"`
	CreatedAt    string          `json:"created_at"`
	UpdatedAt    string          `json:"updated_at"`
	Plans        []RequestPlan   `json:"plans"`
	Tasks        []RequestTask   `json:"tasks"`
}

// RequestPlan is a plan that a request is about (role source), or that it made (new).
type RequestPlan struct {
	PlanID      string  `json:"plan_id"`
	PlanSlug    string  `json:"plan_slug"` // what it was called when the request was made
	Role        string  `json:"role"`
	PlanVersion *string `json:"plan_version"`
}

// RequestTask is a task that a spin-off moves.
type RequestTask struct {
	TaskID   string `json:"task_id"`
	TaskSlug string `json:"task_slug"`
}

// NewRequest is what CreateRequest is asked for. Plans and Tasks are IDs.
type NewRequest struct {
	Kind      string
	Title     string // "" for one made from the kind and the plans
	Body      *string
	CheckOnly bool
	NewTitle  *string
	Plans     []string
	Tasks     []string
}

// CreateRequest stores a request, queued, as made by this transaction's actor and session. A plan has at most one open
// request.
func (t *Tx) CreateRequest(ctx context.Context, in NewRequest) (Request, error) {
	if !slices.Contains(RequestKinds, in.Kind) {
		return Request{}, fmt.Errorf("kind %q: want %s", in.Kind, strings.Join(RequestKinds, ", "))
	}
	switch n := len(in.Plans); {
	case in.Kind == RequestCombine && n < 2:
		return Request{}, errors.New("combine needs two plans or more")
	case in.Kind != RequestCombine && n != 1:
		return Request{}, fmt.Errorf("%s is for one plan; for several, make one request each", in.Kind)
	case in.Kind == RequestSpinOff && len(in.Tasks) == 0:
		return Request{}, errors.New("spin_off needs the tasks to move")
	case in.Kind != RequestSpinOff && len(in.Tasks) > 0:
		return Request{}, errors.New("only spin_off takes tasks")
	case in.NewTitle != nil && in.Kind != RequestCombine && in.Kind != RequestSpinOff:
		return Request{}, errors.New("only combine and spin_off make a plan, with new_title")
	}
	var plans []db.Plan
	for _, id := range in.Plans {
		p, err := t.q.GetPlanByID(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return Request{}, fmt.Errorf("plan not found: %s", id)
		}
		if err != nil {
			return Request{}, err
		}
		if slices.ContainsFunc(plans, func(o db.Plan) bool { return o.ID == p.ID }) {
			return Request{}, fmt.Errorf("plan %s is given twice", p.Slug)
		}
		if p.Status != string(plan.PlanActive) {
			return Request{}, fmt.Errorf("plan %s is %s already", p.Slug, p.Status)
		}
		if len(plans) > 0 && p.Repo != plans[0].Repo {
			return Request{}, fmt.Errorf("plans %s and %s are of different repos, so they can't be combined", plans[0].Slug, p.Slug)
		}
		open, err := t.q.OpenRequestOfPlan(ctx, p.ID)
		if err != nil {
			return Request{}, err
		}
		if len(open) > 0 {
			return Request{}, fmt.Errorf("plan %s has an open request already, number %s: wait for it, or cancel it (gad requests cancel %s)", p.Slug, open[0], open[0])
		}
		plans = append(plans, p)
	}
	var tasks []RequestTask
	for _, id := range in.Tasks {
		planID, err := t.TaskPlanID(ctx, id)
		if err != nil {
			return Request{}, fmt.Errorf("task not found: %s", id)
		}
		if planID != plans[0].ID {
			return Request{}, fmt.Errorf("task %s isn't in plan %s", id, plans[0].Slug)
		}
		doc, err := t.LoadByID(ctx, planID)
		if err != nil {
			return Request{}, err
		}
		i := slices.IndexFunc(doc.Tasks, func(tk plan.Task) bool { return tk.ID == id })
		if slices.ContainsFunc(tasks, func(o RequestTask) bool { return o.TaskID == id }) {
			return Request{}, fmt.Errorf("task %s is given twice", doc.Tasks[i].Slug)
		}
		tasks = append(tasks, RequestTask{TaskID: id, TaskSlug: doc.Tasks[i].Slug})
	}
	slug, err := t.q.NextRequestSlug(ctx)
	if err != nil {
		return Request{}, err
	}
	title := in.Title
	if title == "" {
		title = requestTitle(in.Kind, plans, len(tasks), in.NewTitle)
	}
	actor := t.by.Actor
	if actor == "" {
		actor = "unknown"
	}
	r := Request{ID: t.newID(), Slug: slug, Title: title, Kind: in.Kind, Status: RequestQueued}
	err = t.q.InsertRequest(ctx, db.InsertRequestParams{
		ID: r.ID, Slug: slug, Title: title, Kind: in.Kind, Status: RequestQueued, Body: nullStr(in.Body), CheckOnly: boolInt(in.CheckOnly),
		NewTitle: nullStr(in.NewTitle), Actor: actor, Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return Request{}, err
	}
	for _, p := range plans {
		err := t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: r.ID, PlanID: p.ID, PlanSlug: p.Slug, Role: "source", CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
	}
	for _, tk := range tasks {
		err := t.q.InsertRequestTask(ctx, db.InsertRequestTaskParams{ID: t.newID(), RequestID: r.ID, TaskID: tk.TaskID, TaskSlug: tk.TaskSlug, CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
	}
	return t.Request(ctx, r.ID)
}

// requestTitle says what a request asks, in one line: the action, a colon and its target, as the user chose
// ("Archive: CSV export", "Combine: 2 plans").
func requestTitle(kind string, plans []db.Plan, tasks int, newTitle *string) string {
	switch kind {
	case RequestClose:
		return "Close: " + plans[0].Title
	case RequestArchive:
		return "Archive: " + plans[0].Title
	case RequestCombine:
		if newTitle != nil {
			return fmt.Sprintf("Combine: %d plans into %s", len(plans), *newTitle)
		}
		return fmt.Sprintf("Combine: %d plans", len(plans))
	default:
		if newTitle != nil {
			return "Spin off: " + *newTitle
		}
		return fmt.Sprintf("Spin off: %d %s of %s", tasks, map[bool]string{true: "task", false: "tasks"}[tasks == 1], plans[0].Title)
	}
}

// Requests returns every request, by number, with its plans and tasks.
func (t *Tx) Requests(ctx context.Context) ([]Request, error) {
	rows, err := t.q.ListRequests(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := t.q.ListRequestPlans(ctx)
	if err != nil {
		return nil, err
	}
	tasks, err := t.q.ListRequestTasks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(rows))
	for _, r := range rows {
		q := Request{
			ID: r.ID, Slug: r.Slug, Title: r.Title, Kind: r.Kind, Status: r.Status, Body: strPtr(r.Body), CheckOnly: r.CheckOnly != 0,
			NewTitle: strPtr(r.NewTitle), UndoOfID: strPtr(r.UndoOfID), Error: strPtr(r.Error), Actor: r.Actor, Session: strPtr(r.Session),
			CheckSession: strPtr(r.CheckSession), FinishedAt: strPtr(r.FinishedAt), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			Plans: []RequestPlan{}, Tasks: []RequestTask{},
		}
		if r.Proposal.Valid {
			q.Proposal = json.RawMessage(r.Proposal.String)
		}
		for _, p := range plans {
			if p.RequestID == r.ID {
				q.Plans = append(q.Plans, RequestPlan{PlanID: p.PlanID, PlanSlug: p.PlanSlug, Role: p.Role, PlanVersion: strPtr(p.PlanVersion)})
			}
		}
		for _, tk := range tasks {
			if tk.RequestID == r.ID {
				q.Tasks = append(q.Tasks, RequestTask{TaskID: tk.TaskID, TaskSlug: tk.TaskSlug})
			}
		}
		out = append(out, q)
	}
	return out, nil
}

// Request returns one request, by its number or ID.
func (t *Tx) Request(ctx context.Context, ref string) (Request, error) {
	all, err := t.Requests(ctx)
	if err != nil {
		return Request{}, err
	}
	i := slices.IndexFunc(all, func(r Request) bool { return r.Slug == ref || r.ID == ref })
	if i < 0 {
		return Request{}, fmt.Errorf("request not found: %s: %w", ref, ErrNotFound)
	}
	return all[i], nil
}

// SetRequestStatus moves a request to a status. A finished one gets its finished_at, and only a failed one keeps an error.
// A finished request doesn't change any more.
func (t *Tx) SetRequestStatus(ctx context.Context, ref, status, errText string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Request{}, err
	}
	if !slices.Contains(RequestStatuses, status) {
		return Request{}, fmt.Errorf("status %q: want %s", status, strings.Join(RequestStatuses, ", "))
	}
	if !OpenRequest(r.Status) {
		return Request{}, fmt.Errorf("request %s is %s already, and a finished request doesn't change", r.Slug, r.Status)
	}
	var finished sql.NullString
	if !OpenRequest(status) {
		finished = sql.NullString{String: t.now, Valid: true}
	}
	var e sql.NullString
	if status == RequestFailed {
		e = sql.NullString{String: errText, Valid: errText != ""}
	}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: status, Error: e, FinishedAt: finished, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return Request{}, err
	}
	return t.Request(ctx, r.ID)
}

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// UndoRequest undoes changes as Undo does, and saves the undo as a request of kind undo that's done already, with a step
// comment for each row that went back, so that it has a number and can be undone in turn. The undo's change names the
// request. When every undone change was made for one request, the new one is an undo of it.
func (t *Tx) UndoRequest(ctx context.Context, ids []string, resolve UndoResolve, title string) (UndoResult, Request, error) {
	res, err := t.Undo(ctx, ids, resolve)
	if err != nil {
		return res, Request{}, err
	}
	of, err := t.q.ListChangeRequests(ctx, res.Undone)
	if err != nil {
		return res, Request{}, err
	}
	slug, err := t.q.NextRequestSlug(ctx)
	if err != nil {
		return res, Request{}, err
	}
	if title == "" {
		title = fmt.Sprintf("Undo %d %s", len(res.Undone), map[bool]string{true: "change", false: "changes"}[len(res.Undone) == 1])
	}
	actor := t.by.Actor
	if actor == "" {
		actor = "unknown"
	}
	id := t.newID()
	in := db.InsertRequestParams{
		ID: id, Slug: slug, Title: title, Kind: RequestUndo, Status: RequestQueued, Actor: actor,
		Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
	}
	if len(of) == 1 {
		in.UndoOfID = of[0]
	}
	if err := t.q.InsertRequest(ctx, in); err != nil {
		return res, Request{}, err
	}
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: RequestDone, FinishedAt: done, UpdatedAt: t.now, ID: id}); err != nil {
		return res, Request{}, err
	}
	var plans []string
	for _, r := range res.Rows {
		if !slices.Contains(plans, r.PlanID) {
			plans = append(plans, r.PlanID)
		}
	}
	for _, p := range plans {
		name := p
		if row, err := t.q.GetPlanByID(ctx, p); err == nil {
			name = row.Slug
		}
		err := t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: id, PlanID: p, PlanSlug: name, Role: "source", CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return res, Request{}, err
		}
	}
	for _, r := range res.Rows {
		err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(id), ParentID: nullID(""), Kind: "step", Body: undoStep(r), Actor: actor, Agent: nullStr(nonEmpty(t.by.Agent)),
			Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
		})
		if err != nil {
			return res, Request{}, err
		}
	}
	t.request, res.Request = id, slug
	t.by.Command = CommandUndo // also on the page, whose own command is serve: the activity list tells an undo by it
	r, err := t.Request(ctx, id)
	return res, r, err
}

// undoStep says what an undo did to one row, for the request's step comment.
func undoStep(r UndoRow) string {
	switch r.Op {
	case "delete":
		return r.Ref + " was removed"
	case "create":
		return r.Ref + " came back"
	}
	s := r.Ref + ": " + strings.Join(r.Fields, ", ") + " went back"
	if r.Was != "" {
		s += ", as " + r.Was
	}
	return s
}

// RequestComments returns a request's comments, oldest first.
func (t *Tx) RequestComments(ctx context.Context, id string) ([]plan.Comment, error) {
	rows, err := t.q.ListRequestComments(ctx, nullID(id))
	if err != nil {
		return nil, err
	}
	out := make([]plan.Comment, len(rows))
	for i, r := range rows {
		out[i] = comment(r)
	}
	return out, nil
}

// ErrRequestChanged is a check whose request was cancelled or checked again while the agent worked: its reply isn't used.
var ErrRequestChanged = errors.New("the request changed while the agent checked it")

// StartCheck moves a queued request to checking, as an agent starts on it, and returns it as it is then. One that was
// left checking without a proposal, by a gad that stopped, starts again too.
func (t *Tx) StartCheck(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != RequestQueued && (r.Status != RequestChecking || r.Proposal != nil) {
		return r, ErrRequestChanged
	}
	// The last check's proposal goes: until this one saves its own, there's none to make.
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{CheckSession: nullStr(r.CheckSession), Status: RequestChecking, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// Check is what a check found: what it looked at, the questions only the user can answer, the changes it proposes,
// and the version of each plan it looked at.
type Check struct {
	Session  string
	Agent    string
	Proposal json.RawMessage
	Checked  []CheckNote       // kind check: verdict fine or fix
	Issues   []string          // kind issue: each a question, in the format of a decision's design
	Versions map[string]string // plan ID: its updated_at when the check started
}

// CheckNote is one thing a check looked at.
type CheckNote struct {
	Verdict string // fine, or fix when the agent can settle it
	Body    string
}

// SaveCheck saves what a check found, if the request is as it was when the check started (updatedAt). An issue makes it
// waiting for the user; with none, a request that only checks is checked, and another stays checking until gad makes
// the changes.
func (t *Tx) SaveCheck(ctx context.Context, ref, updatedAt string, c Check) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != RequestChecking || r.UpdatedAt != updatedAt {
		return r, ErrRequestChanged
	}
	add := func(kind string, verdict *string, body string) error {
		return t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(r.ID), Kind: kind, Verdict: nullStr(verdict), Body: body, Actor: "agent",
			Agent: nullStr(nonEmpty(c.Agent)), Session: nullStr(nonEmpty(c.Session)), CreatedAt: t.now, UpdatedAt: t.now,
		})
	}
	for _, n := range c.Checked {
		if err := add("check", &n.Verdict, n.Body); err != nil {
			return r, err
		}
	}
	for _, q := range c.Issues {
		if err := add("issue", nil, q); err != nil {
			return r, err
		}
	}
	for planID, v := range c.Versions {
		if err := t.q.SetRequestPlanVersion(ctx, db.SetRequestPlanVersionParams{PlanVersion: nullStr(&v), UpdatedAt: t.now, RequestID: r.ID, PlanID: planID}); err != nil {
			return r, err
		}
	}
	status, finished := RequestChecking, sql.NullString{}
	switch {
	case len(c.Issues) > 0:
		status = RequestWaiting
	case r.CheckOnly:
		status, finished = RequestChecked, sql.NullString{String: t.now, Valid: true}
	}
	proposal := sql.NullString{String: string(c.Proposal), Valid: len(c.Proposal) > 0}
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		Proposal: proposal, CheckSession: nullStr(nonEmpty(c.Session)), Status: status, FinishedAt: finished, UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// Issues returns a request's issues, oldest first, each with the user's answer to it, if any: the last reply of kind answer.
func (t *Tx) Issues(ctx context.Context, id string) ([]Issue, error) {
	cs, err := t.RequestComments(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []Issue
	for _, c := range cs {
		if c.Kind == "issue" {
			out = append(out, Issue{Comment: c})
		}
	}
	for _, c := range cs {
		if c.Kind != plan.CommentAnswer {
			continue
		}
		for i := range out {
			if string(c.ParentID) == out[i].ID {
				a := c
				out[i].Answer = &a
			}
		}
	}
	return out, nil
}

// Issue is a question that a check asked the user, with their answer.
type Issue struct {
	plan.Comment
	Answer *plan.Comment `json:"answer"`
}

// AnswerIssue saves the user's answer to an issue of a request that waits for them, or changes the one they gave. It's
// saved as they click, and the agent sees it only when they send the request back (ResubmitRequest).
func (t *Tx) AnswerIssue(ctx context.Context, ref, issueID, body string) (Issue, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Issue{}, err
	}
	issues, err := t.Issues(ctx, r.ID)
	if err != nil {
		return Issue{}, err
	}
	i := slices.IndexFunc(issues, func(x Issue) bool { return x.ID == issueID })
	if i < 0 {
		return Issue{}, fmt.Errorf("request %s has no issue %s: %w", r.Slug, issueID, ErrNotFound)
	}
	if r.Status != RequestWaiting {
		return Issue{}, fmt.Errorf("request %s is %s, so it doesn't take answers", r.Slug, r.Status)
	}
	if body = strings.TrimSpace(body); body == "" {
		return Issue{}, errors.New("write an answer")
	}
	if a := issues[i].Answer; a != nil {
		if err := t.q.SetComment(ctx, db.SetCommentParams{Kind: string(plan.CommentAnswer), Body: body, UpdatedAt: t.now, ID: a.ID}); err != nil {
			return Issue{}, err
		}
	} else {
		actor := t.by.Actor
		if actor == "" {
			actor = "unknown"
		}
		err := t.q.InsertRequestComment(ctx, db.InsertRequestCommentParams{
			ID: t.newID(), RequestID: nullID(r.ID), ParentID: nullID(issueID), Kind: string(plan.CommentAnswer), Body: body, Actor: actor,
			Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
		})
		if err != nil {
			return Issue{}, err
		}
	}
	if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
		return Issue{}, err
	}
	if issues, err = t.Issues(ctx, r.ID); err != nil {
		return Issue{}, err
	}
	return issues[i], nil
}

// ResubmitRequest sends a request back to the agent, once every issue has an answer: it's queued for a second check, which
// gets the answers.
func (t *Tx) ResubmitRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != RequestWaiting {
		return r, fmt.Errorf("request %s is %s: only one that waits for your answers goes back to the agent", r.Slug, r.Status)
	}
	issues, err := t.Issues(ctx, r.ID)
	if err != nil {
		return r, err
	}
	var open []string
	for _, x := range issues {
		if x.Answer == nil {
			title, _, _ := strings.Cut(x.Body, "\n")
			open = append(open, strings.Trim(title, "* "))
		}
	}
	if len(open) > 0 {
		return r, fmt.Errorf("answer every issue first; %d %s open: %s", len(open), map[bool]string{true: "is", false: "are"}[len(open) == 1], strings.Join(open, "; "))
	}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: RequestQueued, UpdatedAt: t.now, ID: r.ID}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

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

// Requests: the user, or an agent, asks to close, archive, combine or spin off
// plans, or anything else in their own words (kind general). An agent that can only read checks it, and gad makes the changes it proposes. Requests outlive their plans, and
// have no history of their own.

// Request kinds. Undo is made by an undo, not by CreateRequest.
const (
	RequestClose   = "close"
	RequestArchive = "archive"
	RequestCombine = "combine"
	RequestSpinOff = "spin_off"
	RequestUndo    = "undo"
	RequestUpdate  = "update"   // change plans as the body says
	RequestNewPlan = "new_plan" // make a plan, from the body and the plans it names
	RequestGeneral = "general"  // anything else, such as explaining something: the agent works out what's asked
	RequestReopen  = "reopen"   // make closed plans active again
	RequestReview  = "review"   // review a plan: ask the user what only they can settle, and record an AI review of it
)

// RequestKinds are the kinds that CreateRequest makes.
var RequestKinds = []string{RequestClose, RequestArchive, RequestCombine, RequestSpinOff, RequestUpdate, RequestNewPlan, RequestGeneral, RequestReopen, RequestReview}

// KindOfAction is the kind of request that the form's Action field asks for, from its first word: "Archive these" is
// close (as is "Close"; kind archive is still made by naming it), "New plan" new_plan. Any other words make a general request.
func KindOfAction(action string) string {
	first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(action)), " ")
	switch strings.Trim(first, ".,:;!") {
	case "archive", "close": // one action: the check decides whether the plan is completed or archived
		return RequestClose
	case "update":
		return RequestUpdate
	case "new", "create":
		return RequestNewPlan
	case "reopen":
		return RequestReopen
	case "review":
		return RequestReview
	}
	return RequestGeneral
}

// Request is a request, as gad requests prints it (schema/request.v1.json).
type Request struct {
	ID           string          `json:"id"`
	Slug         string          `json:"slug"` // its number: "12"
	Title        string          `json:"title"`
	Kind         string          `json:"kind"`
	Status       string          `json:"status"`
	Step         *string         `json:"step"` // why or how far: see states.go
	Body         *string         `json:"body"`
	Action       *string         `json:"action"` // the user's words for what to do: "Update", "New plan"
	CheckOnly    bool            `json:"check_only"`
	Priority     plan.Priority   `json:"priority"` // shown and sorted by: gad works through requests in their own order
	NewTitle     *string         `json:"new_title"`
	Folders      []string        `json:"folders,omitempty"` // more folders its agent reads, with the home directory as ~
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
	// Removed are the plans taken off it (RemoveRequestPlan). It isn't about them anymore, so nothing else reads them.
	Removed []RequestPlan `json:"-"`
	// Blockers are its questions and actions: Request fills them in, Requests doesn't.
	Blockers []RequestBlocker `json:"blockers,omitempty"`
	// Artifacts are its notes and links: Request fills them in, Requests doesn't.
	Artifacts []RequestArtifact `json:"artifacts,omitempty"`
}

// RequestPlan is a plan that a request is about (role source), or that it made (new). The table also has the ones the
// user took off it (removed), which are in Request.Removed.
type RequestPlan struct {
	PlanID      string  `json:"plan_id"`
	PlanSlug    string  `json:"plan_slug"` // what it was called when the request was made
	Role        string  `json:"role"`
	PlanVersion *string `json:"plan_version"`
}

// SpinOffLabel starts the line of a spin-off's body that names the tasks to move, which CreateRequest writes:
// "Tasks to spin off: 2.1, 2.3".
const SpinOffLabel = "Tasks to spin off: "

// NewRequest is what CreateRequest is asked for. Plans and Tasks are IDs.
type NewRequest struct {
	Kind      string  // "" for the kind of Action, or general
	Title     string  // "" for one made from the kind and the plans, which the first check replaces for a request in words
	Body      *string // what the user asked, in their words
	Action    *string
	CheckOnly bool
	Priority  plan.Priority // "" for medium
	NewTitle  *string
	Plans     []string
	Tasks     []string
	// Folders are more folders its agent reads, the git repos in them: each absolute, with the home directory as
	// ~, and a folder that exists, which the caller checks.
	Folders []string
}

// severalPlans are the kinds of request that can be about several plans. Only combine keeps them to one repo: the
// others can be about plans of several repos.
var severalPlans = []string{RequestCombine, RequestArchive, RequestUpdate, RequestNewPlan, RequestGeneral, RequestReopen}

// CreateRequest stores a request, queued, as made by this transaction's actor and session. A plan has at most one open
// request, but for requests in words (InWords).
func (t *Tx) CreateRequest(ctx context.Context, in NewRequest) (Request, error) {
	if in.Action != nil && strings.TrimSpace(*in.Action) == "" {
		in.Action = nil
	}
	if in.Body != nil && strings.TrimSpace(*in.Body) == "" {
		in.Body = nil
	}
	if in.Kind == "" {
		in.Kind = RequestGeneral
		if in.Action != nil {
			in.Kind = KindOfAction(*in.Action)
		}
	}
	if !slices.Contains(RequestKinds, in.Kind) {
		return Request{}, fmt.Errorf("kind %q: want %s", in.Kind, strings.Join(RequestKinds, ", "))
	}
	switch n := len(in.Plans); {
	case in.Kind == RequestCombine && n < 2:
		return Request{}, errors.New("combine needs two plans or more")
	case n == 0 && in.Kind != RequestGeneral && in.Kind != RequestNewPlan:
		return Request{}, fmt.Errorf("%s needs a plan", in.Kind)
	case in.Body == nil && in.Action == nil && (in.Kind == RequestGeneral || in.Kind == RequestUpdate || in.Kind == RequestNewPlan):
		return Request{}, fmt.Errorf("say what you ask: %s needs a body", in.Kind)
	case n > 1 && !slices.Contains(severalPlans, in.Kind):
		return Request{}, fmt.Errorf("%s is for one plan; for several, make one request each", in.Kind)
	case in.Kind == RequestSpinOff && len(in.Tasks) == 0:
		return Request{}, errors.New("spin_off needs the tasks to move")
	case in.Kind != RequestSpinOff && len(in.Tasks) > 0:
		return Request{}, errors.New("only spin_off takes tasks")
	case in.NewTitle != nil && in.Kind != RequestCombine && in.Kind != RequestSpinOff && in.Kind != RequestNewPlan:
		return Request{}, errors.New("only combine, spin_off and new_plan make a plan, with new_title")
	}
	if in.Priority == "" {
		in.Priority = plan.PriorityMedium
	}
	if !in.Priority.Valid() {
		return Request{}, fmt.Errorf("priority %q: want %s", in.Priority, plan.PriorityNames)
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
		// A reopen is about closed plans; a request in words or a review, about any; the others, about open ones (active or paused).
		switch active := !plan.PlanStatus(p.Status).Closed(); {
		case in.Kind == RequestReopen && active:
			return Request{}, fmt.Errorf("plan %s is %s: only a completed or archived plan is reopened", p.Slug, p.Status)
		case !active && in.Kind != RequestReopen && in.Kind != RequestUpdate && in.Kind != RequestGeneral && in.Kind != RequestReview:
			return Request{}, fmt.Errorf("plan %s is %s already", p.Slug, p.Status)
		}
		if len(plans) > 0 && p.Repo != plans[0].Repo && in.Kind == RequestCombine { // spin_off has one plan
			return Request{}, fmt.Errorf("plans %s and %s are of different repos, so they can't be combined", plans[0].Slug, p.Slug)
		}
		open, err := t.inTheWay(ctx, p.ID, in.Kind, "")
		if err != nil {
			return Request{}, err
		}
		if open != "" {
			return Request{}, fmt.Errorf("plan %s has an open request already, number %s: wait for it, or cancel it (gad requests cancel %s)", p.Slug, open, open)
		}
		plans = append(plans, p)
	}
	var tasks []string // their numbers, by in.Tasks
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
		if slices.Contains(tasks, doc.Tasks[i].Slug) {
			return Request{}, fmt.Errorf("task %s is given twice", doc.Tasks[i].Slug)
		}
		tasks = append(tasks, doc.Tasks[i].Slug)
	}
	// They go in the body, for the user to read, and in request_tasks by ID, for the check and carry-out: a number can
	// name another task once the plan is renumbered.
	if len(tasks) > 0 {
		line := SpinOffLabel + strings.Join(tasks, ", ")
		if in.Body != nil && strings.TrimSpace(*in.Body) != "" {
			line = strings.TrimRight(*in.Body, "\n") + "\n\n" + line
		}
		in.Body = &line
	}
	slug, err := t.q.NextRequestSlug(ctx)
	if err != nil {
		return Request{}, err
	}
	title := in.Title
	if title == "" {
		title = requestTitle(in.Kind, plans, len(tasks), in.NewTitle, in.Action, in.Body)
	}
	actor := t.by.Actor
	if actor == "" {
		actor = "unknown"
	}
	r := Request{ID: t.newID(), Slug: slug, Title: title, Kind: in.Kind, Status: StatusReview}
	var folders sql.NullString
	for i, f := range in.Folders {
		if f != "~" && !strings.HasPrefix(f, "~/") && !strings.HasPrefix(f, "/") {
			return Request{}, fmt.Errorf("folder %q: want an absolute path, or one under ~/", f)
		}
		if slices.Contains(in.Folders[:i], f) {
			return Request{}, fmt.Errorf("folder %s is given twice", f)
		}
	}
	if len(in.Folders) > 0 {
		b, err := json.Marshal(in.Folders)
		if err != nil {
			return Request{}, err
		}
		folders = sql.NullString{String: string(b), Valid: true}
	}
	err = t.q.InsertRequest(ctx, db.InsertRequestParams{
		ID: r.ID, Slug: slug, Title: title, Kind: in.Kind, Status: StatusReview, Step: nullStr(nonEmpty(StepQueued)), Body: nullStr(in.Body), Action: nullStr(in.Action), CheckOnly: boolInt(in.CheckOnly),
		NewTitle: nullStr(in.NewTitle), Folders: folders, Actor: actor, Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now,
		Priority: string(in.Priority),
	})
	if err != nil {
		return Request{}, err
	}
	for i, id := range in.Tasks {
		err := t.q.InsertRequestTask(ctx, db.InsertRequestTaskParams{ID: t.newID(), RequestID: r.ID, TaskID: id, TaskSlug: tasks[i], CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
	}
	for _, p := range plans {
		err := t.q.InsertRequestPlan(ctx, db.InsertRequestPlanParams{ID: t.newID(), RequestID: r.ID, PlanID: p.ID, PlanSlug: p.Slug, Role: "source", CreatedAt: t.now, UpdatedAt: t.now})
		if err != nil {
			return Request{}, err
		}
	}
	return t.Request(ctx, r.ID)
}

// SpinOffTask is a task that a spin-off moves: its ID, its number when it was asked, and its number now in the plan the
// request is about ("" once it's gone from it: deleted, or moved to another plan).
type SpinOffTask struct {
	ID        string
	AskedSlug string
	Slug      string
}

// SpinOffTasks returns a spin-off's tasks, in the order they were given, each with its number now. The body's numbers
// are the ones when it was asked, which can name other tasks once the plan is renumbered.
func (t *Tx) SpinOffTasks(ctx context.Context, r Request) ([]SpinOffTask, error) {
	rows, err := t.q.ListRequestTasks(ctx, r.ID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	var doc plan.Document
	if i := slices.IndexFunc(r.Plans, func(p RequestPlan) bool { return p.Role == "source" }); i >= 0 {
		doc, err = t.LoadByID(ctx, r.Plans[i].PlanID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	out := make([]SpinOffTask, len(rows))
	for i, row := range rows {
		out[i] = SpinOffTask{ID: row.TaskID, AskedSlug: row.TaskSlug}
		if k := slices.IndexFunc(doc.Tasks, func(tk plan.Task) bool { return tk.ID == row.TaskID }); k >= 0 {
			out[i].Slug = doc.Tasks[k].Slug
		}
	}
	return out, nil
}

// requestTitle says what a request asks, in one line: the action, a colon and its target, as the user chose
// ("Archive: CSV export", "Combine: 2 plans").
// A request in words is called by its first words until the first check gives it a title (see AutoTitle).
func requestTitle(kind string, plans []db.Plan, tasks int, newTitle *string, action, body *string) string {
	of := func() string {
		if len(plans) == 1 {
			return plans[0].Title
		}
		return fmt.Sprintf("%d plans", len(plans))
	}
	switch kind {
	case RequestClose:
		return "Close: " + plans[0].Title
	case RequestArchive:
		return "Archive: " + of()
	case RequestReopen:
		return "Reopen: " + of()
	case RequestReview:
		return "Review: " + plans[0].Title
	case RequestUpdate, RequestNewPlan, RequestGeneral:
		return AutoTitle(action, body)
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

// AutoTitle is a request's title until its first check gives one: the action, else the start of the body.
func AutoTitle(action, body *string) string {
	words := ""
	switch {
	case action != nil:
		words = *action
	case body != nil:
		words = *body
	}
	words, _, _ = strings.Cut(strings.TrimSpace(words), "\n")
	words = strings.TrimSpace(words)
	if r := []rune(words); len(r) > maxAutoTitle {
		words = strings.TrimSpace(string(r[:maxAutoTitle])) + "…"
	}
	if words == "" {
		return "Request"
	}
	return words
}

const maxAutoTitle = 60

// Requests returns every request, by number, with its plans.
func (t *Tx) Requests(ctx context.Context) ([]Request, error) {
	rows, err := t.q.ListRequests(ctx)
	if err != nil {
		return nil, err
	}
	plans, err := t.q.ListRequestPlans(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Request, 0, len(rows))
	for _, r := range rows {
		q := Request{
			ID: r.ID, Slug: r.Slug, Title: r.Title, Kind: r.Kind, Status: r.Status, Step: strPtr(r.Step), Body: strPtr(r.Body), Action: strPtr(r.Action), CheckOnly: r.CheckOnly != 0,
			Priority: plan.Priority(r.Priority),
			NewTitle: strPtr(r.NewTitle), UndoOfID: strPtr(r.UndoOfID), Error: strPtr(r.Error), Actor: r.Actor, Session: strPtr(r.Session),
			CheckSession: strPtr(r.CheckSession), FinishedAt: strPtr(r.FinishedAt), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			Plans: []RequestPlan{},
		}
		if r.Folders.Valid {
			if err := json.Unmarshal([]byte(r.Folders.String), &q.Folders); err != nil {
				return nil, fmt.Errorf("request %s: folders: %w", r.Slug, err)
			}
		}
		if r.Proposal.Valid {
			q.Proposal = json.RawMessage(r.Proposal.String)
		}
		for _, p := range plans {
			if p.RequestID != r.ID {
				continue
			}
			rp := RequestPlan{PlanID: p.PlanID, PlanSlug: p.PlanSlug, Role: p.Role, PlanVersion: strPtr(p.PlanVersion)}
			if p.Role == RoleRemoved {
				q.Removed = append(q.Removed, rp)
			} else {
				q.Plans = append(q.Plans, rp)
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
	ref = strings.TrimPrefix(ref, "r") // r16, as artifacts and blockers name a request
	i := slices.IndexFunc(all, func(r Request) bool { return r.Slug == ref || r.ID == ref })
	if i < 0 {
		return Request{}, fmt.Errorf("request not found: %s: %w", ref, ErrNotFound)
	}
	r := all[i]
	if r.Blockers, err = t.RequestBlockers(ctx, r.ID); err != nil {
		return r, err
	}
	if r.Artifacts, err = t.RequestArtifacts(ctx, r.ID); err != nil {
		return r, err
	}
	return r, nil
}

// SetRequestPriority sets a request's priority, also once it's finished, and reports whether it changed. The request's
// updated_at stays, so a check under way is still saved. The caller checks it's one of plan.Priorities.
func (t *Tx) SetRequestPriority(ctx context.Context, r Request, priority plan.Priority) (bool, error) {
	if r.Priority == priority {
		return false, nil
	}
	return true, t.q.SetRequestPriority(ctx, db.SetRequestPriorityParams{Priority: string(priority), ID: r.ID})
}

// CancelRequest drops a request that isn't finished, and the blockers on it that nobody closed.
func (t *Tx) CancelRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Request{}, err
	}
	if err := t.moveRequest(ctx, r, StatusDropped, "", ""); err != nil {
		return Request{}, err
	}
	bs, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return Request{}, err
	}
	for _, b := range bs {
		if !b.Open() {
			continue
		}
		outcome := b.Outcome
		if outcome == nil {
			outcome = nonEmpty("Dropped: the request was cancelled.")
		}
		if err := t.setRequestBlocker(ctx, b, StatusDropped, "", outcome); err != nil {
			return Request{}, err
		}
	}
	return t.Request(ctx, r.ID)
}

// ReopenRequest takes a finished request back: it's the user's again, at step reopened, with no finished_at. Only its
// status changes: its blockers, comments and what it changed stay as they were, and nothing is queued, so no agent
// starts on it until the user says so ("Try again"). It's logged in the runs log, as an agent's start and end are.
func (t *Tx) ReopenRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Request{}, err
	}
	if OpenRequest(r.Status) {
		return Request{}, fmt.Errorf("request %s is %s: only a done or dropped request is reopened", r.Slug, r.Status)
	}
	if r.Kind == RequestUndo {
		return Request{}, fmt.Errorf("request %s is an undo: make a new request to undo again", r.Slug)
	}
	// The old check's proposal goes, so a worker that was slow to carry it out can't apply it after a reopen and a retry.
	if err := t.q.ClearRequestProposal(ctx, r.ID); err != nil {
		return Request{}, err
	}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{
		Status: StatusOpen, Step: nullStr(nonEmpty(StepReopened)), FinishedAt: t.finishedAt(StatusOpen), UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return Request{}, err
	}
	if err := t.logRun(ctx, runReopened, "requests", r.ID, ""); err != nil {
		return Request{}, err
	}
	return t.Request(ctx, r.ID)
}

// FailRequest hands a request that an agent, or gad, couldn't finish back to the user, with why. What they replied
// stays, unsent.
func (t *Tx) FailRequest(ctx context.Context, ref, why string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Request{}, err
	}
	if r.Status != StatusReview {
		return Request{}, fmt.Errorf("request %s is %s: only one in review fails", r.Slug, r.Status)
	}
	if err := t.moveRequest(ctx, r, StatusOpen, StepFailed, why); err != nil {
		return Request{}, err
	}
	if err := t.moveRequestBlockers(ctx, r.ID, StatusReview, StatusReady); err != nil {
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
		ID: id, Slug: slug, Title: title, Kind: RequestUndo, Status: StatusReview, Step: nullStr(nonEmpty(StepQueued)), Actor: actor,
		Session: nullStr(nonEmpty(t.by.Session)), CreatedAt: t.now, UpdatedAt: t.now, Priority: string(plan.PriorityMedium),
	}
	if len(of) == 1 {
		in.UndoOfID = of[0]
	}
	if err := t.q.InsertRequest(ctx, in); err != nil {
		return res, Request{}, err
	}
	done := sql.NullString{String: t.now, Valid: true}
	if _, err := t.q.SetRequestStatus(ctx, db.SetRequestStatusParams{Status: StatusDone, Step: nullStr(nonEmpty(StepChanged)), FinishedAt: done, UpdatedAt: t.now, ID: id}); err != nil {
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

// StartCheck gives a queued request to an agent, and returns it as it is then. One that was left checking without a
// proposal, by a gad that stopped, starts again too.
func (t *Tx) StartCheck(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != StatusReview || deref(r.Step) != StepQueued && r.Proposal != nil {
		return r, ErrRequestChanged
	}
	// The last check's proposal goes: until this one saves its own, there's none to make.
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		CheckSession: nullStr(r.CheckSession), Status: StatusReview, Step: nullStr(nonEmpty(StepChecking)), UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// Check is what a check found: what it looked at, the questions only the user can answer, the changes it proposes,
// and the version of each plan it looked at.
type Check struct {
	Title    string // what the agent calls the request: the title of one in words that the user gave none
	Session  string
	Agent    string
	Proposal json.RawMessage
	Checked  []CheckNote       // kind check: verdict fine or fix
	Issues   []string          // kind issue: each a question, in the format of a decision's design
	Versions map[string]string // plan ID: its updated_at when the check started
	Model    string            // the model that checked it, as gad names it (opus_5.5): a review's is recorded on its plan
	// Artifacts are the notes and links it wrote. A note whose title the request has already is a new text for it.
	Artifacts []NewRequestArtifact
}

// CheckNote is one thing a check looked at.
type CheckNote struct {
	Verdict string // fine, or fix when the agent can settle it
	Body    string
}

// reviewed records an AI review of a review request's plan, by model, now: when its check asks nothing, and again once
// gad has made the changes it proposed (CarryOut), so that they don't count as changes since it. model "" keeps the
// model recorded already, else is "unknown". read is each plan's version when the check read it: a plan changed since
// isn't marked reviewed, since the review didn't see that change (nil: CarryOut checked the versions already). Another
// kind of request records nothing.
func (t *Tx) reviewed(ctx context.Context, r Request, model string, read map[string]string) error {
	if r.Kind != RequestReview {
		return nil
	}
	for _, p := range r.Plans {
		if v, ok := read[p.PlanID]; ok {
			now, err := t.PlanVersion(ctx, p.PlanID)
			if err != nil {
				return err
			}
			if now != v {
				continue
			}
		}
		m := model
		if m == "" {
			review, err := t.Review(ctx, p.PlanID)
			if err != nil {
				return err
			}
			if m = deref(review.AIModel); m == "" {
				m = "unknown"
			}
		}
		if _, err := t.SetAIReview(ctx, p.PlanID, m); err != nil {
			return err
		}
	}
	return nil
}

// SaveCheck saves what a check found, if the request is as it was when the check started (updatedAt). It closes the
// replies it was given. An issue makes the request the user's; with none, a request that only checks gives them its
// drafts, or is done with none, and another stays in review until gad makes the changes.
func (t *Tx) SaveCheck(ctx context.Context, ref, updatedAt string, c Check) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if r.Status != StatusReview || deref(r.Step) != StepChecking || r.UpdatedAt != updatedAt {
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
	if err := t.closeReviewed(ctx, r.ID); err != nil {
		return r, err
	}
	for _, q := range c.Issues {
		if err := t.fileQuestion(ctx, r.ID, q); err != nil {
			return r, err
		}
	}
	if title := strings.TrimSpace(c.Title); title != "" && r.Title == AutoTitle(r.Action, r.Body) && r.Title != title &&
		(r.Kind == RequestGeneral || r.Kind == RequestUpdate || r.Kind == RequestNewPlan) {
		if err := t.q.SetRequestTitle(ctx, db.SetRequestTitleParams{Title: title, UpdatedAt: t.now, ID: r.ID}); err != nil {
			return r, err
		}
	}
	if err := t.saveCheckArtifacts(ctx, r, c.Artifacts); err != nil {
		return r, err
	}
	for planID, v := range c.Versions {
		if err := t.q.SetRequestPlanVersion(ctx, db.SetRequestPlanVersionParams{PlanVersion: nullStr(&v), UpdatedAt: t.now, RequestID: r.ID, PlanID: planID}); err != nil {
			return r, err
		}
	}
	// A blocker the agent filed itself (gad blockers create) waits for the user too.
	bs, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return r, err
	}
	status, step := StatusReview, StepApplying
	switch {
	case len(c.Issues) > 0 || slices.ContainsFunc(bs, RequestBlocker.Open):
		status, step = StatusOpen, StepQuestions
	case r.CheckOnly && hasChanges(c.Proposal):
		status, step = StatusOpen, StepDraft
	case r.CheckOnly:
		status, step = StatusDone, StepUnchanged
	}
	if err := checkMove(r, status, step); err != nil {
		return r, err
	}
	// A review that asks nothing, its own blockers included, is done; one that asks is done once a later check asks nothing.
	if step != StepQuestions {
		if err := t.reviewed(ctx, r, c.Model, c.Versions); err != nil {
			return r, err
		}
	}
	proposal := sql.NullString{String: string(c.Proposal), Valid: len(c.Proposal) > 0}
	if _, err := t.q.SetRequestCheck(ctx, db.SetRequestCheckParams{
		Proposal: proposal, CheckSession: nullStr(nonEmpty(c.Session)), Status: status, Step: nullStr(&step), FinishedAt: t.finishedAt(status),
		UpdatedAt: t.now, ID: r.ID,
	}); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

// Issues returns a request's blockers as issues, oldest first, each with the user's answer to it, if any. They're what the
// page showed before request blockers had a page of their own.
func (t *Tx) Issues(ctx context.Context, id string) ([]Issue, error) {
	bs, err := t.RequestBlockers(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]Issue, 0, len(bs))
	for _, b := range bs {
		x := Issue{Comment: plan.Comment{
			ID: b.ID, BlockerID: plan.NullID(b.ID), Kind: "issue", Body: "**" + b.Title + "**", Actor: "agent", CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
		}, Slug: b.Slug, Status: b.Status, Step: b.Step}
		if b.Body != nil {
			x.Body += "\n\n" + *b.Body
		}
		if b.Status != StatusOpen && deref(b.Step) != StepClarify && deref(b.Step) != StepOther && (b.Outcome != nil || b.ResolvedAt != nil) {
			for i := len(b.Thread) - 1; i >= 0; i-- {
				if b.Thread[i].Kind == plan.CommentAnswer {
					a := b.Thread[i]
					x.Answer = &a
					break
				}
			}
			if x.Answer == nil && b.Outcome != nil && b.ResolvedAt != nil {
				x.Answer = &plan.Comment{ID: b.ID, Kind: plan.CommentAnswer, Body: *b.Outcome, Actor: "gad", CreatedAt: *b.ResolvedAt, UpdatedAt: *b.ResolvedAt}
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// Issue is a question that a check asked the user, with their answer: a request blocker, as the page shows it.
type Issue struct {
	plan.Comment
	Slug   string        `json:"slug"`   // B1
	Status string        `json:"status"` // its blocker's
	Step   *string       `json:"step"`
	Answer *plan.Comment `json:"answer"`
}

// AnswerIssue saves the user's answer to an issue of an open request, or changes the one they gave. It's saved as they
// click, and the agent sees it only when they send the request back (ResubmitRequest).
func (t *Tx) AnswerIssue(ctx context.Context, ref, issueID, body string) (Issue, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return Issue{}, err
	}
	if !takesAnswers(r) {
		if _, err := t.RequestBlocker(ctx, r.ID, issueID); err != nil {
			return Issue{}, fmt.Errorf("request %s has no issue %s: %w", r.Slug, issueID, ErrNotFound)
		}
		return Issue{}, fmt.Errorf("request %s is %s, so it doesn't take answers", r.Slug, r.Status)
	}
	b, err := t.AnswerRequestBlocker(ctx, r.ID, issueID, body)
	if errors.Is(err, ErrNotFound) {
		return Issue{}, fmt.Errorf("request %s has no issue %s: %w", r.Slug, issueID, ErrNotFound)
	}
	if err != nil {
		return Issue{}, err
	}
	issues, err := t.Issues(ctx, r.ID)
	if err != nil {
		return Issue{}, err
	}
	i := slices.IndexFunc(issues, func(x Issue) bool { return x.ID == b.ID })
	return issues[i], nil
}

// takesAnswers reports whether a request waits for the user's replies to its blockers.
func takesAnswers(r Request) bool {
	return r.Status == StatusReady || r.Status == StatusOpen && deref(r.Step) == StepQuestions
}

// ResubmitRequest sends a request back to the agent, once every blocker has a reply: it's queued for a check, which
// gets them.
func (t *Tx) ResubmitRequest(ctx context.Context, ref string) (Request, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return r, err
	}
	if !takesAnswers(r) {
		return r, fmt.Errorf("request %s is %s: only one that waits for your answers goes back to the agent", r.Slug, r.Status)
	}
	bs, err := t.RequestBlockers(ctx, r.ID)
	if err != nil {
		return r, err
	}
	var open []string
	for _, b := range bs {
		if b.Status == StatusOpen {
			open = append(open, b.Slug+" "+b.Title)
		}
	}
	if len(open) > 0 {
		return r, fmt.Errorf("answer or send back every blocker first; %d %s open: %s", len(open), map[bool]string{true: "is", false: "are"}[len(open) == 1], strings.Join(open, "; "))
	}
	if err := t.moveRequest(ctx, r, StatusReview, StepQueued, ""); err != nil {
		return r, err
	}
	if err := t.moveRequestBlockers(ctx, r.ID, StatusReady, StatusReview); err != nil {
		return r, err
	}
	return t.Request(ctx, r.ID)
}

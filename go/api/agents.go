package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"gad/internal/agent"
	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The agents that the page starts. The user sends a batch of
// questions, and each gets a run of its own. Runs are only in memory: if gad stops, so do they, and the
// questions are as they were before.

// maxRuns is how many agents work at a time, over all plans. They use up the user's Claude plan, and any
// program on this machine can send a batch.
const maxRuns = 2

// Runner runs an agent. agent.Claude is one.
type Runner interface {
	Installed() bool
	Run(ctx context.Context, r agent.Request) (agent.Reply, error)
}

// AgentConfig is what Agents need.
type AgentConfig struct {
	Runner Runner
	Dir    string       // the checkout the agents read; "" for none
	Repos  []string     // what its repo is called; none when it isn't known
	Change store.Change // how what they change is recorded, but for the session
	By     plan.Comment // who their comments are from, but for the session
	Log    *slog.Logger // gets a line when a run starts and when it ends; nil logs none
	// MergedPRs lists a branch's merged PRs in the repo of dir, for a check: the agent can't ask GitHub. Nil asks no one.
	MergedPRs func(ctx context.Context, dir, branch string) ([]gitrepo.PR, error)
}

// Agents runs agents on questions, at most maxRuns at a time, the rest in the order they were sent. A nil
// *Agents can't start any.
type Agents struct {
	AgentConfig
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu      sync.Mutex
	running int
	drained bool // see Drain
	queue   []*run
	runs    map[runKey]*run // the last run for each question, until it's done or the question is answered
}

type runKey struct{ plan, id string } // their IDs

type run struct {
	asked
	state   string
	problem agent.Problem
	detail  string
	started time.Time
	ctx     context.Context
	cancel  context.CancelFunc
	do      func(ctx context.Context, started string) error
}

// What a run can be doing. One that's done has no state: its reply is in the question's thread.
const (
	runWaiting = "waiting" // for another one to finish
	runRunning = "running"
	runStopped = "stopped" // by the user
	runFailed  = "failed"
	runChanged = "changed" // the question changed meanwhile, so the reply wasn't used
)

// errChanged is returned by a run whose question changed meanwhile.
var errChanged = errors.New("the question changed while the agent worked")

// NewAgents returns Agents with nothing running. Close stops them.
func NewAgents(c AgentConfig) *Agents {
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	a := &Agents{AgentConfig: c, runs: map[runKey]*run{}}
	a.ctx, a.stop = context.WithCancel(context.Background())
	return a
}

// Close stops every run, and waits until their processes are gone.
func (a *Agents) Close() {
	a.mu.Lock()
	for _, r := range a.runs {
		if r.live() {
			a.end(r)
		}
	}
	a.stop()
	a.mu.Unlock()
	a.wg.Wait()
}

// errDrained is what a run is told that Drain keeps from starting.
const errDrained = "gad is about to restart as a new version. Submit it again after that"

// Drain lets the runs that are working finish, and starts no others until Resume. The waiting ones fail: what the
// user wrote stays, to be sent again.
func (a *Agents) Drain() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.drained = true
	for _, r := range a.queue {
		r.state, r.problem, r.detail = runFailed, agent.Failed, errDrained
		r.cancel()
	}
	a.queue = nil
}

// Resume undoes Drain.
func (a *Agents) Resume() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.drained = false
}

// Running is how many runs are working.
func (a *Agents) Running() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running
}

func (r *run) live() bool { return r.state == runWaiting || r.state == runRunning }

// start queues a run for a question, unless it has one under way. One for the question as it was before it
// changed is stopped, since its reply wouldn't be used.
func (a *Agents) start(q asked, do func(context.Context, string) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	if old := a.runs[q.key()]; old != nil && old.live() {
		if old.updatedAt == q.updatedAt {
			a.Log.Info("Agent request skipped", append(q.attrs(), "under_way", old.request)...)
			return
		}
		a.end(old)
	}
	// Not the request's context: a run goes on when the page is closed.
	r := &run{asked: q, state: runWaiting, do: do}
	r.ctx, r.cancel = context.WithCancel(a.ctx)
	a.runs[q.key()] = r
	if a.drained {
		r.state, r.problem, r.detail = runFailed, agent.Failed, errDrained
		r.cancel()
		return
	}
	a.queue = append(a.queue, r)
	a.next()
}

// next starts waiting runs while there's room. The caller holds mu.
func (a *Agents) next() {
	for a.running < maxRuns && len(a.queue) > 0 {
		r := a.queue[0]
		a.queue = a.queue[1:]
		r.state, r.started = runRunning, time.Now()
		a.running++
		a.Log.Info("Agent request sent", r.attrs()...)
		a.wg.Go(func() {
			err := r.do(r.ctx, r.started.UTC().Format(time.RFC3339Nano))
			a.finish(r, err)
		})
	}
}

func (a *Agents) finish(r *run, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer r.cancel()
	a.running--
	defer a.next()
	var failed *agent.Error
	switch {
	case err == nil: // also when it was told to stop too late
		if a.runs[r.key()] == r {
			delete(a.runs, r.key())
		}
		r.state = "done"
	case r.state == runStopped:
	case errors.Is(err, errChanged):
		r.state = runChanged
	case errors.As(err, &failed):
		r.state, r.problem, r.detail = runFailed, failed.Problem, failed.Detail
		if failed.Problem == agent.NotLoggedIn || failed.Problem == agent.UsageLimit {
			// The others would fail the same way.
			for _, w := range a.queue {
				w.state, w.problem, w.detail = r.state, r.problem, r.detail
				w.cancel()
				a.logEnd(w)
			}
			a.queue = nil
		}
	default:
		r.state, r.problem, r.detail = runFailed, agent.Failed, err.Error()
	}
	a.logEnd(r)
}

// logEnd logs how a run ended, at error when it failed. One that never started has no duration. The caller holds mu.
func (a *Agents) logEnd(r *run) {
	attrs := append(r.attrs(), "state", r.state)
	level, msg := slog.LevelInfo, "Agent response received"
	switch r.state {
	case runStopped:
		msg = "Agent request stopped"
	case runChanged:
		msg = "Agent response not used"
	case runFailed:
		level, msg = slog.LevelError, "Agent request failed"
		attrs = append(attrs, "problem", r.problem, "detail", r.detail)
	}
	if !r.started.IsZero() {
		attrs = append(attrs, "duration_ms", time.Since(r.started).Milliseconds())
	}
	a.Log.Log(context.Background(), level, msg, attrs...)
}

// halt stops the runs of a plan, or of one of its questions when id isn't "". With forget, nothing is
// left of them: the user answered, so what a run did before that doesn't matter.
func (a *Agents) halt(planID, id string, forget bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, r := range a.runs {
		if key.plan != planID || (id != "" && key.id != id) {
			continue
		}
		if r.live() {
			a.end(r)
		}
		if forget {
			delete(a.runs, key)
		}
	}
}

// end stops a run that's live. The caller holds mu.
func (a *Agents) end(r *run) {
	if r.state == runWaiting { // finish logs one that's running, once it's gone
		defer a.logEnd(r)
	}
	r.state = runStopped
	r.cancel()
	a.queue = slices.DeleteFunc(a.queue, func(w *run) bool { return w == r })
}

// PageAgent is what the page needs to know to send questions to an agent.
type PageAgent struct {
	// Off is why none can be started: not_installed, no_checkout, or other_repo, with the place of
	// that repo in Where. "" when one can.
	Off   string    `json:"off"`
	Where string    `json:"where"`
	Max   int       `json:"max"` // how many work at a time
	Runs  []PageRun `json:"runs"`
}

// PageRun is a run that isn't done: see the states above.
type PageRun struct {
	Task      string        `json:"task"` // the question's number
	State     string        `json:"state"`
	StartedAt string        `json:"started_at"` // "" while it waits
	Problem   agent.Problem `json:"problem"`    // why it failed
	Detail    string        `json:"detail"`
}

// page is the state of the plan's runs, in the order of its questions.
func (a *Agents) page(doc plan.Document, origin plan.StoredPlan) PageAgent {
	p := PageAgent{Max: maxRuns, Runs: []PageRun{}}
	p.Off, p.Where = a.off(origin)
	if a == nil {
		return p
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, b := range doc.Blockers {
		r := a.runs[runKey{doc.Plan.ID, b.ID}]
		if r == nil {
			continue
		}
		pr := PageRun{Task: b.Slug, State: r.state, Problem: r.problem, Detail: r.detail}
		if !r.started.IsZero() {
			pr.StartedAt = r.started.UTC().Format(time.RFC3339Nano)
		}
		p.Runs = append(p.Runs, pr)
	}
	return p
}

// PageStarted is a question that an agent started on and hasn't finished, other than one this server runs.
type PageStarted struct {
	Task      string `json:"task"`  // the question's number
	Where     string `json:"where"` // the checkout and branch it runs in; "" when not known
	StartedAt string `json:"started_at"`
}

// startedOn finds the questions of a plan that other agents have: sessions in a terminal, and those of another gad serve.
func (a *Agents) startedOn(ctx context.Context, tx *store.Tx, doc plan.Document) ([]PageStarted, error) {
	out := []PageStarted{}
	runs, err := tx.UnfinishedRuns(ctx, doc.Plan.ID)
	if err != nil {
		return out, err
	}
	for _, b := range doc.Blockers {
		if u, ok := runs[b.ID]; ok && !a.has(u) {
			out = append(out, PageStarted{Task: b.Slug, Where: strings.TrimPrefix(u.Where(), " in "), StartedAt: u.StartedAt})
		}
	}
	return out, nil
}

// has reports whether an unfinished start is that of a run of this server.
func (a *Agents) has(u store.Unfinished) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.runs {
		if r.id == u.RowID && r.session() == u.Session {
			return true
		}
	}
	return false
}

func (a *Agents) off(origin plan.StoredPlan) (why, where string) {
	switch {
	case a != nil && a.Dir == "": // first: the daemon has no checkout, nor a PATH that Claude Code is on
		return "no_checkout", ""
	case a == nil || !a.Runner.Installed():
		return "not_installed", ""
	case !store.InRepo(origin.Repo, a.Repos): // it would read the wrong code
		if origin.Worktree != nil {
			return "other_repo", *origin.Worktree
		}
		return "other_repo", *origin.Repo
	}
	return "", ""
}

// getAgents is GET /api/plans/{slug}/agent: how the runs are going.
func (c Config) getAgents(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	origin, err := c.origin(r.Context(), slug)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	doc, _, err := c.Store.LoadUpdated(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		err = refuse(http.StatusNotFound, "no plan %q", slug)
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, c.Agents.page(doc, origin))
}

// refused is a question of a batch that wasn't sent.
type refused struct {
	Task  string `json:"task"`
	Error string `json:"error"`
}

// startAgents is POST /api/plans/{slug}/agent: a batch of questions for agents, each with its
// updated_at, as read. One that changed since is refused by itself, and the others still start.
func (c Config) startAgents(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Questions []struct {
			Task      string `json:"task"`
			UpdatedAt string `json:"updated_at"`
			TakeOver  bool   `json:"take_over"` // the user knows that another agent started on it
		} `json:"questions"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	slug := r.PathValue("slug")
	origin, err := c.origin(r.Context(), slug)
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	no := []refused{}
	var asked []asked
	page, err := c.change(r.Context(), slug, func(tx *store.Tx, doc *plan.Document, page mdplan.Page) error {
		if off, _ := c.Agents.off(origin); off != "" {
			return refuse(http.StatusConflict, "no agent can be started on this plan")
		}
		if len(in.Questions) == 0 {
			return refuse(http.StatusBadRequest, "questions is empty")
		}
		for _, q := range in.Questions {
			ask, err := c.ask(r.Context(), tx, doc, page, q.Task, q.UpdatedAt, q.TakeOver)
			var why refusal
			if errors.As(err, &why) {
				no = append(no, refused{q.Task, why.msg})
				continue
			}
			if err != nil {
				return err
			}
			asked = append(asked, ask)
		}
		return nil
	}, func() {
		tasks := []string{}
		for i := range asked {
			if asked[i].request = requestID(r.Context()); asked[i].request == "" {
				asked[i].request = plan.NewID()
			}
			tasks = append(tasks, asked[i].number)
		}
		c.Agents.Log.Info("Blockers submitted", "request_id", requestID(r.Context()), "plan", slug,
			"blockers", len(in.Questions), "sent", len(asked), "refused", len(no), "tasks", strings.Join(tasks, ","))
		for _, q := range asked {
			c.Agents.start(q, func(ctx context.Context, started string) error { return c.answerAsked(ctx, q, started) })
		}
	})
	if err != nil {
		writeRefusal(w, err, page)
		return
	}
	writeValue(w, http.StatusOK, struct {
		Page    Page      `json:"page"`
		Refused []refused `json:"refused"`
	}{page, no})
}

// asked is a question as it was when it was sent to an agent.
type asked struct {
	plan, id     string // the plan's ID and the question's
	slug, number string // what they're called
	what         string // mdplan.SubmitClarify or SubmitReview
	updatedAt    string // the question's: if it's another one later, the reply isn't used
	comment      string // the ID of what the user wrote, which the reply is to
	request      string // the ID of the HTTP request that sent it
	takeOver     bool   // start on it though another agent has
}

// session is what the run is called in the log of what agents start on. Claude Code's own session isn't known before it
// replies.
func (q asked) session() string { return "serve-" + q.request }

func (q asked) key() runKey { return runKey{q.plan, q.id} }

// attrs are what each log line about the question's run starts with. The request ID and the question
// together are one run's.
func (q asked) attrs() []any {
	return []any{"request_id", q.request, "plan", q.slug, "task", q.number, "plan_id", q.plan, "blocker_id", q.id, "kind", q.what}
}

// ask checks that a question can be sent, and makes sure that what the user wrote on it is a comment.
func (c Config) ask(ctx context.Context, tx *store.Tx, doc *plan.Document, page mdplan.Page, number, updatedAt string, takeOver bool) (asked, error) {
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind == plan.BlockerQuestion })
	if i < 0 {
		return asked{}, refuse(http.StatusNotFound, "there's no question %s", number)
	}
	b, shown := doc.Blockers[i], findTask(page, number)
	if err := unchanged(shown.Question.UpdatedAt, updatedAt, "question"); err != nil {
		return asked{}, err
	}
	if shown.Question.Submit == "" {
		return asked{}, refuse(http.StatusConflict, "there's nothing here for an agent to do")
	}
	runs, err := tx.UnfinishedRuns(ctx, doc.Plan.ID)
	if err != nil {
		return asked{}, err
	}
	if u, ok := runs[b.ID]; ok && !takeOver && !c.Agents.has(u) {
		return asked{}, refuse(http.StatusConflict, "another agent has started on it")
	}
	comments, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return asked{}, err
	}
	said, ok := plan.AnswerComment(comments, b)
	if !ok { // saved some other way than on the page, such as by a push
		said = c.User
		said.BlockerID, said.Kind, said.Body = plan.NullID(b.ID), plan.CommentSendBack, *b.Outcome
		if said, err = tx.AddComment(ctx, said); err != nil {
			return asked{}, err
		}
	}
	return asked{
		plan: doc.Plan.ID, id: b.ID, slug: doc.Plan.Slug, number: b.Slug,
		what: shown.Question.Submit, updatedAt: shown.Question.UpdatedAt, comment: said.ID, takeOver: takeOver,
	}, nil
}

// stopAgents is DELETE /api/plans/{slug}/agent, for all of the plan's runs, or .../agent/{number} for one
// question's. The questions stay as they are, to be sent again.
func (c Config) stopAgents(w http.ResponseWriter, r *http.Request) {
	slug, number := r.PathValue("slug"), r.PathValue("number")
	doc, _, err := c.Store.LoadUpdated(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		err = refuse(http.StatusNotFound, "no plan %q", slug)
	}
	id := ""
	if i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind == plan.BlockerQuestion }); i >= 0 {
		id = doc.Blockers[i].ID
	} else if err == nil && number != "" {
		err = refuse(http.StatusNotFound, "plan %s has no question %s", slug, number)
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	c.Agents.halt(doc.Plan.ID, id, false)
	c.getAgents(w, r)
}

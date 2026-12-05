package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"gad/internal/agent"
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
	Log    *slog.Logger // gets a line for each run; nil logs none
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

type runKey struct{ plan, task string } // their IDs

type run struct {
	key     runKey
	stamp   string // the question's updated_at when it was sent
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
	a := &Agents{AgentConfig: c, runs: map[runKey]*run{}}
	a.ctx, a.stop = context.WithCancel(context.Background())
	return a
}

// Close stops every run, and waits until their processes are gone.
func (a *Agents) Close() {
	a.mu.Lock()
	a.queue = nil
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
func (a *Agents) start(key runKey, stamp string, do func(context.Context, string) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx.Err() != nil {
		return
	}
	if old := a.runs[key]; old != nil && old.live() {
		if old.stamp == stamp {
			return
		}
		a.end(old)
	}
	// Not the request's context: a run goes on when the page is closed.
	r := &run{key: key, stamp: stamp, state: runWaiting, do: do}
	r.ctx, r.cancel = context.WithCancel(a.ctx)
	a.runs[key] = r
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
		if a.runs[r.key] == r {
			delete(a.runs, r.key)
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
			}
			a.queue = nil
		}
	default:
		r.state, r.problem, r.detail = runFailed, agent.Failed, err.Error()
	}
	if a.Log != nil {
		a.Log.Info("agent run", "plan_id", r.key.plan, "task_id", r.key.task, "state", r.state, "problem", r.problem,
			"duration_ms", time.Since(r.started).Milliseconds())
	}
}

// halt stops the runs of a plan, or of one of its questions when task isn't "". With forget, nothing is
// left of them: the user answered, so what a run did before that doesn't matter.
func (a *Agents) halt(planID, task string, forget bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, r := range a.runs {
		if key.plan != planID || (task != "" && key.task != task) {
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

// page is the state of the plan's runs, in the order of its tasks.
func (a *Agents) page(doc plan.Document, origin plan.StoredPlan) PageAgent {
	p := PageAgent{Max: maxRuns, Runs: []PageRun{}}
	p.Off, p.Where = a.off(origin)
	if a == nil {
		return p
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range doc.Tasks {
		r := a.runs[runKey{doc.Plan.ID, t.ID}]
		if r == nil {
			continue
		}
		pr := PageRun{Task: t.Slug, State: r.state, Problem: r.problem, Detail: r.detail}
		if !r.started.IsZero() {
			pr.StartedAt = r.started.UTC().Format(time.RFC3339Nano)
		}
		p.Runs = append(p.Runs, pr)
	}
	return p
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
			ask, err := c.ask(r.Context(), tx, doc, page, q.Task, q.UpdatedAt)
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
		for _, q := range asked {
			c.Agents.start(runKey{q.plan, q.task}, q.updatedAt, func(ctx context.Context, started string) error { return c.answerAsked(ctx, q, started) })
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
	plan, task string // their IDs
	what       string // mdplan.SubmitClarify or SubmitReview
	updatedAt  string // the question's: if it's another one later, the reply isn't used
	comment    string // the ID of what the user wrote, which the reply is to
}

// ask checks that a question can be sent, and makes sure that what the user wrote on it is a comment.
func (c Config) ask(ctx context.Context, tx *store.Tx, doc *plan.Document, page mdplan.Page, number, updatedAt string) (asked, error) {
	i := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == number && t.Kind == plan.KindDecision })
	if i < 0 {
		return asked{}, refuse(http.StatusNotFound, "there's no decision %s", number)
	}
	t, shown := doc.Tasks[i], findTask(page, number)
	if err := unchanged(shown.Question.UpdatedAt, updatedAt, "question"); err != nil {
		return asked{}, err
	}
	if shown.Question.Submit == "" {
		return asked{}, refuse(http.StatusConflict, "there's nothing here for an agent to do")
	}
	comments, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return asked{}, err
	}
	said, ok := plan.AnswerComment(comments, t)
	if !ok { // saved some other way than on the page, such as by a push
		said = c.User
		said.TaskID, said.Kind, said.Body = plan.NullID(t.ID), plan.CommentSendBack, *t.Comments
		if said, err = tx.AddComment(ctx, said); err != nil {
			return asked{}, err
		}
	}
	return asked{doc.Plan.ID, t.ID, shown.Question.Submit, shown.Question.UpdatedAt, said.ID}, nil
}

// stopAgents is DELETE /api/plans/{slug}/agent, for all of the plan's runs, or .../agent/{number} for one
// question's. The questions stay as they are, to be sent again.
func (c Config) stopAgents(w http.ResponseWriter, r *http.Request) {
	slug, number := r.PathValue("slug"), r.PathValue("number")
	doc, _, err := c.Store.LoadUpdated(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		err = refuse(http.StatusNotFound, "no plan %q", slug)
	}
	task := ""
	if i := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.Slug == number }); i >= 0 {
		task = doc.Tasks[i].ID
	} else if err == nil && number != "" {
		err = refuse(http.StatusNotFound, "plan %s has no task %s", slug, number)
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	c.Agents.halt(doc.Plan.ID, task, false)
	c.getAgents(w, r)
}

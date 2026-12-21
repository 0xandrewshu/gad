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
	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The agents that the page starts. The user sends a batch of
// questions, and each gets a run of its own. Runs are only in memory: if gad stops, so do they, and the
// questions are as they were before.

// Runner runs an agent. agent.Claude is one.
type Runner interface {
	Installed() bool
	Run(ctx context.Context, r agent.Request) (agent.Reply, error)
}

// AgentConfig is what Agents need.
type AgentConfig struct {
	Runner Runner
	// Parallel is how many work at a time, over all plans (agents.parallel); 0 is the default.
	Parallel int
	// Author is the model that writes replies, rewrites and questions (agents.author).
	Author agent.Model
	// Reviewer is the model that reads what the author wrote before it's saved (agents.reviewer). With no name, none does.
	Reviewer agent.Model
	Dir      string   // the checkout the agents read; "" for none
	Repos    []string // what its repo is called; none when it isn't known
	// ReadDirs are the folders every agent may read as well (agents.read_dirs), as the git repos
	// in them (agent.Repos). A request can name more.
	ReadDirs []string
	Change   store.Change // how what they change is recorded, but for the session
	By       plan.Comment // who their comments are from, but for the session
	Log      *slog.Logger // gets a line when a run starts and when it ends; nil logs none
	// Checkout finds a checkout on this machine of a plan of another repo than Dir's, for an agent to read: "" when
	// there's none. Nil finds none, and then agents only read plans of Dir's repo.
	Checkout func(ctx context.Context, tx *store.Tx, origin plan.StoredPlan) string
	// Anywhere: with no Dir, as the background daemon has none, run a blocker's agent, when no client machine is
	// assigned it, and a request's, in whatever checkouts Checkout finds on this machine.
	Anywhere bool
	// Off: the user turned this server's agents off, so Runner starts none. OffBy is the setting that did
	// (config.Resolved.AgentsOn), for the page.
	Off   bool
	OffBy string
	// MergedPRs lists a branch's merged PRs in the repo of dir, for a check: the agent can't ask GitHub. Nil asks no one.
	MergedPRs func(ctx context.Context, dir, branch string) ([]gitrepo.PR, error)
}

// Agents runs agents on questions, at most Parallel at a time, the rest in the order they were sent. A nil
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
	sends   map[runKey]int  // how often each question was sent, so that an older run's failure isn't saved
	remote  map[string]bool // plans with a review or Other job a client daemon has taken (setRemote)
}

// setRemote says which plans have a review or Other job that a client daemon has taken: a run of those here waits
// for it (reviewing). Runs that waited for one that ended start.
func (a *Agents) setRemote(plans map[string]bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.remote = plans
	a.next()
}

// busyOn reports whether a review or an Other run of the plan runs here: a client daemon's waits for it.
func (a *Agents) busyOn(planID string) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, o := range a.runs {
		if o.state == runRunning && changesPlan(o.what) && o.plan == planID {
			return true
		}
	}
	return false
}

// send counts that a question is sent, and returns which time it is. It's called in the transaction that sends it.
func (a *Agents) send(k runKey) int {
	if a == nil {
		return 0
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sends == nil {
		a.sends = map[runKey]int{}
	}
	a.sends[k]++
	return a.sends[k]
}

// sentSince reports whether the question was sent again after the send q is of.
func (a *Agents) sentSince(q asked) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sends[q.key()] != q.send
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
	if c.Parallel == 0 {
		c.Parallel = config.DefaultAgents.Parallel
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
		a.neverRan(r, &agent.Error{Problem: agent.Failed, Detail: errDrained})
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

// busy reports whether this server has a run under way on the question, or waiting for its turn.
func (a *Agents) busy(k runKey) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.runs[k]
	return r != nil && r.live()
}

// underWay reports whether this server runs the question as it is now, or will when its turn comes.
func (a *Agents) underWay(q asked) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	r := a.runs[q.key()]
	return r != nil && r.live() && r.updatedAt == q.updatedAt
}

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
		a.neverRan(r, &agent.Error{Problem: agent.Failed, Detail: errDrained})
		return
	}
	a.queue = append(a.queue, r)
	a.next()
}

// next starts waiting runs while there's room. The caller holds mu.
func (a *Agents) next() {
	for a.running < a.Parallel {
		i := slices.IndexFunc(a.queue, func(r *run) bool { return !a.reviewing(r) })
		if i < 0 {
			return
		}
		r := a.queue[i]
		a.queue = slices.Delete(a.queue, i, i+1)
		r.state, r.started = runRunning, time.Now()
		a.running++
		a.Log.Info("Agent request sent", r.attrs()...)
		a.wg.Go(func() {
			err := r.do(r.ctx, r.started.UTC().Format(time.RFC3339Nano))
			a.finish(r, err)
		})
	}
}

// reviewing reports whether r is a review or an Other run of a plan that another of those is under way on. It waits
// until that one is saved, so that its prompt has what that one changed: two reviews side by side each filed the same
// question. The caller holds mu.
func (a *Agents) reviewing(r *run) bool {
	if !changesPlan(r.what) {
		return false
	}
	if a.remote[r.plan] { // a client daemon's
		return true
	}
	for _, o := range a.runs {
		if o != r && o.state == runRunning && changesPlan(o.what) && o.plan == r.plan {
			return true
		}
	}
	return false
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
				a.neverRan(w, failed)
				a.gaveUp(w)
			}
			a.queue = nil
		}
	default:
		r.state, r.problem, r.detail = runFailed, agent.Failed, err.Error()
	}
	a.logEnd(r)
	if r.state == runFailed {
		a.gaveUp(r)
	}
}

// gaveUp hands what a failed run was on back to the user, but not when the server is going away (the run didn't
// fail: gad did) or another agent has it. The caller holds mu.
func (a *Agents) gaveUp(r *run) {
	if r.failed != nil && a.ctx.Err() == nil && r.problem != problemTaken {
		a.wg.Go(r.failed)
	}
}

// neverRan ends the stage of a run that ends before its turn. The caller holds mu.
func (a *Agents) neverRan(r *run, why error) {
	if r.unstarted != nil {
		a.wg.Go(func() { r.unstarted(why) })
	}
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
// It returns the questions whose run was live.
func (a *Agents) halt(planID, id string, forget bool) (stopped []string) {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, r := range a.runs {
		if key.plan != planID || (id != "" && key.id != id) {
			continue
		}
		if r.live() {
			a.end(r)
			stopped = append(stopped, key.id)
		}
		if forget {
			delete(a.runs, key)
		}
	}
	return stopped
}

// end stops a run that's live. The caller holds mu.
func (a *Agents) end(r *run) {
	if r.state == runWaiting { // finish logs one that's running, once it's gone
		defer a.logEnd(r)
		a.neverRan(r, &agent.Error{Problem: agent.Stopped})
	}
	r.state = runStopped
	r.cancel()
	a.queue = slices.DeleteFunc(a.queue, func(w *run) bool { return w == r })
}

// PageAgent is what the page needs to know to send questions to an agent.
type PageAgent struct {
	// Off is why none can be started: turned_off, with the setting that did it in Where, not_installed, no_checkout, or
	// other_repo, with the place of that repo in Where. "" when one can.
	Off   string    `json:"off"`
	Where string    `json:"where"`
	Max   int       `json:"max"` // how many work at a time
	Runs  []PageRun `json:"runs"`
	// Copied is the questions and actions, by number, that wait for the shared database's agents, which this one was copied
	// from: the ones here leave them alone until the user changes or sends them here.
	Copied   []string `json:"copied"`
	Reviewer bool     `json:"reviewer"` // whether a second agent here reviews what one writes
	// Work is the runs that go on, with their stages, on any server or machine, and Batch how far the last Submit is; null
	// before the first. What's filed and read before the user is asked is in Work only.
	Work  []PageWork `json:"work"`
	Batch *PageBatch `json:"batch"`
}

// PageRun is a run that isn't done: see the states above.
type PageRun struct {
	Task      string        `json:"task"` // the question's number
	State     string        `json:"state"`
	StartedAt string        `json:"started_at"` // "" while it waits
	Problem   agent.Problem `json:"problem"`    // why it failed
	Detail    string        `json:"detail"`
	// Machine is where it runs or ran, where client daemons are in use, and Note a line about that.
	Machine string `json:"machine"`
	Note    string `json:"note"`

	sent string // for a client machine's run: when it was sent, to tell which of two failed attempts is later
}

// max is how many runs work at a time.
func (a *Agents) max() int {
	if a == nil {
		return config.DefaultAgents.Parallel
	}
	return a.Parallel
}

// page is the state of the plan's runs, in the order of its questions.
// dir is the plan's checkout, as checkout finds it.
func (a *Agents) page(doc plan.Document, origin plan.StoredPlan, dir string) PageAgent {
	p := PageAgent{Max: a.max(), Runs: []PageRun{}, Copied: []string{}, Work: []PageWork{}}
	p.Off, p.Where = a.off(origin, dir)
	if a == nil {
		return p
	}
	p.Reviewer = a.Reviewer.Name != ""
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
	Task      string        `json:"task"`    // the question's number
	Where     string        `json:"where"`   // the checkout and branch it runs in; "" when not known
	Machine   *plan.Machine `json:"machine"` // the machine it runs on; null when not known
	StartedAt string        `json:"started_at"`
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
			out = append(out, PageStarted{Task: b.Slug, Where: strings.TrimPrefix(u.Where(), " in "), Machine: u.Machine, StartedAt: u.StartedAt})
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

// checkout is where an agent reads a plan's code: Dir for a plan of its repo, else a checkout of the plan's repo on
// this machine, or "" when there's none. It reads in tx: the store has one connection, which tx holds.
func (a *Agents) checkout(ctx context.Context, tx *store.Tx, origin plan.StoredPlan) string {
	switch {
	case a == nil:
		return ""
	case a.Dir == "":
		// The background server has no Dir, so it claims what no machine is assigned: it runs the agent in a checkout
		// of the plan's repo on its own computer, daemons or not. (Checkout only finds this machine's.)
		if !a.Anywhere || a.Checkout == nil {
			return ""
		}
		return a.Checkout(ctx, tx, origin)
	case store.InRepo(origin.Repo, a.Repos):
		return a.Dir
	case a.Checkout != nil:
		return a.Checkout(ctx, tx, origin)
	}
	return ""
}

// off says why no agent can be started on a plan whose checkout is dir.
func (a *Agents) off(origin plan.StoredPlan, dir string) (why, where string) {
	switch {
	case a != nil && a.Off:
		return "turned_off", a.OffBy
	case a != nil && a.Dir == "" && dir == "": // before the next: a daemon with no checkout may have no PATH to Claude Code
		return "no_checkout", ""
	case a == nil || !a.Runner.Installed():
		return "not_installed", ""
	case dir == "": // it would read the wrong code
		switch {
		case origin.Worktree != nil:
			return "other_repo", *origin.Worktree
		case origin.Repo != nil:
			return "other_repo", *origin.Repo
		}
		return "other_repo", ""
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
	var dir string
	var away elsewhere
	if err := c.Store.View(r.Context(), func(tx *store.Tx) (err error) {
		dir = c.Agents.checkout(r.Context(), tx, origin)
		away, err = c.elsewhere(r.Context(), tx, doc, origin)
		return err
	}); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	writeValue(w, http.StatusOK, away.on(c.Agents, c.Agents.page(doc, origin, dir)))
}

// startAgents is POST /api/plans/{slug}/agent: a batch of questions for agents, each with its
// updated_at, as read. One that changed since is refused by itself, and the others still start.
func (c Config) startAgents(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Questions []toSend `json:"questions"`
	}
	if err := readBody(w, r, &in); err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	page, no, err := c.send(r.Context(), r.PathValue("slug"), func(*store.Tx, *plan.Document, mdplan.Page) ([]toSend, error) {
		if len(in.Questions) == 0 {
			return nil, refuse(http.StatusBadRequest, "questions is empty")
		}
		return in.Questions, nil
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

// toSend is a question or an action to send to an agent, by its number, with its updated_at as read.
type toSend struct {
	Task      string `json:"task"`
	UpdatedAt string `json:"updated_at"`
	TakeOver  bool   `json:"take_over"` // the user knows that another agent started on it
}

// send sends the questions that pick names to agents, as Send on the page does, and starts their runs once that's
// saved. One that can't be sent is refused by itself, and the others still go.
func (c Config) send(ctx context.Context, slug string, pick func(*store.Tx, *plan.Document, mdplan.Page) ([]toSend, error)) (Page, []refused, error) {
	origin, err := c.origin(ctx, slug)
	if err != nil {
		return Page{}, nil, err
	}
	no := []refused{}
	var asked []asked
	request := requestID(ctx) // all that's sent at once is one batch
	if request == "" {
		request = plan.NewID()
	}
	off := "" // why no agent starts here; the questions are sent all the same
	sent := 0
	page, err := c.change(ctx, slug, func(tx *store.Tx, doc *plan.Document, page mdplan.Page) error {
		off, _ = c.Agents.off(origin, c.Agents.checkout(ctx, tx, origin))
		qs, err := pick(tx, doc, page)
		if err != nil {
			return err
		}
		sent = len(qs)
		for _, q := range qs {
			ask, err := c.ask(ctx, tx, doc, page, q.Task, q.UpdatedAt, q.TakeOver)
			var why refusal
			if errors.As(err, &why) {
				no = append(no, refused{q.Task, why.msg})
				continue
			}
			if err != nil {
				return err
			}
			ask.request = request
			if err := c.dispatch(ctx, tx, doc.Plan.ID, origin, off, &ask); err != nil {
				return err
			}
			asked = append(asked, ask)
		}
		return nil
	}, func() {
		tasks := []string{}
		for i := range asked {
			tasks = append(tasks, asked[i].number)
		}
		if c.Agents == nil {
			return // this server starts none
		}
		c.Agents.Log.Info("Blockers submitted", "request_id", requestID(ctx), "plan", slug,
			"blockers", sent, "sent", len(asked), "refused", len(no), "tasks", strings.Join(tasks, ","))
		for _, q := range asked {
			if off != "" || q.elsewhere || mdplan.ForNextAgent(q.what) {
				continue
			}
			q.failed = func() { c.handBack(q) }
			c.startAsked(q)
		}
	})
	return page, no, err
}

// refused is a question of a batch that wasn't sent.
type refused struct {
	Task  string `json:"task"`
	Error string `json:"error"`
}

// asked is a question as it was when it was sent to an agent.
type asked struct {
	plan, id     string // the plan's ID and the question's
	slug, number string // what they're called
	what         string // mdplan.SubmitClarify, SubmitReview or SubmitOther
	updatedAt    string // the question's: if it's another one later, the reply isn't used
	comment      string // the ID of what the user wrote, which the reply is to
	request      string // the ID of the HTTP request that sent it
	batch        string // that of the first send, for one that moved here from a client machine; "" is request
	send         int    // which send of the question it is (Agents.send)
	takeOver     bool   // start on it though another agent has
	failed       func() // hands the question back to the user when the run fails; nil for a request's
	elsewhere    bool   // dispatch settled it: it's a client machine's, or came back
	// unstarted is called when the run ends without having started, with why; nil for a request's.
	unstarted func(error)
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
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() })
	if i < 0 {
		return asked{}, refuse(http.StatusNotFound, "there's no question %s", number)
	}
	b := doc.Blockers[i]
	stored, what := submitted(page, b)
	if err := unchanged(stored, updatedAt, "question"); err != nil {
		return asked{}, err
	}
	if what == "" {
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
		said.BlockerID, said.Kind, said.Body = plan.NullID(b.ID), plan.CommentAnswer, *b.Outcome
		if b.SentBack() {
			said.Kind = plan.CommentSendBack
		}
		if said, err = tx.AddComment(ctx, said); err != nil {
			return asked{}, err
		}
	}
	// It's the agents' now, whether or not one starts here: with none, gad tasks next offers it. And it's this database's
	// agents', also when it was copied from the shared one with theirs.
	if err := tx.SetBlockerState(ctx, b.ID, store.StatusReview, ""); err != nil {
		return asked{}, err
	}
	if err := tx.ForgetCopied(ctx, b.ID); err != nil {
		return asked{}, err
	}
	return asked{
		plan: doc.Plan.ID, id: b.ID, slug: doc.Plan.Slug, number: b.Slug,
		what: what, updatedAt: stored, comment: said.ID, takeOver: takeOver, send: c.Agents.send(runKey{doc.Plan.ID, b.ID}),
	}, nil
}

// submitted is what the page says of a question or an action: its updated_at, and what sending it to an agent does
// (mdplan.SubmitClarify, SubmitReview, SubmitChanges or SubmitOther), "" when there's nothing for one to do.
func submitted(page mdplan.Page, b plan.Blocker) (updatedAt, what string) {
	if q := findTask(page, b.Slug).Question; q != nil {
		return q.UpdatedAt, q.Submit
	}
	if j := slices.IndexFunc(page.Actions, func(a mdplan.PageAction) bool { return a.ID == b.ID }); j >= 0 {
		return page.Actions[j].UpdatedAt, page.Actions[j].Submit
	}
	return "", ""
}

// dispatch gives a question that was just sent to a client machine's daemon, when daemons are in use here. Every send ends with an owner or a reason, in this order: a client machine that is
// polling and has the repo; else this server, if it can run it (off is ""); else the question goes back to the user as
// failed, with why. With no daemons at all the first step is skipped.
func (c Config) dispatch(ctx context.Context, tx *store.Tx, planID string, origin plan.StoredPlan, off string, q *asked) error {
	if mdplan.ForNextAgent(q.what) {
		return nil
	}
	used, err := tx.AnyDaemon(ctx)
	if err != nil {
		return err
	}
	if !used && off == "" {
		return c.queued(ctx, tx, *q) // the server runs it
	}
	repo := ""
	if origin.Repo != nil {
		repo = *origin.Repo
	}
	pick, ok, err := tx.PickMachine(ctx, planID, repo, c.Now())
	if err != nil {
		return err
	}
	job := store.Job{
		PlanID: planID, Entity: "blockers", RowID: q.id, MachineID: pick.ID, Kind: q.what, CommentID: q.comment,
		SentUpdatedAt: q.updatedAt, TakeOver: q.takeOver,
	}
	switch {
	case ok:
	case off == "":
		if err := tx.EndJobs(ctx, job.Entity, job.RowID); err != nil { // an earlier send's
			return err
		}
		return c.queued(ctx, tx, *q)
	case off == "turned_off":
		// The user runs no agent here: the question stays in review, for the agent session of their own that listens
		// (gad inbox wait). Handing it back as failed would hide it from that session.
		return tx.EndJobs(ctx, job.Entity, job.RowID)
	default:
		what := repo
		if what == "" {
			what = "this plan's repo"
		}
		job.Error = "No machine with " + what + " is polling, and " + serverCant(off, repo) + "."
		if !used {
			job.Error = "No machine is polling, and " + serverCant(off, repo) + "."
		}
	}
	q.elsewhere = true
	id, err := tx.SendJob(ctx, job)
	if err != nil {
		return err
	}
	if job.Error != "" {
		return tx.SetBlockerState(ctx, q.id, store.StatusOpen, store.StepFailed)
	}
	return jobQueued(ctx, tx, id, q.request, job)
}

// setInReview moves those of the plan's blockers in ids that are still in review.
func setInReview(ctx context.Context, tx *store.Tx, planID string, ids []string, status, step string) error {
	stamps, err := tx.BlockerStamps(ctx, planID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if stamps[id].Status != store.StatusReview {
			continue
		}
		if err := tx.SetBlockerState(ctx, id, status, step); err != nil {
			return err
		}
	}
	return nil
}

// handBack gives the user back a question or action whose run failed: open, with the step failed. gad doesn't try again
// by itself. When this can't be saved it stays in review, where gad tasks next offers it.
func (c Config) handBack(q asked) {
	ctx := context.Background()
	err := c.Agents.update(ctx, c.Store.Update, func(tx *store.Tx) error {
		tx.As(c.Agents.Change)
		if c.Agents.sentSince(q) {
			return nil // the user sent it again, and that run has it
		}
		_, _, err := askedQuestion(ctx, tx, q)
		if errors.Is(err, errChanged) {
			return nil // it's another question by now
		}
		if err != nil {
			return err
		}
		return setInReview(ctx, tx, q.plan, []string{q.id}, store.StatusOpen, store.StepFailed)
	})
	if err != nil {
		c.Agents.Log.Error("Agent's failure not saved", append(q.attrs(), "error", err.Error())...)
	}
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
	if i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() }); i >= 0 {
		id = doc.Blockers[i].ID
	} else if err == nil && number != "" {
		err = refuse(http.StatusNotFound, "plan %s has no question %s", slug, number)
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	// A run that the user stops isn't an error: what it was on is theirs again, to send when they like.
	// Halted inside the transaction: nothing can be sent again between the stop and what it saves.
	err = c.Store.Update(r.Context(), func(tx *store.Tx) error {
		stopped := c.Agents.halt(doc.Plan.ID, id, false)
		live, err := tx.LiveJobs(r.Context())
		if err != nil {
			return err
		}
		for _, j := range live { // a client machine's: its daemon is told at its next poll
			if j.PlanID != doc.Plan.ID || (id != "" && j.RowID != id) {
				continue
			}
			by := store.Change{Actor: "agent", Agent: "claude-code", Command: "serve", Session: "serve-" + j.ID}
			if err := endJobStage(r.Context(), tx, j, store.StageStopped, ""); err != nil {
				return err
			}
			if err := c.endRun(r.Context(), tx, j, by, ""); err != nil {
				return err
			}
			stopped = append(stopped, j.RowID)
		}
		return setInReview(r.Context(), tx, doc.Plan.ID, stopped, store.StatusReady, "")
	})
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	c.getAgents(w, r)
}

// RequestAgent is what a request's agents are doing: its check and its reply to the user's last message, while
// they wait, run, or failed. A run that's done is gone: what it did is on the page.
type RequestAgent struct {
	// Off is why no agent can be started: turned_off, not_installed or no_checkout, or copied when the request, or the user's
	// message on it, waits for the agents of the shared database, which this one was copied from. "" when one can.
	Off      string       `json:"off"`
	Where    string       `json:"where"`    // turned_off: the setting that did it
	Max      int          `json:"max"`      // how many work at a time
	Running  int          `json:"running"`  // how many work now, on any plan or request
	Reviewer bool         `json:"reviewer"` // as PageAgent's
	Runs     []RequestRun `json:"runs"`
	// Work is the runs that go on, with their stages, on this server or another, and Reviews those that ended, oldest first.
	Work    []PageWork `json:"work"`
	Reviews []PageWork `json:"reviews"`
}

// RequestRun is a run of a request's: task is check or reply, as PageRun's is a question's number.
type RequestRun struct {
	PageRun
	Ahead int `json:"ahead"` // while it waits: how many runs wait before it
}

// request is the state of the runs of the request id.
func (a *Agents) request(id string) RequestAgent {
	p := RequestAgent{Max: a.max(), Runs: []RequestRun{}, Work: []PageWork{}, Reviews: []PageWork{}}
	switch {
	case a != nil && a.Off:
		p.Off, p.Where = "turned_off", a.OffBy
		return p
	case a == nil || !a.Runner.Installed():
		p.Off = "not_installed"
		return p
	case !a.reads():
		p.Off = "no_checkout"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	p.Running, p.Reviewer = a.running, a.Reviewer.Name != ""
	for _, k := range []struct{ what, key string }{{"check", requestRuns}, {"reply", replyRuns}} {
		r := a.runs[runKey{k.key, id}]
		if r == nil || r.state == runChanged {
			continue
		}
		pr := RequestRun{PageRun: PageRun{Task: k.what, State: r.state, Problem: r.problem, Detail: r.detail}}
		if !r.started.IsZero() {
			pr.StartedAt = r.started.UTC().Format(time.RFC3339Nano)
		}
		if r.state == runWaiting {
			pr.Ahead = slices.Index(a.queue, r)
		}
		p.Runs = append(p.Runs, pr)
	}
	return p
}

// getRequestAgent is GET /api/requests/{number}/agent: what its agents are doing, which the page asks every few seconds.
func (c Config) getRequestAgent(w http.ResponseWriter, r *http.Request) {
	var id string
	var work []PageWork
	var replies map[string][]posted
	var copied bool
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		req, err := tx.Request(r.Context(), r.PathValue("number"))
		if err != nil {
			return err
		}
		id = req.ID
		if copied, err = copiedRequest(r.Context(), tx, req); err != nil {
			return err
		}
		if work, err = c.requestWork(r.Context(), tx, id); err != nil {
			return err
		}
		replies, err = requestReplies(r.Context(), tx, id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		err = refuse(http.StatusNotFound, "no request %s", r.PathValue("number"))
	}
	if err != nil {
		writeRefusal(w, err, Page{})
		return
	}
	p := c.Agents.request(id)
	if copied {
		p.Off, p.Where = "copied", ""
	}
	p.Work, p.Reviews = c.Agents.inLine(live(work)), withReplies(work, replies)
	writeValue(w, http.StatusOK, p)
}

// copiedRequest says whether a request, or the user's last message on it, still waits as it did in the shared database
// that this one was copied from, whose agents have it then.
func copiedRequest(ctx context.Context, tx *store.Tx, r store.Request) (bool, error) {
	copied, err := tx.Copied(ctx)
	if err != nil || len(copied) == 0 {
		return false, err
	}
	if r.Status == store.StatusReview && copied.Has(r.ID, r.UpdatedAt) {
		return true, nil
	}
	last, err := tx.Unanswered(ctx, r.ID)
	return last != nil && copied.Has(last.ID, last.UpdatedAt), err
}

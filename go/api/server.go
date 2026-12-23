// Package api is gad serve's API port: a JSON API over the plan database, for the web page (gad/web, on a port of its
// own) and for gad on other machines. It has none of the page, and never imports cli.
package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"gad/internal/hostcheck"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Store is what the API reads and writes. *store.Store is one.
type Store interface {
	List(ctx context.Context) ([]plan.StoredPlan, error)
	Version(ctx context.Context) (string, error)
	LoadUpdated(ctx context.Context, slug string) (plan.Document, map[string]plan.Stamp, error)
	View(ctx context.Context, fn func(*store.Tx) error) error
	Update(ctx context.Context, fn func(*store.Tx) error) error
	UpdateAs(ctx context.Context, c store.Change, fn func(*store.Tx) error) error // as Update, recorded as c from the start
	DryRun(ctx context.Context, fn func(*store.Tx) error) error                   // as Update, then rolled back
}

// Config is what a server needs.
type Config struct {
	Store     Store
	StaleDays int              // a plan unchanged for this many days is stale, as in `gad plans list`
	Now       func() time.Time // the clock for that; nil means time.Now
	Files     Files            // the checkout to read plans' files from
	Agents    *Agents          // the agents the page can start; nil starts none
	User      plan.Comment     // who the page's comments are from, and where: only the fields that say that
	Version   string           // this gad's, so that an open page can tell when it's another one
	About     About            // what the Admin page's Runtime and Configs tabs show: the binary, the database and the config in effect
	Log       *slog.Logger     // gets a line for each request; nil logs none
	PollLog   *slog.Logger     // gets those for a client daemon's polls, which would fill Log; nil: they go to Log, at debug
	// Hosts are the names the server answers to besides localhost and 127.0.0.1 (serve.hosts), lowercase: the name a
	// TLS proxy in front of it passes on as Host.
	Hosts []string
	// APIPort is the API's port, which /api/server reports; 0 when there's none.
	APIPort int
	// PageOrigins are the addresses the page is at (PageOrigins), which its calls are taken from.
	PageOrigins []string
	// Machine is the ID of the machine the server runs on, "" when not known: the page marks it as this server. A func,
	// since a server started before machine.toml existed learns it later.
	Machine func() string

	kinds *sync.Map // the activity.Kind of each entry that was looked at (kindOf); New makes it
}

// New returns the handler for the API.
func New(c Config) http.Handler {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.User.Actor == "" {
		c.User.Actor = "user"
	}
	c.kinds = &sync.Map{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+versionPath, c.getVersion)
	mux.HandleFunc("GET /api/server", c.getServer)
	mux.HandleFunc(logsPattern, c.getLogs)
	mux.HandleFunc("POST "+JoinPath, c.joinMachine)
	mux.HandleFunc("GET "+mePath, c.getMe)
	mux.HandleFunc("GET /api/v1/plans/{plan}", c.v1GetPlan)
	mux.HandleFunc("POST "+PollPath, c.poll)
	mux.HandleFunc("POST "+JobPath+"{job}", c.jobDone)
	c.v1TaskRoutes(mux)
	c.v1RefRoutes(mux)
	c.v1PlanRoutes(mux)
	c.v1SyncRoutes(mux)
	mux.HandleFunc("GET /api/activity", c.getActivity)
	mux.HandleFunc("GET /api/machines", c.getMachines)
	mux.HandleFunc("POST /api/undo", c.undo)
	mux.HandleFunc("POST /api/undo/ask", c.askUndo)
	mux.HandleFunc("GET /api/requests", c.listRequests)
	mux.HandleFunc("POST /api/requests", c.createRequest)
	mux.HandleFunc("GET /api/requests/{number}", c.getRequest)
	mux.HandleFunc("POST /api/requests/{number}/cancel", c.requestAction(cancelRequest))
	mux.HandleFunc("POST /api/requests/{number}/priority", c.setRequestPriority)
	mux.HandleFunc("POST /api/requests/{number}/reopen", c.requestAction(reopenRequest))
	mux.HandleFunc("POST /api/requests/{number}/retry", c.requestAction(retryRequest))
	mux.HandleFunc("POST /api/requests/{number}/apply", c.requestAction(applyDrafts))
	mux.HandleFunc("POST /api/requests/{number}/discard", c.requestAction(discardDrafts))
	mux.HandleFunc("POST /api/requests/{number}/plans/{plan}/remove", c.requestAction(removeRequestPlan))
	mux.HandleFunc("POST /api/requests/{number}/issues/{id}/answer", c.answerIssue)
	mux.HandleFunc("POST /api/requests/{number}/blockers/{id}/answer", c.answerIssue)
	mux.HandleFunc("POST /api/requests/{number}/blockers/{id}/send_back", c.sendBackRequestBlocker)
	mux.HandleFunc("POST /api/requests/{number}/blockers/{id}/comments", c.commentRequestBlocker)
	mux.HandleFunc("POST /api/requests/{number}/blockers/{id}/priority", c.setRequestBlockerPriority)
	mux.HandleFunc("POST /api/requests/{number}/submit", c.submitRequest)
	mux.HandleFunc("POST /api/requests/{number}/comments", c.postRequestComment)
	mux.HandleFunc("GET /api/requests/{number}/artifacts/{slug}", c.getRequestArtifact)
	mux.HandleFunc("GET /api/listeners", c.getListeners)
	mux.HandleFunc("GET /api/blockers", c.getBlockers)
	mux.HandleFunc("GET /api/blockers/count", c.getBlockersCount)
	mux.HandleFunc(blockersWorkPattern, c.getBlockersWork)
	mux.HandleFunc("GET /api/plans", c.listPlans)
	mux.HandleFunc("POST /api/plans/tags", c.editTags)
	mux.HandleFunc("GET /api/plans/{slug}", c.getPlan)
	mux.HandleFunc("GET /api/plans/{slug}/artifacts/{artifact}", c.getArtifact)
	mux.HandleFunc("GET /api/plans/{slug}/artifacts/{artifact}/raw", c.rawArtifact)
	mux.HandleFunc("POST /api/plans/{slug}/questions/{number}/answer", c.answerQuestion)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/outcome", c.resolveBlocker)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/comments", c.commentBlocker)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/request", c.requestAgent)
	mux.HandleFunc(agentsPattern, c.getAgents)
	mux.HandleFunc(requestAgentPattern, c.getRequestAgent)
	mux.HandleFunc("POST /api/plans/{slug}/agent", c.startAgents)
	mux.HandleFunc("POST /api/plans/priority", c.setPlanPriorities)
	mux.HandleFunc("POST /api/plans/{slug}/status", c.setPlanStatus)
	mux.HandleFunc("POST /api/plans/{slug}/priority", c.setPlanPriority)
	mux.HandleFunc("POST /api/plans/{slug}/review", c.setPlanReview)
	mux.HandleFunc("POST /api/plans/{slug}/tasks/{number}/priority", c.setTaskPriority)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/priority", c.setBlockerPriority)
	mux.HandleFunc("DELETE /api/plans/{slug}/agent", c.stopAgents)
	mux.HandleFunc("DELETE /api/plans/{slug}/agent/{number}", c.stopAgents)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such API route")
	})
	h := sameSite(c.PageOrigins, c.machineToken(mux))
	if len(c.PageOrigins) > 0 {
		h = pageCORS(c.PageOrigins, h)
	}
	h = hostcheck.Only(c.Hosts, h)
	if c.Log != nil {
		h = logRequests(c.Log, c.PollLog, h) // outermost, so refused requests are logged too; it leaves out the page's checks (versionPath)
	}
	return h
}

// sameSite refuses a write that another website's page sends. The server has no login, and a browser
// lets any site post to localhost. A browser says where a request is from; a program such as curl
// doesn't, and is let through. trusted are the page's addresses, when it's on another port than this one.
func sameSite(trusted []string, next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	for _, o := range trusted {
		// Only a name that no browser could send as an origin is refused, so leaving it out is right.
		_ = p.AddTrustedOrigin(o)
	}
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "gad serve only takes changes from its own page")
	}))
	return p.Handler(next)
}

// versionPath is what an open page asks for every 2 seconds, and the gad daemon to know that gad serve is up.
const versionPath = "/api/version"

// agentsPattern is the route a plan's page asks every few seconds while agents work on it.
const agentsPattern = "GET /api/plans/{slug}/agent"

// requestAgentPattern is the route a request's page asks every few seconds.
const requestAgentPattern = "GET /api/requests/{number}/agent"

// blockersWorkPattern is the route the Blockers page asks every few seconds while something on it is being read.
const blockersWorkPattern = "GET /api/blockers/work"

// getVersion is GET /api/version: {"version": "…", "pid": …, "changes": "…"}. version is this gad's, and an open page
// loads again when it's another; pid lets the gad daemon check that the server is its own. changes differs after any
// change to the plans, and the page then loads its data again.
func (c Config) getVersion(w http.ResponseWriter, r *http.Request) {
	v, err := c.Store.Version(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, VersionInfo{Version: c.Version, PID: os.Getpid(), Changes: v, Protocol: Protocol, Protocols: Protocols})
}

// About is what the Admin page's Runtime and Configs tabs show about this gad serve. The cli fills it in when the server starts.
type About struct {
	Exe       string `json:"exe"`        // the binary that's serving
	StartedAt string `json:"started_at"` // when it started serving
	LogFile   string `json:"log_file"`   // the log it writes to, which other gad commands in its checkout share; empty: none
	Database  string `json:"database"`   // the database it serves, as an absolute path
	SharedDB  string `json:"shared_db"`  // the shared database every checkout uses by default; Database may be another
	Config    any    `json:"config"`     // what `gad config show --json` prints under "config"; null: none was loaded
}

// getServer is GET /api/server: {"version", "pid", "api_port", "exe", "started_at", "database", "shared_db", "config"}.
func (c Config) getServer(w http.ResponseWriter, _ *http.Request) {
	writeValue(w, http.StatusOK, struct {
		Version string `json:"version"`
		PID     int    `json:"pid"`
		APIPort int    `json:"api_port,omitempty"`
		About
	}{c.Version, os.Getpid(), c.APIPort, c.About})
}

// listPlans is GET /api/plans: the document `gad plans list` prints.
func (c Config) listPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := c.Store.List(r.Context())
	if err == nil {
		err = plan.MarkStale(plans, c.Now(), c.StaleDays)
	}
	var out []ListedPlan
	if err == nil {
		out, err = c.listed(r.Context(), plans)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string][]ListedPlan{"plans": out})
}

// ListedPlan is a plan as GET /api/plans lists it: as gad plans list does, with what the Plans page shows besides
// . copy_of is in the header.
type ListedPlan struct {
	plan.StoredPlan
	Workspaces  []ListedWorkspace `json:"workspaces"`   // where agents started or finished its tasks, the latest first
	Yours       []ListedYours     `json:"yours"`        // its open questions and actions that wait on the user now
	Request     *ListedReq        `json:"request"`      // its unfinished request, if any
	CreatedTime *string           `json:"created_time"` // the moment it was made, from its ID, when that's on its Created day; else null
	// Substate is where an active plan stands, which the Plans page groups it by under its status: SubstateWaitingOnYou,
	// SubstateFinished or SubstateInProgress. "" (left out) for a paused or closed plan.
	Substate string `json:"substate,omitempty"`
}

// The sub-states of an active plan, in the order the Plans page shows them.
const (
	SubstateWaitingOnYou = "waiting_on_you"      // it has a question or an action for the user now
	SubstateInProgress   = "in_progress"         // neither of the others
	SubstateFinished     = "finished_not_closed" // every task is done or skipped, and nothing waits on the user
)

// substate is a listed plan's Substate.
func substate(l ListedPlan) string {
	switch {
	case l.Status != plan.PlanActive:
		return ""
	case len(l.Yours) > 0:
		return SubstateWaitingOnYou
	case l.Counts.Total > 0 && l.Counts.Done == l.Counts.Total:
		return SubstateFinished
	default:
		return SubstateInProgress
	}
}

// ListedReq is a plan's unfinished request, for its tag on the Plans page.
type ListedReq struct {
	Slug   string  `json:"slug"`
	Kind   string  `json:"kind"`
	Status string  `json:"status"`
	Step   *string `json:"step"`
	Holds  bool    `json:"holds"` // it keeps the plan from other requests: a draft or a failed one doesn't
	// InWords: every request that holds the plan is in words, so another in words may be made.
	InWords bool `json:"in_words"`
}

// ListedWorkspace is a workspace that worked on a plan.
type ListedWorkspace struct {
	Slug      string        `json:"slug"`
	Host      string        `json:"host"`
	Machine   *plan.Machine `json:"machine"` // the machine it's on, by its name now; null when not known
	Directory string        `json:"directory"`
	Branch    *string       `json:"branch"`
	LastAt    string        `json:"last_at"` // when it last worked on the plan
}

// ListedYours is an open question or action for the user.
type ListedYours struct {
	Number   string           `json:"number"` // B1
	Kind     plan.BlockerKind `json:"kind"`
	Title    string           `json:"title"`
	Priority plan.Priority    `json:"priority"` // its own, which the page counts the high ones by
}

// listed adds what the Plans page shows to each plan.
func (c Config) listed(ctx context.Context, plans []plan.StoredPlan) ([]ListedPlan, error) {
	var states map[string]*store.PlanState
	var workspaces map[string]store.Workspace
	var machines map[string]plan.Machine
	open := map[string]*ListedReq{}
	err := c.Store.View(ctx, func(tx *store.Tx) (err error) {
		if states, err = tx.PlanStates(ctx); err != nil {
			return err
		}
		if workspaces, machines, err = workspacesByID(ctx, tx); err != nil {
			return err
		}
		reqs, err := tx.Requests(ctx)
		for _, r := range reqs {
			if r.FinishedAt != nil {
				continue
			}
			for _, p := range r.Plans {
				// The one that holds the plan wins over drafts and failed ones, and one that needs the plan to itself over
				// one in words.
				words := r.Holds() && (store.InWords(r.Kind) || r.Kind == store.RequestReview) // may share the plan (store.Shares)
				if was := open[p.PlanID]; was == nil || !was.Holds || was.InWords && r.Holds() && !words {
					open[p.PlanID] = &ListedReq{r.Slug, r.Kind, r.Status, r.Step, r.Holds(), words}
				}
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]ListedPlan, 0, len(plans))
	for _, p := range plans {
		l := ListedPlan{StoredPlan: p, Workspaces: []ListedWorkspace{}, Yours: []ListedYours{}, Request: open[p.ID], CreatedTime: createdTime(p.Plan, time.Local)}
		if s := states[p.ID]; s != nil {
			l.Workspaces = listedWorkspaces(s.Workspaces, workspaces, machines)
			for _, y := range s.Yours {
				l.Yours = append(l.Yours, ListedYours{y.Slug, plan.BlockerKind(y.Kind), y.Title, plan.Priority(y.Priority)})
			}
		}
		l.Substate = substate(l)
		out = append(out, l)
	}
	return out, nil
}

// getPlan is GET /api/plans/{slug}: the plan rendered for the web page (mdplan.Page).
func (c Config) getPlan(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	origin, err := c.origin(r.Context(), slug)
	var page Page
	if err == nil {
		err = c.Store.View(r.Context(), func(tx *store.Tx) (err error) {
			page, err = c.pageIn(r.Context(), tx, slug, origin)
			return err
		})
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no plan %q", slug))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, page)
}

// pageIn is the plan's page as tx sees it. origin is read before the transaction.
func (c Config) pageIn(ctx context.Context, tx *store.Tx, slug string, origin plan.StoredPlan) (Page, error) {
	doc, p, err := c.loadPage(ctx, tx, slug, origin)
	if err != nil {
		return Page{}, err
	}
	started, err := c.Agents.startedOn(ctx, tx, doc)
	if err != nil {
		return Page{}, err
	}
	next, err := nextPlan(ctx, tx, doc)
	if err != nil {
		return Page{}, err
	}
	inserted, updated, err := tx.PlanTimes(ctx, doc.Plan.ID)
	if err != nil {
		return Page{}, err
	}
	origin.UpdatedAt = updated // at the moment the page is
	away, err := c.elsewhere(ctx, tx, doc, origin)
	if err != nil {
		return Page{}, err
	}
	page := newPage(p, away.on(c.Agents, c.Agents.page(doc, origin, c.Agents.checkout(ctx, tx, origin))), started, next, doc, origin, inserted)
	page.Reviews = withReplies(away.work, planReplies(doc, p))
	if page.PausedAt, err = pausedAt(ctx, tx, doc.Plan.ID, doc.Plan.Status, updated); err != nil {
		return page, err
	}
	if page.Review, err = tx.Review(ctx, doc.Plan.ID); err != nil {
		return page, err
	}
	page.Workspaces, err = planWorkspaces(ctx, tx, doc.Plan.ID)
	return page, err
}

// Page is a plan as the web page gets it: the plan, the agents the page has started on it, what other agents have, and
// where the plan goes on when it's closed.
type Page struct {
	mdplan.Page
	Agent   PageAgent     `json:"agent"`
	Started []PageStarted `json:"started"`
	Next    *PageNext     `json:"next"` // null for an active plan, and when nothing replaced it
	// CreatedAt is the day the plan was made (YYYY-MM-DD), or null. CreatedTime is the moment: when gad inserted it,
	// or for a plan stored before gad kept that, the time its ID holds (a UUIDv7), when that's on its Created day; else
	// null, as for a plan stored from a markdown file later, which got its ID then. UpdatedAt is when it or any of its rows last changed (RFC 3339, UTC), as gad plans list says.
	CreatedAt   *string `json:"created_at"`
	CreatedTime *string `json:"created_time"`
	UpdatedAt   string  `json:"updated_at"`
	// Workspaces are where agents started or finished its tasks, the latest first, each with its machine.
	Workspaces []ListedWorkspace `json:"workspaces"`
	// PausedAt is when a paused plan was paused (RFC 3339, UTC); null for one that isn't.
	PausedAt *string `json:"paused_at"`
	// Reviews are the runs that ended, oldest first, with what came of each one's review and the reply it left.
	Reviews []PageWork `json:"reviews"`
	// Review is when the user and an AI last reviewed the plan, with the changes to its text since each, as gad plans
	// list has it. Not the runs' reviews above.
	Review plan.Review `json:"review"`
}

// newPage puts a plan's page together. inserted is when gad inserted the plan (Tx.PlanInsertedAt), or "".
func newPage(p mdplan.Page, agent PageAgent, started []PageStarted, next *PageNext, doc plan.Document, origin plan.StoredPlan, inserted string) Page {
	created := &inserted
	if inserted == "" {
		created = createdTime(doc.Plan, time.Local)
	}
	return Page{p, agent, started, next, doc.Plan.CreatedAt, created, origin.UpdatedAt, []ListedWorkspace{}, nil, []PageWork{}, plan.Review{}}
}

// pausedAt is when a paused plan was paused, for Page.PausedAt: its history says, or in the transaction that paused it,
// which the history has only once it ends, the plan's updated_at, which that change set.
func pausedAt(ctx context.Context, tx *store.Tx, planID string, status plan.PlanStatus, updated string) (*string, error) {
	if status != plan.PlanPaused {
		return nil, nil
	}
	since, err := tx.PausedSince(ctx, planID)
	since = cmp.Or(since, updated)
	return &since, err
}

// createdTime is when a plan was made, from its ID, if that's on the day its Created line says (in loc).
func createdTime(p plan.Plan, loc *time.Location) *string {
	id, err := uuid.Parse(p.ID)
	if err != nil || id.Version() != 7 || p.CreatedAt == nil {
		return nil
	}
	at := time.Unix(id.Time().UnixTime()).In(loc)
	if at.Format(time.DateOnly) != *p.CreatedAt {
		return nil
	}
	s := at.UTC().Format(time.RFC3339)
	return &s
}

// origin is a stored plan's header, which has the repo, branch and checkout it was first stored from. It's
// empty when there's no such plan.
func (c Config) origin(ctx context.Context, slug string) (plan.StoredPlan, error) {
	plans, err := c.Store.List(ctx)
	if err != nil {
		return plan.StoredPlan{}, err
	}
	if i := slices.IndexFunc(plans, func(p plan.StoredPlan) bool { return p.Slug == slug }); i >= 0 {
		return plans[i], nil
	}
	return plan.StoredPlan{}, nil
}

// loadPage loads a plan and renders it for the web page, as both are at one moment.
func (c Config) loadPage(ctx context.Context, tx *store.Tx, slug string, origin plan.StoredPlan) (plan.Document, mdplan.Page, error) {
	doc, updated, err := tx.LoadUpdated(ctx, slug)
	if err != nil {
		return doc, mdplan.Page{}, err
	}
	comments, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return doc, mdplan.Page{}, err
	}
	withText, err := tx.ArtifactsWithText(ctx, doc.Plan.ID)
	if err != nil {
		return doc, mdplan.Page{}, err
	}
	page, err := mdplan.NewPage(doc, updated, comments, func(a plan.Artifact) bool { return withText[a.ID] || c.Files.has(origin, a) })
	if err == nil {
		err = nameOutside(ctx, tx, &page)
	}
	if err == nil {
		err = workedIn(ctx, tx, doc, &page)
	}
	if err == nil {
		err = changedElsewhere(ctx, tx, doc, &page)
	}
	if err == nil {
		err = entryStates(ctx, tx, page.Entries)
	}
	return doc, page, err
}

// changedElsewhere adds to each question's and action's Conversation an entry for each change made to it elsewhere: from the
// CLI, a terminal agent, a request's check, or an agent's reply on another blocker. What the page and its
// runs did is there already, as answers, replies and entries, so it's left out.
func changedElsewhere(ctx context.Context, tx *store.Tx, doc plan.Document, page *mdplan.Page) error {
	threads := map[string]*[]mdplan.PageComment{}
	page.Threads(doc, func(id string, replies *[]mdplan.PageComment) { threads[id] = replies })
	ids := make([]string, 0, len(threads))
	for id := range threads {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	changes, err := tx.BlockerChanges(ctx, doc.Plan.ID, ids)
	if err != nil || len(changes) == 0 {
		return err
	}
	requests := map[string]*store.Request{} // by ID; nil for one that's gone
	for _, c := range changes {
		replies := threads[c.BlockerID]
		shown := map[string]bool{} // the changes and requests the thread's own entries name
		var walk func(cs []mdplan.PageComment)
		walk = func(cs []mdplan.PageComment) {
			for _, x := range cs {
				if x.Entry != nil {
					shown[x.Entry.ID] = true
				}
				walk(x.Replies)
			}
		}
		walk(*replies)
		if (c.Command == "serve" && c.RequestID == "") || c.Command == store.CommandBaseline || c.Command == store.CommandUndo || shown[c.ChangeID] || (c.RequestID != "" && shown[c.RequestID]) {
			continue
		}
		var r *store.Request
		if c.RequestID != "" {
			if _, ok := requests[c.RequestID]; !ok {
				got, err := tx.Request(ctx, c.RequestID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return err
				}
				if err == nil {
					requests[c.RequestID] = &got
				} else {
					requests[c.RequestID] = nil
				}
			}
			r = requests[c.RequestID]
		}
		if r != nil && r.Kind == store.RequestUndo {
			continue // an undo: the entry of what it took back says so, struck through
		}
		via := fmt.Sprintf("With `gad %s`.", c.Command)
		switch {
		case r != nil:
			via = "By the check of request " + r.Slug + "."
		case c.RequestID != "":
			via = "By a request's check."
		case c.Command == store.CommandOutside:
			via = "Outside gad: something wrote to its database directly."
		case c.Command == store.CommandAgentChanges:
			via = "By an agent's reply on another question or action."
		}
		said := map[string]string{
			"dropped":  "Dropped it: " + strings.TrimSpace(strings.TrimPrefix(c.Outcome, plan.MarkDropped)),
			"closed":   "Closed it: " + c.Outcome,
			"reopened": "Reopened it.",
			"cleared":  "Took its answer away.",
			"answered": "Set its answer: " + c.Outcome,
		}[c.What]
		*replies = append(*replies, mdplan.PageComment{
			ID: "change:" + c.ChangeID, Kind: plan.CommentChanged, Actor: c.Actor, BodyHTML: mdHTML(said + "\n\n" + via),
			CreatedAt: c.CreatedAt, UpdatedAt: c.CreatedAt, Questions: []string{}, Replies: []mdplan.PageComment{},
			Entry: &mdplan.ConvEntry{What: "change", ID: c.ChangeID, Count: 1, Elsewhere: true},
		})
	}
	return nil
}

// entryStates fills in what has become of the changes and proposals that Conversation entries name: a change undone
// since, and a proposal's request as it is now. each walks the entries.
func entryStates(ctx context.Context, tx *store.Tx, each func(func(*mdplan.ConvEntry))) error {
	var changes []string
	each(func(e *mdplan.ConvEntry) {
		if e.What == "change" {
			changes = append(changes, e.ID)
		}
	})
	undone, err := tx.UndoneOf(ctx, changes)
	if err != nil {
		return err
	}
	each(func(e *mdplan.ConvEntry) {
		if u, ok := undone[e.ID]; ok && e.What == "change" {
			e.UndoneAt, e.UndoneBy = u.At, u.Actor
		}
		if e.What != "proposal" || err != nil {
			return
		}
		r, rerr := tx.Request(ctx, e.ID)
		switch {
		case errors.Is(rerr, store.ErrNotFound):
		case rerr != nil:
			err = rerr
		default:
			step := ""
			if r.Step != nil {
				step = *r.Step
			}
			e.Request = &mdplan.EntryRequest{Slug: r.Slug, Status: r.Status, Step: step, UpdatedAt: r.UpdatedAt}
		}
	})
	return err
}

// workedIn says on each finished task, and each in progress, where that happened.
func workedIn(ctx context.Context, tx *store.Tx, doc plan.Document, page *mdplan.Page) error {
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	bySlug := map[string]*plan.WorkedIn{}
	for _, t := range doc.Tasks {
		bySlug[t.Slug] = stamps[t.ID].WorkedIn
	}
	for i := range page.Phases {
		for j := range page.Phases[i].Tasks {
			t := &page.Phases[i].Tasks[j]
			t.WorkedIn = bySlug[t.Slug]
		}
	}
	return nil
}

// writeError sends {"error": msg}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeValue(w, status, map[string]string{"error": msg})
}

// writeValue sends v, which is made of strings, slices and structs, so it always encodes.
func writeValue(w http.ResponseWriter, status int, v any) {
	var body bytes.Buffer
	_ = json.NewEncoder(&body).Encode(v)
	writeJSON(w, status, &body)
}

func writeJSON(w http.ResponseWriter, status int, body io.Reader) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.Copy(w, body) // the client went away: nobody is left to tell
}

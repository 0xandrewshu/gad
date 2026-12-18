// Package poller is a client machine's daemon: it asks a gad server every few seconds
// for the agent runs addressed to this machine, runs each in a checkout here, and sends back what it came to.
package poller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"

	"gad/api"
	"gad/internal/agent"
	"gad/internal/config"
)

// Every is how often a daemon polls.
const Every = 5 * time.Second

// Config is what a Poller needs.
type Config struct {
	URL, Token string // the server's, and this machine's token
	Runner     api.Runner
	// Checkout picks the folder to run in: the first of dirs that's a checkout of repo here, or "".
	Checkout func(repo string, dirs []string) string
	ReadDirs []string // this machine's agents.read_dirs
	// Parallel is how many agents work at a time: this machine's agents.parallel, where 0 is the default. Author and
	// Reviewer are what they run as (agents.author, agents.reviewer), the one that writes and the one that reads it.
	Parallel         int
	Author, Reviewer agent.Model
	Log              *slog.Logger
	Every            time.Duration // 0 means Every
	Polled           func(error)   // called after each poll, with why it failed; nil for none
}

type poller struct {
	Config
	client *http.Client

	mu      sync.Mutex
	running map[string]context.CancelFunc // by job ID
	unsent  map[string]*api.JobReply      // finished, and the server hasn't taken the reply yet
	sending map[string]bool               // the replies being sent now, so a slow one isn't sent twice
	wg      sync.WaitGroup
}

// Run polls until ctx is done, then stops what's running. A server that can't be reached is logged and tried again.
func Run(ctx context.Context, c Config) {
	if c.Every == 0 {
		c.Every = Every
	}
	if c.Parallel == 0 {
		c.Parallel = config.DefaultAgents.Parallel
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	p := &poller{
		Config: c, running: map[string]context.CancelFunc{}, unsent: map[string]*api.JobReply{}, sending: map[string]bool{},
		// A redirect would carry the token elsewhere.
		client: &http.Client{Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	defer p.wg.Wait()
	t := time.NewTicker(c.Every)
	defer t.Stop()
	failing := ""
	for {
		err := p.tick(ctx)
		if c.Polled != nil && ctx.Err() == nil {
			c.Polled(err)
		}
		switch {
		case ctx.Err() != nil:
		case err != nil && err.Error() != failing:
			failing = err.Error()
			c.Log.Error("Can't poll the server", "server", c.URL, "error", failing)
		case err == nil && failing != "":
			failing = ""
			c.Log.Info("Polling the server again", "server", c.URL)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tick sends the replies that are waiting, then polls.
func (p *poller) tick(ctx context.Context) error {
	p.mu.Lock()
	unsent := make(map[string]*api.JobReply, len(p.unsent))
	for id, r := range p.unsent {
		unsent[id] = r
	}
	p.mu.Unlock()
	// Each in its own goroutine: a server that answers slowly mustn't hold up the poll, which is also this daemon's
	// check-in, and the server gives up on a job it hasn't heard of for a minute.
	for id, r := range unsent {
		p.wg.Go(func() { p.send(ctx, id, r) })
	}

	p.mu.Lock()
	// One whose reply is on its way keeps its place: it may go on with another agent.
	in := api.PollIn{Running: []string{}, Free: max(0, p.Parallel-len(p.running)-len(p.unsent))}
	for id := range p.running {
		in.Running = append(in.Running, id)
	}
	for id := range p.unsent { // still this daemon's, so the server mustn't give it up
		in.Running = append(in.Running, id)
	}
	p.mu.Unlock()
	slices.Sort(in.Running)
	var out api.PollOut
	if err := p.post(ctx, api.PollPath, in, &out); err != nil {
		return err
	}
	for _, id := range out.Stop {
		p.mu.Lock()
		if stop := p.running[id]; stop != nil {
			stop()
		}
		delete(p.unsent, id)
		p.mu.Unlock()
	}
	for _, w := range out.Work {
		p.start(ctx, w)
	}
	return nil
}

func (p *poller) start(ctx context.Context, w api.Work) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.run(ctx, w)
}

// run starts a job, or its next step. The caller holds mu.
func (p *poller) run(ctx context.Context, w api.Work) {
	run, stop := context.WithCancel(ctx)
	p.running[w.ID] = stop
	log := p.Log.With("job", w.ID, "plan", w.Plan, "item", w.Item, "kind", w.Kind, "role", w.Role)
	log.Info("Agent request sent")
	p.wg.Go(func() {
		defer stop()
		reply, ok := p.work(run, w)
		p.mu.Lock()
		delete(p.running, w.ID)
		if ok && run.Err() == nil { // one that was stopped has nothing to say
			p.unsent[w.ID] = &reply
		}
		p.mu.Unlock()
		if !ok || run.Err() != nil {
			log.Info("Agent request stopped")
			return
		}
		log.Info("Agent response received", "problem", reply.Problem, "detail", reply.Detail)
		p.send(ctx, w.ID, &reply) // now, not at the next tick
	})
}

// work runs one job. ok is false for a run that was stopped.
func (p *poller) work(ctx context.Context, w api.Work) (api.JobReply, bool) {
	reply, ok := p.ask(ctx, w)
	reply.State = w.State
	return reply, ok
}

func (p *poller) ask(ctx context.Context, w api.Work) (api.JobReply, bool) {
	dir := p.Checkout(w.Repo, w.Directories)
	if dir == "" {
		return api.JobReply{Declined: true, Detail: "it has no checkout of " + w.Repo}, true
	}
	model, reads := p.Author, w.Role == api.RoleReviewer
	if reads {
		model = p.Reviewer
	}
	read, folders, more := api.Opened(p.ReadDirs)
	// The session the server logged the run's start with, so that what the agent writes with gad is the run's.
	session := uuid.NewString() // sent back also for a run that gives no reply
	out, err := p.Runner.Run(ctx, agent.Request{ClaudeSession: session, Dir: dir, ReadDirs: read, Folders: folders, Prompt: w.Prompt + more, Schema: w.Schema, Session: "serve-" + w.ID, Model: model, ReadOnly: reads})
	var failed *agent.Error
	switch {
	case errors.As(err, &failed) && failed.Problem == agent.NotInstalled:
		return api.JobReply{Declined: true, Detail: "Claude Code isn't installed there, or not on the daemon's PATH"}, true
	case errors.As(err, &failed):
		return api.JobReply{Session: session, Problem: failed.Problem, Detail: failed.Detail}, failed.Problem != agent.Stopped
	case err != nil:
		return api.JobReply{Session: session, Problem: agent.Failed, Detail: err.Error()}, true
	}
	return api.JobReply{Output: out.Output, Session: out.Session}, true
}

// send gives the server a job's reply, and starts what the job goes on with, if anything. One it can't take now is kept for
// the next tick; one it refuses is dropped.
func (p *poller) send(ctx context.Context, id string, r *api.JobReply) {
	p.mu.Lock()
	if p.sending[id] || p.unsent[id] != r { // under way, or sent since the caller looked
		p.mu.Unlock()
		return
	}
	p.sending[id] = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.sending, id)
		p.mu.Unlock()
	}()
	var done api.JobDone
	err := p.post(ctx, api.JobPath+id, r, &done)
	var status statusError
	if err != nil && (!errors.As(err, &status) || status >= 500) {
		p.Log.Error("Reply not sent yet", "job", id, "error", err)
		return
	}
	if err != nil {
		p.Log.Error("Reply refused", "job", id, "error", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.unsent[id] != r { // the server said to stop it meanwhile
		return
	}
	delete(p.unsent, id)
	if done.Next != nil && ctx.Err() == nil {
		p.run(ctx, *done.Next)
	}
}

type statusError int

func (s statusError) Error() string { return fmt.Sprintf("the server answered %d", int(s)) }

func (p *poller) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set(api.ProtocolHeader, strconv.Itoa(api.Protocol))
	if d, err := json.Marshal(api.Daemon{Author: p.Author, Reviewer: p.Reviewer}); err == nil {
		req.Header.Set(api.DaemonHeader, string(d))
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // only read
	if resp.StatusCode != http.StatusOK {
		var e api.V1Error
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&e)
		return fmt.Errorf("%w: %s", statusError(resp.StatusCode), e.Error)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, int64(api.MaxAnswer))).Decode(out)
}

package poller

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gad/api"
	"gad/internal/agent"
)

type runner struct {
	mu      sync.Mutex
	got     []agent.Request
	stopped bool
}

func (r *runner) Installed() bool { return true }

func (r *runner) Run(ctx context.Context, q agent.Request) (agent.Reply, error) {
	r.mu.Lock()
	r.got = append(r.got, q)
	r.mu.Unlock()
	if q.Prompt == "wait" {
		<-ctx.Done()
		r.mu.Lock()
		r.stopped = true
		r.mu.Unlock()
		return agent.Reply{}, &agent.Error{Problem: agent.Stopped}
	}
	return agent.Reply{Output: json.RawMessage(`{"ok":true}`), Session: "claude-1"}, nil
}

// The daemon runs what a poll hands it, sends the reply again until the server takes it, and stops what it's told to.
func TestRun(t *testing.T) {
	var mu sync.Mutex
	var polls []string
	replies := map[string]int{}
	handed := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != api.PollPath {
			replies[r.URL.Path]++
			if replies[r.URL.Path] == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(w, `{"used":true}`)
			return
		}
		polls = append(polls, string(body))
		out := api.PollOut{Work: []api.Work{}, Stop: []string{}}
		if !handed {
			handed = true
			out.Work = []api.Work{{ID: "a", Prompt: "answer"}, {ID: "b", Prompt: "wait"}}
		} else if strings.Contains(string(body), `"b"`) && len(polls) > 3 {
			out.Stop = []string{"b"}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer s.Close()
	run := &runner{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Run(ctx, Config{URL: s.URL, Token: "t", Runner: run, Parallel: 3, Author: agent.Model{Name: "claude-opus-5-5", Effort: "high"}, Every: 20 * time.Millisecond, Checkout: func(string, []string) string { return "/co" }})
	}()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		run.mu.Lock()
		ready := replies[api.JobPath+"a"] >= 2 && run.stopped
		run.mu.Unlock()
		mu.Unlock()
		if ready {
			break
		}
	}
	cancel()
	<-done
	s.Close() // waits for a call it's still handling
	if !run.stopped || replies[api.JobPath+"a"] < 2 || replies[api.JobPath+"b"] != 0 {
		t.Errorf("stopped %v, replies %v", run.stopped, replies)
	}
	if len(polls) == 0 || !strings.Contains(polls[0], `"free":3`) {
		t.Errorf("polls: %q", polls)
	}
	for _, r := range run.got {
		if r.Model != (agent.Model{Name: "claude-opus-5-5", Effort: "high"}) {
			t.Errorf("runs as %+v", r.Model)
		}
	}
	if len(run.got) != 2 || run.got[0].Dir != "/co" || !strings.HasPrefix(run.got[0].Session, "serve-") || run.got[0].ClaudeSession == "" {
		t.Errorf("runs: %+v", run.got)
	}
}

// A job that goes on with another agent keeps its place: the reviewer runs with the reviewer's model and only reads, and
// what the server said to carry comes back with each reply.
func TestSteps(t *testing.T) {
	var mu sync.Mutex
	var states []string
	var busy []string // polls that said the job isn't running
	handed, over := false, false
	done := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var d api.Daemon
		if err := json.Unmarshal([]byte(r.Header.Get(api.DaemonHeader)), &d); err != nil || d.Reviewer.Name != "reads" || d.Author.Name != "writes" {
			t.Errorf("the daemon says it's %+v, %v", d, err)
		}
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path == api.PollPath {
			out := api.PollOut{Work: []api.Work{}, Stop: []string{}}
			if !handed {
				handed = true
				out.Work = []api.Work{{ID: "a", Prompt: "write", State: json.RawMessage(`{"n":1}`)}}
			} else if !over && !strings.Contains(string(body), `{"running":["a"],"free":0}`) {
				busy = append(busy, string(body))
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		var in api.JobReply
		if err := json.Unmarshal(body, &in); err != nil {
			t.Error(err)
		}
		states = append(states, string(in.State))
		out := api.JobDone{}
		switch len(states) {
		case 1:
			out.Next = &api.Work{ID: "a", Prompt: "read", Role: api.RoleReviewer, State: json.RawMessage(`{"n":2}`)}
		case 2:
			out.Next = &api.Work{ID: "a", Prompt: "rewrite", State: json.RawMessage(`{"n":3}`)}
		default:
			out.Used, over = true, true
			close(done)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer s.Close()
	run := &runner{}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		Run(ctx, Config{URL: s.URL, Token: "t", Runner: run, Parallel: 1, Author: agent.Model{Name: "writes"}, Reviewer: agent.Model{Name: "reads"}, Every: 5 * time.Millisecond, Checkout: func(string, []string) string { return "/co" }})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the job didn't end")
	}
	cancel()
	<-ended
	s.Close()
	if got := strings.Join(states, " "); got != `{"n":1} {"n":2} {"n":3}` {
		t.Errorf("states %s", got)
	}
	if len(busy) != 0 {
		t.Errorf("polls while it ran: %q", busy)
	}
	var runs []string
	for _, r := range run.got {
		as := r.Prompt + " " + r.Model.Name
		if r.ReadOnly {
			as += " read-only"
		}
		runs = append(runs, as)
	}
	if got := strings.Join(runs, ", "); got != "write writes, read reads read-only, rewrite writes" {
		t.Errorf("runs: %s", got)
	}
}

// TestNewerReply: a reply that the job's next step gave while the one before it was on its way is kept, and sent later.
func TestNewerReply(t *testing.T) {
	older, newer := &api.JobReply{Detail: "older"}, &api.JobReply{Detail: "newer"}
	var p *poller
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		p.mu.Lock()
		p.unsent["a"] = newer
		p.mu.Unlock()
		_ = json.NewEncoder(w).Encode(api.JobDone{Next: &api.Work{ID: "a"}})
	}))
	defer s.Close()
	p = &poller{client: s.Client(), Config: Config{URL: s.URL, Log: slog.New(slog.DiscardHandler)}, running: map[string]context.CancelFunc{}, unsent: map[string]*api.JobReply{"a": older}, sending: map[string]bool{}}
	p.send(context.Background(), "a", older)
	if p.unsent["a"] != newer || len(p.running) != 0 {
		t.Errorf("unsent %+v, %d running", p.unsent["a"], len(p.running))
	}
}

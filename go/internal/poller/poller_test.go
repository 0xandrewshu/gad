package poller

import (
	"context"
	"encoding/json"
	"io"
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
		Run(ctx, Config{URL: s.URL, Token: "t", Runner: run, Every: 20 * time.Millisecond, Checkout: func(string, []string) string { return "/co" }})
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
	if !run.stopped || replies[api.JobPath+"a"] < 2 || replies[api.JobPath+"b"] != 0 {
		t.Errorf("stopped %v, replies %v", run.stopped, replies)
	}
	if len(run.got) != 2 || run.got[0].Dir != "/co" || !strings.HasPrefix(run.got[0].Session, "serve-") {
		t.Errorf("runs: %+v", run.got)
	}
}

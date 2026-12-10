package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeAgents has running agents until the test says that they're done.
type fakeAgents struct {
	running atomic.Int32
	drained atomic.Bool
}

func (f *fakeAgents) Drain()       { f.drained.Store(true) }
func (f *fakeAgents) Resume()      { f.drained.Store(false) }
func (f *fakeAgents) Running() int { return int(f.running.Load()) }

// TestFollow: when a server restarts after its gad was replaced, and when it doesn't.
func TestFollow(t *testing.T) {
	t.Parallel()
	const starts = "#!/bin/sh\necho 'Current version: 0.3.0'\n"
	for _, tc := range []struct {
		name     string
		gad      string // what replaces the server's gad; "" for nothing
		running  int32
		drainFor time.Duration
		tryErr   error
		want     bool
		says     string
	}{
		{name: "nothing replaced it", drainFor: time.Minute},
		{name: "a new gad", gad: starts, drainFor: time.Minute, want: true, says: "gad is now v0.3.0: restarting"},
		{name: "one that doesn't start", gad: "#!/bin/sh\nexit 1\n", drainFor: time.Minute, says: "doesn't start"},
		{name: "one that can't serve the database", gad: starts, drainFor: time.Minute, tryErr: errors.New("no such thing"), says: "can't serve this database, so this one goes on: no such thing"},
		{name: "an agent that isn't done", gad: starts, running: 1, drainFor: time.Minute, says: "as soon as the agents are done (1 running)"},
		{name: "an agent that takes too long", gad: starts, running: 1, drainFor: 20 * time.Millisecond, want: true, says: "restarting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exe := filepath.Join(dir, "gad")
			if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			started, err := os.Stat(exe)
			if err != nil {
				t.Fatal(err)
			}
			if tc.gad != "" {
				next := filepath.Join(dir, "next")
				if err := os.WriteFile(next, []byte(tc.gad), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(next, exe); err != nil {
					t.Fatal(err)
				}
			}
			agents := &fakeAgents{}
			agents.running.Store(tc.running)
			said := ""
			limit := 10 * time.Second
			if !tc.want {
				limit = time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), limit)
			defer cancel()
			got := follow{
				exe: exe, started: started, agents: agents, every: time.Millisecond, drainFor: tc.drainFor,
				try: func(context.Context) error { return tc.tryErr },
				say: func(format string, a ...any) { said += fmt.Sprintf(format, a...) + "\n" },
			}.wait(ctx)
			if got != tc.want || !strings.Contains(said, tc.says) || tc.says == "" && said != "" {
				t.Errorf("restarts: %v, want %v; said %q, want %q", got, tc.want, said, tc.says)
			}
			if strings.Count(said, "goes on") > 1 {
				t.Errorf("repeats itself: %q", said)
			}
			if tc.tryErr != nil && agents.drained.Load() {
				t.Error("goes on, but starts no agents")
			}
		})
	}
}

func TestRestartArgs(t *testing.T) {
	t.Parallel()
	once := restartArgs([]string{"gad", "serve", "--port", "0"}, 8123, 8124)
	if want := []string{"gad", "serve", "--port", "0", "--port=8123", "--api-port=8124"}; !slices.Equal(once, want) || !slices.Equal(restartArgs(once, 8123, 8124), want) {
		t.Errorf("%v, then %v", once, restartArgs(once, 8123, 8124))
	}
}

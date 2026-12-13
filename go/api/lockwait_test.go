package api

import (
	"context"
	"errors"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// locked keeps the database's write lock, as another gad would, until the returned function is called.
func (f agentFixture) locked() (unlock func()) {
	f.t.Helper()
	conn, err := f.st.DB().Conn(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		f.t.Fatal(err)
	}
	return func() {
		if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			f.t.Error(err)
		}
		_ = conn.Close()
	}
}

// TestLockedReplyKept: a reply that's there while another gad holds the database for 8 seconds, longer than one try
// waits, is saved, and the agent ran once.
func TestLockedReplyKept(t *testing.T) {
	for _, c := range []struct {
		name string
		send func(agentFixture) *fakeRun
		out  map[string]any
		done func(agentFixture) bool
	}{
		{"a question", func(f agentFixture) *fakeRun {
			f.clarify("1.1")
			f.send("1.1")
			return f.run(0)
		}, map[string]any{"reply": "Because."}, func(f agentFixture) bool {
			all, _ := f.comments()
			for _, c := range all {
				if c.Kind == plan.CommentPlain && c.Body == "Because." {
					return true
				}
			}
			return false
		}},
		{"a request", func(f agentFixture) *fakeRun {
			f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
			f.checkQueued()
			return f.runFor("1")
		}, map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}}, func(f agentFixture) bool {
			r, _ := f.requestNow("1")
			return state(r) == "done/unchanged"
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newAgentFixture(t)
			run := c.send(f)
			unlock := f.locked()
			run.reply(c.out)
			time.Sleep(8 * time.Second)
			if c.done(f) {
				t.Error("saved while another gad had the write lock")
			}
			unlock()
			for range 1200 {
				if c.done(f) {
					f.runner.mu.Lock()
					defer f.runner.mu.Unlock()
					if n := len(f.runner.runs); n != 1 {
						t.Errorf("the agent ran %d times", n)
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Error("the reply wasn't saved")
		})
	}
}

// TestLockedGivesUp: a refused change isn't tried again, and neither is anything once the server stops.
func TestLockedGivesUp(t *testing.T) {
	f := newAgentFixture(t)
	n := 0
	refused := errors.New("refused")
	if err := f.agents.update(context.Background(), f.st.Update, func(*store.Tx) error { n++; return refused }); !errors.Is(err, refused) || n != 1 {
		t.Errorf("a refused change: %v, tried %d times", err, n)
	}

	unlock := f.locked()
	defer unlock()
	f.agents.stop()
	start := time.Now()
	err := f.agents.update(context.Background(), f.st.Update, func(*store.Tx) error { n++; return nil })
	if !store.Locked(err) || n != 1 {
		t.Errorf("with the server stopping: %v, tried %d times", err, n)
	}
	if d := time.Since(start); d > 7*time.Second { // one try's wait
		t.Errorf("with the server stopping it waited %s", d)
	}
	// One that began isn't tried again either, though it ended on a locked database: what it does outside would be done twice.
	g, writes, began := newAgentFixture(t), 0, 0
	busy := func(_ context.Context, fn func(*store.Tx) error) error {
		writes++
		if fnErr := fn(nil); fnErr != nil {
			return fnErr
		}
		return err
	}
	if got := g.agents.update(context.Background(), busy, func(*store.Tx) error { began++; return nil }); !store.Locked(got) || writes != 1 || began != 1 {
		t.Errorf("a write that began: %v, %d writes, began %d times", got, writes, began)
	}
	if store.Locked(&agent.Error{Problem: agent.Failed}) || store.Locked(nil) {
		t.Error("another error counts as a locked database")
	}
}

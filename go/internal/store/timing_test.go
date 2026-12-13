package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSetSlow: a write that waits for the lock, or holds it, is told with how long and who started it; a quick one isn't.
func TestSetSlow(t *testing.T) {
	s, path := openTemp(t)
	ctx := context.Background()
	other, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close() //nolint:errcheck // test cleanup
	held, waited := make(chan WriteTiming, 5), make(chan WriteTiming, 5)
	s.SetSlow(func(w WriteTiming) { held <- w })
	other.SetSlow(func(w WriteTiming) { waited <- w })
	s.slowAfter, other.slowAfter = 100*time.Millisecond, 100*time.Millisecond

	started, asking, refused := make(chan struct{}), make(chan struct{}), errors.New("refused")
	go func() {
		<-started
		close(asking)
		_ = other.Update(ctx, func(*Tx) error { return nil }) //nolint:errcheck // its timing is what's tested
	}()
	if err := s.Update(ctx, func(tx *Tx) error {
		close(started)
		<-asking
		time.Sleep(300 * time.Millisecond)
		return refused
	}); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	told := func(c chan WriteTiming) WriteTiming {
		t.Helper()
		select {
		case w := <-c:
			return w
		case <-time.After(10 * time.Second):
			t.Fatal("nothing was told")
			return WriteTiming{}
		}
	}
	if w := told(held); w.Held < 300*time.Millisecond || w.Waited > 100*time.Millisecond || !errors.Is(w.Err, refused) || w.Caller != "gad/internal/store.TestSetSlow" {
		t.Errorf("the one that held the lock: %+v", w)
	}
	if w := told(waited); w.Waited < 100*time.Millisecond || w.Err != nil {
		t.Errorf("the one that waited: %+v", w)
	}

	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Errorf("a quick write was told: %+v", <-held)
	}

	// What comes after the commit doesn't hold the lock.
	s.SetSaved(func([]string) { time.Sleep(200 * time.Millisecond) })
	if err := s.Update(ctx, func(*Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(held) != 0 {
		t.Errorf("a quick write with a slow hook was told: %+v", <-held)
	}
}

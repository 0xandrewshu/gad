package api

import (
	"context"
	"time"

	"gad/internal/store"
)

// How long a run tries to write to a database that another gad keeps locked, before it fails, and the pauses between its
// tries. Each try waits 5 seconds by itself (busy_timeout). A run can take minutes, so its reply is worth the wait.
const (
	lockWait     = 2 * time.Minute
	lockPause    = 250 * time.Millisecond // the first; each is twice the one before
	lockPauseMax = 5 * time.Second
)

// update is write (Store.Update or Store.DryRun) for what a run does with the database. While the database is locked it
// tries again, for up to lockWait. It stops trying when ctx is done or the server stops, though ctx may be one that
// doesn't end with the run. Only a write that never began is tried again, so fn runs at most once.
func (a *Agents) update(ctx context.Context, write func(context.Context, func(*store.Tx) error) error, fn func(*store.Tx) error) error {
	var stopping <-chan struct{}
	if a.ctx != nil {
		stopping = a.ctx.Done()
	}
	began := false
	start, pause := time.Now(), lockPause
	for {
		err := write(ctx, func(tx *store.Tx) error { began = true; return fn(tx) })
		if err == nil || began || !store.Locked(err) || time.Since(start)+pause > lockWait {
			return err
		}
		a.Log.Info("The database is locked, trying again", "waited_ms", time.Since(start).Milliseconds())
		t := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-stopping:
		case <-t.C:
			pause = min(2*pause, lockPauseMax)
			continue
		}
		t.Stop()
		return err
	}
}

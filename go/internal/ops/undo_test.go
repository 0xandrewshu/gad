package ops_test

import (
	"context"
	"errors"
	"testing"

	"gad/internal/ops"
	"gad/internal/store"
)

// TestUndoInputChecks: an undo names its changes one way, and an unknown resolve is refused before anything is read or
// saved (IDs beside a session were dropped, and an unknown resolve skipped the conflict stop).
func TestUndoInputChecks(t *testing.T) {
	st := basic(t)
	for name, in := range map[string]ops.UndoInput{
		"nothing":             {},
		"IDs and session":     {IDs: []string{"01a00000-0000-7000-8000-000000000001"}, Session: "s"},
		"session and request": {Session: "s", Request: "r"},
		"plan alone":          {IDs: []string{"01a00000-0000-7000-8000-000000000001"}, Plan: "basic"},
		"unknown resolve":     {IDs: []string{"01a00000-0000-7000-8000-000000000001"}, Resolve: "newest"},
	} {
		err := st.DryRun(context.Background(), func(tx *store.Tx) error {
			_, err := ops.UndoChanges(context.Background(), tx, ops.Deps{}, in)
			return err
		})
		if !errors.Is(err, ops.ErrUsage) {
			t.Errorf("%s: %v; want a usage error", name, err)
		}
	}
}

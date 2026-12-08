package cli

import (
	"context"

	"gad/internal/ops"
	"gad/internal/store"
)

// After a command's saves, gad warns of a plan that has grown too big for an agent to read whole.

// saved is what a command's saves leave to do once it's done.
type saved struct {
	db    string   // the database saved to; "" when nothing was
	plans []string // the plans the saves touched
	after []string // through a server, the warnings it gave for after the output
}

// afterSave is what's left to do once a command's output is printed: warn of a plan its saves made too big to read
// whole. Through a server, the server says so (api.WarningAfterHeader).
func (env Env) afterSave() {
	if env.saved == nil {
		return
	}
	for _, msg := range env.saved.after {
		warnf(env, "%s", msg)
	}
	if env.saved.db == "" {
		return
	}
	st, err := openExisting(env, env.saved.db)
	if err != nil {
		return
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	ctx := context.Background()
	_ = st.View(ctx, func(tx *store.Tx) error {
		for _, msg := range ops.BigPlans(ctx, tx, env.saved.plans) {
			warnf(env, "%s", msg)
		}
		return nil
	})
}

// storedNew finishes storing a new plan from a file or an object in dir: where it was first stored.
func storedNew(ctx context.Context, tx *store.Tx, env Env, planID, dir string) error {
	return setOrigin(ctx, tx, env, planID, dir)
}

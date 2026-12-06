package cli

import (
	"context"

	"gad/internal/mdplan"
	"gad/internal/store"
)

// After a command's saves, gad warns of a plan that has grown too big for an agent to read whole.

// saved is what a command's saves leave to do once it's done.
type saved struct {
	db    string   // the database saved to; "" when nothing was
	plans []string // the plans the saves touched
}

// afterSave is what's left to do once a command's output is printed.
func (env Env) afterSave() {
	if env.saved == nil || env.saved.db == "" {
		return
	}
	env.warnBig()
}

// maxPlan is the size of a plan's markdown that an agent can still read whole. A git hook kept plans under it while they
// were committed here.
const maxPlan = 100 << 10

// warnBig warns of a plan that the command's saves made bigger than maxPlan: it should go on in a new plan.
func (env Env) warnBig() {
	st, err := openExisting(env, env.saved.db)
	if err != nil {
		return
	}
	defer st.Close() //nolint:errcheck // only read from: nothing to lose
	ctx := context.Background()
	_ = st.View(ctx, func(tx *store.Tx) error {
		for _, id := range env.saved.plans {
			doc, err := tx.LoadByID(ctx, id)
			if err != nil {
				continue // deleted
			}
			version, err := tx.PlanVersion(ctx, id)
			if err != nil {
				continue
			}
			if n := len(mdplan.RenderAt(doc, version)); n > maxPlan {
				warnf(env, "plan %s is %d KB, over the %d KB that an agent can read whole. Go on in a new plan: /plan-spinoff replace", doc.Plan.Slug, n>>10, maxPlan>>10)
			}
		}
		return nil
	})
}

// storedNew finishes storing a new plan from a file or an object in dir: where it was first stored.
func storedNew(ctx context.Context, tx *store.Tx, env Env, planID, dir string) error {
	return setOrigin(ctx, tx, env, planID, dir)
}

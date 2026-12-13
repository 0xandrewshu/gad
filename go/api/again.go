package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// A reply whose changes' plan moved while the agent worked. Posting it as it is
// would say "I rewrote 2.3" when gad made nothing. So the agent is asked once more, with the plans as they are now. When
// that can't be used either, its reply is posted under what gad didn't change, and the changes wait as a proposal.

// seen is what the agent that replies went by.
type seen struct {
	docs map[string]plan.Document // the plans it may change, as it read them, by slug
	at   string                   // when it read them (RFC 3339)
	last bool                     // it isn't asked again: save the reply, whatever moved
	left leftover                 // what the review of its reply left to tell the user
}

// movedError is a reply that isn't saved because what its changes stand on moved. The agent is asked again.
type movedError struct {
	what  []string // as store.Moved names them
	reply agent.Reply
	read  seen // what it went by
}

func (e *movedError) Error() string { return list(e.what) + " changed while the agent worked" }

// moved names what the changes stand on that isn't as the agent read it. Call it before the save writes anything: the
// save's own writes move the plan too. Unless this is the last try, it's a *movedError when there's any.
func (s seen) moved(ctx context.Context, tx *store.Tx, w store.Workflow, changes []store.Proposed, reply agent.Reply) ([]string, error) {
	changes = slices.DeleteFunc(slices.Clone(changes), func(c store.Proposed) bool { return store.TierOf(w, c.Op) == store.TierNever })
	if len(changes) == 0 {
		return nil, nil
	}
	now, err := tx.PlansNow(ctx, s.docs)
	if err != nil {
		return nil, err
	}
	var what []string
	for _, c := range changes {
		for _, m := range store.Moved(s.docs, now, c) {
			if !slices.Contains(what, m) {
				what = append(what, m)
			}
		}
	}
	if len(what) > 0 && !s.last {
		return what, &movedError{what: what, reply: reply, read: s}
	}
	return what, nil
}

// prompt goes after the prompt of the second run, which has the plans as they are now.
func (e *movedError) prompt() string {
	var b strings.Builder
	fmt.Fprintf(&b, `
You've answered this once already. While you worked, this changed: %s. So gad used none of your answer: it
posted no reply and made no change. What you were given above is as it is now. Where it points to a file for the plan, read
the plan with "gad plans render <plan>" instead, which is newer. Work out your answer again from that. Keep what still
holds, and drop or redo what doesn't. Don't mention this first try in your reply: the user never saw it.

What you returned the first time:

`, list(e.what))
	tagged(&b, "first_try", string(e.reply.Output))
	return b.String()
}

// notMade is what a reply starts with when gad made none of its changes, as it can say that they're made.
func notMade(moved []string, changes []store.Proposed, next string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Nothing was changed.** %s changed while the agent worked, so gad didn't make these changes, whatever the reply under them says:\n\n", list(moved))
	for _, c := range changes {
		fmt.Fprintf(&b, "- %s\n", describeChange(c))
	}
	fmt.Fprintf(&b, "\n%s\n\nThe agent's reply:\n\n", next)
	return b.String()
}

// whereProposed and sendAgain are what the user can do about changes that weren't made.
const (
	whereProposed = "They're in the proposal below, for you to check again or discard."
	sendAgain     = "The question is yours again: send your note again to have them made."
)

// twice runs do, and once more when what its reply's changes stand on moved meanwhile. do gets the try before it, nil
// the first time, and whether this is the last. When the second agent fails, the first one's reply is saved, by save,
// rather than lost; not when it was stopped.
func (a *Agents) twice(attrs []any, do func(before *movedError, last bool) error, save func(reply agent.Reply, read seen) error) error {
	err := do(nil, false)
	var moved *movedError
	if !errors.As(err, &moved) {
		return err
	}
	a.Log.Info("Agent asked again: the plan moved", append(attrs, "moved", moved.what)...)
	err = do(moved, true)
	var failed *agent.Error
	if !errors.As(err, &failed) || failed.Problem == agent.Stopped || failed.Problem == problemTaken {
		return err
	}
	a.Log.Warn("The second try failed, so the first one's reply is saved", append(attrs, "error", err.Error())...)
	read := moved.read
	read.last = true
	return save(moved.reply, read)
}

// list is items as a sentence says them: "A", "A and B", "A, B and C".
func list(items []string) string {
	if n := len(items); n > 1 {
		return strings.Join(items[:n-1], ", ") + " and " + items[n-1]
	}
	return strings.Join(items, "")
}

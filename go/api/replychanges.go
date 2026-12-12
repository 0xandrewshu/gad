package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/plan"
	"gad/internal/store"
)

// Changes through the reply: an
// agent that the user's answers and messages start lists the changes it makes in its reply, and its shell writes
// nothing to gad. gad sorts them by tier when it saves the reply (store.SortChanges), makes the ones the user's words
// asked for, keeps the rest as a proposal (a draft request), and posts what it did as Conversation entries (Note 1).

// changesProp is the "changes" property of a reply's schema.
const changesProp = `"changes":{"type":"array","description":"The changes to the plans for gad to make, in order. Leave it out, or empty, for none.",` +
	`"items":{"type":"object","additionalProperties":false,"required":["op","asked","why"],"properties":{` + changeProps + `,
          "asked": {"type": "string", "description": "The user's own words in this thread that ask for this change, copied exactly, including the number of the task or question it changes (such as 2.3 or B3); empty when they didn't ask for it. With them gad makes it, without them it proposes it."}}}}`

// changesHow tells the agent how to change the plans: through its reply only, and what gad does with each change.
// plans are the slugs of the plans it may change.
func changesHow(plans []string) string {
	return fmt.Sprintf(`
How to change plans: never with gad in your shell, not even a command that looks harmless. List each change in
"changes" instead, and gad makes it when it saves your reply. It makes a change at once only when its "asked" quotes
the user's own words in this thread that ask for it, copied exactly, and those words name what it changes: the task or
question by its number (such as 2.3 or B3), or the plan by its slug. A change to the question this thread is on, or
a new task, to-do or section, needs no name. Any other change is proposed: the user applies or
discards it. So change only what they asked for, or what their request needs, and say in your reply what you changed or
proposed. Only %s can change. You can never delete a plan, a question or an action, answer a question for the user,
change a question's words, edit or delete comments, make or cancel requests, or change gad's settings, machines,
database or server: say so in your reply if they ask.
`, strings.Join(plans, " and "))
}

// replyChanges is what gad needs to save a reply's changes.
type replyChanges struct {
	workflow store.Workflow
	changes  []store.Proposed
	said     []string                               // the user's own words in the thread
	own      string                                 // the question the thread is on, as <plan>:<number>; "" for a request's
	plans    map[string]string                      // the plans it may change: ID to slug
	fresh    func(planID, now string) (bool, error) // whether the plan, at version now, is as the agent read it
	by       store.Change                           // the agent, with its reply's session
	where    string                                 // a link to where it was asked, for the proposal's body
}

// convEntry is a Conversation entry to post after the reply.
type convEntry struct {
	kind plan.CommentKind
	body string
}

// readChanges reads the "changes" of a reply's output; none when it has none.
func readChanges(output []byte) ([]store.Proposed, error) {
	var out struct {
		Changes []store.Proposed `json:"changes"`
	}
	if err := json.Unmarshal(output, &out); err != nil {
		return nil, badReply("%v", err)
	}
	return out.Changes, nil
}

// save makes what may be made, keeps the rest as a proposal, and returns the entries that say so. Call it after the
// reply's own writes to the question, and post the reply and the entries after it (Note 1: what comes after the changes
// must be new rows, or Undo meets them as later work). An error means the reply can't be saved.
func (rc replyChanges) save(ctx context.Context, tx *store.Tx) ([]convEntry, error) {
	if len(rc.changes) == 0 {
		return nil, nil
	}
	sorted := store.SortChanges(rc.workflow, rc.changes, rc.said, rc.own)
	refused := sorted.Refused
	versions, stale := map[string]string{}, false
	keep := func(list []store.Proposed) []store.Proposed {
		var out []store.Proposed
		for _, p := range list {
			ids, err := rc.plansOf(p)
			if err != nil {
				refused = append(refused, store.Refusal{Change: p, Why: err.Error()})
				continue
			}
			var bad error
			for _, id := range ids {
				if _, ok := versions[id]; ok {
					continue
				}
				v, err := tx.PlanVersion(ctx, id)
				if err != nil {
					bad = err
					break
				}
				ok, err := rc.fresh(id, v)
				stale = stale || !ok || err != nil
				versions[id] = v
			}
			if bad != nil { // a plan it can't read, such as one deleted while the agent worked
				refused = append(refused, store.Refusal{Change: p, Why: bad.Error()})
				continue
			}
			out = append(out, p)
		}
		return out
	}
	toMake, propose := keep(sorted.Make), keep(sorted.Propose)
	if stale { // the plan moved while the agent worked: nothing is made without the user's look
		toMake, propose = nil, append(toMake, propose...)
	}
	var out []convEntry
	if len(toMake) > 0 {
		made, err := tx.MakeChanges(ctx, store.ChangeSet{Changes: toMake, Versions: versionsOf(versions, toMake, rc.plansOf), By: rc.by})
		if err != nil {
			return nil, badReply("its changes can't be made: %v", err)
		}
		if made.ChangeID == "" { // all of it was so already: nothing to undo
			out = append(out, convEntry{plan.CommentUnchanged, "Nothing changed: it was so already.\n\n" + lines(made.Steps)})
		} else {
			out = append(out, convEntry{plan.CommentChanged, lines(made.Steps) + plan.EntryTrailer(plan.CommentChanged, made.ChangeID)})
		}
		for id := range versions { // what it made moved them, and a proposal is about them as they are now
			if versions[id], err = tx.PlanVersion(ctx, id); err != nil {
				return nil, err
			}
		}
	}
	if len(propose) > 0 {
		vs := versionsOf(versions, propose, rc.plansOf)
		if stale {
			for id := range vs {
				vs[id] = "moved" // Apply then asks for a check again
			}
		}
		body := proposedLines(propose)
		r, err := tx.ProposeDraft(ctx, store.Draft{
			Title: fmt.Sprintf("Proposed by an agent: %d %s", len(propose), map[bool]string{true: "change", false: "changes"}[len(propose) == 1]),
			Body:  body + "\nProposed in a reply on " + rc.where + ".", Changes: propose, Versions: vs,
		})
		if err != nil {
			return nil, err
		}
		why := "No words of yours asked for these, so they wait for you: apply or discard them."
		if stale {
			why = "The plan changed while the agent worked, so nothing was made: these wait for you."
		}
		out = append(out, convEntry{plan.CommentProposed, body + "\n" + why + "\n\n" + plan.EntryTrailer(plan.CommentProposed, r.ID)})
	}
	if len(refused) > 0 {
		var b strings.Builder
		for _, r := range refused {
			fmt.Fprintf(&b, "- Not made: %s: %s\n", describeChange(r.Change), r.Why)
		}
		if len(out) == 0 {
			return []convEntry{{plan.CommentUnchanged, "Nothing changed.\n\n" + b.String()}}, nil
		}
		last := &out[len(out)-1]
		if head, trailer, ok := strings.Cut(last.body, "<!-- gad:"); ok {
			last.body = head + b.String() + "\n<!-- gad:" + trailer
		} else {
			last.body += b.String()
		}
	}
	return out, nil
}

// plansOf are the IDs of the plans a change is about, which must be ones it may change.
func (rc replyChanges) plansOf(p store.Proposed) ([]string, error) {
	var slugs []string
	for _, ref := range []string{p.Plan, p.ToPlan, p.Task, p.WaitsOn, p.Question} {
		if slug, _, _ := strings.Cut(ref, ":"); slug != "" && !slices.Contains(slugs, slug) {
			slugs = append(slugs, slug)
		}
	}
	var ids []string
	for _, slug := range slugs {
		found := ""
		for id, s := range rc.plans {
			if s == slug {
				found = id
			}
		}
		if found == "" {
			return nil, fmt.Errorf("plan %s isn't one this reply may change", slug)
		}
		ids = append(ids, found)
	}
	if len(ids) == 0 {
		return nil, errors.New("it names no plan")
	}
	return ids, nil
}

// versionsOf are the versions of the plans that changes are about.
func versionsOf(all map[string]string, changes []store.Proposed, plansOf func(store.Proposed) ([]string, error)) map[string]string {
	out := map[string]string{}
	for _, p := range changes {
		ids, _ := plansOf(p)
		for _, id := range ids {
			out[id] = all[id]
		}
	}
	return out
}

// lines is one markdown list item for each step.
func lines(steps []string) string {
	var b strings.Builder
	for _, s := range steps {
		fmt.Fprintf(&b, "- %s\n", entryLine(s))
	}
	return b.String()
}

// proposedLines says what each proposed change would do, in a line.
func proposedLines(ps []store.Proposed) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "- %s", describeChange(p))
		if p.Why != "" {
			fmt.Fprintf(&b, ". Why: %s", entryLine(p.Why))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// describeChange is a change in a few words.
func describeChange(p store.Proposed) string {
	var parts []string
	for _, s := range []string{p.Plan, p.Task, p.Question, p.Status, p.Title} {
		if s = entryLine(s); s != "" {
			parts = append(parts, s)
		}
	}
	return entryLine(p.Op + " " + strings.Join(parts, " "))
}

// entryLine is s with its spaces and line breaks made single spaces: an entry has one list item per change, which is
// how the page counts them (mdplan.EntryOf).
func entryLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// theirWords are the user's own comments on blocker id: what a change's "asked" may quote.
func theirWords(cs []plan.Comment, id string) []string {
	var out []string
	for _, c := range cs {
		if string(c.BlockerID) == id && store.Theirs(c) {
			out = append(out, c.Body)
		}
	}
	return out
}

// notMovedSince is a fresh check for a run that started at since: the plan hasn't changed after it. Runs don't touch
// a plan's updated_at, so the run's own start doesn't count.
func notMovedSince(since *string) func(string, string) (bool, error) {
	return func(_, now string) (bool, error) {
		if since == nil {
			return false, nil
		}
		s, errS := time.Parse(time.RFC3339Nano, *since)
		v, errV := time.Parse(time.RFC3339Nano, now)
		return errS == nil && errV == nil && !v.After(s), nil // a time it can't read counts as moved
	}
}

// planFresh reports whether a plan hasn't changed since the agent read it, at since (a run's start). Call it before the
// save writes anything: the save's own writes move the plan.
func planFresh(ctx context.Context, tx *store.Tx, planID string, since *string) (bool, error) {
	v, err := tx.PlanVersion(ctx, planID)
	if err != nil {
		return false, err
	}
	return notMovedSince(since)(planID, v)
}

// questionChanges saves the changes of a run on a plan's question b (clarify or review), as the agent: it may change
// that plan only, and the user's words are what they wrote on b. fresh is planFresh, from before the save wrote.
func (c Config) questionChanges(ctx context.Context, tx *store.Tx, doc plan.Document, b *plan.Blocker, reply agent.Reply, fresh bool, w store.Workflow) ([]convEntry, error) {
	changes, err := readChanges(reply.Output)
	if err != nil || len(changes) == 0 {
		return nil, err
	}
	cs, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	return replyChanges{
		workflow: w, changes: changes, said: theirWords(cs, b.ID), own: doc.Plan.Slug + ":" + b.Slug,
		plans: map[string]string{doc.Plan.ID: doc.Plan.Slug}, fresh: func(string, string) (bool, error) { return fresh, nil },
		by:    c.Agents.agentChange(reply.Session),
		where: fmt.Sprintf("%s:%s (/plans/%s#blockers-%s)", doc.Plan.Slug, b.Slug, doc.Plan.Slug, b.Slug),
	}.save(ctx, tx)
}

// postEntries posts the entries in the question's thread, under what the user wrote, as the reply is.
func (c Config) postEntries(ctx context.Context, tx *store.Tx, said plan.Comment, entries []convEntry, session string) error {
	for _, e := range entries {
		on := said
		on.Kind, on.Body, on.Verdict = e.kind, e.body, nil
		if _, err := c.Agents.say(ctx, tx, on, session); err != nil {
			return err
		}
	}
	return nil
}

// agentChange is how an agent run's changes are recorded: as the agent, never as gad, so that every guard that's the
// user's applies (store.MakeChanges).
func (a *Agents) agentChange(session string) store.Change {
	by := store.Change{Actor: "agent", Session: session}
	if a.By.Agent != nil {
		by.Agent = *a.By.Agent
	}
	if a.By.Host != nil {
		by.Host = *a.By.Host
	}
	if a.By.Cwd != nil {
		by.Cwd = *a.By.Cwd
	}
	return by
}

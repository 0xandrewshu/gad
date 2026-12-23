package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	`"items":{"type":"object","additionalProperties":false,"required":["op","asked","relies_on","why"],"properties":{` + changeProps + `,
          "asked": {"type": "string", "description": "The user's own words in this thread that ask for this change, copied exactly, including the number of the task or question it changes (such as 2.3 or B3); empty when they didn't ask for it. With them gad makes it, without them it proposes it."},
          "answer": {"type": "string", "description": "edit only: the question whose answer by the user makes the old text wrong, as <plan>:<number>; asked then quotes that answer. Leave it out for any other change."},
          "relies_on": {"type": "array", "items": {"type": "string"}, "description": "The other tasks, questions and sections that you went by to write this change, each as <plan>:<number> or <plan>:<the section's title>, such as my-plan:2.3 or my-plan:Work Log. Leave out what the change itself names. Empty when there are none."}}}}`

// changesHow tells the agent how to change the plans: through its reply only, and what gad does with each change.
// plans are the slugs of the plans it may change.
func changesHow(plans []string) string {
	return fmt.Sprintf(`
How to change plans: never with gad in your shell, not even a command that looks harmless. List each change in
"changes" instead, and gad makes it when it saves your reply. It makes a change at once only when its "asked" quotes
the user's own words in this thread that ask for it, copied exactly, and those words name what it changes: the task or
question by its number (such as 2.3 or B3), or the plan by its slug. A change to the question this thread is on, or
a new task, to-do or section, needs no name. Any other change is proposed: the user applies or
discards it. Others work on the plan while you do. When something that a change names, or that its "relies_on" lists,
changed since you read it, gad makes none of your changes and asks you again, so list in "relies_on" what you went by. Change only what they asked for, or what their request needs, and say in your reply what you changed or
proposed. Only %s can change. You can never delete a plan, a question or an action, answer a question for the user,
change a question's words, edit or delete comments, make or cancel requests, or change gad's settings, machines,
database or server: say so in your reply if they ask.
`, strings.Join(plans, " and "))
}

// correctionsHow tells the agent about the one change that gad makes though the user didn't ask for it (store.Corrects). A
// run that makes all of its changes or none (otherPrompt) doesn't get it.
const correctionsHow = `
There's one more change that gad makes at once: a correction that an answer of the user's calls for. When a task that isn't
finished still says something that their answer to a question of the plan makes wrong (they chose 14 days, and the task says
that a script copies 180), list an edit of that task, with the question in "answer" (my-plan:B3) and the words of their answer
in "asked", copied exactly. Change only what the answer makes wrong, and nothing else in that text. Another agent checks
that the edit follows from the answer, and the user can undo it. If that agent isn't sure, it's proposed instead, so say in
your reply that you corrected the task to match their answer, not that they asked for it.
`

// replyChanges is what gad needs to save a reply's changes.
type replyChanges struct {
	workflow store.Workflow
	changes  []store.Proposed
	moved    []string          // what they stand on that isn't as the agent read it (seen.moved): with any, none is made
	said     []string          // the user's own words in the thread
	own      string            // the question the thread is on, as <plan>:<number>; "" for a request's
	plans    map[string]string // the plans it may change: ID to slug
	by       store.Change      // the agent, with its reply's session
	where    string            // a link to where it was asked, for the proposal's body
	left     leftover          // what the review of the reply left to tell the user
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
	corrections, rest, err := rc.corrections(ctx, tx, rc.changes)
	if err != nil {
		return nil, err
	}
	sorted := store.SortChanges(rc.workflow, rest, rc.said, rc.own)
	refused := sorted.Refused
	versions, stale := map[string]string{}, len(rc.moved) > 0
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
	if stale { // they may be wrong by now: nothing is made without the user's look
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
	}
	if len(toMake) > 0 && len(corrections) > 0 {
		// What was just made can have finished the task, or changed the answer: those wait for the user after all.
		var late []store.Proposed
		if corrections, late, err = rc.corrections(ctx, tx, corrections); err != nil {
			return nil, err
		}
		propose = append(propose, keep(late)...)
	}
	if len(corrections) > 0 { // on their own, so that Undo takes back only what the user didn't ask for
		entry, err := rc.correct(ctx, tx, corrections)
		switch {
		case err != nil: // such as text that isn't there: the reply and the other changes still count
			for _, p := range corrections {
				refused = append(refused, store.Refusal{Change: p, Why: err.Error()})
			}
		case entry.body != "":
			out = append(out, entry)
		}
	}
	for id := range versions { // what it made moved them, and a proposal is about them as they are now
		if versions[id], err = tx.PlanVersion(ctx, id); err != nil {
			return nil, err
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
			why = list(rc.moved) + " changed while the agent worked, so nothing was made: these wait for you."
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
		out[len(out)-1].add(b.String())
	}
	if note := rc.left.note(notOnQuestions); note != "" && len(out) > 0 {
		out[len(out)-1].add("\n" + note + "\n")
	}
	return out, nil
}

// corrections splits off the changes that are made because they match an answer of the user's: code checks the quote
// (store.Corrects), and the reviewer has confirmed that the edit follows from it. Without a reviewer there are none.
func (rc replyChanges) corrections(ctx context.Context, tx *store.Tx, changes []store.Proposed) (corrections, rest []store.Proposed, err error) {
	if len(rc.moved) > 0 || len(rc.left.confirmed) == 0 {
		return nil, changes, nil
	}
	for _, p := range changes {
		ok := false
		for id, slug := range rc.plans {
			if was, _, _ := strings.Cut(p.Answer, ":"); was != slug || !slices.Contains(rc.left.confirmed, changeKey(p)) {
				continue
			}
			doc, err := tx.LoadByID(ctx, id) // with what this save did to the question
			if err != nil {
				return nil, nil, err
			}
			comments, err := tx.Comments(ctx, id)
			if err != nil {
				return nil, nil, err
			}
			ok = store.Corrects(p, doc, comments)
		}
		if ok {
			corrections = append(corrections, p)
		} else {
			rest = append(rest, p)
		}
	}
	return corrections, rest, nil
}

// correct makes the corrections as one change, and returns the entry that says so; an empty one when all of it was so
// already.
func (rc replyChanges) correct(ctx context.Context, tx *store.Tx, corrections []store.Proposed) (convEntry, error) {
	versions := map[string]string{}
	var after []string
	for _, p := range corrections {
		ids, err := rc.plansOf(p)
		if err != nil {
			return convEntry{}, err
		}
		for _, id := range ids {
			if versions[id], err = tx.PlanVersion(ctx, id); err != nil {
				return convEntry{}, err
			}
		}
		_, number, _ := strings.Cut(p.Answer, ":")
		if s := fmt.Sprintf("%s (“%s”)", number, entryLine(p.Asked)); !slices.Contains(after, s) {
			after = append(after, s)
		}
	}
	var made store.Made
	err := tx.Try(ctx, func() (err error) {
		made, err = tx.MakeChanges(ctx, store.ChangeSet{Changes: corrections, Versions: versions, By: rc.by})
		return err
	})
	if err != nil || made.ChangeID == "" {
		return convEntry{}, err
	}
	return convEntry{plan.CommentChanged, lines(made.Steps) + "\nYou didn’t ask for this: it matches your answer to " + list(after) + ".\n" +
		plan.EntryTrailer(plan.CommentChanged, made.ChangeID)}, nil
}

// add puts text at the entry's end, before the trailer that says what it's about.
func (e *convEntry) add(text string) {
	if head, trailer, ok := strings.Cut(e.body, "<!-- gad:"); ok {
		e.body = head + text + "\n<!-- gad:" + trailer
	} else {
		e.body += text
	}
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

// proposedLines says what each proposed change would do, so that the user can Apply or Discard it from the entry: a
// list item for each, with the text it takes out and puts in, and why, under it.
func proposedLines(ps []store.Proposed) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "- %s\n", describeChange(p))
		under := func(label, text string) {
			if text = entryLine(text); text != "" {
				fmt.Fprintf(&b, "  - %s: %s\n", label, shownAsText(text))
			}
		}
		switch {
		case p.Op == "edit" && p.New == "":
			under("Removed", p.Old)
		case p.Op == "edit": // in full: a cut could hide the words that change
			under("Before", p.Old)
			under("After", p.New)
			if entryLine(p.Old) == entryLine(p.New) { // the two above read the same
				under("Note", "only the spacing or line breaks differ")
			}
		default:
			text := []rune(entryLine(p.Body))
			if len(text) > 300 {
				text = append(text[:300], '…')
			}
			under("Text", string(text))
		}
		under("Why", p.Why)
	}
	return b.String()
}

// describeChange says in a line what a change does, in the words of the request page (changeText in requestsData.ts).
func describeChange(p store.Proposed) string {
	title := "“" + p.Title + "”"
	var s string
	switch p.Op {
	case "plan_status":
		s = "Mark " + p.Plan + " " + p.Status
	case "task_status":
		s = "Mark " + p.Task + " " + p.Status
	case "task_priority":
		s = "Set " + p.Task + "'s priority to " + p.Priority
	case "note":
		s = "Add the note " + title + " to " + p.Plan
	case "task":
		s = "Add the task " + title + " to " + p.Plan + priorityWords(p.Priority)
	case "todo":
		s = "Add the to-do " + title + " to " + p.Plan + priorityWords(p.Priority)
	case "edit":
		verb := "Change"
		if p.New == "" {
			verb = "Remove"
		}
		s = verb + " text in " + cmp.Or(p.Task, p.Plan)
	case "link":
		s = "Link " + p.Plan + " to " + p.ToPlan + " (" + p.Kind + ")"
	case "blocker":
		s = "Make " + p.Task + " wait on " + p.WaitsOn
	case "new_plan":
		s = "Make the plan " + cmp.Or(p.Plan, p.Title)
	case "move_task":
		s = "Move " + p.Task + " to " + p.ToPlan
	case "drop_question":
		s = "Drop the question " + p.Question
	case "replace_question":
		s = "Replace the question " + p.Question + " with " + title
	case "free_task":
		s = "Stop " + p.Question + " holding up " + p.Task
	default: // one gad refuses, such as delete_plan: as the agent wrote it
		s = strings.Join([]string{p.Op, p.Plan, p.Task, p.Question, p.Status, p.Title}, " ")
	}
	return shownAsText(entryLine(s))
}

// priorityWords names a new task's priority after what describes it, when it isn't the default.
func priorityWords(p string) string {
	if p == "" || p == string(plan.PriorityMedium) {
		return ""
	}
	return ", " + plan.Priority(p).Label() + " priority"
}

// shownAsText keeps a "<" outside a code span from being read as HTML, which the page leaves out. As in Markdown, a code
// span runs from a run of backticks to the next run of the same length, and a run with no such partner is only text.
func shownAsText(s string) string {
	var out strings.Builder
	run := func(at int) int {
		n := 0
		for at+n < len(s) && s[at+n] == '`' {
			n++
		}
		return n
	}
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s): // escaped already, a backtick too
			out.WriteString(s[i : i+2])
			i += 2
		case s[i] == '`':
			n, end := run(i), -1
			for j := i + n; j < len(s) && end < 0; j++ {
				if m := run(j); m == n {
					end = j + m
				} else if m > 0 {
					j += m - 1
				}
			}
			if end < 0 {
				end = i + n
			}
			out.WriteString(s[i:end])
			i = end
		case s[i] == '<':
			out.WriteString(`\<`)
			i++
		default:
			out.WriteByte(s[i])
			i++
		}
	}
	return out.String()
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

// questionChanges saves the changes of a run on a plan's question b (clarify or review), as the agent: it may change
// that plan only, and the user's words are what they wrote on b. on has the reply: b, or what took its place. moved is seen.moved, from before the save wrote.
func (c Config) questionChanges(ctx context.Context, tx *store.Tx, doc plan.Document, b, on plan.Blocker, changes []store.Proposed, reply agent.Reply, moved []string, left leftover, w store.Workflow) ([]convEntry, error) {
	if len(changes) == 0 {
		return nil, nil
	}
	cs, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	return replyChanges{
		workflow: w, changes: changes, said: theirWords(cs, b.ID), own: doc.Plan.Slug + ":" + b.Slug,
		plans: map[string]string{doc.Plan.ID: doc.Plan.Slug}, moved: moved, left: left,
		by:    c.Agents.agentChange(reply.Session),
		where: fmt.Sprintf("%s:%s (/plans/%s#blockers-%s)", doc.Plan.Slug, on.Slug, doc.Plan.Slug, on.Slug),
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

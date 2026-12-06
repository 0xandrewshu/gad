package api

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Checks of requests. gad serve starts a read-only agent on each queued request, in the same
// queue as the questions, so at most maxRuns run at a time. gad gives it what it knows about the plans, and the agent
// compares that with the code. Its reply lists what it checked, each fine, fix or ask, and the changes to make, which gad
// checks and makes itself. Nothing changes during a check.

// requestRuns is the runKey plan of a request's check, whose id is the request's.
const requestRuns = "requests"

// checkEvery is how often gad serve looks for requests to check. gad requests create, in a terminal, makes them too.
const checkEvery = 3 * time.Second

// WatchRequests checks queued requests as they come, until Close, and stops the check of one that's cancelled. A check
// that a gad which stopped had started is started again.
func (a *Agents) WatchRequests(st Store) {
	if a == nil {
		return
	}
	a.wg.Go(func() {
		t := time.NewTicker(checkEvery)
		defer t.Stop()
		for {
			if err := a.checkQueued(a.ctx, st); err != nil && a.ctx.Err() == nil {
				a.Log.Error("Can't look for requests to check", "error", err)
			}
			select {
			case <-a.ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// checkQueued queues a check for each request that needs one, and stops those of requests that aren't checking any more.
func (a *Agents) checkQueued(ctx context.Context, st Store) error {
	if !a.Runner.Installed() || a.Dir == "" {
		return nil
	}
	var all []store.Request
	if err := st.View(ctx, func(tx *store.Tx) (err error) { all, err = tx.Requests(ctx); return err }); err != nil {
		return err
	}
	listed, err := st.List(ctx)
	if err != nil {
		return err
	}
	repos := map[string]*string{}
	for _, p := range listed {
		repos[p.ID] = p.Repo
	}
	for _, r := range all {
		// The agent reads this checkout, so only a request about its repo's plans: another gad serve checks the others.
		if slices.ContainsFunc(r.Plans, func(p store.RequestPlan) bool { repo, ok := repos[p.PlanID]; return ok && !store.InRepo(repo, a.Repos) }) {
			continue
		}
		key := runKey{requestRuns, r.ID}
		a.mu.Lock()
		old := a.runs[key]
		live := old != nil && old.live()
		if live && r.Status != store.RequestQueued && r.Status != store.RequestChecking {
			a.end(old)
		}
		a.mu.Unlock()
		if !live && r.Status == store.RequestChecking && r.Proposal != nil { // checked, and a gad stopped before it carried it out
			a.carryOut(st, r.ID)
			continue
		}
		due := r.Status == store.RequestQueued || r.Status == store.RequestChecking && r.Proposal == nil // or cut off
		if live || !due {
			continue
		}
		q := asked{plan: requestRuns, id: r.ID, slug: "request", number: r.Slug, what: "check", updatedAt: r.UpdatedAt, request: "check-" + r.Slug + "-" + plan.NewID()[24:]}
		a.start(q, func(ctx context.Context, started string) error { return a.check(ctx, st, r.ID, q.session()) })
	}
	return nil
}

// check runs one check: it moves the request to checking, asks the agent, and saves what it found, or why it failed.
func (a *Agents) check(ctx context.Context, st Store, id, session string) error {
	var r store.Request
	var prompt string
	versions := map[string]string{}
	undone, undo, err := a.undoFirst(ctx, st, id)
	if err != nil || undone {
		return err
	}
	err = st.Update(ctx, func(tx *store.Tx) (err error) {
		if r, err = tx.StartCheck(ctx, id); err != nil {
			return err
		}
		prompt, err = a.checkPrompt(ctx, tx, st, r, versions)
		prompt += undo
		return err
	})
	if errors.Is(err, store.ErrRequestChanged) {
		return errChanged
	}
	if err != nil {
		return err
	}
	reply, err := a.Runner.Run(ctx, agent.Request{Dir: a.Dir, Prompt: prompt, Schema: checkSchema})
	if err != nil {
		var failed *agent.Error
		if ctx.Err() == nil && (!errors.As(err, &failed) || failed.Problem != agent.Stopped) {
			a.failCheck(st, r, "the agent didn't reply: "+err.Error())
		}
		return err
	}
	c, err := readCheck(reply)
	if err != nil {
		a.failCheck(st, r, err.Error())
		return &agent.Error{Problem: agent.BadReply, Detail: err.Error()}
	}
	c.Versions, c.Agent = versions, a.Change.Agent
	var saved store.Request
	err = st.Update(ctx, func(tx *store.Tx) (err error) {
		tx.As(a.change(session))
		saved, err = tx.SaveCheck(ctx, r.ID, r.UpdatedAt, c)
		return err
	})
	if errors.Is(err, store.ErrRequestChanged) {
		return errChanged
	}
	if err == nil && saved.Status == store.RequestChecking {
		a.carryOut(st, r.ID)
	}
	return err
}

// undoFirst handles a request of kind undo before any agent: when nothing is in the way anymore, gad undoes it alone
// (undone). Otherwise it says, for the agent, what is in the way and what keeping the later work would undo. For other
// kinds it does nothing.
func (a *Agents) undoFirst(ctx context.Context, st Store, id string) (undone bool, text string, err error) {
	var inWay []store.UndoConflict
	var later store.UndoResult
	err = st.DryRun(ctx, func(tx *store.Tx) error {
		r, err := tx.Request(ctx, id)
		if err != nil || r.Kind != store.RequestUndo {
			return err
		}
		inWay, later, err = tx.UndoPreview(ctx, r.ID)
		if err == nil && len(inWay) == 0 {
			undone = true
		}
		return err
	})
	if err != nil || !undone && len(inWay) == 0 {
		return false, "", err
	}
	if undone {
		by := a.Change
		by.Actor, by.Agent, by.Session = "gad", "", ""
		err = st.Update(ctx, func(tx *store.Tx) error {
			tx.As(by)
			_, err := tx.UndoAlone(ctx, id)
			return err
		})
		return err == nil, "", err
	}
	var b strings.Builder
	b.WriteString("\n# What's in the way\n\nLater work is in the way of these, as gad found it just now:\n")
	for _, c := range inWay {
		fmt.Fprintf(&b, "- %s\n", c)
	}
	b.WriteString("\nWith the later work kept (undo, status later), this would go back:\n")
	for _, r := range later.Rows {
		fmt.Fprintf(&b, "- %s (%s)\n", r.Ref, r.Op)
	}
	for _, k := range later.Kept {
		fmt.Fprintf(&b, "- kept: %s\n", k)
	}
	return false, b.String(), nil
}

// carryOut makes the changes of a request that a check found no issue in. When its plans changed since the check, it's
// checked again; when gad can't make them, it fails, and nothing changes. Not with a run's context: it's quick, and
// shouldn't stop halfway between its two transactions.
func (a *Agents) carryOut(st Store, id string) {
	ctx := context.Background()
	by := a.Change
	by.Actor, by.Agent, by.Session, by.Command = "gad", "", "", store.CommandCarryOut
	err := st.Update(ctx, func(tx *store.Tx) error {
		tx.As(by)
		_, err := tx.CarryOut(ctx, id)
		return err
	})
	switch {
	case errors.Is(err, store.ErrPlansChanged):
		err = st.Update(ctx, func(tx *store.Tx) error { return tx.RequeueRequest(ctx, id) })
	case err != nil:
		why := "gad couldn't make the changes, so it changed nothing: " + err.Error()
		err = st.Update(ctx, func(tx *store.Tx) error {
			r, err := tx.Request(ctx, id)
			if err != nil || r.Status != store.RequestChecking {
				return err
			}
			_, err = tx.SetRequestStatus(ctx, id, store.RequestFailed, why)
			return err
		})
	}
	if err != nil {
		a.Log.Error("Can't carry out a request", "request_id", id, "error", err)
	}
}

// change is how a check's run is recorded.
func (a *Agents) change(session string) store.Change {
	c := a.Change
	c.Session, c.Command = session, "requests check"
	return c
}

// failCheck marks a request failed, with why, unless it changed meanwhile. Not with the run's context, which has ended.
func (a *Agents) failCheck(st Store, r store.Request, why string) {
	err := st.Update(context.Background(), func(tx *store.Tx) error {
		now, err := tx.Request(context.Background(), r.ID)
		if err != nil || now.Status != store.RequestChecking || now.UpdatedAt != r.UpdatedAt {
			return err
		}
		_, err = tx.SetRequestStatus(context.Background(), r.ID, store.RequestFailed, why)
		return err
	})
	if err != nil {
		a.Log.Error("Can't save that a check failed", "request", r.Slug, "error", err)
	}
}

// checkReply is the agent's reply (checkSchema).
type checkReply struct {
	Summary string `json:"summary"`
	Checks  []struct {
		Title    string `json:"title"`
		Verdict  string `json:"verdict"`
		Evidence string `json:"evidence"`
		Question *struct {
			Why            string `json:"why"`
			Options        []struct{ Key, Text string }
			Recommendation string `json:"recommendation"`
		} `json:"question"`
	} `json:"checks"`
	Changes []json.RawMessage `json:"changes"`
}

// readCheck turns a reply into what's saved. An ask is an issue: with its options and the one recommended when the agent
// gave them, and otherwise for the user to answer in words.
func readCheck(reply agent.Reply) (store.Check, error) {
	var r checkReply
	dec := json.NewDecoder(bytes.NewReader(reply.Output))
	if err := dec.Decode(&r); err != nil {
		return store.Check{}, fmt.Errorf("the agent's reply isn't what gad asked for: %w", err)
	}
	c := store.Check{Session: reply.Session, Checked: []store.CheckNote{}}
	if s := strings.TrimSpace(r.Summary); s != "" {
		c.Checked = append(c.Checked, store.CheckNote{Verdict: "fine", Body: "**Summary**\n\n" + s})
	}
	for _, x := range r.Checks {
		title := strings.TrimSpace(x.Title)
		switch x.Verdict {
		case "fine", "fix":
			c.Checked = append(c.Checked, store.CheckNote{Verdict: x.Verdict, Body: "**" + title + "**\n\n" + strings.TrimSpace(x.Evidence)})
		case "ask":
			// A question without its options is still asked, for the user to answer in words, rather than lose the check.
			var b strings.Builder
			fmt.Fprintf(&b, "**%s**\n\n", title)
			q := x.Question
			if q != nil && strings.TrimSpace(q.Why) != "" {
				fmt.Fprintf(&b, "%s\n\n", strings.TrimSpace(q.Why))
			}
			fmt.Fprintf(&b, "Evidence: %s\n", strings.TrimSpace(x.Evidence))
			if q != nil && len(q.Options) > 0 {
				b.WriteString("\n")
				for _, o := range q.Options {
					fmt.Fprintf(&b, "- %s: %s\n", strings.TrimSpace(o.Key), strings.TrimSpace(o.Text))
				}
				key, _, _ := strings.Cut(q.Recommendation, ":")
				key = strings.TrimSpace(key)
				if i := slices.IndexFunc(q.Options, func(o struct{ Key, Text string }) bool { return strings.EqualFold(strings.TrimSpace(o.Key), key) }); i >= 0 {
					fmt.Fprintf(&b, "\nRecommendation: %s.", strings.TrimSpace(q.Options[i].Key))
				}
			}
			c.Issues = append(c.Issues, b.String())
		default:
			return c, fmt.Errorf("the agent's verdict %q on %q isn't fine, fix or ask", x.Verdict, title)
		}
	}
	changes := r.Changes
	if changes == nil {
		changes = []json.RawMessage{}
	}
	proposal, err := json.Marshal(map[string]any{"changes": changes})
	c.Proposal = proposal
	return c, err
}

// checkPrompt is what the agent is told: the request, how to check it, and the plans with what gad knows about them.
// versions gets each plan's version as it's read.
func (a *Agents) checkPrompt(ctx context.Context, tx *store.Tx, st Store, r store.Request, versions map[string]string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "The user asks gad, which keeps this repo's plans, for request %s: %s (kind %s).\n", r.Slug, r.Title, r.Kind)
	if r.Body != nil {
		fmt.Fprintf(&b, "They wrote:\n\n%s\n\n", *r.Body)
	}
	if r.NewTitle != nil {
		fmt.Fprintf(&b, "The new plan's title: %s\n", *r.NewTitle)
	}
	if len(r.Tasks) > 0 {
		var ts []string
		for _, t := range r.Tasks {
			ts = append(ts, t.TaskSlug)
		}
		fmt.Fprintf(&b, "The tasks to move: %s\n", strings.Join(ts, ", "))
	}
	if r.CheckOnly {
		b.WriteString("They asked only for the check: say what would change, and gad changes nothing.\n")
	}
	b.WriteString(checkSteps[r.Kind])
	b.WriteString(checkRules)
	issues, err := tx.Issues(ctx, r.ID)
	if err != nil {
		return "", err
	}
	if len(issues) > 0 {
		b.WriteString("\nAn earlier check asked the user these questions, and they answered. Go by their answers, don't ask them again, " +
			"and check again: the plans may have changed since. Ask only about what's new.\n")
		for _, x := range issues {
			answer := "(no answer)"
			if x.Answer != nil {
				answer = x.Answer.Body
			}
			fmt.Fprintf(&b, "\n%s\n\nThe user's answer: %s\n", x.Body, answer)
		}
	}
	listed, err := st.List(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range r.Plans {
		doc, err := tx.LoadByID(ctx, p.PlanID)
		if errors.Is(err, store.ErrNotFound) {
			fmt.Fprintf(&b, "\n# Plan %s\n\nIt was deleted after the request was made.\n", p.PlanSlug)
			continue
		}
		if err != nil {
			return "", err
		}
		if versions[p.PlanID], err = tx.PlanVersion(ctx, p.PlanID); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n# Plan %s\n\n````markdown\n%s````\n\n## What gad knows about %s\n\n", doc.Plan.Slug, mdplan.Render(doc), doc.Plan.Slug)
		if err := a.known(ctx, tx, &b, doc, listed); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// known writes what gad knows about a plan that its text doesn't say.
func (a *Agents) known(ctx context.Context, tx *store.Tx, b *strings.Builder, doc plan.Document, listed []plan.StoredPlan) error {
	ptrs, err := tx.PointingAt(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	line := func(label string, items []string) {
		if len(items) == 0 {
			items = []string{"none"}
		}
		fmt.Fprintf(b, "- %s: %s\n", label, strings.Join(items, "; "))
	}
	var waits []string
	for _, p := range ptrs {
		waits = append(waits, fmt.Sprintf("%s:%s (%s)", p.PlanSlug, p.Slug, p.What))
	}
	line("Other plans that point at it", waits)
	var copies []string
	for _, p := range listed {
		if p.CopyOf != nil && *p.CopyOf == doc.Plan.Slug {
			copies = append(copies, fmt.Sprintf("%s (%s)", p.Slug, p.Status))
		}
	}
	line("Its copies", copies)
	runs, err := tx.UnfinishedRuns(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	var working []string
	for _, t := range doc.Tasks {
		if u, ok := runs[t.ID]; ok {
			working = append(working, fmt.Sprintf("%s, started %s%s", t.Slug, u.StartedAt, u.Where()))
		}
	}
	line("Agents working on it now", working)
	stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	var reached, noCommit []string
	for _, t := range doc.Tasks {
		w := stamps[t.ID].WorkedIn
		if w != nil && w.Commit == nil && t.Status == plan.StatusCompleted {
			noCommit = append(noCommit, t.Slug)
		}
		if w == nil || w.Commit == nil || len(reached) >= maxReached {
			continue
		}
		branch := ""
		if w.Branch != nil {
			branch = *w.Branch
		}
		var prs func(context.Context, string) ([]gitrepo.PR, error)
		if a.MergedPRs != nil {
			prs = func(ctx context.Context, branch string) ([]gitrepo.PR, error) { return a.MergedPRs(ctx, a.Dir, branch) }
		}
		r := gitrepo.Reached(ctx, a.Dir, *w.Commit, branch, w.At, prs)
		s := fmt.Sprintf("%s (%s, finished %s at commit %.7s", t.Slug, t.Status, w.At, *w.Commit)
		if branch != "" {
			s += " on " + branch
		}
		s += "): " + r.Where
		if r.PR != nil {
			s += fmt.Sprintf(", by PR #%d", r.PR.Number)
		}
		reached = append(reached, s)
	}
	line("Where its tasks were finished, and whether that code reached main", reached)
	line("Finished tasks with no commit, so nothing to look for on main: stored already finished (the work came before gad had "+
		"them, as in an import or a copy), or finished with no code", noCommit)
	line("Where code and docs mention it", mentions(ctx, a.Dir, doc.Plan.Slug))
	return nil
}

// maxReached and maxMentions keep the prompt to a size: each Reached runs git several times.
const (
	maxReached  = 25
	maxMentions = 40
)

// mentions are the lines of the checkout outside plans/ that name a plan, as path:line: text.
func mentions(ctx context.Context, dir, slug string) []string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "grep", "-n", "-I", "-F", "--no-color", "-e", slug, "--", ".", ":!plans").Output() //nolint:gosec // git, with gad's own arguments
	if err != nil {
		return nil // none, or no git: the agent can look
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) > maxMentions {
		lines = append(lines[:maxMentions], fmt.Sprintf("and %d more lines", len(lines)-maxMentions))
	}
	for i, l := range lines {
		if len(l) > 200 {
			lines[i] = l[:200] + "…"
		}
	}
	return lines
}

// The steps to close and to archive a plan, which the plan-complete skill has too (TestStepsMatchTheSkill).
var (
	//go:embed steps/close.md
	closeSteps string
	//go:embed steps/archive.md
	archiveSteps string
)

// checkSteps are what to check for each kind of request.
var checkSteps = map[string]string{
	store.RequestClose: "\n" + closeSteps + `
Propose: the tasks' statuses, the to-dos, the section in the parent plan (or this one), and the plan's status completed.
`,
	store.RequestArchive: "\n" + archiveSteps + `
Propose: the tasks' statuses, the section with the reason, the section in the parent plan (or this one), and the plan's
status archived.
`,
	store.RequestCombine: `
To combine plans into one, check:
- Which tasks are still open in each, and which of them are the same work, contradict each other, or are done already.
- What each plan's other plans wait on, and the open questions in each: a question that isn't about one task stays in its
  plan, which is archived, so ask the user about it first.
Propose: one new_plan (its title is the user's, when they gave one), a move_task to it for each open task (gad carries its
blockers and what waits on it), a task_status for each that's done already or the same as another, and a plan_status
archived for each plan combined. gad links the new plan to them. When nothing needs the user, it goes ahead at once.
`,
	store.RequestUndo: `
To undo changes that later work is in the way of (below, under "What's in the way"), check:
- What each later edit, task or note is, and who made it: keep it, unless the user said otherwise.
- Where the later work goes once the changes are undone: a task that was finished since stays finished, and a task that was
  added since needs a plan to be in. When there's no clear place, ask.
- No agent is working on what goes back now.
Propose: one undo, with status later (keep the later edits) or old (put the old text back over them), and the changes that
give the later work its place. gad makes them all at once, or none of them. Never undo part of it.
`,
	store.RequestSpinOff: `
To spin the tasks the user picked off into a new plan, check:
- What else in the plan waits on the tasks, or they on it: tasks left behind that wait on ones that move, and questions
  that only the moved tasks wait on (move those too, by their number).
- Whether an agent is working on any of them (gad's runs, above).
- Which files both plans would change, so their work doesn't collide.
Propose: one new_plan (its title is the user's, when they gave one) and a move_task to it for each picked task. Move
only those the user picked; to move another, ask. gad links the two plans, carries each task's blockers, and repoints
what waits on it. The plan they came from stays open.
`,
}

const checkRules = `
You can read this checkout and nothing else, and you change nothing: gad makes the changes you propose, after it checks them.
Compare what gad knows, below, with the code and the git history. For each thing you check, give a verdict:
- fine: nothing to do. Say what you saw.
- fix: something to change that you can settle. The change is in your proposal.
- ask: only the user can settle it. Write a full question: why it matters, two options or more, each with a key (A, B…), and
  the key you recommend. Ask only when the answer changes what gad does.
Each verdict has evidence: files and lines, commits, or what the plan says.
`

// checkSchema is the reply's JSON schema. The kinds of change are the ones gad knows how to make.
const checkSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["summary", "checks", "changes"],
  "properties": {
    "summary": {"type": "string", "description": "What you found, in two sentences or fewer."},
    "checks": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["title", "verdict", "evidence"],
        "properties": {
          "title": {"type": "string", "description": "What was checked, in a few words."},
          "verdict": {"enum": ["fine", "fix", "ask"]},
          "evidence": {"type": "string", "description": "Files and lines, commits, or what the plan says."},
          "question": {
            "type": "object",
            "description": "Only for ask: the question for the user.",
            "additionalProperties": false,
            "required": ["why", "options", "recommendation"],
            "properties": {
              "why": {"type": "string"},
              "options": {"type": "array", "minItems": 2, "items": {"type": "object", "additionalProperties": false, "required": ["key", "text"], "properties": {"key": {"type": "string"}, "text": {"type": "string"}}}},
              "recommendation": {"type": "string", "description": "The key of the option you recommend."}
            }
          }
        }
      }
    },
    "changes": {
      "type": "array",
      "description": "The changes for gad to make, in order.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["op"],
        "properties": {
          "op": {"enum": ["undo", "plan_status", "task_status", "note", "todo", "new_plan", "move_task", "link", "blocker"]},
          "plan": {"type": "string", "description": "The plan's slug."},
          "task": {"type": "string", "description": "task_status, move_task, blocker: a task, as <plan>:<number>."},
          "status": {"type": "string", "description": "plan_status: completed or archived. task_status: completed or skipped. undo: later keeps the later edits, old puts the old text back over them."},
          "title": {"type": "string", "description": "note, todo, new_plan: its title."},
          "body": {"type": "string", "description": "note, todo: its text, as markdown. todo: what to do, with the files and lines. new_plan: its objective."},
          "slug": {"type": "string", "description": "new_plan: its slug, such as 2026-12-04-cli-follow-ups; use the same in to_plan. move_task: the task's number in the new plan, such as 1.1; leave it out to take the next number in the phase of its old number."},
          "to_plan": {"type": "string", "description": "move_task, link: the other plan's slug."},
          "kind": {"type": "string", "description": "link: origin or related."},
          "waits_on": {"type": "string", "description": "blocker: the task that task waits on, as <plan>:<number>."},
          "why": {"type": "string", "description": "Why gad should make it."}
        }
      }
    }
  }
}`

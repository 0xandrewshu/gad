package api

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Checks of requests. gad serve starts an agent on each queued request, in the same
// queue as the questions, so at most AgentConfig.Parallel run at a time. gad gives it what it knows about the plans, and the agent
// compares that with the code. Its reply lists what it checked, each fine, fix or ask, and the changes to make, which gad
// checks and makes itself. Nothing changes during a check.

// requestRuns is the runKey plan of a request's check, whose id is the request's.
const requestRuns = "requests"

// checkKind is the kind of a check's run stages. Its live stage keeps other servers on the database from checking the
// same request: once two did, and each one's start made the other's reply unusable.
const checkKind = "check"

// replyKind is the kind of the run stages of an answer to the user's message on a request, whose live stage keeps other
// servers from answering it too.
const replyKind = "reply"

// checkEvery is how often gad serve looks for requests to check. gad requests create, in a terminal, makes them too.
const checkEvery = 3 * time.Second

// WatchRequests checks queued requests as they come, until Close, and stops the check of one that's cancelled. A check
// that a gad which stopped had started is started again: at once when that one ended its stage, or else once no run could
// still be at it (recoverAfter).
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
	if !a.Runner.Installed() || !a.reads() {
		return nil
	}
	var all []store.Request
	var stages map[string]store.RunStage
	var copied store.Copied
	if err := st.View(ctx, func(tx *store.Tx) (err error) {
		if all, err = tx.Requests(ctx); err != nil {
			return err
		}
		if copied, err = tx.Copied(ctx); err != nil {
			return err
		}
		stages, err = tx.LiveRunStages(ctx, store.RunRequest, checkKind)
		return err
	}); err != nil {
		return err
	}
	listed, err := st.List(ctx)
	if err != nil {
		return err
	}
	// Only an update or an archive whose plans the agent can read, each in a checkout on this machine: another gad
	// serve, on another machine, checks the others. When two can, the first to start the check has it (ClaimRun). A request in
	// words goes ahead here too, as the page promises (Config.readable), and the agent says what it can't read: else it would stay queued.
	unread := map[string]bool{} // request ID
	err = st.View(ctx, func(tx *store.Tx) error {
		dirs := map[string]string{} // plan ID
		for _, p := range listed {
			// A plan with no repo has no code to look for.
			if d := a.checkout(ctx, tx, p); d != "" || p.Repo != nil {
				dirs[p.ID] = d
			}
		}
		for _, r := range all {
			if r.Kind != store.RequestUpdate && r.Kind != store.RequestArchive {
				continue
			}
			unread[r.ID] = slices.ContainsFunc(r.Plans, func(p store.RequestPlan) bool { d, ok := dirs[p.PlanID]; return ok && d == "" })
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, r := range all {
		if unread[r.ID] {
			continue
		}
		if err := a.replyDue(ctx, st, r, copied); err != nil {
			return err
		}
		if copied.Has(r.ID, r.UpdatedAt) { // the shared database's server has it
			continue
		}
		key := runKey{requestRuns, r.ID}
		a.mu.Lock()
		old := a.runs[key]
		live := old != nil && old.live()
		if live && r.Status != store.StatusReview {
			a.end(old)
		}
		a.mu.Unlock()
		if s, ok := stages[r.ID]; ok && !live && s.Claimed(time.Now(), recoverAfter) {
			continue // another server's, or this one's that is just ending
		}
		if !live && r.Status == store.StatusReview && r.Step != nil && *r.Step == store.StepApplying { // checked, and a gad stopped before it carried it out
			a.carryOut(st, r.ID)
			continue
		}
		due := r.Status == store.StatusReview && (r.Step == nil || *r.Step != store.StepApplying) // queued, or cut off
		if live || !due {
			continue
		}
		q := asked{plan: requestRuns, id: r.ID, slug: "request", number: r.Slug, what: "check", updatedAt: r.UpdatedAt, request: "check-" + r.Slug + "-" + plan.NewID()[24:]}
		a.start(q, func(ctx context.Context, started string) error { return a.check(ctx, st, r.ID, q.session()) })
	}
	return nil
}

// check runs one check: it moves the request to checking, asks the agent, and saves what it found, or why it failed.
func (a *Agents) check(ctx context.Context, st Store, id, session string) (err error) {
	var r store.Request
	var prompt string
	var dirs, others []string
	versions := map[string]string{}
	undone, undo, err := a.undoFirst(ctx, st, id)
	if err != nil || undone {
		return err
	}
	live := liveStage{run: store.RunStage{Entity: store.RunRequest, RowID: id, Session: session, Kind: checkKind}}
	err = a.update(ctx, st.Update, func(tx *store.Tx) (err error) {
		tx.As(a.change(session))
		if err = tx.ClaimRun(ctx, live.at(store.StageQueued, agent.Model{}), recoverAfter); err != nil {
			return err
		}
		r, err = tx.StartCheck(ctx, id)
		return err
	})
	var claimed *store.ClaimedError
	if errors.As(err, &claimed) {
		a.Log.Info("Check left to another server", "request", id, "session", session, "has_it", claimed.Session, "since", claimed.StartedAt)
		return errChanged
	}
	if errors.Is(err, store.ErrRequestChanged) {
		return errChanged
	}
	if err != nil {
		return err
	}
	ended := false
	defer func() {
		if !ended {
			a.endCheck(st, r, live, err)
		}
	}()
	// Not in the transaction above: this asks git and GitHub about every finished task, which can take over a minute, and
	// nothing else could write to the database meanwhile. What changes the request from here on makes SaveCheck refuse it.
	docs := map[string]plan.Document{} // the request's plans, by slug
	err = st.View(ctx, func(tx *store.Tx) (err error) {
		prompt, err = a.checkPrompt(ctx, tx, st, r, versions, &dirs)
		if err != nil {
			return err
		}
		if docs, err = requestPlans(ctx, tx, r); err != nil {
			return err
		}
		prompt += undo
		var more string
		dirs, others, more, err = a.dirsFor(ctx, tx, st, dirs)
		prompt += more
		return err
	})
	if err != nil {
		return err
	}
	if len(dirs) == 0 {
		a.failCheck(st, r, errNoCheckout)
		return &agent.Error{Problem: agent.Failed, Detail: errNoCheckout}
	}
	read, whole, more := a.opened(r.Folders)
	// next begins a stage, unless the request changed, or another server has taken it. The claim is as old as its stage, and
	// each agent may take all of its timeout from here on.
	next := func(ctx context.Context, _ *draft, stage string, m agent.Model) error {
		err := a.update(ctx, st.Update, func(tx *store.Tx) error {
			now, err := tx.Request(ctx, id)
			if err != nil {
				return err
			}
			if now.Status != store.StatusReview || now.UpdatedAt != r.UpdatedAt {
				return errChanged
			}
			tx.As(a.change(session))
			return live.next(ctx, tx, stage, m)
		})
		if errors.Is(err, store.ErrStageLost) {
			return errChanged
		}
		if err == nil {
			live.began()
		}
		return err
	}
	if err := next(ctx, nil, store.StageDrafting, a.Author); err != nil {
		return err
	}
	author := agent.Request{Dir: dirs[0], AddDirs: dirs[1:], ReadDirs: append(others, read...), Folders: whole, Schema: checkSchema, Session: session, Model: a.Author}
	write := func(ctx context.Context, after string) (d draft, err error) {
		r := author
		r.Prompt = prompt + after + more
		d.Reply, err = a.runAgent(ctx, st, r)
		return d, err
	}
	d, err := write(ctx, "")
	if err != nil {
		var failed *agent.Error
		if ctx.Err() == nil && (!errors.As(err, &failed) || failed.Problem != agent.Stopped) {
			a.failCheck(st, r, "the agent didn't reply: "+err.Error())
		}
		return err
	}
	c, names, err := readCheck(d.Reply)
	if err != nil {
		a.failCheck(st, r, err.Error())
		return &agent.Error{Problem: agent.BadReply, Detail: err.Error()}
	}
	if linked, err := a.link(ctx, st, r, session, names); linked || err != nil {
		return err
	}
	rewrote := false
	d, err = a.reviewed(ctx, d, pipeline{
		attrs: []any{"request", r.Slug, "session", session}, st: st, author: author, next: next, ended: live.ended, rewrote: &rewrote, rewrite: write,
		written: func(d draft) (written, error) { return writtenInCheck(d, docs) },
		material: func(ctx context.Context) (s string, err error) {
			err = st.View(ctx, func(tx *store.Tx) error { s, err = requestMaterial(ctx, tx, id); return err })
			return s, err
		},
	})
	if err != nil {
		return err
	}
	if c, _, err = readCheck(d.Reply); err != nil { // it was read before it was kept
		return err
	}
	if note := d.read.left.note(anything); note != "" {
		c.Checked = append(c.Checked, store.CheckNote{Verdict: "fix", Body: "**What gad's review of this check left**\n\n" + note})
	}
	c.Versions, c.Agent, c.Model = versions, a.Change.Agent, shortModel(a.Author.Name)
	var saved store.Request
	err = a.update(ctx, st.Update, func(tx *store.Tx) (err error) {
		tx.As(a.change(session))
		saved, err = tx.SaveCheck(ctx, r.ID, r.UpdatedAt, c)
		return err
	})
	if errors.Is(err, store.ErrRequestChanged) {
		return errChanged
	}
	if err == nil && saved.Status == store.StatusReview {
		// First, since carryOut can queue the request for another check. Only one server can carry it out (Tx.CarryOut).
		a.endCheck(st, r, live, nil)
		ended = true
		a.carryOut(st, r.ID)
	}
	return err
}

// endCheck ends a check's last stage, which gives up its claim on the request. When its reply wasn't used, it logs what the
// request is now and which run had it last. Not with the run's context, which may have ended.
func (a *Agents) endCheck(st Store, r store.Request, live liveStage, runErr error) {
	ctx := context.Background()
	outcome, _ := stageOutcome(runErr)
	s := live.run
	var now store.Request
	var last *store.RunStage
	saveErr := a.update(ctx, st.Update, func(tx *store.Tx) (err error) {
		if outcome == store.StageChanged {
			if now, err = tx.Request(ctx, r.ID); err != nil {
				return err
			}
			if last, err = tx.LastRunStage(ctx, s.Entity, s.RowID, s.Kind); err != nil {
				return err
			}
		}
		tx.As(a.change(s.Session))
		return live.end(ctx, tx, runErr)
	})
	if saveErr != nil {
		a.Log.Error("Can't save how a check ended", "request", r.Slug, "session", s.Session, "error", saveErr)
		return
	}
	if outcome == store.StageChanged {
		attrs := []any{"request", r.Slug, "session", s.Session, "status", now.Status, "updated_at", now.UpdatedAt, "was_updated_at", r.UpdatedAt}
		if now.Step != nil {
			attrs = append(attrs, "step", *now.Step)
		}
		if last != nil {
			attrs = append(attrs, "last_session", last.Session)
		}
		a.Log.Warn("Check not used: the request changed meanwhile", attrs...)
	}
}

// link adds the plans the agent says the request's words are about (store.LinkRequestPlans), and reports whether the
// check is done with: the request is queued again, or failed because a plan can't be linked.
func (a *Agents) link(ctx context.Context, st Store, r store.Request, session string, names []string) (bool, error) {
	if len(names) == 0 {
		return false, nil
	}
	// An update waits for a server that has its plans' code (checkQueued): linking one whose code isn't here would leave
	// it queued for good, so it fails instead, and says why.
	var unread string
	if r.Kind == store.RequestUpdate {
		listed, err := st.List(ctx)
		if err != nil {
			return false, err
		}
		err = st.View(ctx, func(tx *store.Tx) error {
			// A request gets links once: names in a later check are ignored, whether or not their code is here.
			if linked, err := tx.Linked(ctx, r.ID); err != nil || linked {
				return err
			}
			for _, p := range listed {
				known := slices.ContainsFunc(slices.Concat(r.Plans, r.Removed), func(rp store.RequestPlan) bool { return rp.PlanID == p.ID })
				if !known && slices.Contains(names, p.Slug) && p.Repo != nil && a.checkout(ctx, tx, p) == "" {
					unread = p.Slug
				}
			}
			return nil
		})
		if err != nil {
			return false, err
		}
	}
	var n int
	var why error
	if unread != "" {
		why = fmt.Errorf("it's about plan %s, whose repo has no checkout on this machine: make the request where it has one", unread)
	} else {
		why = a.update(ctx, st.Update, func(tx *store.Tx) (err error) {
			tx.As(a.change(session))
			n, err = tx.LinkRequestPlans(ctx, r.ID, r.UpdatedAt, names)
			return err
		})
	}
	switch {
	case errors.Is(why, store.ErrRequestChanged):
		return true, errChanged
	case why != nil:
		a.failCheck(st, r, why.Error())
		return true, &agent.Error{Problem: agent.Failed, Detail: why.Error()}
	}
	return n > 0, nil
}

// errNoCheckout is why a request's agent can't start on the background server, which has no checkout of its own.
const errNoCheckout = "no checkout of any plan's repo is on this machine"

// reads reports whether this server has code for a request's agent to read: its own checkout, or, for the background
// server, those of the plans' repos.
func (a *Agents) reads() bool { return a.Dir != "" || a.Anywhere && a.Checkout != nil }

// dirsFor are the checkouts a request's agent reads, given those of its plans: dirs, whose instructions it gets, with
// this server's first, also for a request about no plan. The background server has none of its own, so when the plans
// give none either, it runs in the first checkout any plan has, reads the others (others), and is told so (prompt).
// No dirs means there's no checkout at all.
func (a *Agents) dirsFor(ctx context.Context, tx *store.Tx, st Store, planDirs []string) (dirs, others []string, prompt string, err error) {
	if a.Dir != "" {
		rest := slices.DeleteFunc(slices.Clone(planDirs), func(d string) bool { return d == a.Dir })
		return append([]string{a.Dir}, rest...), nil, "", nil
	}
	if len(planDirs) > 0 {
		return planDirs, nil, "", nil
	}
	listed, err := st.List(ctx)
	if err != nil {
		return nil, nil, "", err
	}
	var all []string
	for _, p := range listed {
		if d := a.checkout(ctx, tx, p); d != "" && !slices.Contains(all, d) {
			all = append(all, d)
		}
	}
	if len(all) == 0 {
		return nil, nil, "", nil
	}
	prompt = "\n# The code\n\nNo plan of this request has a checkout, so these are the checkouts on this machine, of any plan's " +
		"repo. Read the ones the request is about: " + strings.Join(all, ", ") + "\n"
	return all[:1], all[1:], prompt, nil
}

// undoFirst handles a request of kind undo before any agent: when nothing is in the way anymore, gad undoes it alone
// (undone). Otherwise it says, for the agent, what is in the way and what keeping the later work would undo. For other
// kinds it does nothing.
func (a *Agents) undoFirst(ctx context.Context, st Store, id string) (undone bool, text string, err error) {
	var inWay []store.UndoConflict
	var later store.UndoResult
	err = a.update(ctx, st.DryRun, func(tx *store.Tx) error {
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
		err = a.update(ctx, st.Update, func(tx *store.Tx) error {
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
	err := a.update(ctx, st.Update, func(tx *store.Tx) error {
		tx.As(by)
		_, err := tx.CarryOut(ctx, id)
		return err
	})
	switch {
	case errors.Is(err, store.ErrPlansChanged):
		err = a.update(ctx, st.Update, func(tx *store.Tx) error { return tx.RequeueRequest(ctx, id) })
		if errors.Is(err, store.ErrRequestChanged) { // cancelled meanwhile: it stays so
			err = nil
		}
	case err != nil:
		why := "gad couldn't make the changes, so it changed nothing: " + err.Error()
		err = a.update(ctx, st.Update, func(tx *store.Tx) error {
			r, err := tx.Request(ctx, id)
			if err != nil || r.Status != store.StatusReview || r.Step == nil || *r.Step != store.StepApplying { // answered meanwhile: it's checked again
				return err
			}
			_, err = tx.FailRequest(ctx, id, why)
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
	err := a.update(context.Background(), st.Update, func(tx *store.Tx) error {
		now, err := tx.Request(context.Background(), r.ID)
		if err != nil || now.Status != store.StatusReview || now.UpdatedAt != r.UpdatedAt {
			return err
		}
		_, err = tx.FailRequest(context.Background(), r.ID, why)
		return err
	})
	if err != nil {
		a.Log.Error("Can't save that a check failed", "request", r.Slug, "error", err)
	}
}

// checkReply is the agent's reply (checkSchema).
type checkReply struct {
	Title   string `json:"title"`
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
	Plans   []string          `json:"plans"`
	Notes   []struct {
		Title string `json:"title"`
		Text  string `json:"text"`
	} `json:"notes"`
	Links []struct {
		Title string `json:"title"`
		URL   string `json:"url"`
	} `json:"links"`
}

// readCheck turns a reply into what's saved. An ask is an issue: with its options and the one recommended when the agent
// gave them, and otherwise for the user to answer in words.
func readCheck(reply agent.Reply) (c store.Check, plans []string, err error) {
	var r checkReply
	dec := json.NewDecoder(bytes.NewReader(reply.Output))
	if err := dec.Decode(&r); err != nil {
		return store.Check{}, nil, fmt.Errorf("the agent's reply isn't what gad asked for: %w", err)
	}
	c = store.Check{Title: r.Title, Session: reply.Session, Checked: []store.CheckNote{}}
	// One that gad can't keep is left out, rather than lose the check.
	for _, n := range r.Notes {
		text := n.Text
		if strings.TrimSpace(n.Title) != "" && strings.TrimSpace(text) != "" && len(text) <= store.MaxArtifactText {
			c.Artifacts = append(c.Artifacts, store.NewRequestArtifact{Kind: plan.ArtifactNote, Title: n.Title, Text: &text})
		}
	}
	for _, l := range r.Links {
		u := strings.TrimSpace(l.URL)
		if strings.TrimSpace(l.Title) != "" && (strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://")) {
			c.Artifacts = append(c.Artifacts, store.NewRequestArtifact{Kind: plan.ArtifactLink, Title: l.Title, Target: u})
		}
	}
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
			return c, nil, fmt.Errorf("the agent's verdict %q on %q isn't fine, fix or ask", x.Verdict, title)
		}
	}
	changes := r.Changes
	if changes == nil {
		changes = []json.RawMessage{}
	}
	proposal, err := json.Marshal(map[string]any{"changes": changes})
	c.Proposal = proposal
	return c, r.Plans, err
}

// checkPrompt is what the agent is told: the request, how to check it, and the plans with what gad knows about them.
// versions gets each plan's version as it's read.
// dirs gets the checkouts of the plans' repos that the agent reads besides this server's.
func (a *Agents) checkPrompt(ctx context.Context, tx *store.Tx, st Store, r store.Request, versions map[string]string, dirs *[]string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "The user asks gad, which keeps this repo's plans, for request %s: %s (kind %s).\n", r.Slug, r.Title, r.Kind)
	if r.Action != nil { // in full: the title keeps only its first line
		fmt.Fprintf(&b, "What they asked for:\n\n%s\n\n", *r.Action)
	}
	if r.Body != nil {
		fmt.Fprintf(&b, "They wrote:\n\n%s\n\n", *r.Body)
	}
	if r.Kind == store.RequestSpinOff { // by their numbers now: the body's are from when it was asked
		tasks, err := tx.SpinOffTasks(ctx, r)
		if err != nil {
			return "", err
		}
		var now []string
		for _, t := range tasks {
			switch {
			case t.Slug == "":
				now = append(now, t.AskedSlug+" (no longer in the plan: say so, and move nothing for it)")
			case t.Slug != t.AskedSlug:
				now = append(now, t.Slug+" (asked as "+t.AskedSlug+", renumbered since)")
			default:
				now = append(now, t.Slug)
			}
		}
		if len(now) > 0 {
			fmt.Fprintf(&b, "The tasks they picked, by their numbers now: %s\n\n", strings.Join(now, ", "))
		}
	}
	if r.NewTitle != nil {
		fmt.Fprintf(&b, "The new plan's title: %s\n", *r.NewTitle)
	}
	if r.CheckOnly {
		b.WriteString("They asked for drafts: propose the changes as usual, and gad keeps them for the user to apply or discard.\n")
	}
	b.WriteString(checkSteps[r.Kind])
	b.WriteString(checkRules)
	blockers, err := tx.RequestBlockers(ctx, r.ID)
	if err != nil {
		return "", err
	}
	if len(blockers) > 0 {
		b.WriteString("\nAn earlier check asked the user these questions, and they answered, or sent them back to be clarified or " +
			"changed. Go by their answers, don't ask them again, and check again: the plans may have changed since. Ask only about " +
			"what's new, and ask again, clearer, what was sent back. An answer that asks you something, or doesn't decide the " +
			"question, isn't one: answer theirs and ask again.\n")
		for _, x := range blockers {
			fmt.Fprintf(&b, "\n%s: **%s**\n", x.Slug, x.Title)
			if x.Body != nil {
				fmt.Fprintf(&b, "\n%s\n", *x.Body)
			}
			if x.Status != store.StatusOpen && x.Outcome != nil {
				fmt.Fprintf(&b, "\nThe user's answer: %s\n", *x.Outcome)
			}
			for _, c := range x.Thread {
				switch c.Kind {
				case plan.CommentSendBack:
					if note, ok := strings.CutPrefix(c.Body, plan.MarkOther); ok {
						fmt.Fprintf(&b, "\nThe user didn't decide this, and asked for something else instead: do it through your "+
							"changes, and don't ask it again unless you can't. A plan question it names by number, such as "+
							"<plan>:B3, may be dropped or replaced, or a task it holds up freed (drop_question, replace_question, "+
							"free_task). Their note: %s\n", strings.TrimSpace(note))
						continue
					}
					fmt.Fprintf(&b, "\nThe user sent it back: %s\n", c.Body)
				case plan.CommentPlain:
					fmt.Fprintf(&b, "\nComment (%s): %s\n", c.Actor, c.Body)
				}
			}
		}
	}
	// What the user said since, on the request itself: a check after a draft goes by it too.
	said, err := tx.RequestComments(ctx, r.ID)
	if err != nil {
		return "", err
	}
	said = slices.DeleteFunc(said, func(c plan.Comment) bool { return c.Kind != plan.CommentPlain })
	if len(said) > 0 {
		b.WriteString("\nThe user and gad's agent talked about the request since it was made. Go by what the user asked for there:\n")
		for _, c := range said {
			who := "The user"
			if c.Actor == "agent" {
				who = "The agent"
			}
			fmt.Fprintf(&b, "\n%s, %s: %s\n", who, c.CreatedAt, c.Body)
		}
	}
	listed, err := st.List(ctx)
	if err != nil {
		return "", err
	}
	if checkSteps[r.Kind] == wordsSteps || r.Kind == store.RequestReview {
		openPlans(&b, listed)
	}
	if store.InWords(r.Kind) {
		linked, err := tx.Linked(ctx, r.ID)
		if err != nil {
			return "", err
		}
		if linked {
			b.WriteString("\ngad has linked the plans their words are about, and they're below. Name no more in plans.\n")
		} else {
			b.WriteString(linkSteps)
		}
	}
	for _, p := range r.Removed {
		fmt.Fprintf(&b, "\nThe user took the plan %s off this request: don't change it, or name it in plans.\n", p.PlanSlug)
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
		dir, repo := "", ""
		if i := slices.IndexFunc(listed, func(s plan.StoredPlan) bool { return s.ID == p.PlanID }); i >= 0 {
			dir = a.checkout(ctx, tx, listed[i])
			if listed[i].Repo != nil {
				repo = *listed[i].Repo
			}
		}
		if dir != "" && !slices.Contains(*dirs, dir) {
			*dirs = append(*dirs, dir)
		}
		fmt.Fprintf(&b, "\n# Plan %s\n\n````markdown\n%s````\n\n## What gad knows about %s\n\n", doc.Plan.Slug, mdplan.Render(doc), doc.Plan.Slug)
		if dir != "" {
			fmt.Fprintf(&b, "- Its code: the checkout in %s%s\n", dir, onBranch(dir))
		} else if repo != "" {
			fmt.Fprintf(&b, "- Its code: in %s, which has no checkout on this machine. Say so in your answer, and what you couldn't check.\n", repo)
		}
		if err := a.known(ctx, tx, &b, doc, listed, dir); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// openPlans lists the plans that are still open, for a request in words that may be about any of them.
func openPlans(b *strings.Builder, listed []plan.StoredPlan) {
	b.WriteString("\n# The open plans gad keeps\n\nThe ones attached to the request are in full below.\n\n")
	n := 0
	for _, p := range listed {
		if p.Status.Closed() {
			continue
		}
		if n++; n > maxOpenPlans {
			b.WriteString("- and more\n")
			break
		}
		repo := ""
		if p.Repo != nil {
			repo = " in " + *p.Repo
		}
		fmt.Fprintf(b, "- %s: %s (%s)%s\n", p.Slug, p.Title, p.Status, repo)
	}
	if n == 0 {
		b.WriteString("- none\n")
	}
}

// linkSteps ask for the plans a request in words is about that the user didn't attach.
const linkSteps = `
When their words are about a plan that isn't in full below, name its slug in plans, and propose no changes yet: gad links
it to the request and asks you again, with it in full. Name only plans they mean, by name or by what they describe, not
ones that are merely related.
`

// maxOpenPlans keeps the list of open plans to a size.
const maxOpenPlans = 100

// known writes what gad knows about a plan that its text doesn't say.
func (a *Agents) known(ctx context.Context, tx *store.Tx, b *strings.Builder, doc plan.Document, listed []plan.StoredPlan, dir string) error {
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
	var prs func(context.Context, string) ([]gitrepo.PR, error)
	if a.MergedPRs != nil {
		prs = oncePerBranch(func(ctx context.Context, branch string) ([]gitrepo.PR, error) { return a.MergedPRs(ctx, dir, branch) })
	}
	for _, t := range doc.Tasks {
		w := stamps[t.ID].WorkedIn
		if w != nil && w.Commit == nil && t.Status == plan.StatusCompleted {
			noCommit = append(noCommit, t.Slug)
		}
		if w == nil || w.Commit == nil || len(reached) >= maxReached || dir == "" {
			continue
		}
		branch := ""
		if w.Branch != nil {
			branch = *w.Branch
		}
		r := gitrepo.Reached(ctx, dir, *w.Commit, branch, w.At, prs)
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
	if dir == "" {
		line("Its code", []string{"no checkout of its repo is on this machine, so it can't be read"})
		return nil
	}
	line("Where code and docs mention it", mentions(ctx, dir, doc.Plan.Slug))
	return nil
}

// onBranch says which branch a checkout is on, as " (branch x)", or "" when it isn't on one.
func onBranch(dir string) string {
	if b := gitrepo.Find(dir).Branch; b != "" {
		return " (branch " + b + ")"
	}
	return ""
}

// oncePerBranch asks prs about each branch once, also when it failed: a plan's tasks are mostly of one or two branches, and
// each question to GitHub takes about a second.
func oncePerBranch(prs func(context.Context, string) ([]gitrepo.PR, error)) func(context.Context, string) ([]gitrepo.PR, error) {
	type answer struct {
		prs []gitrepo.PR
		err error
	}
	asked := map[string]answer{}
	return func(ctx context.Context, branch string) ([]gitrepo.PR, error) {
		got, ok := asked[branch]
		if !ok {
			got.prs, got.err = prs(ctx, branch)
			asked[branch] = got
		}
		return got.prs, got.err
	}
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
	store.RequestClose: `
Closing a plan ends it, finished or not. Decide which from the tasks: when every task is done or skipped, the plan is
finished, so check:
` + "\n" + closeSteps + `
and propose the tasks' statuses, the to-dos, the section in the parent plan (or this one), and the plan's status completed.

When tasks are still open, the plan stopped unfinished, so check:
` + "\n" + archiveSteps + `
and propose the tasks' statuses, the section with the reason, the section in the parent plan (or this one), and the plan's
status archived. Its open tasks stay open.

Say in the summary which of the two you chose and why. Don't ask the user which to choose; ask only when the tasks don't
show whether the work was finished.
`,
	store.RequestArchive: "\n" + archiveSteps + `
Propose: the tasks' statuses, the section with the reason, the section in the parent plan (or this one), and the plan's
status archived. If its work is all done, you may ask the user whether to close it as completed instead.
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
	store.RequestUpdate:  wordsSteps,
	store.RequestNewPlan: wordsSteps,
	store.RequestGeneral: wordsSteps,
	store.RequestReview: `
To review the plan, check:
- Inconsistencies in it: task statuses, descriptions, notes, links and questions that contradict each other, or that no
  longer match the code and git history.
- Other plans (the open ones are below) that overlap with it, contradict it or depend on it, and are now out of date.
Propose a fix for each thing in this plan you can settle from what you read (edit, task_status, task, todo, note,
link): gad makes changes only to the plan the review is about, so a change to another plan would stop them all. For
another plan that's out of date or contradicts this one, say what's wrong in your note, and ask the user whether to
file a request for it. Ask the user about each thing only they can settle. Write a note titled "Review" that says what you checked
and what you found, also when nothing is wrong. gad records the review on the plan, with your model, once a check of it
asks the user nothing, and again after it makes the changes you propose.
`,
	store.RequestReopen: `
To reopen a closed plan, check:
- Why it was closed: its notes (a note artifact or a section on closing or archiving it), and the one about it in its parent plan.
- What changed since in the code and in other plans: tasks done elsewhere, files that moved, plans that took its work.
- Which of its skipped tasks the user may want back: ask, unless their words say.
Propose: plan_status active, a task_status for each task to take up again, and a note "Reopened" that says why and what
changed since it was closed.
`,
}

// wordsSteps are what a request in words does, whatever its kind: the user said what they want, and gad's kind only
// guesses at it.
const wordsSteps = `
Work out what they ask, from their words and the plans, and do it:
- To explain something: answer in a note (notes, below), with the files, lines and commits it rests on. Change nothing.
- To change plans: propose the changes (task_status, task_priority, task, edit, todo, note, link, blocker, move_task,
  plan_status). A task's priority is in task (a new one) or task_priority (one there is), not an edit.
  To reword what a plan or task already says, use edit, not a new task or note that corrects it. A plan's question or
  action is dropped (drop_question), replaced (replace_question) or stops holding up a task (free_task) only when nobody
  has written on it, or the user's own note on it, or an "Other:" note of theirs that names it, asks for that.
- To make a plan: one new_plan (its title is the user's, when they gave one), then a task for each of its tasks, with
  plan set to the new plan's slug. Give it phases by the tasks' numbers (1.1, 1.2, 2.1).
- To close or archive a plan: plan_status completed or archived, with the steps below.
- To set a plan aside without closing it: plan_status paused, which takes it off the Blockers page and the lists of work;
  plan_status active resumes it. A paused plan is still open.
When you propose changes, write a note titled "What changes, plan by plan": for each plan, a heading with its slug and a
` + "```diff" + ` block of its markdown lines that change, - for a line that goes and + for one that comes. The user reads it
before gad makes them. When something is unclear, ask (a question for the user) rather than guess. Link (links, below) the
web pages you read that matter.
`

const checkRules = `
Don't make the changes yourself: gad makes the ones you propose, after it checks them.
Compare what gad knows, below, with the code and the git history. For each thing you check, give a verdict:
- fine: nothing to do. Say what you saw.
- fix: something to change that you can settle. The change is in your proposal.
- ask: only the user can settle it. Write a full question: why it matters, two options or more, each with a key (A, B…), and
  the key you recommend. Ask only when the answer changes what gad does.
Each verdict has evidence: files and lines, commits, or what the plan says.
Before you finish, read again what they asked first. A request with nothing left to ask is closed, so what you propose
or write has to meet all of that, not only their latest answer or message. Ask about what it doesn't. What they asked
stays as written: when it's wrong or no longer applies, ask them whether to cancel this request and make a new one,
rather than do something else in its place.
Whatever the request's kind, you may propose any change gad knows, to the plans it's about, their parent plans and the
plans it makes. The kind is what the user asked first: when what you find calls for something else, such as archiving a
plan they asked to close whose work was never done, ask them, and propose what they choose. A request to close a plan is
the exception: it ends the plan as completed or archived, as its own steps say, without asking.
`

// changeProps are the properties of one change, in a check's reply and in every other agent's (replyChanges). The kinds
// of change are the ones gad knows how to make.
const changeProps = `
          "op": {"enum": ["undo", "plan_status", "task_status", "task_priority", "note", "todo", "task", "edit", "new_plan", "move_task", "link", "blocker", "drop_question", "replace_question", "free_task"]},
          "plan": {"type": "string", "description": "The plan's slug."},
          "task": {"type": "string", "description": "task_status, task_priority, move_task, blocker, free_task: a task, as <plan>:<number>. edit: the task whose text changes; leave it out to change the plan's own text."},
          "question": {"type": "string", "description": "drop_question, replace_question, free_task: a plan's open question or action, as <plan>:<number> (my-plan:B3)."},
          "status": {"type": "string", "description": "plan_status: completed, archived, paused to set an open plan aside, or active to resume a paused plan or reopen a closed one. task_status: completed, skipped, or todo to take it up again (blocked while a blocker is open). undo: later keeps the later edits, old puts the old text back over them."},
          "priority": {"type": "string", "description": "task, todo: its priority, highest, high, medium, low or lowest; leave it out for medium. task_priority: the task's new priority."},
          "title": {"type": "string", "description": "note, todo, task, new_plan, replace_question (the new question): its title."},
          "body": {"type": "string", "description": "note, todo: its text, as markdown. todo: what to do, with the files and lines. task: its design, as markdown. new_plan: its objective. replace_question: the new question's body, with its options."},
          "slug": {"type": "string", "description": "new_plan: its slug, such as 2026-12-04-cli-follow-ups; use the same in plan and to_plan. move_task, task: the task's number, such as 1.1; leave it out to take the next number in the phase (move_task: of its old number; task: the plan's last)."},
          "to_plan": {"type": "string", "description": "move_task, link: the other plan's slug."},
          "kind": {"type": "string", "description": "link: origin or related. replace_question: user_question or user_action; leave it out to keep the old one's."},
          "waits_on": {"type": "string", "description": "blocker: the task that task waits on, as <plan>:<number>."},
          "old": {"type": "string", "description": "edit: the text there is, copied exactly, with enough around it to be there only once. It's within one field: a title, an objective, a section's body, or a task's brief comments, design, relevant files, unknowns or verification, without the markdown's label (**Design**:), heading or table marks. A status, a blocker or a link isn't text to edit."},
          "new": {"type": "string", "description": "edit: the text to put in old's place; empty takes old out."},
          "why": {"type": "string", "description": "Why gad should make it. drop_question: required, why nobody needs it anymore. replace_question: required."}`

// checkSchema is the reply's JSON schema.
const checkSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["summary", "checks", "changes"],
  "properties": {
    "title": {"type": "string", "description": "What the request asks, in a few words, as its title: \"Explain why 2.1 waits on 1.3\"."},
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
` + changeProps + `
        }
      }
    },
    "plans": {
      "type": "array",
      "description": "The slugs of plans the user's words are about that aren't attached to the request. gad links them and asks you again.",
      "items": {"type": "string"}
    },
    "notes": {
      "type": "array",
      "description": "Notes for the user, kept on the request as Note 1, Note 2: an explanation they asked for, or What changes, plan by plan.",
      "items": {"type": "object", "additionalProperties": false, "required": ["title", "text"], "properties": {"title": {"type": "string"}, "text": {"type": "string", "description": "As markdown."}}}
    },
    "links": {
      "type": "array",
      "description": "Web pages you read or point the user to, kept on the request as Link 1, Link 2.",
      "items": {"type": "object", "additionalProperties": false, "required": ["title", "url"], "properties": {"title": {"type": "string"}, "url": {"type": "string"}}}
    }
  }
}`

// shortModel is a model's name as gad records an AI review's (opus_5.5): claude-opus-5-5 is opus_5.5. Claude Code's
// default, which has no name here, is "default".
func shortModel(name string) string {
	name = strings.ToLower(strings.TrimPrefix(name, "claude-"))
	if m := modelParts.FindStringSubmatch(name); m != nil {
		return m[1] + "_" + m[2] + "." + m[3]
	}
	name = strings.Trim(badModelChars.ReplaceAllString(name, "_"), "_.-")
	if name == "" {
		return "default"
	}
	return name[:min(len(name), 64)]
}

var (
	modelParts    = regexp.MustCompile(`^([a-z]+)-(\d+)-(\d+)$`)
	badModelChars = regexp.MustCompile(`[^a-z0-9._-]+`)
)

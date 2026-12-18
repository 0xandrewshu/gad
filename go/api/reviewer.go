package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gad/internal/agent"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The reviewer: a second agent reads what the first one, the author, wrote for
// the user, before gad saves it. It looks at new questions, questions that replace another, and changes to plans; a reply
// with none of these is saved at once. Code looks first (mdplan.CheckQuestion). What either finds goes back to the author
// once, with its draft. What's still wrong after that is saved all the same, with a note that says so: a finished run is
// never lost over its wording. Not to be confused with a review (review.go), which is of the user's answer.

// sendBackAt is how likely, from 0 to 100, the reviewer has to find that the user sends a text back before gad has it
// rewritten. It's the one number that decides: lower, and more texts are sent back, including some that would have been
// accepted; higher, and fewer, including some that were unclear. It leans to flagging freely.
const sendBackAt = 40

// draft is what an author returned, and what it went by.
type draft struct {
	agent.Reply
	read seen
}

// written is what there is to look at in a draft.
type written struct {
	reply     string        // what the user reads with the changes
	gadDoes   string        // what gad does by itself when it saves the draft, so that its absence isn't found wrong
	questions []newQuestion // asked in the draft, or in place of another
	changes   []json.RawMessage
	wrong     []finding // what code found
	// corrections are the changes that say they follow from an answer (store.Corrects), by their place in changes, and
	// answers the questions they name, with the options and the answer, by <plan>:<number>.
	corrections map[int]store.Proposed
	answers     map[string]string
	refused     string // why the save would refuse it, though it can be read; "" when it wouldn't
}

// newQuestion is a question or action the user would be asked.
type newQuestion struct {
	on          string // what findings call it: see finding
	title, body string
	action      bool
	replaces    string // the question it replaces, as <plan>:<number>; "" for none
}

// toRead reports whether there's anything for the reviewer.
func (w written) toRead() bool { return len(w.questions) > 0 || len(w.changes) > 0 }

// finding is something wrong in a draft. On is "question 1" for the first new question, "replacement 1" for the first
// change's when it replaces one, or onChanges.
type finding struct {
	On    string `json:"on"`
	Words string `json:"words,omitempty"` // quoted from the draft; "" when it's about all of it
	Why   string `json:"why"`
	Fix   string `json:"fix,omitempty"` // for the author only; "" for what code found
}

// onChanges is what a finding about the changes as a whole, or the reply with them, is on.
const onChanges = "changes"

func onQuestion(i int) string    { return fmt.Sprintf("question %d", i+1) }
func onReplacement(i int) string { return fmt.Sprintf("replacement %d", i+1) }

// leftover is what the user is told about a draft that's saved though something is still wrong with it, or though no
// one read it.
type leftover struct {
	found []finding
	why   string // why the reviewer, or the rewrite, didn't happen: a sentence; "" when they did
	// confirmed are the corrections that the reviewer found to follow from an answer, by their changeKey.
	confirmed []string
}

// changeKey names a change by all it says.
func changeKey(p store.Proposed) string {
	b, err := json.Marshal(p)
	if err != nil { // it was read from JSON
		return ""
	}
	return string(b)
}

// note is the leftover about what on accepts, as markdown for the user; "" for nothing. Its list has stars: an entry
// counts the lines that start with a dash as changes (mdplan.EntryOf).
func (l leftover) note(on func(string) bool) string {
	var b strings.Builder
	var found []finding
	for _, f := range l.found {
		if on(f.On) {
			found = append(found, f)
		}
	}
	if len(found) > 0 {
		b.WriteString("**Still not right.** Before this came to you it was reviewed, and this is left:\n\n")
		for _, f := range found {
			b.WriteString("* ")
			if words := entryLine(f.Words); words != "" {
				fmt.Fprintf(&b, "“%s”: ", words)
			}
			fmt.Fprintf(&b, "%s\n", entryLine(f.Why))
		}
	}
	if l.why != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(l.why + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func anything(string) bool { return true }

// notOnQuestions is everything but what's on one of the draft's own new questions, which is said where each is filed.
func notOnQuestions(on string) bool { return !strings.HasPrefix(on, "question ") }

// step is what a run does next.
type step int

const (
	stepSave    step = iota // save the draft, with what's left to tell the user
	stepReview              // have the reviewer read it
	stepRewrite             // have the author rewrite it
)

// progress is how far the review of a run's draft has got. What comes next is decided here alone, whether this server's
// agents do the work (reviewed) or a client machine's (jobsteps.go).
type progress struct {
	d       draft
	w       written   // what there is to look at in d
	found   []finding // what's wrong in d
	why     string    // why nobody read d, or nobody rewrote it, for the user
	rewrote bool      // a run rewrites once
	// confirmed is leftover.confirmed, of d as it is now.
	confirmed []string
}

// wrote takes a draft of the author's. reviewer says whether there's one to read it. An error is a draft that can't be
// read at all: the save refuses a first one, and says why.
func (p *progress) wrote(d draft, read func(draft) (written, error), reviewer bool) (step, error) {
	w, err := read(d)
	if err == nil && w.refused != "" && p.rewrote { // the draft before it may be one that can be saved
		err = errors.New(w.refused)
	}
	if err != nil {
		return stepSave, err
	}
	p.d, p.w, p.found, p.confirmed = d, w, w.wrong, nil
	if reviewer && p.why == "" && w.toRead() {
		return stepReview, nil
	}
	return p.after(), nil
}

// looked takes what the reviewer wants changed and which corrections it confirmed, or why it read nothing.
func (p *progress) looked(found []finding, confirmed []string, failed *agent.Error) step {
	p.found, p.confirmed = append(p.found, found...), confirmed
	if failed != nil {
		p.why = "**Not reviewed:** " + cant(failed) + ", so nobody but its author has read this."
		if p.rewrote {
			p.why = "**Not reviewed again:** it was rewritten once, and then " + cant(failed) + "."
		}
	}
	return p.after()
}

func (p *progress) after() step {
	if len(p.found) == 0 || p.rewrote {
		return p.save()
	}
	p.rewrote = true
	return stepRewrite
}

// notRewritten keeps the first draft, as there's no better one.
func (p *progress) notRewritten(failed *agent.Error) step {
	why := "**Not rewritten:** " + cant(failed) + "."
	if p.why != "" { // nobody read it either
		why = p.why + "\n\n" + why
	}
	p.why = why
	return p.save()
}

func (p *progress) save() step {
	p.d.read.left = leftover{p.found, p.why, p.confirmed}
	if slices.ContainsFunc(p.found, func(f finding) bool { return f.On == onChanges }) {
		p.d.read.left.confirmed = nil // something is wrong with the changes, so the user decides them all
	}
	return stepSave
}

// pipeline is what the review of a draft needs to know about its run, on this server.
type pipeline struct {
	st     Store         // where its stages are kept
	attrs  []any         // for the log
	author agent.Request // the author's, for its folders and session
	// written reads a draft. An error is one that the save refuses, so nobody reads it.
	written func(d draft) (written, error)
	// material is what the reviewer gets to judge by: the plan, what the user wrote, and the plan's other questions.
	material func(ctx context.Context) (string, error)
	// next begins a stage of the run, after checking that the run is still wanted. d is the draft that's read from here on,
	// nil when there's none to keep.
	next func(ctx context.Context, d *draft, stage string, m agent.Model) error
	// ended says what the stage that's live now came to, for when the run goes on (readOutcome).
	ended func(found []finding, err error)
	// rewrite asks the author again, with more after its prompt: what prompt says about the draft and what's wrong in it.
	// Without one, that's rewritePrompt.
	rewrite func(ctx context.Context, more string) (draft, error)
	prompt  func(d draft, found []finding) string
	// rewrote is set once it has, for a run that's asked again later.
	rewrote *bool
}

// reviewed has a draft read, and rewritten once when something is wrong with it. It returns the draft to save, with what's
// left to tell the user. An error is a run that ends here: stopped, or about something that changed meanwhile.
func (a *Agents) reviewed(ctx context.Context, d draft, run pipeline) (draft, error) {
	p := progress{rewrote: *run.rewrote}
	if run.prompt == nil {
		run.prompt = rewritePrompt
	}
	defer func() { *run.rewrote = p.rewrote }()
	next, err := p.wrote(d, run.written, a.Reviewer.Name != "")
	if err != nil {
		return d, nil //nolint:nilerr // the save says why, as it does for any reply it can't use
	}
	for {
		switch next {
		case stepReview:
			found, confirmed, err := a.look(ctx, p.d, p.w, run)
			f := given(ctx, err)
			if err != nil && f == nil {
				return p.d, err
			}
			next = p.looked(found, confirmed, f)
		case stepRewrite:
			if err := run.next(ctx, nil, store.StageRewriting, a.Author); err != nil {
				return p.d, err
			}
			again, err := run.rewrite(ctx, run.prompt(p.d, p.found))
			if err == nil {
				if next, err = p.wrote(again, run.written, a.Reviewer.Name != ""); err == nil {
					continue
				}
				err = badReply("%v", err)
			}
			f := given(ctx, err)
			if f == nil {
				return p.d, err
			}
			run.ended(nil, f)
			next = p.notRewritten(f)
		default:
			return p.d, nil
		}
	}
}

// given is why an agent gave nothing that can be used, when the run goes on without it; nil when there's no error, the run
// was stopped, or it's not the agent's doing.
func given(ctx context.Context, err error) *agent.Error {
	var f *agent.Error
	if errors.As(err, &f) && ctx.Err() == nil && f.Problem != agent.Stopped && f.Problem != problemTaken {
		return f
	}
	return nil
}

// cant says why an agent gave nothing, as part of a sentence.
func cant(f *agent.Error) string {
	switch f.Problem {
	case agent.TooSlow:
		return "the agent took too long"
	case agent.UsageLimit:
		return "the Claude usage limit was reached"
	case agent.NotLoggedIn:
		return "Claude Code isn't logged in"
	case agent.BadReply:
		return "the agent gave no usable reply"
	case agent.NotInstalled, agent.Outdated:
		return "Claude Code can't run"
	}
	if d := strings.TrimSuffix(entryLine(f.Detail), "."); d != "" {
		return "the agent failed (" + d + ")"
	}
	return "the agent failed"
}

// look has the reviewer read a draft, and returns what it wants changed and which corrections it confirmed.
func (a *Agents) look(ctx context.Context, d draft, w written, p pipeline) ([]finding, []string, error) {
	if err := p.next(ctx, &d, store.StageChecking, a.Reviewer); err != nil {
		return nil, nil, err
	}
	material, err := p.material(ctx)
	if err != nil {
		return nil, nil, err
	}
	r := p.author
	r.Prompt, r.Schema, r.Model, r.ReadOnly = reviewerPrompt(w, material), reviewerSchema, a.Reviewer, true
	start := time.Now()
	reply, err := a.runAgent(ctx, p.st, r)
	var found []finding
	var scores []string
	if err == nil {
		found, scores, err = readFindings(w, reply.Output)
	}
	p.ended(slices.Concat(w.wrong, found), err)
	attrs := append(slices.Clone(p.attrs), "questions", len(w.questions), "changes", len(w.changes), "duration_ms", time.Since(start).Milliseconds())
	switch {
	case err != nil:
		a.Log.Warn("Draft not reviewed", append(attrs, "error", err.Error())...)
	default:
		a.Log.Info("Draft reviewed", append(attrs, "send_back", strings.Join(scores, ","), "found", len(found))...)
	}
	if err != nil {
		return nil, nil, err
	}
	return found, readConfirmed(w, reply.Output), nil
}

// readConfirmed is which of the draft's corrections the reviewer found to follow from the user's answer, by changeKey.
func readConfirmed(w written, output []byte) []string {
	var r struct {
		Corrections []struct {
			Change  int  `json:"change"` // from 1
			Follows bool `json:"follows"`
		} `json:"corrections"`
	}
	if json.Unmarshal(output, &r) != nil { // readFindings says so
		return nil
	}
	said := map[int]bool{}
	for _, c := range r.Corrections {
		was, twice := said[c.Change-1]
		said[c.Change-1] = c.Follows && (was || !twice)
	}
	var out []string
	for i, p := range w.corrections {
		if said[i] {
			out = append(out, changeKey(p))
		}
	}
	return out
}

// readOutcome is how the stage ends in which a draft was read, and its note. found has what code found too: it also sends
// the draft back.
func readOutcome(found []finding, err error) (outcome, note string) {
	switch {
	case err != nil:
		return store.StageFailed, err.Error()
	case len(found) == 0:
		return store.StagePassed, ""
	}
	return store.StageFlagged, flagNote(found)
}

// maxFlagNote is the most characters of a finding that a stage's note has.
const maxFlagNote = 200

// flagNote is what a review found, in a line.
func flagNote(found []finding) string {
	s := entryLine(found[0].Why)
	if r := []rune(s); len(r) > maxFlagNote {
		s = strings.TrimSpace(string(r[:maxFlagNote])) + "…"
	}
	if n := len(found) - 1; n > 0 {
		s += fmt.Sprintf(" (and %d more)", n)
	}
	return s
}

// reviewerItem is what the reviewer says of one thing it read (reviewerSchema).
type reviewerItem struct {
	Item   string `json:"item"`
	Grades []struct {
		Part      string `json:"part"`
		Grade     int    `json:"grade"`
		HardWords string `json:"hard_words"`
	} `json:"grades"`
	Problems []struct {
		Words string `json:"words"`
		Why   string `json:"why"`
		Fix   string `json:"fix"`
	} `json:"problems"`
	SendBack int `json:"send_back"`
}

// items are the names of what the reviewer reads, as findings use them.
func (w written) items() []string {
	var out []string
	for _, q := range w.questions {
		out = append(out, q.on)
	}
	if len(w.changes) > 0 {
		out = append(out, onChanges)
	}
	return out
}

// hardGrade is the grade from which the words alone are something to change: the reader has to guess what they mean.
const hardGrade = 4

// readFindings is what the reviewer wants changed, and its score of each item. gad goes by the score, not by the
// reviewer's own verdict, which asked for a rewrite of nearly everything when it was tested.
func readFindings(w written, output []byte) (found []finding, scores []string, err error) {
	var r struct {
		Items []reviewerItem `json:"items"`
	}
	if err := json.Unmarshal(output, &r); err != nil {
		return nil, nil, badReply("%v", err)
	}
	for _, on := range w.items() {
		i := slices.IndexFunc(r.Items, func(x reviewerItem) bool { return strings.EqualFold(strings.TrimSpace(x.Item), on) })
		if i < 0 {
			return nil, nil, badReply("it says nothing about %s", on)
		}
		x := r.Items[i]
		scores = append(scores, strconv.Itoa(x.SendBack))
		if x.SendBack < sendBackAt {
			continue
		}
		n := len(found)
		for _, p := range x.Problems {
			if strings.TrimSpace(p.Why) != "" {
				found = append(found, finding{on, p.Words, p.Why, p.Fix})
			}
		}
		if len(found) > n {
			continue
		}
		for _, g := range x.Grades {
			if g.Grade >= hardGrade && strings.TrimSpace(g.HardWords) != "" {
				found = append(found, finding{on, g.HardWords, "The reader has to guess what this means (" + entryLine(g.Part) + ").", ""})
			}
		}
		if len(found) == n {
			return nil, nil, badReply("it sends %s back, and doesn't say why", on)
		}
	}
	return found, scores, nil
}

// readChanges adds the changes of a draft to what there is to look at. docs are the plans they're about, by slug.
func (w *written) readChanges(docs map[string]plan.Document, changes []json.RawMessage) error {
	n := 0
	for i, raw := range changes {
		var p store.Proposed
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		if p.Op == "edit" && p.Answer != "" {
			if w.corrections == nil {
				w.corrections = map[int]store.Proposed{}
			}
			w.corrections[i] = p
			w.answered(docs, p.Answer)
		}
		if p.Op != "replace_question" {
			continue
		}
		on := onReplacement(n)
		n++
		slug, number, _ := strings.Cut(p.Question, ":")
		doc := docs[slug]
		kind := plan.BlockerKind(p.Kind)
		if i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() }); kind == "" && i >= 0 {
			kind = doc.Blockers[i].Kind
		}
		if !kind.OnUser() {
			kind = plan.BlockerQuestion
		}
		q := newQuestion{on: on, title: strings.TrimSpace(p.Title), body: strings.TrimSpace(p.Body), action: kind == plan.BlockerAction, replaces: p.Question}
		w.add(doc, q)
		if strings.TrimSpace(p.Why) == "" {
			w.wrong = append(w.wrong, finding{On: on, Why: "It doesn't say why it replaces " + p.Question + ", in why."})
		}
	}
	w.changes = changes
	return nil
}

// answered keeps the question that a correction names, as the reviewer has to read the option that the user picked.
func (w *written) answered(docs map[string]plan.Document, ref string) {
	slug, number, _ := strings.Cut(ref, ":")
	doc := docs[slug]
	i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.Slug == number && b.Kind.OnUser() })
	if i < 0 || doc.Blockers[i].Outcome == nil {
		return
	}
	if w.answers == nil {
		w.answers = map[string]string{}
	}
	b := doc.Blockers[i]
	w.answers[ref] = fmt.Sprintf("%s\n\n%s\n\nThe user's answer: %s", b.Title, deref(b.Body), *b.Outcome)
}

// add adds a question or action, with what code finds wrong in it.
func (w *written) add(doc plan.Document, q newQuestion) {
	w.questions = append(w.questions, q)
	for _, why := range q.wrong(doc) {
		w.wrong = append(w.wrong, finding{On: q.on, Why: why})
	}
}

// wrong is what code finds wrong in a question, each a sentence.
func (q newQuestion) wrong(doc plan.Document) []string {
	b := plan.Blocker{Title: q.title, Kind: plan.BlockerQuestion, Body: &q.body}
	what := "The question "
	if q.action {
		b.Kind, what = plan.BlockerAction, "The action "
	}
	var out []string
	if q.title == "" {
		out = append(out, what+"has no title.")
	}
	if err := mdplan.CheckField(q.body); err != nil {
		out = append(out, strings.TrimSuffix(err.Error(), ".")+".")
	}
	for _, p := range mdplan.CheckQuestion(doc, b).Refuse {
		out = append(out, what+strings.TrimSuffix(p, ".")+".")
	}
	return out
}

// writtenOn reads the draft of a run of kind what on the question with this ID, "" for a request's. What the save would refuse is found here too when the
// author can put it right; a reply that isn't one at all is an error.
func writtenOn(what, id string, d draft) (written, error) {
	var out struct {
		Reply     string            `json:"reply"`
		Verdict   string            `json:"verdict"`
		Result    string            `json:"result"`
		Questions []raisedQuestion  `json:"questions"`
		Question  *newWords         `json:"question"`
		Changes   []json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(d.Output, &out); err != nil {
		return written{}, err
	}
	w := written{reply: strings.TrimSpace(out.Reply)}
	switch {
	case w.reply == "":
		return w, errors.New("it has no reply")
	case what == mdplan.SubmitReview && out.Verdict != plan.VerdictFine && out.Verdict != plan.VerdictConcern:
		return w, fmt.Errorf("its verdict is %q", out.Verdict)
	case what == mdplan.SubmitOther && out.Result == otherBack: // nothing is made
		return w, nil
	}
	switch {
	case what == mdplan.SubmitReview:
		w.raise(d.read.docs, out.Questions)
	case what == mdplan.SubmitOther && out.Result == otherDone:
		w.gadDoes = "gad lets the question go that the user wrote this on, as part of the changes: no change has to say so."
	case what == mdplan.SubmitOther:
		w.gadDoes = "gad gives the user the question back that they wrote this on."
	case what == mdplan.SubmitClarify && out.Question != nil:
		w.gadDoes = "gad closes the question that the user wrote this on, as replaced by the new one, which takes over the tasks it holds up. " +
			"The reply goes in the new one's thread, under what they wrote: no change has to say so."
		w.replace(d.read.docs, id, *out.Question)
	case what == mdplan.SubmitClarify:
		w.gadDoes = "gad gives the user the question back that they wrote this on, unless a change drops or replaces it."
	}
	return w, w.readChanges(d.read.docs, out.Changes)
}

// replace adds the question that takes the place of the one with this ID. docs has the one plan they're for.
func (w *written) replace(docs map[string]plan.Document, id string, q newWords) {
	for _, doc := range docs {
		next := newQuestion{on: onQuestion(0), title: strings.TrimSpace(q.Title), body: strings.TrimSpace(q.Body), replaces: "the one the user sent back"}
		if i := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id }); i >= 0 {
			next.action, next.replaces = doc.Blockers[i].Kind == plan.BlockerAction, doc.Plan.Slug+":"+doc.Blockers[i].Slug
		}
		w.add(doc, next)
	}
}

// raise adds the questions that a review of the user's answer raises. docs has the one plan they're for.
func (w *written) raise(docs map[string]plan.Document, questions []raisedQuestion) {
	var doc plan.Document
	for _, d := range docs {
		doc = d
	}
	if n := len(questions); n > maxRaised {
		w.refused = fmt.Sprintf("There are %d questions, and gad files %d at most: keep the ones the work needs first.", n, maxRaised)
		w.wrong = append(w.wrong, finding{On: onQuestion(maxRaised), Why: w.refused})
	}
	for i, q := range questions {
		on := onQuestion(i)
		title, design := q.text()
		w.add(doc, newQuestion{on: on, title: title, body: design})
		unfiled, refused := q.unfiled(doc, questions[:i])
		for _, why := range unfiled {
			w.wrong = append(w.wrong, finding{On: on, Why: why})
		}
		if w.refused == "" {
			w.refused = refused
		}
	}
}

// writtenInCheck reads the draft of a request's check. docs are the request's plans, by slug.
func writtenInCheck(d draft, docs map[string]plan.Document) (written, error) {
	c, _, err := readCheck(d.Reply)
	if err != nil {
		return written{}, err
	}
	var out checkReply
	if err := json.Unmarshal(d.Output, &out); err != nil {
		return written{}, err
	}
	w := written{
		reply: strings.TrimSpace(out.Summary),
		gadDoes: "gad links a new plan to the ones its tasks come from. A task that moves takes its blockers along, and what waits on it " +
			"still does. The notes and checks the agent wrote are kept on the request.",
	}
	for i, issue := range c.Issues {
		title, body := store.SplitQuestion(issue)
		w.add(plan.Document{}, newQuestion{on: onQuestion(i), title: title, body: body})
	}
	return w, w.readChanges(docs, out.Changes)
}

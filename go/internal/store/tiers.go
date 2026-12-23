package store

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gad/internal/plan"
)

// The tiers: what an agent's reply may change, in each
// workflow that the user's answers and messages start. A change is made on its own, made when the user's words ask for
// it and proposed for Apply or Discard otherwise, or never made. gad sorts a reply's changes when it saves the reply
// (SortChanges); the agent's shell writes nothing (B10).

// Workflow is the kind of run a reply comes from.
type Workflow string

const (
	WorkflowReply   Workflow = "reply"   // a reply to a request's message
	WorkflowCheck   Workflow = "check"   // a request's check
	WorkflowClarify Workflow = "clarify" // a question sent back with Clarify:
	WorkflowReview  Workflow = "review"  // the review of an answer
	WorkflowOther   Workflow = "other"   // a question or action sent back with Other: ("Something else instead")
)

// Tier is what an agent may do with a kind of change.
type Tier string

const (
	TierOwn   Tier = "own"   // on its own, when it judges it right
	TierAsked Tier = "asked" // when the user's words ask for it; otherwise proposed, for them to Apply or Discard
	TierNever Tier = "never" // refused, and said in the reply
)

// tiers is Note 6's table for the changes a reply can list (Proposed.Op), the same in every workflow: each makes or
// reshapes the user's plans, so each is TierAsked. A check is the exception (TierOf): the request is the user's
// explicit request. What a reply does on its own (its reply, a comment, a question for the user, a review's verdict)
// isn't a change in this list, and what it may never do (delete a plan or a question, answer for the user, change a
// question's words, edit comments, requests, machines, config) has no op, so it can't be listed at all.
var tiers = map[string]Tier{
	"task_status":      TierAsked, // a task's status
	"task_priority":    TierAsked, // a task's priority
	"edit":             TierAsked, // a task's or a plan's text
	"task":             TierAsked, // a new task
	"todo":             TierAsked, // a new to-do
	"note":             TierAsked, // a note artifact in a plan
	"blocker":          TierAsked, // waits between tasks
	"link":             TierAsked, // links between plans and tasks
	"move_task":        TierAsked, // a task or question to another plan
	"new_plan":         TierAsked,
	"plan_status":      TierAsked, // close, archive or reopen a plan
	"undo":             TierAsked,
	"drop_question":    TierAsked, // let a question go (B9: made at once for the ones the user's note covers)
	"replace_question": TierAsked,
	"free_task":        TierAsked,
}

// requestOnly are the ops only a request can make (MakeChanges refuses them): asked for or not, they're proposed, and
// Apply makes them as a request.
var requestOnly = []string{"new_plan", "move_task", "undo"}

// TierOf is the tier of a change in a workflow. An op the table doesn't have is never made.
func TierOf(w Workflow, op string) Tier {
	tier, ok := tiers[op]
	switch {
	case !ok:
		return TierNever
	case w == WorkflowCheck && tier == TierAsked:
		return TierOwn // a request asks explicitly; a check's changes are made, or kept as drafts, as before
	}
	return tier
}

// Sorted is a reply's changes, by what gad does with each.
type Sorted struct {
	Make    []Proposed // made when the reply is saved
	Propose []Proposed // kept for the user to Apply or Discard
	Refused []Refusal  // never made
}

// Refusal is a change that isn't made, and why, for the reply.
type Refusal struct {
	Change Proposed
	Why    string
}

// minAsked is the fewest words a quote of the user's has to have: "yes" or "ok" alone says nothing about which change.
const minAsked = 2

// SortChanges sorts the changes of a reply in workflow w. said is what the user wrote themselves in the thread the
// reply answers: their note, their message, the answer it replies to. own is the question that thread is on, as
// <plan>:<number>, or "" for a request's. A TierAsked change is made when its Asked field quotes said (the same words,
// spaced and cased as may be, of at least minAsked words) and that quote names what the change changes (Names). A
// paraphrase, or words of theirs about something else, is proposed, which is the safe side. Deterministic: no
// judgement of what the words mean.
func SortChanges(w Workflow, changes []Proposed, said []string, own string) Sorted {
	var out Sorted
	for _, c := range changes {
		switch TierOf(w, c.Op) {
		case TierOwn:
			out.Make = append(out.Make, c)
		case TierNever:
			out.Refused = append(out.Refused, Refusal{c, fmt.Sprintf("an agent's reply can't %q", c.Op)})
		default:
			if Quotes(c.Asked, said) && Names(c, own) && !slices.Contains(requestOnly, c.Op) {
				out.Make = append(out.Make, c)
			} else {
				out.Propose = append(out.Propose, c)
			}
		}
	}
	return out
}

// Corrects reports whether c is a correction that the user needn't ask for: an edit of an unfinished task of plan d that
// brings it in line with an answer they gave on one of d's questions. It quotes the answer, which is accepted (its
// question is done), and which they wrote themselves: comments are the plan's. Whether the edit follows from the answer,
// and changes nothing else, takes judgement: a reviewer has to say so too before it's made.
func Corrects(c Proposed, d plan.Document, comments []plan.Comment) bool {
	in := func(ref string) string {
		slug, number, _ := strings.Cut(ref, ":")
		if slug != d.Plan.Slug {
			return ""
		}
		return number
	}
	task, question := in(c.Task), in(c.Answer)
	if c.Op != "edit" || task == "" || question == "" || c.Plan != "" && c.Plan != d.Plan.Slug {
		return false
	}
	if !slices.ContainsFunc(d.Tasks, func(t plan.Task) bool { return t.Slug == task && !t.Status.Done() }) {
		return false
	}
	i := slices.IndexFunc(d.Blockers, func(b plan.Blocker) bool { return b.Slug == question && b.Kind == plan.BlockerQuestion })
	if i < 0 {
		return false
	}
	b := d.Blockers[i]
	if b.ResolvedAt == nil || b.Outcome == nil || b.Dropped() || plan.IsSendBack(*b.Outcome) {
		return false
	}
	theirs := func(m plan.Comment) bool { return string(m.BlockerID) == b.ID && m.Body == *b.Outcome && Theirs(m) }
	return slices.ContainsFunc(comments, theirs) && Quotes(c.Asked, []string{*b.Outcome})
}

// additions are the ops that only add to a plan: they change nothing that's there, so their quote names nothing.
var additions = []string{"task", "todo", "note"}

// Names reports whether c's quote of the user's words names what c changes (B of the review of PR 62: a quote of theirs
// about something else doesn't make a change): one of its tasks or questions by number ("2.3", "B3", or as
// <plan>:<number>), or one of its plans by slug. A change to own, the question the thread is on, needs no name ("drop
// this"), nor does one that only adds to a plan.
func Names(c Proposed, own string) bool {
	if slices.Contains(additions, c.Op) {
		return true
	}
	q := strings.Join(strings.Fields(strings.ToLower(c.Asked)), " ")
	named := func(w string) bool { return w != "" && wordsAt(q, strings.ToLower(w)) }
	for _, ref := range []string{c.Task, c.Question, c.WaitsOn} {
		_, number, _ := strings.Cut(ref, ":")
		if ref != "" && (ref == own || named(ref) || named(number)) {
			return true
		}
	}
	return named(c.Plan) || named(c.ToPlan)
}

// Quotes reports whether asked is the user's own words: found in one of said, with spacing and case set aside, and at
// least minAsked words long.
func Quotes(asked string, said []string) bool {
	words := strings.Fields(strings.ToLower(asked))
	if len(words) < minAsked {
		return false
	}
	q := strings.Join(words, " ")
	for _, said := range said {
		if wordsAt(strings.Join(strings.Fields(strings.ToLower(said)), " "), q) {
			return true
		}
	}
	return false
}

// wordsAt reports whether q starts and ends at word edges somewhere in s, punctuation counting as an edge: "skip 2.3"
// is in "please skip 2.3." but "kip 2" isn't, and neither is "marquer" in "démarquer".
func wordsAt(s, q string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], q)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(q)
		if edgeBefore(s, start) && edgeAfter(s, end) {
			return true
		}
		i = start + 1
	}
}

// edgeBefore reports whether a word may start at s[start:].
func edgeBefore(s string, start int) bool {
	if start <= 0 {
		return true
	}
	r, n := utf8.DecodeLastRuneInString(s[:start])
	return edge(r, s[:start-n], s[start:])
}

// edgeAfter reports whether a word may end at s[:end].
func edgeAfter(s string, end int) bool {
	if end >= len(s) {
		return true
	}
	r, n := utf8.DecodeRuneInString(s[end:])
	return edge(r, s[:end], s[end+n:])
}

// edge reports whether r, between left and right, is where a word ends: not a letter or digit, and not a dot, colon or
// dash inside a word ("2.3", "plan:B3", "co-op").
func edge(r rune, left, right string) bool {
	if word(r) {
		return false
	}
	if !strings.ContainsRune(".:-", r) {
		return true
	}
	l, _ := utf8.DecodeLastRuneInString(left)
	n, _ := utf8.DecodeRuneInString(right)
	return left == "" || right == "" || !word(l) || !word(n)
}

// word reports whether r is part of a word: a letter or a digit, in any script.
func word(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// ValidOp reports whether op is one a change can name (Proposed.Op).
func ValidOp(op string) bool {
	_, ok := tiers[op]
	return ok
}

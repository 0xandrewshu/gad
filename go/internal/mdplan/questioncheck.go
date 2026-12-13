package mdplan

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"

	gast "github.com/yuin/goldmark/ast"
)

// The structure checks of questions and actions. Code finds what's wrong with
// how one is written; whether it's clear is for an agent to judge. A check that refuses a good question is worse than
// none, so the rules were measured on past ones, and what can be fine is only a warning.

// QuestionCheck is what's wrong with a question or action. Each line follows "the question" or "the action", and says
// how to write it instead.
type QuestionCheck struct {
	Refuse []string // the user can't answer it as it is
	Warn   []string // it may be fine
}

// All is every line, the worst first.
func (c QuestionCheck) All() []string { return slices.Concat(c.Refuse, c.Warn) }

// longBody is how many characters a body has before it's called long. A longer body is hard to answer on the page.
const longBody = 2000

// CheckQuestion checks an open question or action that the user hasn't answered. doc is its plan, with what it waits
// on; it's empty for one of a request. Anything else has nothing wrong.
func CheckQuestion(doc plan.Document, b plan.Blocker) QuestionCheck {
	var c QuestionCheck
	if !b.Kind.OnUser() || b.ResolvedAt != nil || b.Replied() && !b.SentBack() {
		return c
	}
	body := strings.TrimSpace(deref(b.Body))
	if b.Kind == plan.BlockerAction {
		switch {
		case body == "":
			c.Refuse = append(c.Refuse, `has no steps, so the user sees only its title: say why it needs them, then the exact steps, as "1. <step>"`)
			return c
		case !hasSteps(body):
			c.Warn = append(c.Warn, `has no list of steps: write each one as its own item, "1. <step>"`)
		}
	} else {
		if body == "" {
			c.Refuse = append(c.Refuse, "has no body, so the user sees only its title: write "+QuestionFormat)
			return c
		}
		c = checkChoice(doc, b, body)
	}
	if n := len([]rune(body)); n > longBody {
		c.Warn = append(c.Warn, fmt.Sprintf("is %d characters long: under %d, leave out what the user doesn't need to decide, or link it", n, longBody))
	}
	if bare := bareReferences(b.Title + "\n" + body); len(bare) > 0 {
		example := bare[0] + " (<its name>)"
		if title := nameOf(doc, bare[0]); title != "" {
			example = fmt.Sprintf("%s (%s)", bare[0], title)
		}
		c.Warn = append(c.Warn, fmt.Sprintf("names %s by number alone, which the user doesn't know by heart: write %q", strings.Join(bare, ", "), example))
	}
	return c
}

// checkChoice checks a question's body: its options, its recommendation, and what an approval asks them to look at.
func checkChoice(doc plan.Document, b plan.Blocker, body string) QuestionCheck {
	var c QuestionCheck
	q := parseQuestion(body, nil)
	const each = `write each as its own list item, "- A: <option>. Cost: <cost>", two or more of them`
	approval := slices.ContainsFunc(q.options, func(o option) bool { return strings.EqualFold(o.key, optionApprove) })
	switch n := len(q.options); {
	case q.mixed:
		c.Refuse = append(c.Refuse, "mixes lettered options with Approve or Request changes, so the page shows none to pick: letter every option of a choice, or ask for an approval with those two alone")
	case q.joined:
		c.Refuse = append(c.Refuse, `has its options in one list with the bullets above them, so the page shows none of them: markdown joins two lists with only a blank line between. Put a line of text between them, such as "The options:"`)
	case q.restarts:
		c.Refuse = append(c.Refuse, "asks for more than one decision, since its options start again at A: file a question for each")
	case q.skips:
		c.Refuse = append(c.Refuse, "has options whose letters skip one, so the page shows none to pick: letter them A, B, C in order")
	case repeated(q.options) != "":
		c.Refuse = append(c.Refuse, fmt.Sprintf("has two options called %q, so the user can pick only the first: give each its own name", repeated(q.options)))
	case n == 1:
		c.Refuse = append(c.Refuse, "has only one option: "+each+", or file an action (user_action) when there's nothing to choose")
	case n == 0 && (len(q.recommendation) > 0 || q.loose):
		c.Refuse = append(c.Refuse, "has no options that gad can read, so the page shows none to pick: "+each)
	case n == 0:
		c.Warn = append(c.Warn, "has no options, so the user has to write an answer from nothing: when you can think of likely ones, "+each)
	case q.again:
		c.Refuse = append(c.Refuse, "asks for more than one decision, since it has a second list of options: file a question for each")
	case q.asks > 1:
		c.Refuse = append(c.Refuse, fmt.Sprintf("asks %d numbered questions with one list of options: file a question for each", q.asks))
	}
	// An approval's options are words, and need no recommendation.
	if len(q.options) > 1 && len(q.options[0].key) == 1 && len(q.recommendation) == 0 {
		c.Refuse = append(c.Refuse, `has options and no recommendation: end with "Recommendation: A, because …"`)
	}
	if approval && !looksAt(doc, deref(b.RelevantFiles)) && !looksAt(doc, body) {
		msg := "asks for an approval and links nothing to look at: add the file, artifact or web page to its relevant_files. " +
			"An artifact has to be saved first (gad artifacts create), or give its URL"
		if waitsOpen(doc, b) { // what it's about isn't made yet
			c.Warn = append(c.Warn, msg+" once it's made")
		} else {
			c.Refuse = append(c.Refuse, msg)
		}
	}
	if q.inExample {
		c.Warn = append(c.Warn, "gives its options only under Example: list them before it, and say there what happens with each")
	} else if len(q.options) > 0 && len(q.background) == 0 {
		c.Warn = append(c.Warn, "has no background before its options: say in a few sentences what it's about")
	}
	return c
}

// repeated is the key that two of the options share, "" for none. The user's answer names the option by its key.
func repeated(options []option) string {
	seen := map[string]bool{}
	for _, o := range options {
		k := strings.ToLower(o.key)
		if seen[k] {
			return o.key
		}
		seen[k] = true
	}
	return ""
}

// NothingToApprove is what's wrong with an open approval that the user can answer now, and that names nothing to look
// at. "" for any other blocker.
func NothingToApprove(doc plan.Document, b plan.Blocker) string {
	if b.Replied() || waitsOpen(doc, b) {
		return ""
	}
	for _, p := range CheckQuestion(doc, b).Refuse {
		if strings.HasPrefix(p, "asks for an approval") {
			return p
		}
	}
	return ""
}

// waitsOpen reports whether the user can't answer b yet: it waits on something else.
func waitsOpen(doc plan.Document, b plan.Blocker) bool {
	return slices.ContainsFunc(doc.Waits, func(w plan.Wait) bool { return string(w.BlockerID) == b.ID && waitOpen(w, doc) })
}

var (
	// lookRe is something to look at: a link, a web page, code such as a path or a command, an artifact by its label, or
	// the plan that the question is in, which the page shows around it.
	lookRe = regexp.MustCompile("\\]\\(|://|`[^`\\s]*[/.][^`]*`|`git [^`]+`|\\b(?:Link|Log|Mock|Note|Research) [0-9]+\\b|(?i:\\b(?:this|the) plan\\b)")
	taskRe = regexp.MustCompile(`\bTasks? ([0-9]+[A-Z]?\.[0-9]+)\b`)
)

// looksAt reports whether s names something to look at. A task counts when the plan has an artifact for it.
func looksAt(doc plan.Document, s string) bool {
	if lookRe.MatchString(s) {
		return true
	}
	for _, m := range taskRe.FindAllStringSubmatch(s, -1) {
		for _, t := range doc.Tasks {
			if t.Slug == m[1] && slices.ContainsFunc(doc.Artifacts, func(a plan.Artifact) bool { return slices.Contains(a.TaskIDs, t.ID) }) {
				return true
			}
		}
	}
	return false
}

// stepsRe is steps in words: "Steps: open it, then …".
var stepsRe = regexp.MustCompile(`(?mi)^steps:`)

// hasSteps reports whether an action's body has a list, a code block, or a line that starts with "Steps:".
func hasSteps(body string) bool {
	q := parseQuestion(body, nil)
	for _, n := range slices.Concat(q.background, q.more, q.example) {
		switch n.(type) {
		case *gast.List, *gast.FencedCodeBlock, *gast.CodeBlock:
			return true
		}
	}
	return len(q.options) > 0 || stepsRe.MatchString(body)
}

var (
	referenceRe = regexp.MustCompile(`\b([Tt]asks? )?([0-9]+[A-Z]?\.[0-9]+|[BD][0-9]+)\b`)
	codeSpanRe  = regexp.MustCompile("(?s)```.*?```|`[^`]*`|\\]\\([^)]*\\)")
	seeAlsoRe   = regexp.MustCompile(`(?m)^See also:.*$`) // headings, as the plan has them
)

// bareReferences are the tasks ("Task 2.3") and questions ("B4") that s names only by number, each once. One that says
// its name once is fine from then on: "Task 2.3 (add the endpoint)", or "the new endpoint".
func bareReferences(s string) []string {
	s = seeAlsoRe.ReplaceAllString(codeSpanRe.ReplaceAllString(s, ""), "")
	var out []string
	named := map[string]bool{}
	for _, m := range referenceRe.FindAllStringSubmatchIndex(s, -1) {
		ref := s[m[4]:m[5]]
		if ref[0] != 'B' && ref[0] != 'D' {
			if m[2] < 0 { // a version, or an amount
				continue
			}
			ref = "Task " + ref
		}
		before, after := s[:m[0]], strings.TrimLeft(s[m[1]:], " \n")
		line := before[strings.LastIndexByte(before, '\n')+1:]
		switch {
		case strings.HasPrefix(after, "("), strings.HasPrefix(after, ":"), strings.LastIndexByte(line, '(') > strings.LastIndexByte(line, ')'):
			named[ref] = true
		case !slices.Contains(out, ref):
			out = append(out, ref)
		}
	}
	return slices.DeleteFunc(out, func(ref string) bool { return named[ref] })
}

// nameOf is the title of a task or question that bareReferences found, "" when the plan hasn't got it.
func nameOf(doc plan.Document, ref string) string {
	if number, ok := strings.CutPrefix(ref, "Task "); ok {
		for _, t := range doc.Tasks {
			if t.Slug == number {
				return t.Title
			}
		}
		return ""
	}
	for _, b := range doc.Blockers {
		if b.Slug == ref && b.Kind.OnUser() {
			return b.Title
		}
	}
	return ""
}

// looseRe is an option that isn't a list item: a line of a paragraph.
var looseRe = regexp.MustCompile(`^(?:Option )?([A-Z])(?:\s*:|[.)])\s`)

// shape notes what parseQuestion's parts don't say about a body that isn't written as one choice.
type shape struct {
	joined    bool // options are in a list with other items
	mixed     bool // options are letters and words
	restarts  bool // one list has option A twice
	skips     bool // a list's options aren't lettered in order
	again     bool // there's a second list of options, outside the example
	inExample bool // the options are under Example:
	loose     bool // options are lines of text
	asks      int  // numbered questions
}

// note looks at a list that isn't the question's options.
func (s *shape) note(q *question, l *gast.List) {
	as, letters, words, items, asks := 0, 0, 0, 0, 0
	for item := l.FirstChild(); item != nil; item = item.NextSibling() {
		items++
		first := item.FirstChild()
		if first == nil {
			continue
		}
		if m := optionRe.FindStringSubmatch(q.leading(first)); m != nil && len(m[1]) > 1 {
			words++
		} else if m != nil {
			letters++
			if m[1] == "A" {
				as++
			}
		}
		if strings.HasSuffix(strings.TrimSpace(plainOf(q, first)), "?") {
			asks++
		}
	}
	switch {
	case as > 1:
		s.restarts = true
	case letters > 0 && words > 0 && letters+words == items:
		s.mixed = true
	case as == 1 && letters > 1 && letters < items:
		s.joined = true
	case letters > 1 && letters == items:
		s.skips = true
	}
	if l.IsOrdered() {
		s.asks += asks
	}
}

// noteLoose looks at a paragraph: two or more of its lines, or of the paragraphs so far, are options.
func (s *shape) noteLoose(q *question, p gast.Node, seen *int) {
	for _, line := range strings.Split(plainOf(q, p), "\n") {
		if m := looseRe.FindStringSubmatch(line); m != nil && strings.Index("ABCDEFGHIJKLMNOPQRSTUVWXYZ", m[1]) == *seen {
			*seen++
		}
	}
	s.loose = s.loose || *seen > 1
}

// plainOf is a block's text, with its line breaks.
func plainOf(q *question, block gast.Node) string {
	var b strings.Builder
	for _, t := range leaves(block) {
		b.Write(t.Value(q.src))
		if t.SoftLineBreak() || t.HardLineBreak() {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

package mdplan

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gad/internal/plan"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// PageQuestion is a question's body in parts, for the page's Blockers tab. The format is in
// .claude/skills/plan-create/plan-conventions.md (Questions and actions). gad doesn't enforce it, so every part
// may be empty, and text that fits no part is in BackgroundHTML or MoreHTML: nothing is left out.
type PageQuestion struct {
	TitleHTML          string        `json:"title_html"`          //
	UpdatedAt          string        `json:"updated_at"`          // the blocker's; an answer sends it back
	AskedAt            string        `json:"asked_at"`            // when the blocker was filed
	ResolvedAt         string        `json:"resolved_at"`         // when it was closed; "" while it's open
	Status             string        `json:"status"`              // as a stored blocker's: open, ready (not sent), review, done, ...
	Step               string        `json:"step"`                // failed, clarify, changes or ""
	SentBack           string        `json:"sent_back"`           // OptionClarify, "changes" or OptionOther, when the user sent it back instead of answering
	SentBackHTML       string        `json:"sent_back_html"`      // what they wrote
	Submit             string        `json:"submit"`              // what Send does with it: SubmitClarify, SubmitReview, SubmitChanges, SubmitOther, or "" for nothing
	LookHTML           string        `json:"look_html"`           // the artifacts among its relevant files, as list items
	Answer             *PageAnswer   `json:"answer"`              // what the user picked, or null: see savedAnswer
	BackgroundHTML     string        `json:"background_html"`     // the whole body, if it has no options
	Options            []PageOption  `json:"options"`             //
	MoreHTML           string        `json:"more_html"`           // what's after the options and has no label
	Recommended        string        `json:"recommended"`         // an option's key, or ""
	RecommendationHTML string        `json:"recommendation_html"` // "" when it only names the option
	UndoHTML           string        `json:"undo_html"`           // after "Can it be undone:"
	ExampleHTML        string        `json:"example_html"`        // after "Example:"; what happens in it is in each option's ThenHTML
	SeeAlso            []PagePassage `json:"see_also"`            // what "See also:" names
	FilesHTML          string        `json:"files_html"`          // its other relevant files
	Holds              []string      `json:"holds"`               // the tasks of this plan that wait on it, or did until it was answered
	Replies            []PageComment `json:"replies"`             // what the user and agents wrote on it, oldest first
}

// What an agent can be asked about a question.
const (
	SubmitClarify = "clarify" // answer what the user asked about it, in its thread; change it only if it has to
	SubmitReview  = "review"
	SubmitChanges = "changes" // sent to the next agent on the plan: the page starts none  // look for what's wrong with the user's answer, or left open by it
	SubmitOther   = "other"   // do what the user's note says instead of deciding it: a run's changes, all or nothing
)

// ForNextAgent reports whether what Send does (submit) waits for the next terminal agent on the plan, which gad tasks
// next hands it to: the page starts no run for it.
func ForNextAgent(what string) bool { return what == SubmitChanges }

// submit is what Send does with a question or action: one with a reply that no review has closed goes to the agents.
// That holds on a paused plan too, which only hides the plan; a closed one sends nothing.
func (b *pageBuilder) submit(q plan.Blocker) string {
	if b.doc.Plan.Status.Closed() || !q.Replied() {
		return ""
	}
	if !q.SentBack() {
		return SubmitReview
	}
	switch {
	case strings.HasPrefix(*q.Outcome, plan.MarkClarify):
		return SubmitClarify
	case plan.IsOther(*q.Outcome):
		return SubmitOther
	}
	return SubmitChanges
}

// PageAnswer is a saved answer as the page sent it: what AnswerLine was given.
type PageAnswer struct {
	Option string `json:"option"`
	Note   string `json:"note"`
}

// PageOption is one of a question's choices: "- A: Yes. gad saves it. Cost: a column." has the key
// "A", the name "Yes", the detail "gad saves it." and the cost "a column.".
type PageOption struct {
	Key        string `json:"key"` // a letter, or a word such as "Approve", which has no name
	NameHTML   string `json:"name_html"`
	DetailHTML string `json:"detail_html"`
	CostHTML   string `json:"cost_html"`
	ThenHTML   string `json:"then_html"`
}

// PagePassage is a part of the plan that a question names. HTML is "" for one that isn't found, or
// that's too long to show beside a question.
type PagePassage struct {
	Title string `json:"title"`
	Href  string `json:"href"`
	HTML  string `json:"html"`
}

// Answers that aren't one of a question's options.
const (
	OptionNew     = "new"     // none of these: the note says what instead
	OptionClarify = "clarify" // no answer: the question goes back to an agent
	OptionReset   = "reset"   // takes back what was saved, so the question is open again
	OptionOther   = "other"   // "Something else instead": no answer; the note says what to do instead (plan.MarkOther)
)

// optionApprove is the key of an approval's answer.
const optionApprove = "Approve"

// optionChanges is the key of an approval's option that isn't an answer either: what was asked about is
// redone first, so the tasks that wait on it keep waiting.
const optionChanges = "Request changes"

// AnswerLine is the line that records the user's answer: the option in words, then their note. option is
// an option's key, OptionNew, OptionClarify, OptionOther, or "" for a question that has no options. open reports
// that the question stays open, with the line saying why (plan.Blocker.SentBack).
func (q PageQuestion) AnswerLine(option, note string) (line string, open bool, err error) {
	note = strings.Join(strings.Fields(note), " ")
	if option == OptionClarify {
		if note == "" {
			note = unclear
		}
		return plan.MarkClarify + " " + note, true, nil
	}
	if option == OptionOther {
		return OtherLine(note)
	}
	if strings.EqualFold(option, optionChanges) {
		if note == "" {
			return "", false, errors.New("say what to change")
		}
		return plan.MarkChanges + " " + note, true, nil
	}
	line, err = q.answer(option, note)
	return line, false, err
}

// OtherLine is the outcome of "Something else instead", on a question or an action: the note is required. open is
// always true: it's sent back.
func OtherLine(note string) (line string, open bool, err error) {
	if note = strings.Join(strings.Fields(note), " "); note == "" {
		return "", false, errors.New("say what to do instead")
	}
	return plan.MarkOther + " " + note, true, nil
}

func (q PageQuestion) answer(option, note string) (string, error) {
	switch {
	case option == OptionNew && note == "":
		return "", errors.New("describe your option")
	case option == OptionNew:
		return "New option: " + note, nil
	case option == "" && len(q.Options) > 0:
		return "", errors.New("pick an option")
	case option == "" && note == "":
		return "", errors.New("write an answer")
	case option == "":
		return note, nil
	}
	for _, o := range q.Options {
		if o.Key != option {
			continue
		}
		answer := o.Key
		if o.NameHTML != "" {
			answer += ": " + plainText(codeRe.ReplaceAllString(o.NameHTML, "`$1`"))
		}
		if note == "" {
			return answer, nil
		}
		if !strings.ContainsAny(answer[len(answer)-1:], ".!?") {
			answer += "."
		}
		return answer + " " + note, nil
	}
	return "", fmt.Errorf("the question has no option %q", option)
}

// unclear is the note of a question sent back without one.
const unclear = "the question is unclear"

// savedAnswer reads an AnswerLine back, so that the page can show the option as picked. It's nil when
// nothing is saved, or when the line was written some other way, such as by an agent in its own words.
func (q PageQuestion) savedAnswer(b plan.Blocker) *PageAnswer {
	if !b.UserWrote() {
		return nil
	}
	line := strings.TrimSpace(*b.Outcome)
	if b.SentBack() {
		if note, ok := strings.CutPrefix(line, plan.MarkOther); ok {
			return &PageAnswer{OptionOther, strings.TrimSpace(note)}
		}
		if note, ok := strings.CutPrefix(line, plan.MarkChanges); ok {
			for _, o := range q.Options {
				if strings.EqualFold(o.Key, optionChanges) {
					return &PageAnswer{o.Key, strings.TrimSpace(note)}
				}
			}
			return nil
		}
		note := strings.TrimSpace(strings.TrimPrefix(line, plan.MarkClarify))
		if note == unclear {
			note = ""
		}
		return &PageAnswer{OptionClarify, note}
	}
	if note, ok := strings.CutPrefix(line, "New option: "); ok {
		return &PageAnswer{OptionNew, note}
	}
	if len(q.Options) == 0 {
		return &PageAnswer{"", line}
	}
	// The note is what makes the same line again. An option's words can start another's.
	var found *PageAnswer
	for _, o := range q.Options {
		words, err := q.answer(o.Key, "")
		rest, ok := strings.CutPrefix(line, words)
		if err != nil || !ok || (found != nil && len(rest) >= len(found.Note)) {
			continue
		}
		note := strings.TrimSpace(strings.TrimPrefix(rest, "."))
		if again, err := q.answer(o.Key, note); err == nil && again == line {
			found = &PageAnswer{o.Key, note}
		}
	}
	return found
}

// question is a question's body cut into parts, still as markdown nodes.
type question struct {
	pageBuilder
	background, more, recommendation, undo, example, seeAlso []gast.Node

	options     []option
	recommended string
}

type option struct {
	key                string
	name               gast.Node // nil when it has none
	detail, cost, then []gast.Node
}

var (
	// partRe is a label that starts a line of a body. Its capital matters: a wrapped line
	// can start with "example:".
	partRe = regexp.MustCompile(`^(?:(Recommendation)|(Can it be undone)\??|(Example)|(See also))\s*:\s*`)
	// optionRe is what starts an option: a letter, or a word used for approvals.
	optionRe = regexp.MustCompile(`^([A-Z]|(?i:approve|request changes|reject|yes|no))(?:\s*:|[.)])(?:\s+|$)`)
	codeRe   = regexp.MustCompile(`<code>(.*?)</code>`)
	idAttrRe = regexp.MustCompile(` id="[^"]*"`)
	costRe   = regexp.MustCompile(`(?:^|\s)Cost:\s*`)
	// recommendsRe is an option at the start of a recommendation. "A" is also a word, so it needs
	// punctuation, or a word that can't follow the article.
	recommendsRe = regexp.MustCompile(`^(?i:option\s+)?([A-Z]|(?i:approve|request changes|reject|yes|no))(?:$|\s*[.,:;()—–]|\s+(?:with|because|since|and|but|if|for|unless|plus|as|then|now)\b)`)
)

// parseQuestion cuts a question's body into parts. It reads the markdown as a tree, so a label or
// the end of a sentence inside code isn't taken for one.
func parseQuestion(body string, pages map[string]string) *question {
	src := []byte(strings.TrimSpace(body))
	q := &question{pageBuilder: pageBuilder{src: src, root: pageMD.Parser().Parse(text.NewReader(src))}}
	q.tidy(pages)

	into := &q.background
	for n := q.root.FirstChild(); n != nil; n = q.root.FirstChild() {
		q.root.RemoveChild(q.root, n)
		switch n := n.(type) {
		case *gast.Paragraph:
			for _, p := range q.splitParts(n) {
				m := partRe.FindStringSubmatch(q.leading(p))
				if m == nil {
					*into = append(*into, p)
					continue
				}
				for i, part := range []*[]gast.Node{&q.recommendation, &q.undo, &q.example, &q.seeAlso} {
					if m[i+1] != "" {
						into = part
					}
				}
				q.cut(p, len(m[0]))
				if p.HasChildren() {
					*into = append(*into, p)
				}
			}
		case *gast.List:
			keys := q.optionKeys(n)
			switch {
			case keys == nil:
				*into = append(*into, n)
			case q.options == nil:
				for item := n.FirstChild(); item != nil; item = item.NextSibling() {
					q.options = append(q.options, q.option(item))
				}
				into = &q.more
			case into == &q.example && q.thens(n, keys):
			default:
				*into = append(*into, n)
			}
		default:
			*into = append(*into, n)
		}
	}
	if len(q.recommendation) > 0 {
		if m := recommendsRe.FindStringSubmatch(q.leading(q.recommendation[0])); m != nil {
			for _, o := range q.options {
				if strings.EqualFold(o.key, m[1]) {
					q.recommended = o.key
				}
			}
		}
	}
	return q
}

// QuestionFormat is how a question's body is written, in one line, for the warning about one that isn't.
const QuestionFormat = "the background first, then \"- A: <option>. Cost: <cost>\" for each option, then \"Recommendation: A, because …\""

// QuestionRules are the rules for a question's body, for an agent that writes one. They're the ones in
// .claude/skills/plan-create/plan-conventions.md (a test compares them), which other repos may not have.
//
//go:embed question_rules.md
var QuestionRules string

// QuestionProblems says what's hard to answer about how an open question is written; nil for any other
// blocker.
func QuestionProblems(b plan.Blocker) []string {
	if b.Kind != plan.BlockerQuestion || b.ResolvedAt != nil || b.Replied() && !b.SentBack() {
		return nil
	}
	if b.Body == nil {
		return []string{"has no body, so the user sees only its title"}
	}
	q := parseQuestion(*b.Body, nil)
	var out []string
	if len(q.options) > 0 && len(q.background) == 0 {
		out = append(out, "has no background before its options")
	}
	if len(q.options) == 1 {
		out = append(out, "has only one option")
	}
	// An approval's options are words, and need no recommendation.
	if len(q.options) > 0 && len(q.options[0].key) == 1 && len(q.recommendation) == 0 {
		out = append(out, "has options and no recommendation")
	}
	if len(q.options) == 0 && len(q.recommendation) > 0 {
		out = append(out, "has a recommendation and no options that gad can read")
	}
	return out
}

// NothingToApprove is what's wrong with an open approval that the user can answer now, and that names
// nothing to look at: no file or link. "" for any other blocker.
func NothingToApprove(doc plan.Document, b plan.Blocker) string {
	if b.Kind != plan.BlockerQuestion || b.ResolvedAt != nil || b.Replied() ||
		b.Body == nil || b.RelevantFiles != nil || strings.Contains(*b.Body, "](") || strings.Contains(*b.Body, "://") ||
		slices.ContainsFunc(doc.Waits, func(w plan.Wait) bool { return string(w.BlockerID) == b.ID && waitOpen(w, doc) }) {
		return ""
	}
	q := parseQuestion(*b.Body, nil)
	if !slices.ContainsFunc(q.options, func(o option) bool { return strings.EqualFold(o.key, optionApprove) }) {
		return ""
	}
	return "asks for an approval and links nothing to look at: add the file or web page to its relevant_files"
}

// HasOptions reports whether a question's body has options to pick from.
func HasOptions(body string) bool { return len(parseQuestion(body, nil).options) > 0 }

// leading is the text of a block's first line. It stops at code, which can't hold a label.
func (q *question) leading(block gast.Node) string {
	var b strings.Builder
	for _, t := range leaves(block) {
		if _, ok := t.Parent().(*gast.CodeSpan); ok {
			break
		}
		b.Write(t.Value(q.src))
		if t.SoftLineBreak() || t.HardLineBreak() {
			break
		}
	}
	return b.String()
}

// leaves are the text nodes under n, in order.
func leaves(n gast.Node) []*gast.Text {
	var out []*gast.Text
	_ = gast.Walk(n, func(c gast.Node, entering bool) (gast.WalkStatus, error) {
		if t, ok := c.(*gast.Text); ok && entering {
			out = append(out, t)
		}
		return gast.WalkContinue, nil
	})
	return out
}

// cut drops the first n bytes of a block's text, the space after them, and what that leaves empty
// ("**A:** x").
func (q *question) cut(block gast.Node, n int) {
	for _, t := range leaves(block) {
		k := min(n, t.Segment.Len())
		t.Segment, n = t.Segment.WithStart(t.Segment.Start+k), n-k
		if t.Segment = t.Segment.TrimLeftSpace(q.src); t.Segment.Len() > 0 {
			return
		}
		for c := gast.Node(t); c != block && c.ChildCount() == 0; {
			p := c.Parent()
			p.RemoveChild(p, c)
			c = p
		}
	}
}

// splitParts cuts a paragraph before each line that starts with a label, since a label needs no
// blank line before it.
func (q *question) splitParts(p *gast.Paragraph) []gast.Node {
	out := []gast.Node{p}
	for c := p.FirstChild(); c != nil; c = c.NextSibling() {
		before, ok := c.PreviousSibling().(*gast.Text)
		t, isText := c.(*gast.Text)
		startsLine := ok && (before.SoftLineBreak() || before.HardLineBreak())
		if !startsLine || !isText || !partRe.Match(q.src[t.Segment.Start:]) {
			continue
		}
		before.SetSoftLineBreak(false)
		before.SetHardLineBreak(false)
		rest := gast.NewParagraph()
		moveFrom(c, rest)
		return append(out, q.splitParts(rest)...)
	}
	return out
}

// moveFrom moves c and what follows it into block.
func moveFrom(c, block gast.Node) {
	for p := c.Parent(); c != nil; {
		next := c.NextSibling()
		p.RemoveChild(p, c)
		block.AppendChild(block, c)
		c = next
	}
}

// optionKeys are the keys of a list whose every item is an option: A, B, C and so on, or all words.
func (q *question) optionKeys(l *gast.List) []string {
	var keys []string
	letters := 0
	for item := l.FirstChild(); item != nil; item = item.NextSibling() {
		if item.FirstChild() == nil {
			return nil
		}
		m := optionRe.FindStringSubmatch(q.leading(item.FirstChild()))
		if m == nil {
			return nil
		}
		if len(keys) < 26 && m[1] == "ABCDEFGHIJKLMNOPQRSTUVWXYZ"[len(keys):len(keys)+1] {
			letters++
		} else if len(m[1]) == 1 {
			return nil
		}
		keys = append(keys, m[1])
	}
	if letters != 0 && letters != len(keys) {
		return nil
	}
	return keys
}

// option reads a list item that optionKeys accepted.
func (q *question) option(item gast.Node) option {
	first := item.FirstChild()
	m := optionRe.FindStringSubmatch(q.leading(first))
	q.cut(first, len(m[0]))
	o := option{key: m[1]}
	blocks := []gast.Node{first}
	for n := first.NextSibling(); n != nil; n = n.NextSibling() {
		blocks = append(blocks, n)
	}
	for _, n := range blocks {
		item.RemoveChild(item, n)
	}
	if len(o.key) == 1 {
		o.name, blocks[0] = first, q.splitSentence(first)
	}
	// The cost is the text after "Cost:", and any blocks below it.
	into := &o.detail
	for _, n := range blocks {
		if into == &o.detail {
			if cost := q.splitCost(n); cost != nil {
				if n.HasChildren() {
					o.detail = append(o.detail, n)
				}
				into = &o.cost
				n = cost
			}
		}
		if n.HasChildren() || n.Lines().Len() > 0 {
			*into = append(*into, n)
		}
	}
	return o
}

// splitAt moves what follows offset in t, a child of block, into a new block. Trailing space stays
// off the first and leading space off the second.
func (q *question) splitAt(block gast.Node, t *gast.Text, offset int) gast.Node {
	rest := gast.NewTextBlock()
	if t.NextSibling() != nil {
		moveFrom(t.NextSibling(), rest)
	}
	if offset < t.Segment.Len() {
		tail := gast.NewTextSegment(t.Segment.WithStart(t.Segment.Start + offset))
		tail.SetSoftLineBreak(t.SoftLineBreak())
		tail.SetHardLineBreak(t.HardLineBreak())
		rest.InsertBefore(rest, rest.FirstChild(), tail)
	}
	t.Segment = t.Segment.WithStop(t.Segment.Start + offset)
	t.Segment = t.Segment.TrimRightSpace(q.src)
	t.SetSoftLineBreak(false)
	t.SetHardLineBreak(false)
	if t.Segment.Len() == 0 {
		block.RemoveChild(block, t)
	}
	q.cut(rest, 0)
	return rest
}

// splitSentence leaves a block its first sentence, without the period, and returns the rest. A
// sentence doesn't end inside code, quotes or parentheses.
func (q *question) splitSentence(block gast.Node) gast.Node {
	depth, quoted := 0, false
	for c := block.FirstChild(); c != nil; c = c.NextSibling() {
		if _, ok := c.(*gast.CodeSpan); ok {
			continue
		}
		for _, t := range leaves(c) {
			if _, ok := t.Parent().(*gast.CodeSpan); ok {
				continue
			}
			for i := t.Segment.Start; i < t.Segment.Stop; i++ {
				switch q.src[i] {
				case '(':
					depth++
				case ')':
					depth = max(0, depth-1)
				case '"':
					quoted = !quoted
				case '.', '!', '?':
					if depth > 0 || !q.endsSentence(i, quoted) {
						continue
					}
					if q.src[i] == '.' && t.Segment.Stop == i+1 {
						t.Segment = t.Segment.WithStop(i)
						if c == gast.Node(t) {
							return q.splitAt(block, t, t.Segment.Len())
						}
					} else if c == gast.Node(t) {
						rest := q.splitAt(block, t, i+1-t.Segment.Start)
						if q.src[i] == '.' {
							t.Segment = t.Segment.WithStop(i)
						}
						return rest
					}
					// The sentence is bold, or ends with bold text or a link: the rest follows that.
					rest := gast.NewTextBlock()
					if c.NextSibling() != nil {
						moveFrom(c.NextSibling(), rest)
						q.cut(rest, 0)
					}
					return rest
				}
			}
		}
	}
	return gast.NewTextBlock()
}

var abbreviationRe = regexp.MustCompile(`(?i)(?:^|[\s(])(?:e\.g|i\.e|etc|vs|cf|approx)$`)

// endsSentence reports whether the mark at i ends a sentence: what follows is the end of the text,
// or space and then something other than a lowercase letter.
func (q *question) endsSentence(i int, quoted bool) bool {
	rest := bytes.TrimLeft(q.src[i+1:], "*_")
	if quoted || (len(rest) > 0 && !bytes.ContainsRune([]byte(" \t\r\n"), rune(rest[0]))) {
		return false
	}
	if abbreviationRe.Match(q.src[max(0, i-8):i]) {
		return false
	}
	rest = bytes.TrimSpace(rest)
	return len(rest) == 0 || rest[0] < 'a' || rest[0] > 'z'
}

// splitCost cuts a block before "Cost:" and returns what's after it, or nil if it has none.
func (q *question) splitCost(block gast.Node) gast.Node {
	for c := block.FirstChild(); c != nil; c = c.NextSibling() {
		t, ok := c.(*gast.Text)
		if !ok {
			continue
		}
		if m := costRe.FindIndex(t.Value(q.src)); m != nil {
			rest := q.splitAt(block, t, m[0])
			q.cut(rest, len("Cost:"))
			return rest
		}
	}
	return nil
}

// thens gives each option what happens in the example if it's picked, or reports false if the list
// names other options.
func (q *question) thens(l *gast.List, keys []string) bool {
	for _, k := range keys {
		if !slices.ContainsFunc(q.options, func(o option) bool { return strings.EqualFold(o.key, k) }) {
			return false
		}
	}
	for i, item := 0, l.FirstChild(); item != nil; i, item = i+1, item.NextSibling() {
		first := item.FirstChild()
		q.cut(first, len(optionRe.FindString(q.leading(first))))
		for j := range q.options {
			if strings.EqualFold(q.options[j].key, keys[i]) {
				for n := item.FirstChild(); n != nil; n = item.FirstChild() {
					item.RemoveChild(item, n)
					q.options[j].then = append(q.options[j].then, n)
				}
			}
		}
	}
	return true
}

// html renders blocks.
func (q *question) html(blocks []gast.Node) (string, error) {
	return renderBlocks(pageMD, q.src, blocks)
}

func renderBlocks(md goldmark.Markdown, src []byte, blocks []gast.Node) (string, error) {
	var out bytes.Buffer
	for _, n := range blocks {
		if err := md.Renderer().Render(&out, src, n); err != nil {
			return "", err
		}
		if _, ok := n.(*gast.TextBlock); ok {
			out.WriteByte('\n')
		}
	}
	return strings.TrimSpace(out.String()), nil
}

// fieldHTML renders markdown that isn't part of the plan's own render, such as one field. pages is
// pageBuilder.filePages.
func fieldHTML(src *string, pages map[string]string) (string, error) {
	if src == nil {
		return "", nil
	}
	b := pageBuilder{src: []byte(*src)}
	b.root = pageMD.Parser().Parse(text.NewReader(b.src))
	b.tidy(pages)
	return renderBlocks(pageMD, b.src, []gast.Node{b.root})
}

// fieldInline is fieldHTML for one line of text: no paragraph around it.
func fieldInline(s string, pages map[string]string) (string, error) {
	out, err := fieldHTML(&s, pages)
	if one, ok := strings.CutPrefix(out, "<p>"); ok && strings.Count(out, "<p>") == 1 {
		out = strings.TrimSuffix(one, "</p>")
	}
	return out, err
}

// question is a question in parts. title is its title as HTML.
func (b *pageBuilder) question(bl plan.Blocker, title string) (*PageQuestion, error) {
	q := parseQuestion(deref(bl.Body), b.pages)
	p := &PageQuestion{
		TitleHTML: title, UpdatedAt: b.stamps[bl.ID].UpdatedAt, AskedAt: b.stamps[bl.ID].CreatedAt, ResolvedAt: deref(bl.ResolvedAt),
		Options: []PageOption{}, Recommended: q.recommended, SeeAlso: []PagePassage{}, Holds: []string{},
	}
	var failed error
	html := func(blocks []gast.Node) string {
		s, err := q.html(blocks)
		if err != nil && failed == nil {
			failed = err
		}
		return s
	}
	p.BackgroundHTML, p.MoreHTML = html(q.background), html(q.more)
	p.UndoHTML, p.ExampleHTML = html(q.undo), html(q.example)
	if s := html(q.recommendation); q.recommended == "" || !strings.EqualFold(strings.Trim(plainText(s), ". \n"), q.recommended) {
		p.RecommendationHTML = s
	}
	for _, o := range q.options {
		po := PageOption{Key: o.key, DetailHTML: html(o.detail), CostHTML: html(o.cost), ThenHTML: html(o.then)}
		if o.name != nil {
			po.NameHTML = q.inline(o.name)
		}
		p.Options = append(p.Options, po)
	}
	p.Answer = p.savedAnswer(bl)
	p.Submit = b.submit(bl)
	p.Status, p.Step = b.stamps[bl.ID].Status, b.stamps[bl.ID].Step
	var files *string
	p.LookHTML, files = b.lookAt(bl)
	if bl.SentBack() {
		var err error
		if p.SentBack, p.SentBackHTML, err = b.sentBack(bl); err != nil {
			return nil, err
		}
	}
	var err error
	if p.FilesHTML, err = fieldHTML(files, b.pages); err != nil {
		return nil, err
	}
	if len(q.seeAlso) > 0 {
		var names []string
		for _, n := range q.seeAlso {
			names = append(names, plainText(html([]gast.Node{n})))
		}
		if p.SeeAlso, err = b.passages(strings.Join(names, "; ")); err != nil {
			return nil, err
		}
	}
	for _, id := range b.doc.Holds(bl) {
		held, _ := taskByID(b.doc, id)
		p.Holds = append(p.Holds, held.Slug)
	}
	// Another question can wait on it too. The page lists those with the tasks.
	for _, w := range b.doc.Waits {
		if held, ok := blockerByID(b.doc, string(w.BlockerID)); ok && string(w.BlockingBlockerID) == bl.ID && held.Kind == plan.BlockerQuestion {
			p.Holds = append(p.Holds, held.Slug)
		}
	}
	if p.Replies, err = b.thread(bl); err != nil {
		return nil, err
	}
	return p, failed
}

// passageMax is the most HTML of a passage the page shows beside a question. A longer one is a link.
const passageMax = 8000

// passages finds the headings that a "See also:" line names: "Project Background; Task 1.2".
func (b *pageBuilder) passages(line string) ([]PagePassage, error) {
	type part struct {
		title, anchor string
		blocks        []gast.Node
	}
	var parts []part
	for n := b.root.FirstChild(); n != nil; n = n.NextSibling() {
		h, ok := n.(*gast.Heading)
		if !ok || h.Level < 2 || h.Level > 3 {
			continue
		}
		p := part{title: plainText(b.inline(h)), anchor: b.anchor(h)}
		for c := n.NextSibling(); c != nil; c = c.NextSibling() {
			if next, ok := c.(*gast.Heading); ok && next.Level <= h.Level {
				break
			}
			p.blocks = append(p.blocks, c)
		}
		parts = append(parts, p)
	}
	find := func(name string) *part {
		if strings.HasSuffix(name, ")") {
			name, _, _ = strings.Cut(name, " (") // "Task 1.1 (add it)"
		}
		for i, p := range parts {
			short, _, _ := strings.Cut(p.title, " — ")
			if strings.EqualFold(p.title, name) || strings.EqualFold(short, name) {
				return &parts[i]
			}
		}
		return nil
	}
	out := []PagePassage{}
	add := func(name string) error {
		name = strings.Trim(name, " \n.\"'“”")
		if name == "" {
			return nil
		}
		p := find(name)
		if p == nil {
			out = append(out, PagePassage{Title: name})
			return nil
		}
		s, err := renderBlocks(pageMD, b.src, p.blocks)
		if err != nil {
			return err
		}
		if len(s) > passageMax {
			s = ""
		}
		// The plan itself has these anchors too, and an id can be on a page only once.
		out = append(out, PagePassage{Title: p.title, Href: "#" + p.anchor, HTML: idAttrRe.ReplaceAllString(s, "")})
		return nil
	}
	for _, name := range strings.Split(line, ";") {
		names := []string{name}
		if find(strings.Trim(name, " \n.\"'“”")) == nil { // not one heading with a comma in it
			names = strings.Split(name, ",")
		}
		for _, n := range names {
			if err := add(n); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// sentBack is what the user sent a question or action back for: OptionClarify, "changes" or OptionOther, and their note.
func (b *pageBuilder) sentBack(bl plan.Blocker) (string, string, error) {
	what, note := OptionClarify, *bl.Outcome
	switch {
	case plan.IsOther(note):
		what, note = OptionOther, strings.TrimPrefix(note, plan.MarkOther)
	case strings.HasPrefix(note, plan.MarkClarify):
		note = strings.TrimPrefix(note, plan.MarkClarify)
	default:
		what, note = "changes", strings.TrimPrefix(note, plan.MarkChanges)
	}
	s, err := fieldInline(strings.TrimSpace(note), b.pages)
	return what, s, err
}

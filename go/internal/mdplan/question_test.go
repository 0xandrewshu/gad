package mdplan

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gad/internal/plan"
)

// questionPage is a plan with one decision, 1.1B, whose Design is design.
func questionPage(t *testing.T, design string) *PageQuestion {
	t.Helper()
	src := strings.NewReplacer(
		"| 1.2 | No entry |", "| 1.1B | **Decision:** Keep `it`? | ⬜ TODO | High | |\n| 1.2 | No entry |",
		"## Work Log\n", "### Task 1.1B — Keep it?\n\n**Design**: "+design+"\n**Relevant files**: `a.go`\n\n## Work Log\n",
		"| 1.2 | user | user | say yes | open |", "| 1.2 | 1.1B | task | | open |",
	).Replace(pagePlan)
	q := pageOf(t, src).Phases[0].Tasks[1].Question
	if q == nil {
		t.Fatal("no question")
	}
	return q
}

func (q PageQuestion) shape() string {
	s := fmt.Sprintf("background: %s\n", q.BackgroundHTML)
	for _, o := range q.Options {
		s += fmt.Sprintf("%s|%s|%s|%s|%s\n", o.Key, o.NameHTML, o.DetailHTML, o.CostHTML, o.ThenHTML)
	}
	for _, p := range [][2]string{{"more", q.MoreHTML}, {"recommended", q.Recommended}, {"why", q.RecommendationHTML}, {"undo", q.UndoHTML}, {"example", q.ExampleHTML}} {
		if p[1] != "" {
			s += p[0] + ": " + p[1] + "\n"
		}
	}
	return s
}

func TestQuestion(t *testing.T) {
	for _, tc := range []struct{ name, design, want string }{
		{
			"everything", "The pages move.\nSee *this*.\n\nMore.\n\n- A: Keep `a. B` (e.g. x. Y). It works. Cost: a step.\n\n  Two steps.\n- B: Drop them.\n\n" +
				"B needs A.\n\nRecommendation: A, because\nit works.\nCan it be undone: yes.\n\nExample: say you open it.\n\n- A: It opens.\n- B: It doesn't.\n\nSee also: Task 1.1",
			"background: <p>The pages move.\nSee <em>this</em>.</p>\n<p>More.</p>\n" +
				"A|Keep <code>a. B</code> (e.g. x. Y)|It works.|a step.\n<p>Two steps.</p>|It opens.\nB|Drop them|||It doesn't.\n" +
				"more: <p>B needs A.</p>\nrecommended: A\nwhy: <p>A, because\nit works.</p>\nundo: <p>yes.</p>\nexample: <p>say you open it.</p>\n",
		},
		{
			"approval", "Look.\n\n- Approve: it starts.\n- Request changes: say what.\n\nCan it be undone: cheaply.",
			"background: <p>Look.</p>\nApprove||it starts.||\nRequest changes||say what.||\nundo: <p>cheaply.</p>\n",
		},
		{"just the letter", "Why.\n\n- A: Yes.\n- B: No.\n\nRecommendation: B.", "background: <p>Why.</p>\nA|Yes|||\nB|No|||\nrecommended: B\n"},
		{
			"A is also a word", "Why.\n\n- A: Yes.\n- B: No.\n\nRecommendation: A third way is best.",
			"background: <p>Why.</p>\nA|Yes|||\nB|No|||\nwhy: <p>A third way is best.</p>\n",
		},
		{"no options", "Cut the release:\n\n- Note: it's slow.\n- Run it.\n\n1. One", "background: <p>Cut the release:</p>\n<ul>\n<li>Note: it's slow.</li>\n<li>Run it.</li>\n</ul>\n<ol>\n<li>One</li>\n</ol>\n"},
		{"an option that names another", "Why.\n\n- A: Yes\n- B: A, and more. Cost: both.", "background: <p>Why.</p>\nA|Yes|||\nB|A, and more||both.|\n"},
		{"letters that skip", "Why.\n\n- A: Yes\n- C: No", "background: <p>Why.</p>\n<ul>\n<li>A: Yes</li>\n<li>C: No</li>\n</ul>\n"},
		{
			"bold and other marks", "Why.\n\n- **A:** Yes. Fine.\n- **B: No.** Not *fine*. Cost: `x`\n- C) Use v1.2 of \"it. Now\". Then stop.",
			"background: <p>Why.</p>\nA|Yes|Fine.||\nB|No|Not <em>fine</em>.|<code>x</code>|\nC|Use v1.2 of &quot;it. Now&quot;|Then stop.||\n",
		},
		{
			"HTML", "Is <b>it</b>?\n\n- A: <script>alert(1)</script>. [x](javascript:alert(1))\n- B: <img src=x onerror=alert(1)>",
			"background: <p>Is &lt;b&gt;it&lt;/b&gt;?</p>\nA|&lt;script&gt;alert(1)&lt;/script&gt;|<a href=\"\">x</a>||\nB|&lt;img src=x onerror=alert(1)&gt;|||\n",
		},
		{"code that looks like a label", "Why.\n\n```\nRecommendation: A\n- A: x\n```\n\n- A: One\n- B: `Cost: none`. Two", "background: <p>Why.</p>\n<pre><code>Recommendation: A\n- A: x\n</code></pre>\nA|One|||\nB|<code>Cost: none</code>|Two||\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := questionPage(t, tc.design)
			if got := q.shape(); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			if q.TitleHTML != "Keep <code>it</code>?" || q.FilesHTML != "<p><code>a.go</code></p>" || strings.Join(q.Holds, " ") != "1.2" {
				t.Errorf("title %q, files %q, holds %v", q.TitleHTML, q.FilesHTML, q.Holds)
			}
		})
	}
}

func TestQuestionSeeAlso(t *testing.T) {
	q := questionPage(t, "Why.\n\nSee also: Task 1.1 (add it), `work log`; Nowhere")
	if len(q.SeeAlso) != 3 {
		t.Fatalf("%+v", q.SeeAlso)
	}
	if p := q.SeeAlso[0]; p.Title != "Task 1.1 — add it" || p.Href != "#breakdown_task_1.1" || !strings.Contains(p.HTML, "<strong>Design</strong>: one") {
		t.Errorf("%+v", p)
	}
	if p := q.SeeAlso[1]; p.Title != "Work Log" || !strings.Contains(p.HTML, "Both, <br> together.") || strings.Contains(p.HTML, " id=") {
		t.Errorf("%+v", p)
	}
	if p := q.SeeAlso[2]; p != (PagePassage{Title: "Nowhere"}) {
		t.Errorf("%+v", p)
	}
}

// TestQuestionRepoPlans: every word of every real decision's Design is in one of its parts.
func TestQuestionRepoPlans(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/plans/repo/20*.md")
	words := regexp.MustCompile(`[\p{L}\p{N}]+`)
	n := 0
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, _, err := parseOpts(src, "demo", plan.NewID, true)
		if err != nil {
			t.Fatal(err)
		}
		doc.DeriveSlugs()
		p, err := NewPage(doc, nil, nil, allHere)
		if err != nil {
			t.Fatal(err)
		}
		designs := map[string]*string{}
		for _, task := range doc.Tasks {
			designs[task.Slug] = task.Design
		}
		for _, ph := range p.Phases {
			for _, task := range ph.Tasks {
				q := task.Question
				if q == nil || designs[task.Slug] == nil {
					continue
				}
				n++
				sent := q.BackgroundHTML + " " + q.MoreHTML + " " + q.Recommended + " " + q.RecommendationHTML + " " + q.UndoHTML + " " + q.ExampleHTML
				for _, o := range q.Options {
					sent += " " + o.Key + " " + o.NameHTML + " " + o.DetailHTML + " " + o.CostHTML + " " + o.ThenHTML
				}
				for _, o := range q.Options {
					if o.ThenHTML != "" {
						sent += " " + o.Key // the option is named again in the example's list
					}
				}
				for _, s := range q.SeeAlso {
					sent += " " + s.Title
				}
				have := map[string]int{"Cost": len(q.Options), "Recommendation": 1, "Can": 1, "it": 1, "be": 1, "undone": 1, "Example": 1, "See": 1, "also": 1}
				for _, w := range words.FindAllString(plainText(sent), -1) {
					have[w]++
				}
				whole, err := fieldHTML(designs[task.Slug], nil)
				if err != nil {
					t.Fatal(err)
				}
				for _, w := range words.FindAllString(plainText(whole), -1) {
					if have[w]--; have[w] < 0 {
						t.Errorf("%s %s: %q is missing", filepath.Base(f), task.Slug, w)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Error("no decisions found")
	}
}

// TestQuestionRules: the rules that gad gives an agent are the ones in the skill.
func TestQuestionRules(t *testing.T) {
	b, err := os.ReadFile("../../../.claude/skills/plan-create/plan-conventions.md")
	if err != nil {
		t.Fatal(err)
	}
	if QuestionRules == "" || !strings.Contains(string(b), QuestionRules) {
		t.Error("question_rules.md isn't the Design rule of plan-conventions.md (Decisions) anymore: copy it again")
	}
}

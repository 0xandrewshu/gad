package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goodQuestion is one that nothing is wrong with.
const goodQuestion = "It's slow.\\n\\n- A: Keep it. Cost: time.\\n- B: Drop it. Cost: work.\\n\\nRecommendation: A, it's small."

// TestBadQuestionRefused: an agent can't file a question or action that the user
// couldn't answer as it's written. The message says how to write it, nothing is saved, and --dry-run says the same. The
// user's own is saved, with a warning.
func TestBadQuestionRefused(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, kind, body, want string }{
		{"no body", "user_question", "", "the question has no body"},
		{"one option", "user_question", "Why.\n\n- A: Keep it.\n\nRecommendation: A.", `has only one option: write each as its own list item, "- A: <option>. Cost: <cost>"`},
		{"no options", "user_question", "Why.\n\n1. Yes\n2. No\n\nRecommendation: 1.", "has no options that gad can read"},
		{"joined", "user_question", "Two:\n\n- one\n- two\n\n- A: Yes.\n- B: No.\n\nRecommendation: A.", "Put a line of text between them"},
		{"two decisions", "user_question", "Why.\n\n- A: Yes.\n- B: No.\n\nAnd?\n\n- A: Red.\n- B: Blue.\n\nRecommendation: A.", "file a question for each"},
		{"no recommendation", "user_question", "Why.\n\n- A: Yes.\n- B: No.", `end with "Recommendation: A, because …"`},
		{"nothing to approve", "user_question", "Is it fine?\n\n- Approve: go.\n- Request changes: say what.", "An artifact has to be saved first"},
		{"no steps", "user_action", "", "the action has no steps"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			u := newUndoDB(t)
			in := map[string]any{"kind": c.kind, "title": "Keep it?", "holds": []string{"p:1.3"}}
			if c.body != "" {
				in["body"] = c.body
			}
			body, _ := json.Marshal(in)
			before := u.run("a", "plans", "get", "--json", "p")
			want := "gad: <argument>: blockers[0] (null): the "
			for _, args := range [][]string{{"blockers", "create", string(body)}, {"blockers", "create", string(body), "--dry-run"}} {
				u.refuses("a", c.want, args...)
				u.refuses("a", want, args...)
			}
			if u.run("a", "plans", "get", "--json", "p") != before {
				t.Error("a refused question changed the plan")
			}
			code, _, stderr := u.try("human", "blockers", "create", string(body))
			if code != ExitOK || !strings.Contains(stderr, "gad: warning: p B1: the ") || !strings.Contains(stderr, c.want) {
				t.Errorf("the user's own: exit %d, %s", code, stderr)
			}
		})
	}
	u := newUndoDB(t)
	// The item that's wrong is named, and the good one beside it isn't saved either.
	u.refuses("a", "blockers[1] (null): the question has no body", "blockers", "create",
		`{"blockers":[{"kind":"user_question","title":"Keep it?","plan_id":"p","body":"`+goodQuestion+`"},{"kind":"user_question","title":"Why?","plan_id":"p"}]}`)
	if got := u.run("a", "blockers", "list", "p"); strings.Contains(got, "Keep it?") {
		t.Error("half of a bulk create was saved")
	}
	// What may be fine is saved, with a warning.
	if code, _, stderr := u.try("a", "blockers", "create", `{"kind":"user_question","title":"What's it called?","plan_id":"p","body":"It needs a name."}`); code != ExitOK || !strings.Contains(stderr, "has no options, so the user has to write") {
		t.Errorf("a warning: exit %d, %s", code, stderr)
	}
}

// TestBadQuestionInAPlan: so for one in a plan's markdown or JSON, when it's new. A plan that has an old one still
// saves.
func TestBadQuestionInAPlan(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	entry := func(number, body string) string {
		return "\n### " + number + " — Keep it?\n\n**Kind**: user_question\n**State**: open\n\n" + body
	}
	const bad = "Why.\n\n- A: Yes.\n- B: No.\n"
	push := func(session, name string) (int, string) {
		t.Helper()
		code, _, stderr := u.try(session, "sync", "push", filepath.Join(u.dir, name))
		return code, stderr
	}
	file := filepath.Join(u.dir, "p.md")
	u.run("a", "sync", "pull", "p", "--dir", u.dir)
	addTo := func(text string) {
		t.Helper()
		src := readFile(t, file)
		i := strings.Index(src, "\n## Links")
		if i < 0 {
			t.Fatalf("no Links section:\n%s", src)
		}
		if err := os.WriteFile(file, []byte(src[:i]+text+src[i:]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	addTo(entry("B1", bad))
	if code, stderr := push("a", "p.md"); code != ExitError || !strings.Contains(stderr, "p.md: B1 (Keep it?): the question has options and no recommendation") {
		t.Errorf("a push: exit %d, %s", code, stderr)
	}
	// The user's own is saved, and then an agent's later push of the plan is too.
	if code, stderr := push("human", "p.md"); code != ExitOK || !strings.Contains(stderr, "no recommendation") {
		t.Errorf("the user's push: exit %d, %s", code, stderr)
	}
	editFile(t, file, "| A |", "| A, edited |")
	if code, stderr := push("a", "p.md"); code != ExitOK || strings.Contains(stderr, "no recommendation") {
		t.Errorf("a plan with an old one: exit %d, %s", code, stderr)
	}
	// plans create, from markdown and from JSON, with the same words.
	made := strings.ReplaceAll(u.run("a", "plans", "get", "--json", "p"), "\n", " ")
	u2 := newUndoDB(t)
	u2.run("human", "plans", "delete", "p")
	if code, _, stderr := u2.try("a", "plans", "create", made); code != ExitError || !strings.Contains(stderr, "B1 (Keep it?): the question has options and no recommendation") {
		t.Errorf("plans create: exit %d, %s", code, stderr)
	}
	if code, _, stderr := u2.try("human", "plans", "create", made); code != ExitOK {
		t.Errorf("the user's plans create: exit %d, %s", code, stderr)
	}
}

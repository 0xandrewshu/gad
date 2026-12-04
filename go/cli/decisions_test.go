package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// One call adds a task and the decision it waits on; the answer, saved with the status, lets the
// tasks it held start.
func TestDecisions(t *testing.T) {
	db := storedDB(t)
	run := func(args ...string) string { t.Helper(); return mustRun(t, append(args, "--db", db)...) }

	// The decision comes first and names a task the same body adds after it, and a stored one.
	made := decodeTasks(t, run("tasks", "create", `{"tasks": [
		{"kind": "decision", "phase_id": "`+phase2BID+`", "title": "Keep old URLs?", "priority": "high", "design": "**Options:** A or B", "blocks": ["2B.9", "`+task2B1ID+`"]},
		{"phase_id": "`+phase2BID+`", "slug": "2B.9", "title": "Move the pages"}]}`))
	if len(made) != 2 || made[0].Kind != plan.KindDecision || made[0].Status != plan.StatusTodo ||
		made[1].Kind != plan.KindTask || made[1].Status != plan.StatusBlocked {
		t.Fatalf("created %+v", made)
	}
	d := made[0]

	n := nextOf(t, run("tasks", "next", basicID))
	why := map[string]string{}
	for _, s := range n.Skipped {
		why[s.Task.Slug] = s.Reason
	}
	if nextSlug(n) != "1.2" || why[d.Slug] != "decision" || why["2B.9"] != "blocked" || why["2B.1"] != "blocked" {
		t.Fatalf("next %s, skipped %v", nextSlug(n), why)
	}

	// In the Task List by default, and by kind; never ready work.
	if got := taskSlugs(t, run("tasks", "list", basicID, "--kind", "decision")); got != d.Slug {
		t.Errorf("--kind decision: %s", got)
	}
	all := strings.Fields(taskSlugs(t, run("tasks", "list", basicID)))
	ready := strings.Fields(taskSlugs(t, run("tasks", "list", basicID, "--ready")))
	if !slices.Contains(all, d.Slug) || !slices.Contains(all, "2B.9") || slices.Contains(ready, d.Slug) {
		t.Errorf("list %v, ready %v", all, ready)
	}

	code, _, stderr := runWithIDs("", plan.NewID, "tasks", "update", d.ID, `{"status": "completed"}`, "--db", db)
	if code != ExitError || !strings.Contains(stderr, "a completed decision needs its answer in comments") {
		t.Errorf("completed with no answer: exit %d, %s", code, stderr)
	}
	run("tasks", "update", d.ID, `{"status": "completed", "comments": "Keep them, as redirects"}`)
	for _, id := range []string{made[1].ID, task2B1ID} {
		if got := decodeTask(t, run("tasks", "get", id)); got.Status != plan.StatusTodo {
			t.Errorf("%s is %s after the answer", got.Slug, got.Status)
		}
	}

	// A task and a decision turn into each other in place.
	got := decodeTask(t, run("tasks", "update", made[1].ID, `{"kind": "decision"}`))
	if got.Kind != plan.KindDecision || got.Slug != "2B.9" || string(got.PhaseID) != phase2BID {
		t.Errorf("task to decision: %+v", got)
	}
}

func TestBlocksRefusals(t *testing.T) {
	db := storedDB(t)
	before := mustRun(t, "plans", "get", basicID, "--db", db)
	for _, c := range []struct{ name, blocks, want string }{
		{"unknown", `["9.9"]`, "blocks: no task 9.9 in plan basic"},
		{"itself", `["2B.8"]`, "blocks: 2B.8 is this task"},
		{"twice", `["1.2", "` + task12ID + `"]`, "is named twice"},
		{"not a list", `"1.2"`, "blocks: got string, want array"},
		{"null", `null`, "blocks: got null, want array"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, f := range []string{`%`, `{"tasks": [%]}`} {
				body := strings.ReplaceAll(f, "%", `{"phase_id": "`+phase2BID+`", "slug": "2B.8", "title": "x", "blocks": `+c.blocks+`}`)
				code, _, stderr := runWithIDs("", plan.NewID, "tasks", "create", body, "--db", db)
				if code != ExitError || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "tasks[0]") {
					t.Errorf("exit %d: %s", code, stderr)
				}
			}
		})
	}
	if after := mustRun(t, "plans", "get", basicID, "--db", db); after != before {
		t.Error("a refused create changed the plan")
	}
}

// Agents also write decisions as rows in the plan's markdown: one push stores the question and
// what it holds up, and the file comes back the same.
func TestDecisionMarkdown(t *testing.T) {
	db := storedDB(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "basic.md")
	mustRun(t, "sync", "pull", basicID, "--dir", dir, "--db", db)
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(src), "\n"), "\n")
	var out []string
	for _, l := range lines {
		out = append(out, l)
		if strings.HasPrefix(l, "| 1.2 |") {
			out = append(out, "| 1.3 | **Decision:** Keep old \\| new URLs? | ⬜ TODO | High | |")
		}
		if strings.HasPrefix(l, "|------|----------|------|") {
			out = append(out, "| 2B.1 | 1.3 | task | | open |")
		}
	}
	if err := os.WriteFile(file, []byte(strings.Join(out, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "sync", "push", file, "--db", db)
	got := decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--kind", "decision", "--db", db))
	if len(got) != 1 || got[0].Title != "Keep old | new URLs?" || got[0].Slug != "1.3" {
		t.Fatalf("decisions %+v", got)
	}
	if b := decodeTask(t, mustRun(t, "tasks", "get", task2B1ID, "--db", db)); b.Status != plan.StatusBlocked {
		t.Errorf("2B.1 is %s", b.Status)
	}
	first, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(first), "| 1.3 | **Decision:** Keep old \\| new URLs? | ⬜ TODO | High |") {
		t.Errorf("rendered:\n%s", first)
	}
	mustRun(t, "sync", "push", file, "--db", db)
	if again, _ := os.ReadFile(file); string(again) != string(first) {
		t.Error("a second push changed the file")
	}
}

// A field that wouldn't read back from the plan's markdown is refused when it's written, since the
// next sync push of the pulled file would fail.
func TestFieldsThatDontReadBack(t *testing.T) {
	db := storedDB(t)
	for _, args := range [][]string{
		{"tasks", "create", `{"kind": "decision", "phase_id": "` + phase2BID + `", "title": "Q?", "design": "Why.\n\n**Options:**\n- A"}`},
		{"tasks", "update", task2B1ID, `{"design": "Why.\n\n**Options:**\n- A"}`},
	} {
		code, _, stderr := runWithIDs("", plan.NewID, append(args, "--db", db)...)
		if code != ExitError || !strings.Contains(stderr, `design: line 3 starts with a bold label ("**Options:**")`) {
			t.Errorf("%s: exit %d, %s", args[1], code, stderr)
		}
	}
}

// An answer that reads like a dependency is still the answer: pushing the plan's file keeps it.
func TestDecisionAnswerKept(t *testing.T) {
	for _, answer := range []string{"Replaced by 1.2", "Waits on 1.2; then ask again"} {
		md, db := syncDir(t)
		editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** Which? | ✅ Completed | High | "+answer+" |\n| 1.2 | Second |")
		f, _ := pushOK(t, md, db)
		got := decodeTask(t, mustRun(t, "tasks", "get", f.Slug+":1.3", "--db", db))
		if got.Comments == nil || *got.Comments != answer {
			t.Errorf("answer %q stored as %v", answer, got.Comments)
		}
		// A plan from before the two tables: drafting them leaves the answer alone.
		src := readFile(t, md)
		old, err := mdplan.WithDraft([]byte(src[:strings.Index(src, "## Blockers")]), f.Slug)
		if err != nil || !strings.Contains(string(old), "| "+answer+" ") {
			t.Errorf("drafted: %v\n%s", err, old)
		}
	}
}

// One that waits on something can be sent back too, and is offered while it waits.
func TestWaitingDecisionSentBack(t *testing.T) {
	md, db := syncDir(t)
	editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** Which? | ⬜ TODO | High | |\n| 1.2 | Second |")
	f, _ := pushOK(t, md, db)
	id := func(slug string) string {
		return decodeTask(t, mustRun(t, "tasks", "get", f.Slug+":"+slug, "--db", db)).ID
	}
	mustRun(t, "blockers", "create", `{"task_id": "`+id("1.3")+`", "kind": "user", "title": "say yes"}`, "--db", db)
	mustRun(t, "tasks", "update", f.Slug+":1.1", `{"status": "completed"}`, "--db", db)
	mustRun(t, "tasks", "update", f.Slug+":1.3", `{"comments": "Clarify: what?"}`, "--db", db)
	_, out, stderr := runWithIDs("", plan.NewID, "tasks", "next", f.Slug, "--db", db)
	if n := nextOf(t, out); nextSlug(n) != "1.3" || n.Task.Status != plan.StatusBlocked || !strings.Contains(stderr, "leave its status as it is (🚫)") {
		t.Errorf("next: %s, %s", out, stderr)
	}
	if got := taskSlugs(t, mustRun(t, "tasks", "list", f.Slug, "--ready", "--db", db)); !strings.Contains(got, "1.3") {
		t.Errorf("ready: %s", got)
	}
	mustRun(t, "tasks", "update", f.Slug+":1.3", `{"comments": null}`, "--db", db)
	if _, out, _ := runWithIDs("", plan.NewID, "tasks", "next", f.Slug, "--db", db); nextSlug(nextOf(t, out)) == "1.3" {
		t.Errorf("after the rewrite: %s", out)
	}
}

// A decision that the user sent back is an agent's to work on: tasks next picks it by priority, and
// --ready lists it, until its comments are empty again. The mark survives a pull and a push.
func TestDecisionSentBack(t *testing.T) {
	for _, mark := range []string{"Clarify: what is it? Waits on 1.2", "Request changes: Replaced by 1.2"} {
		md, db := syncDir(t)
		editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** Which? | ⬜ TODO | High | |\n| 1.2 | Second |")
		f, _ := pushOK(t, md, db)
		ref := f.Slug + ":1.3"
		mustRun(t, "tasks", "update", f.Slug+":1.1", `{"status": "completed"}`, "--db", db)
		state := func() (next string, ready bool, stderr string) {
			t.Helper()
			_, out, stderr := runWithIDs("", plan.NewID, "tasks", "next", f.Slug, "--db", db)
			return nextSlug(nextOf(t, out)), slices.Contains(strings.Fields(taskSlugs(t, mustRun(t, "tasks", "list", f.Slug, "--ready", "--db", db))), "1.3"), stderr
		}
		if next, ready, _ := state(); next == "1.3" || ready {
			t.Errorf("before: next %s, ready %v", next, ready)
		}
		mustRun(t, "tasks", "update", ref, `{"comments": "`+mark+`"}`, "--db", db)
		mustRun(t, "sync", "pull", f.Slug, "--dir", filepath.Dir(md), "--db", db)
		editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
		pushOK(t, md, db)
		if got := decodeTask(t, mustRun(t, "tasks", "get", ref, "--db", db)); got.Comments == nil || *got.Comments != mark {
			t.Errorf("after a pull and a push: %v", got.Comments)
		}
		if next, ready, stderr := state(); next != "1.3" || !ready || !strings.Contains(stderr, "1.3: the user sent this question back") {
			t.Errorf("sent back: next %s, ready %v, %s", next, ready, stderr)
		}
		mustRun(t, "tasks", "update", ref, `{"comments": null}`, "--db", db)
		if next, ready, _ := state(); next == "1.3" || ready {
			t.Errorf("asked again: next %s, ready %v", next, ready)
		}
	}
}

// A question that isn't written as a choice is saved, with a warning that names it.
func TestQuestionWarnings(t *testing.T) {
	db := storedDB(t)
	ask := func(design string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"kind": "decision", "phase_id": phase2BID, "title": "Q?", "design": design})
		code, out, stderr := runWithIDs("", plan.NewID, "tasks", "create", string(body), "--db", db)
		if code != ExitOK || !strings.Contains(out, `"title": "Q?"`) {
			t.Fatalf("exit %d, %s", code, stderr)
		}
		return stderr
	}
	for design, want := range map[string]string{
		"- A: Yes\n- B: No\n\nRecommendation: A.":                                 "has no background before its options",
		"Why.\n\n- A: Yes\n\nRecommendation: A.":                                  "has only one option",
		"Why.\n\n- A: Yes\n- B: No":                                               "has options and no recommendation",
		"Why.\n\n1. Yes\n2. No\n\nRecommendation: 1.":                             "has a recommendation and no options that gad can read",
		"Why.\n\n- A: Yes\n- B: No\n\nRecommendation: A.":                         "",
		"Look at it.\n\n- Approve: go.\n- Request changes: say so.":               "links nothing to look at",
		"Look at [it](notes/x.md).\n\n- Approve: go.\n- Request changes: say so.": "",
		"Cut the release:\n\n1. Run it.\n2. Say how it went.":                     "",
	} {
		if got := ask(design); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", design, got, want)
		}
	}

	// On an update only when the question changes, and never once it's answered.
	bad := decodeTasks(t, mustRun(t, "tasks", "list", basicID, "--kind", "decision", "--db", db))[0].ID
	for _, tc := range []struct {
		body string
		warn bool
	}{{`{"priority": "low"}`, false}, {`{"design": "- A: Yes"}`, true}, {`{"status": "completed", "comments": "A", "design": "- A: No"}`, false}} {
		if code, _, stderr := runWithIDs("", plan.NewID, "tasks", "update", bad, tc.body, "--db", db); code != ExitOK || strings.Contains(stderr, "the question has") != tc.warn {
			t.Errorf("update %s: exit %d, %q", tc.body, code, stderr)
		}
	}
}

// sync push warns about a question when it's new or changed, and plans validate about every open one.
func TestQuestionWarningsMarkdown(t *testing.T) {
	md, db := syncDir(t)
	editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** Which? | ⬜ TODO | High | |\n| 1.2 | Second |")
	if _, stderr := pushOK(t, md, db); !strings.Contains(stderr, "1.3: the question has no design") {
		t.Errorf("new: %q", stderr)
	}
	editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
	if _, stderr := pushOK(t, md, db); strings.Contains(stderr, "the question") {
		t.Errorf("unchanged: %q", stderr)
	}
	out := mustRun(t, "plans", "validate", md)
	if !strings.Contains(out, "1.3: the question has no design") {
		t.Errorf("validate: %s", out)
	}
}

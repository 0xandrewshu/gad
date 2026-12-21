package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// A question holds up the tasks that need the answer, and the answer lets them start.
func TestQuestions(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	run := func(args ...string) string { t.Helper(); return mustRun(t, append(args, "--db", db)...) }

	made := decodeTask(t, run("tasks", "create", `{"phase_id": "`+phase2BID+`", "slug": "2B.9", "title": "Move the pages"}`))
	q := blockerOf(t, run("blockers", "create", `{"kind": "user_question", "title": "Keep old URLs?", "holds": ["`+made.ID+`", "`+task2B1ID+`"],
		"body": "Why.\n\n- A: Keep them.\n- B: Drop them.\n\nRecommendation: A."}`))
	if q.Kind != plan.BlockerQuestion || q.Slug != "B1" || !q.Open || len(q.Holds) != 2 {
		t.Fatalf("created %+v", q)
	}
	n := nextOf(t, run("tasks", "next", basicID))
	why := map[string]string{}
	for _, s := range n.Skipped {
		why[s.Task.Slug] = s.Reason
	}
	if nextSlug(n) != "1.2" || n.Question != nil || why["2B.9"] != "blocked" || why["2B.1"] != "blocked" {
		t.Fatalf("next %s, skipped %v", nextSlug(n), why)
	}

	for _, body := range []string{`{"kind": "decision", "phase_id": "` + phase2BID + `", "title": "Q?"}`, `{"phase_id": "` + phase2BID + `", "title": "x", "kind": "question"}`} {
		code, _, stderr := runWithIDs("", plan.NewID, "tasks", "create", body, "--db", db)
		if code != ExitError || strings.Contains(body, "decision") != strings.Contains(stderr, "gad blockers create with kind user_question") {
			t.Errorf("%s: exit %d, %s", body, code, stderr)
		}
	}
	code, _, stderr := runWithIDs("", plan.NewID, "blockers", "update", q.ID, `{"resolved_at": "2026-12-04T09:00:00Z"}`, "--db", db)
	if code != ExitError || !strings.Contains(stderr, "needs its answer in outcome") {
		t.Errorf("resolved with no answer: exit %d, %s", code, stderr)
	}
	run("blockers", "update", q.ID, `{"outcome": "Keep them, as redirects", "review": "Read the routes."}`)
	for _, id := range []string{made.ID, task2B1ID} {
		if got := decodeTask(t, run("tasks", "get", id)); got.Status != plan.StatusTodo {
			t.Errorf("%s is %s after the answer", got.Slug, got.Status)
		}
	}
	// The answer is on the question, so no Work Log says it again.
	if notes := run("notes", "list", basicID, "--kind", "log"); strings.Contains(notes, "Keep them, as redirects") {
		t.Errorf("logged: %s", notes)
	}
	// Asking it again holds them up again.
	run("blockers", "update", q.ID, `{"resolved_at": null}`)
	if got := decodeTask(t, run("tasks", "get", made.ID)); got.Status != plan.StatusBlocked {
		t.Errorf("%s is %s after asking again", got.Slug, got.Status)
	}
}

func TestBlocksRefusals(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	before := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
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
	if after := mustRun(t, "plans", "get", "--json", basicID, "--db", db); after != before {
		t.Error("a refused create changed the plan")
	}
}

// oldQuestion puts a question where a file from before questions were blockers had it, in the Task List.
func oldQuestion(t *testing.T, md, row string) {
	t.Helper()
	editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** "+row+" |\n| 1.2 | Second |")
}

// getQuestion is the plan's blocker 1.3 as `blockers get` prints it.
func getQuestion(t *testing.T, slug, db string) plan.StoredBlocker {
	t.Helper()
	return blockerOf(t, mustRun(t, "blockers", "get", slug+":1.3", "--db", db))
}

// A file from before questions were blockers still has them in its Task List: one push stores the question and what it
// holds up, under its number, and writes the file the new way.
func TestOldDecisionMarkdown(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "basic.md")
	mustRun(t, "sync", "pull", basicID, "--dir", dir, "--db", db)
	lines := strings.Split(strings.TrimRight(readFile(t, file), "\n"), "\n")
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
	got := getQuestion(t, "basic", db)
	if got.Title != "Keep old | new URLs?" || got.Kind != plan.BlockerQuestion || !got.Open || len(got.Holds) != 1 {
		t.Fatalf("question %+v", got)
	}
	if b := decodeTask(t, mustRun(t, "tasks", "get", task2B1ID, "--db", db)); b.Status != plan.StatusBlocked {
		t.Errorf("2B.1 is %s", b.Status)
	}
	first := readFile(t, file)
	if strings.Contains(first, "**Decision:**") || !strings.Contains(first, "### 1.3 — Keep old | new URLs?") || !strings.Contains(first, "**Holds up**: 2B.1") {
		t.Errorf("rendered:\n%s", first)
	}
	mustRun(t, "sync", "push", file, "--db", db)
	if readFile(t, file) != first {
		t.Error("a second push changed the file")
	}
	// A task can wait on it by that number, and can't have it.
	made := decodeTask(t, mustRun(t, "tasks", "create", `{"phase_id": "`+phase2BID+`", "title": "Later"}`, "--db", db))
	mustRun(t, "blockers", "update", "basic:1.3", `{"holds": ["`+made.ID+`"]}`, "--db", db)
	if code, _, stderr := runWithIDs("", plan.NewID, "tasks", "create", `{"phase_id": "`+phase2BID+`", "slug": "1.3", "title": "x"}`, "--db", db); code != ExitError || !strings.Contains(stderr, "1.3") {
		t.Errorf("a task with its number: exit %d, %s", code, stderr)
	}
}

// A field that wouldn't read back from the plan's markdown is refused when it's written, since the
// next sync push of the pulled file would fail.
func TestFieldsThatDontReadBack(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	for _, args := range [][]string{
		{"tasks", "create", `{"phase_id": "` + phase2BID + `", "title": "Q?", "design": "Why.\n\n**Options:**\n- A"}`},
		{"tasks", "update", task2B1ID, `{"design": "Why.\n\n**Options:**\n- A"}`},
	} {
		code, _, stderr := runWithIDs("", plan.NewID, append(args, "--db", db)...)
		if code != ExitError || !strings.Contains(stderr, `design: line 3 starts with a bold label ("**Options:**")`) {
			t.Errorf("%s: exit %d, %s", args[1], code, stderr)
		}
	}
}

// An answer that reads like a dependency is still the answer: pushing the plan's file keeps it.
func TestOldAnswerKept(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"Replaced by 1.2", "Waits on 1.2; then ask again"} {
		md, db := syncDir(t)
		oldQuestion(t, md, "Which? | ✅ Completed | High | "+answer)
		f, _ := pushOK(t, md, db)
		if got := getQuestion(t, f.Slug, db); got.Outcome == nil || *got.Outcome != answer || got.Open {
			t.Errorf("answer %q stored as %+v", answer, got)
		}
		// A plan from before the two tables: drafting them leaves the answer alone.
		md, _ = syncDir(t)
		oldQuestion(t, md, "Which? | ✅ Completed | High | "+answer)
		src := readFile(t, md)
		old, err := mdplan.WithDraft([]byte(src[:strings.Index(src, "## Blockers")]), f.Slug)
		if err != nil || !strings.Contains(string(old), "| "+answer+" ") {
			t.Errorf("drafted: %v\n%s", err, old)
		}
	}
}

// A question that the user sent back is an agent's to work on, also while it waits: tasks next gives it before the
// tasks that haven't started, until its outcome is empty again. The mark survives a pull and a push.
func TestQuestionSentBack(t *testing.T) {
	t.Parallel()
	for _, mark := range []string{"Clarify: what is it? Waits on 1.2", "Request changes: Replaced by 1.2"} {
		md, db := syncDir(t)
		oldQuestion(t, md, "Which? | ⬜ TODO | High | ")
		f, _ := pushOK(t, md, db)
		ref := f.Slug + ":1.3"
		mustRun(t, "blockers", "update", ref, `{"waits_on": ["1.2"]}`, "--db", db)
		state := func() (question string, stderr string) {
			t.Helper()
			_, out, stderr := runWithIDs("", plan.NewID, "tasks", "next", f.Slug, "--db", db)
			n := nextOf(t, out)
			if (n.Question == nil) == (n.Task == nil) {
				t.Errorf("next: %s", out)
			}
			if n.Question == nil {
				return "", stderr
			}
			return n.Question.Slug, stderr
		}
		mustRun(t, "tasks", "update", f.Slug+":1.1", `{"status": "completed"}`, "--db", db)
		if q, _ := state(); q != "" {
			t.Errorf("before: %s", q)
		}
		mustRun(t, "blockers", "update", ref, `{"outcome": "`+mark+`"}`, "--db", db)
		mustRun(t, "sync", "pull", f.Slug, "--dir", filepath.Dir(md), "--db", db)
		editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
		pushOK(t, md, db)
		if got := getQuestion(t, f.Slug, db); got.Outcome == nil || *got.Outcome != mark || !got.Open {
			t.Errorf("after a pull and a push: %+v", got)
		}
		// Sent back with blockers update, which makes no send_back comment, so the reply goes on the question. The user's
		// own "Request changes:" is the exception: it's kept as a comment, to show who asked.
		where := `with no comment to reply under: gad comments create '{"blocker_id": "`
		if strings.HasPrefix(mark, plan.MarkChanges) {
			where = `gad comments create '{"parent_id": "`
		}
		if q, stderr := state(); q != "1.3" || !strings.Contains(stderr, "1.3: the user sent this question back") ||
			!strings.Contains(stderr, where) {
			t.Errorf("sent back: %s, %s", q, stderr)
		}
		// A started task still comes first.
		mustRun(t, "tasks", "update", f.Slug+":1.2", `{"status": "in_progress"}`, "--db", db)
		if q, _ := state(); q != "" {
			t.Errorf("with a started task: %s", q)
		}
		mustRun(t, "tasks", "update", f.Slug+":1.2", `{"status": "todo"}`, "--db", db)
		mustRun(t, "blockers", "update", ref, `{"body": "Better.", "outcome": null}`, "--db", db)
		if q, _ := state(); q != "" || !getQuestion(t, f.Slug, db).Open {
			t.Errorf("asked again: %s", q)
		}
	}
}

// A question that isn't written as a choice is saved, with a warning that names it.
func TestQuestionWarnings(t *testing.T) {
	t.Parallel()
	db := storedDB(t)
	ask := func(text string) (plan.StoredBlocker, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"kind": "user_question", "plan_id": basicID, "title": "Q?", "body": text})
		code, out, stderr := runWithIDs("", plan.NewID, "blockers", "create", string(body), "--db", db)
		if code != ExitOK {
			t.Fatalf("exit %d, %s", code, stderr)
		}
		return blockerOf(t, out), stderr
	}
	for text, want := range map[string]string{
		"- A: Yes\n- B: No\n\nRecommendation: A.":                                 "has no background before its options",
		"Why.\n\n- A: Yes\n\nRecommendation: A.":                                  "has only one option",
		"Why.\n\n- A: Yes\n- B: No":                                               "has options and no recommendation",
		"Why.\n\n1. Yes\n2. No\n\nRecommendation: 1.":                             "has no options that gad can read",
		"Why.\n\n- A: Yes\n- B: No\n\nRecommendation: A.":                         "",
		"Look at it.\n\n- Approve: go.\n- Request changes: say so.":               "links nothing to look at",
		"Look at [it](notes/x.md).\n\n- Approve: go.\n- Request changes: say so.": "",
		"What should the release be called?":                                      "has no options, so the user has to write",
	} {
		if _, got := ask(text); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}

	// What was asked stays as filed.
	q, _ := ask("- A: Yes")
	for _, body := range []string{`{"title": "Q2?"}`, `{"body": "- A: Maybe"}`, `{"outcome": "A", "body": "- A: No"}`} {
		if code, _, stderr := runWithIDs("", plan.NewID, "blockers", "update", q.ID, body, "--db", db); code != ExitError || !strings.Contains(stderr, "stay as filed") {
			t.Errorf("update %s: exit %d, %q", body, code, stderr)
		}
	}
}

// sync push warns about a question when it's new or changed, and plans validate about every open one.
func TestQuestionWarningsMarkdown(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	oldQuestion(t, md, "Which? | ⬜ TODO | High | ")
	if _, stderr := pushOK(t, md, db); !strings.Contains(stderr, "1.3: the question has no body") {
		t.Errorf("new: %q", stderr)
	}
	editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
	if _, stderr := pushOK(t, md, db); strings.Contains(stderr, "the question") {
		t.Errorf("unchanged: %q", stderr)
	}
	if out := mustRun(t, "plans", "validate", md); !strings.Contains(out, "1.3: the question has no body") {
		t.Errorf("validate: %s", out)
	}
}

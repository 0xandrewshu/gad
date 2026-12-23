package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"gad/internal/plan"
)

// requestOf is the request a command printed.
func requestOf(t *testing.T, out string) (number, updatedAt, status string) {
	t.Helper()
	var r struct {
		Request struct {
			Slug      string
			UpdatedAt string `json:"updated_at"`
			Status    string
		}
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil || r.Request.Slug == "" {
		t.Fatalf("request: %v\n%s", err, out)
	}
	return r.Request.Slug, r.Request.UpdatedAt, r.Request.Status
}

// An agent proposes changes, and the user applies or discards them: the agent can't apply its own, and a draft that
// changed since it was read is refused.
func TestRequestPropose(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	const changes = `{"changes": [{"op": "task_status", "plan": "p", "task": "p:1.1", "status": "skipped", "why": "not needed"}]}`

	u.refuses("agent-1", "give changes", "requests", "propose", `{"title": "x"}`)
	u.refuses("agent-1", "isn't one of the changes", "requests", "propose", `{"changes": [{"op": "delete_everything", "plan": "p"}]}`)
	u.refuses("agent-1", "name the plan", "requests", "propose", `{"changes": [{"op": "task_status", "task": "p:1.1", "status": "skipped"}]}`)
	u.refuses("agent-1", "more after the JSON object", "requests", "propose", changes+` {}`)
	u.refuses("agent-1", "plan not found: gone", "requests", "propose", `{"changes": [{"op": "task_status", "plan": "p", "task": "p:1.1", "status": "skipped", "relies_on": ["gone:1.1"]}], "versions": {"gone": "x"}}`)
	u.refuses("agent-1", "plan not found: nope", "requests", "propose", `{"changes": [{"op": "task_status", "plan": "nope", "task": "p:1.1", "status": "skipped"}]}`)

	n, at, status := requestOf(t, u.run("agent-1", "requests", "propose", changes))
	if status != "open" || !strings.Contains(u.run("agent-1", "requests", "get", n), "Proposed by an agent: 1 change") {
		t.Fatalf("the draft: %s %s", status, u.run("agent-1", "requests", "get", n))
	}

	// Not an agent's to apply.
	u.refuses("agent-1", "the user's", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
	u.refuses("agent-1", "the user's", "requests", "apply", n, `{"updated_at": "`+at+`"}`, "--actor", "user") // a label isn't proof
	if got := u.task("p:1.1").Status; got == "skipped" {
		t.Fatal("an agent applied its own proposal")
	}
	// A stale stamp is refused, then the user's apply makes the change.
	u.refuses("human", "updated_at", "requests", "apply", n, `{"updated_at": "2020-01-01T00:00:00Z"}`)
	u.run("human", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
	if got := u.task("p:1.1").Status; got != "skipped" {
		t.Errorf("after the user applied it, 1.1 is %s", got)
	}
}

// A proposal can give a new task a priority, and change an existing task's, which the user's apply makes.
func TestRequestProposePriority(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	const changes = `{"changes": [{"op": "task", "plan": "p", "slug": "1.9", "title": "Tidy up", "priority": "low"},
		{"op": "task_priority", "plan": "p", "task": "p:1.1", "priority": "lowest"}]}`
	u.refuses("agent-1", "want highest, high, medium, low, lowest", "requests", "propose",
		`{"changes": [{"op": "task_priority", "plan": "p", "task": "p:1.1", "priority": "urgent"}]}`)
	u.run("agent-1", "requests", "propose", changes, "--dry-run")
	n, at, _ := requestOf(t, u.run("agent-1", "requests", "propose", changes))
	u.run("human", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
	if got := u.task("p:1.9").Priority; got != plan.PriorityLow {
		t.Errorf("the new task is %s, want low", got)
	}
	if got := u.task("p:1.1").Priority; got != plan.PriorityLowest {
		t.Errorf("1.1 is %s, want lowest", got)
	}
}

// A proposal that relied on another plan can't be applied once that one moved.
// TestRequestProposeStdin: the JSON of these commands can come on stdin, as everywhere.
func TestRequestProposeStdin(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	run := func(session, stdin string, args ...string) (int, string, string) {
		env, out, errOut := provEnv(map[string]string{"GAD_SESSION": session, "HOME": t.TempDir()}, u.dir)
		env.Stdin = strings.NewReader(stdin)
		code := Run(env, append(args, "--db", u.db))
		return code, out.String(), errOut.String()
	}
	code, out, errOut := run("agent-1", `{"changes": [{"op": "task_status", "plan": "p", "task": "p:1.1", "status": "skipped"}]}`, "requests", "propose")
	if code != ExitOK {
		t.Fatal(errOut)
	}
	n, at, _ := requestOf(t, out)
	if code, _, errOut := run("agent-1", "", "requests", "propose"); code != ExitUsage || !strings.Contains(errOut, "want a JSON object") {
		t.Errorf("no input: exit %d: %s", code, errOut)
	}
	if code, _, errOut := run("agent-1", "", "requests", "discard", n); code != ExitUsage || !strings.Contains(errOut, "updated_at") {
		t.Errorf("no stamp: exit %d: %s", code, errOut)
	}
	if code, _, errOut := run("agent-1", `{"updated_at": "2020-01-01T00:00:00Z"}`, "requests", "discard", n); code != ExitError || !strings.Contains(errOut, "changed since") {
		t.Errorf("an old stamp: exit %d: %s", code, errOut)
	}
	if code, _, errOut := run("agent-1", `{"updated_at": "`+at+`"}`, "requests", "discard", n); code != ExitOK {
		t.Errorf("the stamp: exit %d: %s", code, errOut)
	}
}

func TestRequestProposeReliesOn(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("setup", "plans", "create", `{"title": "Other", "slug": "other"}`)
	const changes = `{"changes": [{"op": "task_status", "plan": "p", "task": "p:1.1", "status": "skipped", "relies_on": ["other:Objective", "1.2"]}]`
	read := func() string {
		var v struct {
			Plans []struct {
				Slug      string
				UpdatedAt string `json:"updated_at"`
			}
		}
		if err := json.Unmarshal([]byte(u.run("agent-1", "plans", "list", "--all-repos")), &v); err != nil {
			t.Fatal(err)
		}
		at := map[string]string{}
		for _, p := range v.Plans {
			at[p.Slug] = p.UpdatedAt
		}
		return `, "versions": {"other": "` + at["other"] + `", "p": "` + at["p"] + `"}}`
	}
	u.refuses("agent-1", "relies on plan other: give its updated_at", "requests", "propose", changes+`}`)
	u.refuses("agent-1", "relies on plan p: give its updated_at", "requests", "propose", changes+`, "versions": {"other": "x"}}`) // its 1.2
	refused := func(when, versions string, between func()) {
		t.Helper()
		n, at, _ := requestOf(t, u.run("agent-1", "requests", "propose", changes+versions))
		between()
		u.refuses("human", "plans changed", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
		if got := u.task("p:1.1").Status; got == "skipped" {
			t.Errorf("applied, though a plan it relied on moved %s", when)
		}
	}
	refused("after the proposal", read(), func() { u.run("setup", "plans", "update", "other", `{"title": "Another"}`) })
	before := read()
	u.run("setup", "plans", "update", "other", `{"title": "A third"}`)
	refused("between the read and the proposal", before, func() {})
	n, at, _ := requestOf(t, u.run("agent-1", "requests", "propose", changes+read()))
	u.run("human", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
	if got := u.task("p:1.1").Status; got != "skipped" {
		t.Errorf("nothing moved, and 1.1 is %s", got)
	}
}

// A draft is dropped with discard, which anyone may do as it was read.
func TestRequestDiscard(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	n, at, _ := requestOf(t, u.run("agent-1", "requests", "propose", `{"changes": [{"op": "task_status", "plan": "p", "task": "p:1.1", "status": "skipped"}]}`))
	u.refuses("agent-1", "updated_at", "requests", "discard", n, `{"updated_at": "2020-01-01T00:00:00Z"}`)
	u.run("agent-1", "requests", "discard", n, `{"updated_at": "`+at+`"}`)
	if got := u.task("p:1.1").Status; got == "skipped" {
		t.Errorf("a discarded draft changed 1.1")
	}
	u.refuses("human", "with no drafts to apply", "requests", "apply", n, `{"updated_at": "`+at+`"}`)
}

// Reopen, retry and unlink do what the page's buttons do.
func TestRequestReopenRetryUnlink(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	n, _, _ := requestOf(t, u.run("human", "requests", "create", `{"body": "Explain it.", "plans": ["p"], "kind": "update"}`))
	if !strings.Contains(u.run("agent-1", "requests", "unlink", n, "p"), `"request"`) {
		t.Error("unlink prints no request")
	}
	if code, _, errOut := u.try("agent-1", "requests", "reopen", n); code == ExitOK || errOut == "" {
		t.Errorf("reopening a request that is open: exit %d", code)
	}
	if code, _, errOut := u.try("agent-1", "requests", "retry", "99"); code == ExitOK || !strings.Contains(errOut, "not found") {
		t.Errorf("retrying one that isn't there: exit %d, %s", code, errOut)
	}
	if code, _, _ := u.try("agent-1", "requests", "unlink", n); code != ExitUsage {
		t.Errorf("unlink without a plan: exit %d", code)
	}
}

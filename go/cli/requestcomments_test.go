package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// The conversation of a request, from the command line: the user writes a message, an agent answers it by naming the
// message, and an agent can't start a message of its own, which it would be woken by.
func TestRequestConversation(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("human", "requests", "create", `{"body": "Why does 1.2 wait on 1.1?"}`)
	idOf := func(out string) string {
		var c struct{ Comment struct{ ID string } }
		if err := json.Unmarshal([]byte(out), &c); err != nil || c.Comment.ID == "" {
			t.Fatalf("comment: %v\n%s", err, out)
		}
		return c.Comment.ID
	}

	// The user's own message, then an agent's answer to it.
	first := idOf(u.run("human", "comments", "create", `{"request_id": "1", "body": "Can you look at it?"}`))
	u.refuses("agent-1", "an agent answers a message", "comments", "create", `{"request_id": "1", "body": "Hello?"}`)
	u.refuses("agent-1", "request_id, body and parent_id only", "comments", "create", `{"request_id": "1", "body": "x", "parent_id": "`+first+`", "task_id": "p:1.1"}`)
	u.run("agent-1", "comments", "create", `{"request_id": "1", "parent_id": "`+first+`", "body": "It waits because 1.1 builds what 1.2 tests."}`)

	out := u.run("agent-1", "comments", "list", "--request", "1")
	if !strings.Contains(out, "Can you look at it?") || !strings.Contains(out, "It waits because") {
		t.Errorf("the conversation:\n%s", out)
	}
	if code, _, errOut := u.try("agent-1", "comments", "list", "p", "--request", "1"); code != ExitUsage || !strings.Contains(errOut, "takes no <plan-id>") {
		t.Errorf("a plan with --request: exit %d, %s", code, errOut)
	}
	u.refuses("agent-1", "not found", "comments", "create", `{"request_id": "9", "parent_id": "`+first+`", "body": "x"}`)
}

// A question on a request can be commented on from the command line, by its ID, as the page does. Answering it is the user's.
func TestRequestBlockerFromCommandLine(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("human", "requests", "create", `{"body": "Look into it."}`)
	out := u.run("agent-1", "blockers", "create", `{"request_id": "1", "kind": "user_question", "title": "Which one?", "body": "- A: x\n- B: y\n\nRecommendation: A."}`)
	var made struct {
		Request struct{ Blockers []struct{ ID, Slug string } }
	}
	if err := json.Unmarshal([]byte(out), &made); err != nil || len(made.Request.Blockers) != 1 {
		t.Fatalf("blockers create: %v\n%s", err, out)
	}
	b := made.Request.Blockers[0]
	u.run("human", "comments", "create", `{"blocker_id": "`+b.ID+`", "body": "Do you mean the old one?"}`)
	u.run("agent-1", "comments", "create", `{"blocker_id": "`+b.ID+`", "body": "The new one."}`)
	// Answering it, or sending it back, is the user's, on the page: no command does it for an agent.
	if code, _, _ := u.try("agent-1", "blockers", "update", b.ID, `{"outcome": "A"}`); code == ExitOK {
		t.Error("an agent answered a request's question from the command line")
	}
}

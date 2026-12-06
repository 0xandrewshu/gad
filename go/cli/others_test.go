package cli

import (
	"strings"
	"testing"
)

// TestOthersChanged: a session hears once, with its next write, that its task in progress was changed.
func TestOthersChanged(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	const notice = "which you have in progress"
	hears := func(when, session string, want string, args ...string) {
		t.Helper()
		code, _, errOut := u.try(session, args...)
		if code != ExitOK {
			t.Fatalf("%s: exit %d: %s", when, code, errOut)
		}
		if n := strings.Count(errOut, notice); want == "" && n != 0 || want != "" && (n != 1 || !strings.Contains(errOut, want)) {
			t.Errorf("%s: stderr %q, want %q", when, errOut, want)
		}
	}
	log := func() []string {
		return []string{"notes", "create", `{"plan_id":"p","kind":"log","title":"L","body":"- x"}`}
	}

	hears("starting it", "a", "", "tasks", "update", "p:1.1", `{"status":"in_progress"}`)
	hears("its own edit", "a", "", "tasks", "update", "p:1.1", `{"comments":"mine"}`)
	hears("the other session's edit", "b", "", "tasks", "update", "p:1.1", `{"design":"new","title":"A2"}`)
	hears("the other session's edit of another task", "b", "", "tasks", "update", "p:1.3", `{"design":"new"}`)
	hears("a read", "a", "", "tasks", "list", "p")
	hears("a dry run", "a", "", append(log(), "--dry-run")...)
	hears("the next write", "a", "p:1.1, which you have in progress, was changed by someone else since your last change to this plan: title, design. Read it again before you go on: gad tasks get p:1.1", log()...)
	hears("the write after that", "a", "", log()...)
	hears("the other session's own write", "b", "", log()...)

	hears("changed", "b", "", "tasks", "update", "p:1.1", `{"design":"newer"}`)
	hears("and changed back", "b", "", "tasks", "update", "p:1.1", `{"design":"new"}`)
	hears("nothing is different", "a", "", log()...)

	hears("changed once more", "b", "", "tasks", "update", "p:1.1", `{"verification":"try it"}`)
	u.run("a", "plans", "create", `{"title":"Q","slug":"q"}`)
	hears("a write to another plan isn't the one that tells", "a", "", "phases", "create", `{"plan_id":"q","title":"One","slug":"1"}`)
	hears("finishing it", "a", ": verification. ", "tasks", "update", "p:1.1", `{"status":"completed"}`)
	hears("a person", "human", "", "tasks", "update", "p:1.3", `{"status":"in_progress"}`)
	hears("changed under them", "b", "", "tasks", "update", "p:1.3", `{"design":"x"}`)
	hears("a person isn't told", "human", "", "tasks", "update", "p:1.3", `{"comments":"y"}`)
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"gad/api"
	"gad/internal/config"
	"gad/internal/store"
)

// The errors, limits and logs of commands through a server. These tests set
// package variables, so none of them is parallel.

func TestRemoteUnreachable(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.srv.Close()
	code, _, stderr := tw.run(true, "", "tasks", "get", "basic:1.1")
	if code != ExitError || !strings.HasPrefix(stderr, "gad: tasks get: can't reach the server box ("+tw.srv.URL+"): ") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

func TestRemoteTimeout(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	slow := tw.srv.Config.Handler
	tw.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		slow.ServeHTTP(w, r)
	})
	defer func(d time.Duration) { callTimeout = d }(callTimeout)
	callTimeout = 50 * time.Millisecond
	code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Late"}`)
	if code != ExitError || !strings.Contains(stderr, "gad: tasks update: the server box ("+tw.srv.URL+") didn't answer within 50ms; it may have saved the change before it answered") {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}

// TestRemoteRedirect: a server that answers with a redirect is refused, so neither the body nor the token goes where it
// points, and a 302 after a write can't read as saved.
func TestRemoteRedirect(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	hit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit = true }))
	defer other.Close()
	tw.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	})
	code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Moved"}`)
	if code != ExitError || !strings.Contains(stderr, "redirect, which gad doesn't follow") || hit {
		t.Errorf("exit %d, stderr %q, other server called: %v", code, stderr, hit)
	}
}

func TestRemoteRefusedToken(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	if err := config.SaveToken(tw.global, tw.srv.URL, config.ServerToken{Token: "gad_m_not-the-token", MachineID: tw.machine}); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := tw.run(true, "", "tasks", "get", "basic:1.1")
	want := "gad: tasks get: the server box (" + tw.srv.URL + ") refused this machine's token: token refused: this server doesn't know the token; join it again"
	if code != ExitError || !strings.HasPrefix(stderr, want) {
		t.Errorf("exit %d, stderr %q; want %q", code, stderr, want)
	}
	// A revoked machine is told how to join again.
	tw2 := newTwin(t, twoPlanSeed)
	err := tw2.st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.RevokeMachine(context.Background(), tw2.machine)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	code, _, stderr = tw2.run(true, "", "tasks", "get", "basic:1.1")
	want = "gad: tasks get: the server box (" + tw2.srv.URL + ") refused this machine's token: token refused: machine revoked: machine laptop ("
	if code != ExitError || !strings.HasPrefix(stderr, want) {
		t.Errorf("revoked: exit %d, stderr %q; want %q", code, stderr, want)
	}
}

// A server refuses a call in a protocol it doesn't answer, saying which side to update.
func TestRemoteProtocolMismatch(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	for _, c := range []struct {
		protocol, want string
	}{
		{"99", "which is older than this one (protocol 99; it answers [1]): update gad on the server first"},
		{"0", "which no longer answers this gad's protocol 0 (it answers [1]): update gad here (gad update)"},
	} {
		req, _ := http.NewRequest(http.MethodGet, tw.srv.URL+"/api/v1/plans/basic", nil)
		req.Header.Set(api.ProtocolHeader, c.protocol)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var e api.V1Error
		_ = json.NewDecoder(resp.Body).Decode(&e)
		resp.Body.Close() //nolint:errcheck // test
		if resp.StatusCode != http.StatusBadRequest || e.Exit != 1 || !strings.Contains(e.Error, c.want) {
			t.Errorf("protocol %s: %s, %+v; want %q", c.protocol, resp.Status, e, c.want)
		}
	}
	// This gad's own protocol goes through.
	if code, _, stderr := tw.run(true, "", "plans", "get", "--json", "basic"); code != ExitOK {
		t.Errorf("this gad's protocol: exit %d, %s", code, stderr)
	}
}

func TestRemoteLimits(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	big := `{"title": "` + strings.Repeat("x", api.MaxCallBody) + `"}`
	code, _, stderr := tw.run(true, big, "tasks", "update", "basic:1.2")
	if code != ExitError || !strings.Contains(stderr, "gad: tasks update: the input is 32 MB, over the 32 MB a server takes") {
		t.Errorf("big input: exit %d, stderr %.200q", code, stderr)
	}

	defer func(n int) { maxAnswer = n }(maxAnswer)
	maxAnswer = 1 << 10
	code, _, stderr = tw.run(true, "", "plans", "get", "--json", "basic")
	if code != ExitError || !strings.Contains(stderr, "answered more than 0 MB, more than this gad reads") {
		t.Errorf("big answer: exit %d, stderr %q", code, stderr)
	}
}

// Both sides log a call: the client with the server's request ID, the server with the machine and the command.
func TestRemoteLogs(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	var server, client bytes.Buffer
	tw.srv.Config.Handler = api.New(api.Config{Store: tw.st, Log: slog.New(slog.NewJSONHandler(&server, nil))})
	tw.log = slog.New(slog.NewJSONHandler(&client, nil))
	if code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Logged"}`); code != ExitOK {
		t.Fatalf("exit %d, %s", code, stderr)
	}
	call := logEntry(t, client.String(), "server call")
	if call["cmd"] != "tasks update" || call["server"] != "box" || call["method"] != "PATCH" || call["status"] != float64(200) || call["request_id"] == "" {
		t.Errorf("client's line: %v", call)
	}
	if strings.Contains(client.String(), "Logged") {
		t.Errorf("the client logged the input: %s", client.String())
	}
	m := logEntry(t, server.String(), "machine call")
	if m["machine"] != tw.machine || m["cmd"] != "tasks update" || m["request_id"] != call["request_id"] {
		t.Errorf("server's line: %v; want machine %s, cmd tasks update, request_id %v", m, tw.machine, call["request_id"])
	}
}

// logEntry finds the JSON log line with msg.
func logEntry(t *testing.T, log, msg string) map[string]any {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["msg"] == msg {
			return m
		}
	}
	t.Fatalf("no %q line in:\n%s", msg, log)
	return nil
}

// TestTwinBigPlan: a save that makes a plan over 100 KB warns after the output, through a server as on this machine.
func TestTwinBigPlan(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	text := strings.Repeat("A long note. ", 9000)
	code, _, stderr := tw.same("", "notes", "create", `{"plan_id": "basic", "kind": "background", "title": "Long", "body": "`+text+`"}`)
	// The size moves with gad's own text in every plan (the workflow), so only its form is checked.
	if code != ExitOK || !regexp.MustCompile(`gad: warning: plan basic is 1[0-9][0-9] KB, over the 100 KB that an agent can read whole\. Go on in a new plan: /plan-spinoff replace\n$`).MatchString(stderr) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
	if _, _, stderr := tw.same("", "notes", "create", `{"plan_id": "basic", "kind": "background", "title": "Again", "body": "x"}`, "--dry-run"); strings.Contains(stderr, "100 KB") {
		t.Errorf("a dry run warned: %s", stderr)
	}
}

// TestRemoteOthersChanged: a session working through a server hears, with its next write, that another session changed
// its task in progress, as it would on a database of its own (the notices were worked out for the
// server's own session).
func TestRemoteOthersChanged(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	as := func(session string, args ...string) string {
		t.Helper()
		tw.vars = map[string]string{"GAD_SESSION": session}
		defer func() { tw.vars = nil }()
		code, _, stderr := tw.run(true, "", args...)
		if code != ExitOK {
			t.Fatalf("%s %v: exit %d: %s", session, args, code, stderr)
		}
		return stderr
	}
	as("a", "tasks", "update", "basic:2B.1", `{"status":"in_progress"}`)
	as("b", "tasks", "update", "basic:2B.1", `{"design":"changed by b"}`)
	if got := as("a", "tasks", "update", "basic:2B.1", `{"comments":"mine"}`); !strings.Contains(got, "which you have in progress, was changed by someone else") {
		t.Errorf("session a's next write: stderr %q; want the notice", got)
	}
}

// TestTwinBareRefs: a bare phase number in an update of one task is in that task's plan, through a server as on this
// machine, and two references to one task are refused the same way.
func TestTwinBareRefs(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	if code, _, stderr := tw.same("", "tasks", "update", "basic:2B.1", `{"phase_id": "1", "slug": "1.5"}`); code != ExitOK {
		t.Errorf("update with a bare phase: exit %d: %s", code, stderr)
	}
	if code, _, stderr := tw.same("", "tasks", "update", `{"tasks": [{"id": "basic:1.2", "title": "A"}, {"id": "00000000-0000-7000-8000-000000000004", "title": "B"}]}`); code != ExitError || !strings.Contains(stderr, "id given twice") {
		t.Errorf("one task twice: exit %d: %s", code, stderr)
	}
}

// TestRemoteDBFlag: --db naming the configured database uses it, even with a server in effect, as --db always means
// a database on this machine (it went to the server when the path was the configured one).
func TestRemoteDBFlag(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	called := false
	tw.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true })
	code, _, stderr := tw.run(true, "", "plans", "list", "--db", filepath.Join(tw.global, "gad.db")) // the configured path
	if code != ExitOK || called {
		t.Errorf("exit %d, server called %v: %s", code, called, stderr)
	}
	// Without --db, the same command goes to the server.
	tw.run(true, "", "plans", "list")
	if !called {
		t.Error("without --db, the server wasn't called")
	}
}

// TestTwinDuplicateGets: tasks get with a task's number and its ID refuses it the same way through a server, and an
// empty <plan> for plans search is refused before either runs.
func TestTwinDuplicateGets(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	if code, _, stderr := tw.same("", "tasks", "get", "basic:1.2", "00000000-0000-7000-8000-000000000004"); code != ExitError || !strings.Contains(stderr, "given twice") {
		t.Errorf("tasks get, one task twice: exit %d: %s", code, stderr)
	}
	if code, _, stderr := tw.same("", "plans", "search", "", "needle"); code != ExitUsage {
		t.Errorf("plans search with an empty plan: exit %d: %s", code, stderr)
	}
}

// TestTwinSearchSlug: a plan whose slug is "search" is found by it through a server (the search
// route took the call).
func TestTwinSearchSlug(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.same("", "plans", "create", `{"title": "Search", "slug": "search"}`)
	if code, _, stderr := tw.same("", "plans", "get", "--json", "search"); code != ExitOK {
		t.Errorf("plans get search: exit %d: %s", code, stderr)
	}
	if code, _, stderr := tw.same("", "plans", "search", "basic", "pipe"); code != ExitOK {
		t.Errorf("plans search: exit %d: %s", code, stderr)
	}
}

// TestRemoteCommaRef: one argument with a comma is one reference, which no row has, through a server as locally; the
// server, which splits on commas, never sees two (tasks delete 'a,b' deleted both).
func TestRemoteCommaRef(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	code, _, stderr := tw.run(true, "", "tasks", "delete", "basic:1.2,basic:2B.1")
	if code != ExitUsage || !strings.Contains(stderr, "has a comma") {
		t.Errorf("exit %d: %s", code, stderr)
	}
	if code, _, _ := tw.run(true, "", "tasks", "get", "basic:1.2"); code != ExitOK {
		t.Error("basic:1.2 is gone")
	}
}

// TestBatchResultAfterAllSaves: a batch that saves plan other and then finishes the task in basic that other's task
// waits on prints the waiting task as the last save left it, unblocked, here and through a server.
func TestBatchResultAfterAllSaves(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.same("", "blockers", "create", `{"plan_id": "other", "kind": "task", "task_id": "other:2B.1", "blocking_task_id": "basic:1.2"}`)
	// The other order first: basic is saved first, which unblocks other:2B.1, and other's save keeps that.
	if code, _, stderr := tw.same("", "tasks", "update", `{"tasks": [{"id": "basic:1.2", "status": "completed"}, {"id": "other:2B.1", "title": "Renamed"}]}`, "--dry-run"); code != ExitOK {
		t.Errorf("basic first: exit %d: %s", code, stderr)
	}
	code, out, stderr := tw.same("", "tasks", "update", `{"tasks": [{"id": "other:2B.1", "title": "Renamed"}, {"id": "basic:1.2", "status": "completed"}]}`)
	var got struct {
		Tasks []struct {
			Status string `json:"status"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out), &got); code != ExitOK || err != nil || len(got.Tasks) != 2 || got.Tasks[0].Status != "todo" {
		t.Errorf("exit %d, %v: %s %s", code, err, stderr, out)
	}
}

// TestBlockerBatchKeepsUnblock: resolving a question in basic that a task in other waits on unblocks it, even when the
// same batch names other through the question's holds, and other is saved after basic.
func TestBlockerBatchKeepsUnblock(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	const q = "01980000-0000-7000-8000-00000000b001"
	tw.same("", "blockers", "create", `{"id": "`+q+`", "plan_id": "basic", "kind": "user_question", "title": "Which?", "holds": ["other:2B.1"]}`)
	if code, _, stderr := tw.same("", "blockers", "update", `{"blockers": [{"id": "`+q+`", "outcome": "A", "review": "Checked.", "holds": ["other:2B.1"]}]}`); code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if _, out, _ := tw.same("", "tasks", "get", "other:2B.1"); !strings.Contains(out, `"status": "todo"`) {
		t.Errorf("other:2B.1 after its question was answered: %s", out)
	}
}

// TestRemoteOldServerAsOf: a server from before plans render --as-of ignores as_of and answers with the plan as it is
// now. The client sees that it didn't say which change it rendered as of, and refuses the answer.
func TestRemoteOldServerAsOf(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	if code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Renamed"}`); code != ExitOK {
		t.Fatalf("update: exit %d, %s", code, stderr)
	}
	_, out, _ := tw.run(true, "", "changes", "list", basicID)
	var l ChangeList
	if err := json.Unmarshal([]byte(out), &l); err != nil || len(l.Changes) == 0 {
		t.Fatalf("changes list: %v: %s", err, out)
	}
	id := l.Changes[len(l.Changes)-1].ID
	if code, _, stderr := tw.run(true, "", "plans", "render", "basic", "--as-of", id); code != ExitOK {
		t.Errorf("a server that renders as of a change: exit %d, %s", code, stderr)
	}
	current := tw.srv.Config.Handler
	tw.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		q.Del("as_of") // what an older server does: it doesn't read it
		r.URL.RawQuery = q.Encode()
		current.ServeHTTP(w, r)
	})
	code, stdout, stderr := tw.run(true, "", "plans", "render", "basic", "--as-of", id)
	if code != ExitError || stdout != "" || !strings.Contains(stderr, "too old to render a plan as of a change") {
		t.Errorf("an older server: exit %d, stdout %.80q, stderr %q", code, stdout, stderr)
	}
}

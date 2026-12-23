package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/api"
	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
)

// The twin test: a command run against a database of this machine, and run
// through a server on the same database, prints the same stdout and stderr and exits with the same code.

// twin is two databases made alike: one for commands run on this machine, and one a server serves, to a machine joined
// to it. A write runs once on each.
type twin struct {
	t       *testing.T
	db      string // this machine's
	global  string // the client's global config dir: its servers.toml has the token
	srv     *httptest.Server
	st      *store.Store      // the server's
	machine string            // the joined machine's ID
	vars    map[string]string // the environment, if not only GAD_SESSION=human
	log     *slog.Logger      // the client's log; nil for none
}

// newTwin makes two databases with seed, serves the second, and joins a machine to it.
func newTwin(t *testing.T, seed func(*testing.T) string) *twin {
	t.Helper()
	ctx := context.Background()
	db := seed(t)
	st, err := store.Open(ctx, seed(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() }) //nolint:errcheck // test cleanup
	srv := httptest.NewServer(api.New(api.Config{Store: st}))
	t.Cleanup(srv.Close)

	code, _ := store.NewInviteCode()
	token, _ := store.NewMachineToken()
	machine := plan.NewID()
	err = st.Update(ctx, func(tx *store.Tx) error {
		if err := tx.AddInvite(ctx, store.HashSecret(code), time.Now().Add(time.Hour), ""); err != nil {
			return err
		}
		_, err := tx.JoinMachine(ctx, store.Join{
			CodeHash: store.HashSecret(code), MachineID: machine, Title: "laptop", Host: "laptop.local", TokenHash: store.HashSecret(token),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	global := t.TempDir()
	if err := config.SaveToken(global, srv.URL, config.ServerToken{Token: token, MachineID: machine}); err != nil {
		t.Fatal(err)
	}
	// As machines join leaves it: this machine's ID is the one the server knows it by.
	if err := config.WriteMachine(global, config.Machine{ID: machine, Name: "Laptop"}); err != nil {
		t.Fatal(err)
	}
	return &twin{t: t, db: db, global: global, srv: srv, st: st, machine: machine}
}

// run runs a command against this machine's database, or with remote, through the server. Through the server, the
// database in effect is one that doesn't exist, so a command that opens one fails instead of reading another.
func (tw *twin) run(remote bool, stdin string, args ...string) (code int, stdout, stderr string) {
	tw.t.Helper()
	cfg := &config.Resolved{GlobalDir: tw.global, DBPath: tw.db}
	if remote {
		cfg.DBPath = filepath.Join(tw.global, "gad.db")
		cfg.Server, cfg.ServerURL = "box", tw.srv.URL
	}
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb,
		Getenv: func(k string) string {
			if tw.vars != nil {
				return tw.vars[k]
			}
			return map[string]string{"GAD_SESSION": "human"}[k]
		},
		Hostname: func() (string, error) { return "laptop.local", nil },
		Config:   cfg,
		Logger:   tw.log,
		Repo: func(string) gitrepo.Repo {
			return gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop", Branch: "main", Worktree: filepath.Join(tw.global, "shop"), Commit: strings.Repeat("a", 40)}
		},
	}
	code = Run(env, args)
	return code, out.String(), errb.String()
}

// same runs a command both ways, with stdin, fails the test unless the two agree but for new IDs and times, and
// returns what they gave on this machine.
func (tw *twin) same(stdin string, args ...string) (code int, stdout, stderr string) {
	tw.t.Helper()
	code, stdout, stderr = tw.run(false, stdin, args...)
	rcode, rstdout, rstderr := tw.run(true, stdin, args...)
	if rcode != code || normal(rstdout) != normal(stdout) || normal(rstderr) != normal(stderr) {
		tw.t.Errorf("gad %s:\n local: exit %d, stderr %q, stdout %.300q\nserver: exit %d, stderr %q, stdout %.300q\n  diff: %s",
			strings.Join(args, " "), code, stderr, stdout, rcode, rstderr, rstdout, textDiff(normal(stdout), normal(rstdout)))
	}
	return code, stdout, stderr
}

var (
	newIDRe = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\b`)
	timeRe  = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z`)
)

// normal writes the IDs that commands made and the times as placeholders, which differ between two databases however
// alike. The IDs a test gives (the seeds' start 00000000-, the tests' own 01980000-0000-7000-8000-) stay, so an
// answer that puts one where another belongs still differs.
func normal(s string) string {
	s = newIDRe.ReplaceAllStringFunc(s, func(id string) string {
		if strings.HasPrefix(id, "00000000-") || strings.HasPrefix(id, "01980000-0000-7000-8000-") {
			return id
		}
		return "<id>"
	})
	return timeRe.ReplaceAllString(s, "<time>")
}

// TestTwinGets: plans get and tasks get give the same answer through a server as on this machine, references,
// failures and warnings included.
func TestTwinGets(t *testing.T) {
	tw := newTwin(t, basicDB)
	const task1, task2 = "00000000-0000-7000-8000-000000000003", "00000000-0000-7000-8000-000000000004"
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"plans", "get", "--json", basicID}, ExitOK},
		{[]string{"plans", "get", "--json", "basic"}, ExitOK},
		{[]string{"plans", "get", "--json", "nosuch"}, ExitError},
		{[]string{"plans", "get", "--json", basicID, "--as-of", basicID}, ExitError}, // no such change
		{[]string{"plans", "render", "basic"}, ExitOK},
		{[]string{"plans", "render", "basic", "--section", "Task List"}, ExitOK},
		{[]string{"plans", "render", basicID, "--as-of", basicID}, ExitError}, // no such change
		{[]string{"tasks", "get", task1}, ExitOK},
		{[]string{"tasks", "get", "basic:1.2"}, ExitOK},
		{[]string{"tasks", "get", task1, "basic:1.2"}, ExitOK},
		{[]string{"tasks", "get", "basic:1.2", "--markdown"}, ExitOK},
		{[]string{"tasks", "get", "basic:9.9"}, ExitError},
		{[]string{"tasks", "get", "1.2"}, ExitError}, // the plan isn't known
		{[]string{"tasks", "get", task1, task1}, ExitError},
		{[]string{"tasks", "get", plan.NewID()}, ExitError},
	} {
		if code, _, stderr := tw.same("", tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}

	// A read warns about a 🚫 task with no open blocker: the warning comes back with the answer.
	if code, _, stderr := tw.same("", "tasks", "update", task2, `{"status": "blocked"}`, "--force"); code != ExitOK {
		t.Fatalf("block 1.2: %s", stderr)
	}
	if _, _, stderr := tw.same("", "plans", "get", "--json", "basic"); !strings.Contains(stderr, "gad: warning: tasks[1] ("+task2+")") {
		t.Errorf("plans get: stderr %q, want the warning about 1.2", stderr)
	}
}

// TestRemoteRefusals: through a server, a command it doesn't serve yet fails and names itself; a machine without a
// token for the server is told to join; and --db still reaches a database of this machine.
func TestRemoteRefusals(t *testing.T) {
	tw := newTwin(t, basicDB)
	code, out, stderr := tw.run(true, "", "requests", "list")
	if code != ExitError || out != "" || !strings.Contains(stderr, "gad: requests list isn't available through a server yet") {
		t.Errorf("requests list through a server: exit %d, stderr %q", code, stderr)
	}
	if code, _, stderr := tw.run(true, "", "plans", "get", "--json", basicID, "--db", tw.db); code != ExitOK {
		t.Errorf("plans get --db with a server in effect: exit %d: %s", code, stderr)
	}

	tw.global = t.TempDir() // a machine that never joined
	code, _, stderr = tw.run(true, "", "plans", "get", "--json", basicID)
	if code != ExitError || !strings.Contains(stderr, "this machine hasn't joined the server box") {
		t.Errorf("not joined: exit %d, stderr %q", code, stderr)
	}
}

// twoPlanSeed seeds basic.json and a second plan, other, for moves.
func twoPlanSeed(t *testing.T) string {
	t.Helper()
	db, _ := twoPlanDB(t)
	return db
}

// TestTwinTasks: the tasks and runs commands give the same answer through a server as on this machine, writes
// included, and a write through the server records the client's machine and
// session.
func TestTwinTasks(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	const phase1, task4 = "00000000-0000-7000-8000-000000000002", "00000000-0000-7000-8000-000000000004"
	for _, tc := range []struct {
		stdin string
		args  []string
		exit  int
	}{
		{"", []string{"tasks", "list", "basic"}, ExitOK},
		{"", []string{"tasks", "list", "basic", "--status", "todo", "--fields"}, ExitOK},
		{"", []string{"tasks", "list", "basic", "--phase", "basic:1"}, ExitOK},
		{"", []string{"tasks", "list", "--plan-status", "all", "--all-repos"}, ExitOK},
		{"", []string{"tasks", "list", "nosuch"}, ExitError},
		{"", []string{"tasks", "next", "basic", "--dry-run"}, ExitOK},
		{"", []string{"tasks", "next", "basic"}, ExitOK},
		{"", []string{"tasks", "next", "--plan-status", "all", "--all-repos"}, ExitOK},
		{"", []string{"runs", "list", "basic"}, ExitOK},
		{"", []string{"tasks", "start", "basic:2B.1"}, ExitOK},
		{"", []string{"tasks", "start", "basic:2B.1"}, ExitOK}, // its own session again
		{"", []string{"runs", "list", "--unfinished", "--all-repos"}, ExitOK},
		{"", []string{"tasks", "finish", "basic:2B.1", "--no-code", "--log", "Did it; checked it."}, ExitOK},
		{"", []string{"tasks", "finish", "basic:2B.1", "--no-code", "--log", "Again."}, ExitError},
		{"", []string{"runs", "start", "basic:1.2", "--dry-run"}, ExitOK},
		{"", []string{"runs", "start", "basic:9.9"}, ExitError},

		{`{"phase_id": "` + phase1 + `", "title": "A new one"}`, []string{"tasks", "create"}, ExitOK},
		{"", []string{"tasks", "create", `{"phase_id": "` + phase1 + `", "title": "Inline", "priority": "high"}`}, ExitOK},
		{`{"tasks": [{"phase_id": "` + phase1 + `", "title": "Bulk one"}, {"phase_id": "` + phase1 + `", "title": "Bulk two", "blocks": ["1.5"]}]}`, []string{"tasks", "create", "--dry-run"}, ExitOK},
		{`{"phase_id": "` + phase1 + `"}`, []string{"tasks", "create"}, ExitError},
		{`[{"title": "x"}]`, []string{"tasks", "create"}, ExitError},
		{"### A part\n\n**Priority**: Low\n**Design**: Sent as markdown.\n", []string{"tasks", "create", "basic:1"}, ExitOK},
		{"### A part\n", []string{"tasks", "create", "basic:9"}, ExitError},

		{"", []string{"tasks", "update", "basic:1.2", `{"title": "Renamed"}`}, ExitOK},
		{`{"tasks": [{"id": "` + task4 + `", "priority": "low"}]}`, []string{"tasks", "update"}, ExitOK},
		{`{"tasks": [{"id": "` + task4 + `"}]}`, []string{"tasks", "update", task4}, ExitUsage},
		{"", []string{"tasks", "update", task4, `{"title": "Stale", "updated_at": "2020-01-01T00:00:00Z"}`}, ExitError},
		{"", []string{"tasks", "update", task4, `{"status": "bogus"}`}, ExitError},
		{"", []string{"tasks", "update", "basic:1.3", `{"status": "in_progress"}`}, ExitOK},

		{"", []string{"tasks", "check", "basic:2B.1", "--no-github"}, ExitOK},
		{"", []string{"tasks", "check", "basic:1.2", "--no-github"}, ExitError}, // not finished
		{"", []string{"tasks", "move", "basic:1.4", `{"phase_id": "other:1"}`}, ExitOK},
		{"", []string{"tasks", "move", "basic:1.4", `{"phase_id": "other:1"}`}, ExitError}, // moved already
		{"", []string{"tasks", "delete", "basic:2B.1B", "--dry-run"}, ExitOK},
		{"", []string{"tasks", "delete", "basic:2B.1B"}, ExitOK},
		{"", []string{"tasks", "delete", "basic:2B.1B"}, ExitError},
		{`{"tasks": []}`, []string{"tasks", "delete"}, ExitOK},
		{`{"id": "` + task4 + `"}`, []string{"tasks", "delete"}, ExitUsage},
	} {
		if code, _, stderr := tw.same(tc.stdin, tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}

	// A task sent back as markdown, from its own side's get.
	for _, remote := range []bool{false, true} {
		_, md, _ := tw.run(remote, "", "tasks", "get", "basic:1.1", "--markdown")
		md = strings.Replace(md, "Write the schema", "Write the schemas", 1)
		if code, _, errb := tw.run(remote, md, "tasks", "update"); code != ExitOK || !strings.Contains(errb, "changed title") {
			t.Errorf("markdown update (server %v): exit %d: %s", remote, code, errb)
		}
	}

	// The two databases agree, and the server's changes name the joined machine and the session.
	for _, p := range []string{"basic", "other"} {
		_, a, _ := tw.run(false, "", "plans", "get", "--json", p)
		_, b, _ := tw.run(true, "", "plans", "get", "--json", p)
		if normal(a) != normal(b) {
			t.Errorf("plan %s differs after the same writes:\n local: %.500s\nserver: %.500s", p, a, b)
		}
	}
	// Every write after the seed, whatever its session, so that one that lost its session is counted, not skipped.
	var machines, workspaces, sessions, n int
	err := tw.st.DB().QueryRow(`SELECT COUNT(*), COUNT(CASE WHEN machine_id = ? THEN 1 END), COUNT(workspace_id),
		COUNT(CASE WHEN session = 'human' THEN 1 END) FROM changes
		WHERE command IS NOT NULL AND command NOT IN ('plans create', 'baseline')`, tw.machine).Scan(&n, &machines, &workspaces, &sessions)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || machines != n || workspaces != n || sessions != n {
		t.Errorf("changes through the server: %d, %d by the joined machine, %d with a workspace, %d in session human", n, machines, workspaces, sessions)
	}
}

// TestTwinRefs: the blockers and comments commands give the same answer through a server as on this machine.
func TestTwinRefs(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	const (
		task3, task4 = "00000000-0000-7000-8000-000000000003", "00000000-0000-7000-8000-000000000004"
		q1, q2       = "01980000-0000-7000-8000-00000000b001", "01980000-0000-7000-8000-00000000b002"
		c1, c2       = "01980000-0000-7000-8000-00000000c001", "01980000-0000-7000-8000-00000000c002"
	)
	for _, tc := range []struct {
		stdin string
		args  []string
		exit  int
	}{
		{"", []string{"blockers", "list", "basic"}, ExitOK},
		{"", []string{"blockers", "create", `{"id": "` + q1 + `", "kind": "user_question", "title": "Which one?", "holds": ["` + task4 + `"]}`}, ExitOK},
		{`{"blockers": [{"id": "` + q2 + `", "kind": "task", "task_id": "` + task3 + `", "blocking_task_id": "` + task4 + `"}]}`, []string{"blockers", "create", "--dry-run"}, ExitOK},
		{`{"blockers": [{"id": "` + q2 + `", "kind": "task", "task_id": "` + task3 + `", "blocking_task_id": "` + task4 + `"}]}`, []string{"blockers", "create"}, ExitOK},
		{"", []string{"blockers", "create", `{"kind": "user_question", "title": "No holds"}`}, ExitError},
		{"", []string{"blockers", "list", "basic", "--kind", "user", "--open"}, ExitOK},
		{"", []string{"blockers", "list", "--all-repos"}, ExitOK},
		{"", []string{"blockers", "list", "basic", "--task", task3}, ExitOK},
		{"", []string{"blockers", "list", "basic", "--kind", "bogus"}, ExitUsage},
		{"", []string{"blockers", "get", q1}, ExitOK},
		{"", []string{"blockers", "get", q1, q2}, ExitOK},
		{"", []string{"blockers", "get", "01980000-0000-7000-8000-00000000ffff"}, ExitError},

		{"", []string{"comments", "create", `{"id": "` + c1 + `", "plan_id": "` + basicID + `", "blocker_id": "` + q1 + `", "body": "Thinking."}`}, ExitOK},
		{`{"comments": [{"id": "` + c2 + `", "plan_id": "` + basicID + `", "parent_id": "` + c1 + `", "body": "A reply."}]}`, []string{"comments", "create"}, ExitOK},
		{"", []string{"comments", "create", `{"plan_id": "` + basicID + `", "body": "x", "actor": "me"}`}, ExitError},
		{"", []string{"comments", "list", "basic"}, ExitOK},
		{"", []string{"comments", "list", "--blocker", q1}, ExitOK},
		{"", []string{"comments", "list", "--blocker", "basic:B1"}, ExitOK},
		{"", []string{"comments", "list", "--blocker", "basic:B9"}, ExitError},
		{"", []string{"comments", "get", c1, c2}, ExitOK},
		{"", []string{"comments", "update", c1, `{"body": "Thought about it."}`}, ExitOK},
		{`{"comments": [{"id": "` + c2 + `", "body": "Edited reply."}]}`, []string{"comments", "update"}, ExitOK},
		{"", []string{"comments", "update", c1, `{"kind": "review"}`}, ExitError},

		{"", []string{"blockers", "update", q1, `{"outcome": "The first.", "review": "Checked."}`}, ExitOK},
		{`{"blockers": [{"id": "` + q2 + `", "title": "Waits on 1.4"}]}`, []string{"blockers", "update"}, ExitOK},
		{"", []string{"blockers", "update", q2, `{"title": "Stale", "updated_at": "2020-01-01T00:00:00Z"}`}, ExitError},
		{"", []string{"blockers", "update"}, ExitUsage},
		{"", []string{"comments", "delete", c1, "--dry-run"}, ExitOK},
		{"", []string{"comments", "delete", c1}, ExitOK},
		{"", []string{"comments", "delete", c1}, ExitError},
		{"", []string{"blockers", "delete", q2}, ExitOK},
		{`{"blockers": [{"id": "` + q1 + `"}]}`, []string{"blockers", "delete"}, ExitOK},
		{"", []string{"blockers", "delete"}, ExitUsage},
	} {
		if code, _, stderr := tw.same(tc.stdin, tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}
	_, a, _ := tw.run(false, "", "plans", "get", "--json", "basic")
	_, b, _ := tw.run(true, "", "plans", "get", "--json", "basic")
	if normal(a) != normal(b) {
		t.Errorf("plan basic differs after the same writes:\n local: %.500s\nserver: %.500s", a, b)
	}
}

// textDiff is the two texts around where they first differ.
func textDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	from := max(0, i-60)
	return fmt.Sprintf("%q vs %q", a[from:min(len(a), i+60)], b[from:min(len(b), i+60)])
}

// TestTwinNotesPhasesLinks: the notes, phases and links commands give the same answer through a server as on this
// machine, markdown included.
func TestTwinNotesPhasesLinks(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	const (
		task11         = "00000000-0000-7000-8000-000000000003"
		phase2B        = "00000000-0000-7000-8000-000000000005"
		n1, n2, p1, l1 = "01980000-0000-7000-8000-00000000d001", "01980000-0000-7000-8000-00000000d002", "01980000-0000-7000-8000-00000000e001", "01980000-0000-7000-8000-00000000f001"
	)
	bgNote := plan.SectionNoteID(basicID, plan.NoteBackground)
	for _, tc := range []struct {
		stdin string
		args  []string
		exit  int
	}{
		{"", []string{"notes", "list", "basic"}, ExitOK},
		{"", []string{"notes", "list", "basic", "--kind", "log", "--task", task11}, ExitOK},
		{"", []string{"notes", "list", "basic", "--kind", "breakdown"}, ExitUsage},
		{"", []string{"notes", "list", "basic", "--kind", "bogus"}, ExitUsage},
		{"", []string{"notes", "get", bgNote}, ExitOK},
		{"", []string{"notes", "get", bgNote, "--markdown"}, ExitOK},
		{"", []string{"notes", "create", `{"id": "` + n1 + `", "plan_id": "` + basicID + `", "kind": "log", "body": "- Another entry"}`}, ExitOK},
		{"", []string{"notes", "create", `{"plan_id": "` + basicID + `", "kind": "todos", "body": "- A to-do"}`}, ExitError},
		{`{"notes": [{"id": "` + n2 + `", "plan_id": "` + basicID + `", "kind": "log", "title": "A log entry", "body": "Did a thing."}]}`, []string{"notes", "create", "--dry-run"}, ExitOK},
		{`{"notes": [{"id": "` + n2 + `", "plan_id": "` + basicID + `", "kind": "log", "title": "A log entry", "body": "Did a thing."}]}`, []string{"notes", "create"}, ExitOK},
		{"", []string{"notes", "create", `{"plan_id": "` + basicID + `", "kind": "bogus", "body": "x"}`}, ExitError},
		{"", []string{"notes", "get", bgNote, n2}, ExitOK},
		{"## Project Background\n\n- Added as markdown\n", []string{"notes", "create", basicID}, ExitOK},
		{"## Future to-dos\n\n- Added as markdown\n", []string{"notes", "create", basicID}, ExitError},
		{"", []string{"notes", "update", n1, `{"body": "- Changed entry"}`}, ExitOK},
		{`{"notes": [{"id": "` + n2 + `", "title": "Renamed entry"}]}`, []string{"notes", "update"}, ExitOK},
		{"", []string{"notes", "update", n1, `{"body": "x", "updated_at": "2020-01-01T00:00:00Z"}`}, ExitError},
		{"", []string{"notes", "update"}, ExitUsage},
		{"", []string{"notes", "delete", n1, "--dry-run"}, ExitOK},
		{"", []string{"notes", "delete", n1}, ExitOK},
		{"", []string{"notes", "delete", n1}, ExitError},
		{"", []string{"log", "create", "basic", `{"task": "1.1", "body": "- Logged with log create."}`}, ExitOK},
		{`{"title": "From stdin", "body": "- From stdin."}`, []string{"log", "create", "basic"}, ExitOK},
		{"", []string{"log", "create", "basic", `{"body": "- Not saved."}`, "--dry-run"}, ExitOK},
		{"", []string{"log", "create", "basic", `{"task": "9.9", "body": "x"}`}, ExitError},
		{"", []string{"plans", "update", "basic", `{"instructions": "A rule of the plan's own."}`}, ExitOK},
		{"", []string{"plans", "update", "basic", `{"Work Log": "x"}`}, ExitError},

		{"", []string{"phases", "list", "basic"}, ExitOK},
		{"", []string{"phases", "get", phase2B}, ExitOK},
		{"", []string{"phases", "create", `{"id": "` + p1 + `", "plan_id": "` + basicID + `", "title": "A third phase"}`}, ExitOK},
		{"", []string{"phases", "create", `{"plan_id": "` + basicID + `"}`}, ExitError},
		{"", []string{"phases", "update", p1, `{"title": "Renamed phase"}`}, ExitOK},
		{"", []string{"phases", "update", phase2B, `{"slug": "4"}`}, ExitOK}, // renumbers 2B.1 and warns
		{`{"phases": [{"id": "` + p1 + `", "slug": "2B"}]}`, []string{"phases", "update"}, ExitOK},
		{"", []string{"phases", "delete", phase2B}, ExitError}, // has tasks
		{"", []string{"phases", "delete", phase2B, "--force", "--dry-run"}, ExitOK},
		{"", []string{"phases", "delete", p1, "--force"}, ExitOK},

		{"", []string{"links", "list", "basic"}, ExitOK},
		{"", []string{"links", "list", "basic", "--task", "1.2"}, ExitOK}, // a bare number, in the plan given
		{"", []string{"links", "create", `{"id": "` + l1 + `", "plan_id": "` + basicID + `", "to_plan_id": "other", "kind": "related"}`}, ExitOK},
		{"", []string{"links", "create", `{"plan_id": "` + basicID + `", "kind": "bogus"}`}, ExitError},
		{"", []string{"links", "list", "other"}, ExitOK},
		{"", []string{"links", "get", l1}, ExitOK},
		{"", []string{"links", "update", l1, `{"title": "See also"}`}, ExitOK},
		{"", []string{"links", "list", "basic", "--kind", "related"}, ExitOK},
		{"", []string{"links", "delete", l1}, ExitOK},
		{"", []string{"links", "delete", l1}, ExitError},
	} {
		if code, _, stderr := tw.same(tc.stdin, tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}

	// A note sent back as markdown, from its own side's get.
	for _, remote := range []bool{false, true} {
		_, md, _ := tw.run(remote, "", "notes", "get", n2, "--markdown")
		md = strings.Replace(md, "Did a thing.", "Did two things.", 1)
		if code, _, errb := tw.run(remote, md, "notes", "update"); code != ExitOK || !strings.Contains(errb, "1 note changed") {
			t.Errorf("markdown note update (server %v): exit %d: %s", remote, code, errb)
		}
		// A section sent by its name, to its plan.
		_, md, _ = tw.run(remote, "", "plans", "render", "basic", "--section", "Project Background")
		md = strings.Replace(md, "Ignored: outside the Task List section", "Ignored: not in the Task List", 1)
		if code, _, errb := tw.run(remote, md, "notes", "update", "basic"); code != ExitOK || !strings.Contains(errb, "1 note changed") {
			t.Errorf("markdown section update (server %v): exit %d: %s", remote, code, errb)
		}
	}
	for _, p := range []string{"basic", "other"} {
		_, a, _ := tw.run(false, "", "plans", "get", "--json", p)
		_, b, _ := tw.run(true, "", "plans", "get", "--json", p)
		if normal(a) != normal(b) {
			t.Errorf("plan %s differs after the same writes: %s", p, textDiff(normal(a), normal(b)))
		}
	}
}

// TestTwinAgentInstructions: an agent's change to a plan's Agent Instructions is refused without --user-asked, and
// made with it, through a server as on this machine: the client sends the words with the call.
func TestTwinAgentInstructions(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.vars = map[string]string{"GAD_SESSION": "agent-1"}
	const md = "## Agent Instructions\n\nNever push.\n"
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"notes", "create", basicID}, ExitError},
		{[]string{"notes", "create", basicID, "--user-asked", "yes"}, ExitError},
		{[]string{"notes", "create", basicID, "--user-asked", "add a rule: never push"}, ExitOK},
	} {
		code, _, stderr := tw.same(md, tc.args...)
		if code != tc.exit || code != ExitOK && !strings.Contains(stderr, "Agent Instructions are the user's") {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}
}

// TestTwinPlanReads: plans list, search and render, changes list and workspaces list and get give the same answer
// through a server as on this machine.
func TestTwinPlanReads(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"plans", "list"}, ExitOK},
		{[]string{"plans", "list", "--all-repos"}, ExitOK},
		{[]string{"plans", "list", "--all-repos", "--status", "active", "--stale-days", "0"}, ExitOK},
		{[]string{"plans", "list", "--all-repos", "--stale"}, ExitOK},
		{[]string{"plans", "search", "schema", "--all-repos"}, ExitOK},
		{[]string{"plans", "search", "basic", "schema"}, ExitOK},
		{[]string{"plans", "search", "the", "--all-repos", "--limit", "2"}, ExitOK},
		{[]string{"plans", "search", "nosuch", "schema"}, ExitError},
		{[]string{"plans", "render", "basic"}, ExitOK},
		{[]string{"plans", "render", "basic", "--section", "Work Log"}, ExitOK},
		{[]string{"plans", "render", "basic", "--section", "Nope"}, ExitError},
		{[]string{"plans", "render", "nosuch"}, ExitError},
		{[]string{"changes", "list", basicID}, ExitOK},
		{[]string{"changes", "list", basicID, "--agent", "nobody"}, ExitOK},
		{[]string{"changes", "list", "--machine", "nosuch"}, ExitError},
		{[]string{"changes", "list", "01980000-0000-7000-8000-0000000000ff"}, ExitError},
	} {
		if code, _, stderr := tw.same("", tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}

	// A write records a workspace on each side.
	tw.same("", "tasks", "start", "basic:1.2")
	_, out, _ := tw.same("", "workspaces", "list")
	var ws struct {
		Workspaces []struct{ Slug string } `json:"workspaces"`
	}
	if err := json.Unmarshal([]byte(out), &ws); err != nil || len(ws.Workspaces) != 1 {
		t.Fatalf("workspaces list: %v: %s", err, out)
	}
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"workspaces", "list", "--all-repos"}, ExitOK},
		{[]string{"workspaces", "get", ws.Workspaces[0].Slug}, ExitOK},
		{[]string{"workspaces", "get", ws.Workspaces[0].Slug, ws.Workspaces[0].Slug}, ExitError},
		{[]string{"workspaces", "get", "nosuch"}, ExitError},
		{[]string{"changes", "list", "--workspace", ws.Workspaces[0].Slug, "--branch", "nope"}, ExitOK},
	} {
		if code, _, stderr := tw.same("", tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}
}

// TestTwinPlanWrites: plans create, update and replace and changes undo give the same answer through a server as on
// this machine.
func TestTwinPlanWrites(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	md, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	_, doc, _ := tw.run(false, "", "plans", "get", "--json", "basic")
	doc = strings.NewReplacer(`"slug": "basic"`, `"slug": "basic-again"`, "-8000-000000000", "-8000-00000000a").Replace(doc)
	for _, tc := range []struct {
		stdin string
		args  []string
		exit  int
	}{
		{"", []string{"plans", "create", `{"title": "Made from a title", "objective": "To check."}`}, ExitOK},
		{"", []string{"plans", "create", `{"title": "Made from a title"}`}, ExitError}, // the slug is taken
		{"", []string{"plans", "create", `{"title": "Dry", "slug": "dry-run"}`, "--dry-run"}, ExitOK},
		{string(md), []string{"plans", "create", "--slug", "from-markdown"}, ExitOK},
		{doc, []string{"plans", "create"}, ExitOK},
		{doc, []string{"plans", "create"}, ExitError},
		{"", []string{"plans", "list"}, ExitOK},
		{"", []string{"plans", "update", "basic", `{"title": "Basic, renamed"}`}, ExitOK},
		{"", []string{"plans", "update", "basic", `{"status": "bogus"}`}, ExitUsage},
		{"", []string{"plans", "update", "basic", `{"slug": "other"}`}, ExitError},
		{"", []string{"plans", "update", "nosuch", `{"title": "x"}`}, ExitError},
		{"", []string{"plans", "replace", "basic", `{"old": "Write the schema", "new": "Write the schemas"}`, "--all"}, ExitOK},
		{"", []string{"plans", "replace", "basic", `{"old": "the", "new": "a"}`}, ExitError}, // more than once
		{"", []string{"plans", "replace", "basic", `{"old": "nowhere to be found", "new": "x"}`}, ExitError},
		{"", []string{"plans", "replace", "basic", `{"old": "x", "new": "x"}`}, ExitError},
		{"", []string{"changes", "list", "basic"}, ExitOK},
		{"", []string{"changes", "undo", "--of-session", "human", "from-markdown", "--dry-run"}, ExitOK},
		{"", []string{"changes", "undo", "--of-session", "human", "from-markdown"}, ExitOK},
		{"", []string{"changes", "undo", "01980000-0000-7000-8000-0000000000ff"}, ExitError},
		{"", []string{"changes", "undo", "--resolve", "bogus", "--of-session", "human"}, ExitUsage},
	} {
		if code, _, stderr := tw.same(tc.stdin, tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}
	// The whole plan sent back with a change.
	for _, remote := range []bool{false, true} {
		_, got, _ := tw.run(remote, "", "plans", "get", "--json", "basic")
		got = strings.Replace(got, `"title": "Basic`, `"title": "Whole basic`, 1)
		if code, _, errb := tw.run(remote, got, "plans", "update", "basic"); code != ExitOK || !strings.Contains(errb, "saved basic") {
			t.Errorf("whole plans update (server %v): exit %d: %s", remote, code, errb)
		}
	}
	for _, p := range []string{"basic", "from-markdown", "basic-again"} {
		_, a, _ := tw.run(false, "", "plans", "get", "--json", p)
		_, b, _ := tw.run(true, "", "plans", "get", "--json", p)
		if normal(a) != normal(b) {
			t.Errorf("plan %s differs after the same writes: %s", p, textDiff(normal(a), normal(b)))
		}
	}
}

// TestTwinArtifacts: the artifacts commands give the same answer through a server as on this machine, with and without
// --dir. The plans directory is the client's: through a server, the client
// reads a file the database has no text of, and checks new targets, itself.
func TestTwinArtifacts(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "research"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "research", "c.md"), []byte("On disk.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	disk := plan.FileVersion([]byte("On disk.\n"))
	const a1, a2, a3 = "01980000-0000-7000-8000-0000000aa001", "01980000-0000-7000-8000-0000000aa002", "01980000-0000-7000-8000-0000000aa003"
	for _, tc := range []struct {
		stdin string
		args  []string
		exit  int
	}{
		{"", []string{"artifacts", "list", "basic"}, ExitOK},
		{"", []string{"artifacts", "create", `{"id": "` + a1 + `", "plan_id": "` + basicID + `", "title": "Missing", "target": "notes/a.md"}`, "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "create", `{"id": "` + a2 + `", "plan_id": "basic", "title": "With text", "target": "notes/b.md", "text": "Hello.\n"}`, "--dir", dir}, ExitOK},
		{`{"artifacts": [{"id": "` + a3 + `", "plan_id": "` + basicID + `", "title": "On disk", "target": "research/c.md", "task_ids": ["1.1"]}]}`, []string{"artifacts", "create", "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "create", `{"plan_id": "` + basicID + `", "title": "Twice", "target": "notes/b.md"}`, "--dir", dir}, ExitError},
		{"", []string{"artifacts", "create", `{"plan_id": "` + basicID + `", "title": "No kind", "target": "elsewhere/x.md"}`, "--dir", dir}, ExitError},
		{"", []string{"artifacts", "list", "basic", "--kind", "note"}, ExitOK},
		{"", []string{"artifacts", "list", "basic", "--task", "basic:1.1"}, ExitOK},
		{"", []string{"artifacts", "get", a1}, ExitOK},
		{"", []string{"artifacts", "get", a1, a2, a3, "--text", "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "get", "basic:research-1", "--text", "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "update", `{"artifacts": [{"id": "research-1", "plan_id": "basic", "target": "research/c.md"}]}`, "--dir", dir}, ExitOK}, // a bare slug in its plan
		{"", []string{"artifacts", "update", a3, `{"text": "Changed.\n", "file_version": "stale"}`, "--dir", dir}, ExitError},
		{"", []string{"artifacts", "update", a3, `{"text": "Changed.\n", "file_version": "stale"}`, "--dir", dir, "--dry-run"}, ExitError}, // as the real one
		{"", []string{"artifacts", "update", a3, `{"text": "Changed.\n", "file_version": "` + disk + `"}`, "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "get", a3, "--text", "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "update", a2, `{"text": "Again.\n"}`, "--dir", dir}, ExitError}, // no file_version
		{`{"artifacts": [{"id": "` + a1 + `", "title": "Moved", "target": "notes/moved.md"}]}`, []string{"artifacts", "update", "--dir", dir}, ExitOK},
		{"", []string{"artifacts", "update", "basic:note-1", `{"title": "By its label"}`}, ExitOK},
		{"", []string{"artifacts", "delete", a1, "--dry-run"}, ExitOK},
		{"", []string{"artifacts", "delete", a1, a2}, ExitOK},
		{"", []string{"artifacts", "delete", a1}, ExitError},
	} {
		if code, _, stderr := tw.same(tc.stdin, tc.args...); code != tc.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(tc.args, " "), code, tc.exit, stderr)
		}
	}
	_, a, _ := tw.run(false, "", "plans", "get", "--json", "basic")
	_, b, _ := tw.run(true, "", "plans", "get", "--json", "basic")
	if normal(a) != normal(b) {
		t.Errorf("plan basic differs after the same writes: %s", textDiff(normal(a), normal(b)))
	}
}

// syncTwin runs sync commands both ways, each side with its own plans directory, since the files are the client's.
type syncTwin struct {
	*twin
	dirs [2]string // this machine's, and the client's of the server
}

// same runs a command both ways, with {dir} in args as each side's directory, and fails the test unless the two agree
// but for that, new IDs and times. It returns the exit code and stderr of this machine's.
func (st syncTwin) same(args ...string) (int, string) {
	st.t.Helper()
	var code [2]int
	var out, errs [2]string
	for i, dir := range st.dirs {
		a := make([]string, len(args))
		for j, arg := range args {
			a[j] = strings.ReplaceAll(arg, "{dir}", dir)
		}
		code[i], out[i], errs[i] = st.run(i == 1, "", a...)
		out[i] = normal(strings.ReplaceAll(out[i], dir, "{dir}"))
		errs[i] = normal(strings.ReplaceAll(errs[i], dir, "{dir}"))
	}
	if code[0] != code[1] || out[0] != out[1] || errs[0] != errs[1] {
		st.t.Errorf("gad %s:\n local: exit %d, stderr %q\nserver: exit %d, stderr %q\n  diff: %s",
			strings.Join(args, " "), code[0], errs[0], code[1], errs[1], textDiff(out[0], out[1]))
	}
	return code[0], errs[0]
}

// files fails the test unless every file in the two directories is the same, but for new IDs and times.
func (st syncTwin) files() {
	st.t.Helper()
	var got [2]map[string]string
	for i, dir := range st.dirs {
		got[i] = map[string]string{}
		entries, err := os.ReadDir(dir)
		if err != nil {
			st.t.Fatal(err)
		}
		for _, e := range entries {
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				st.t.Fatal(err)
			}
			got[i][e.Name()] = normal(strings.ReplaceAll(string(data), dir, "{dir}"))
		}
	}
	if len(got[0]) != len(got[1]) {
		st.t.Errorf("files differ: %v vs %v", slices.Sorted(maps.Keys(got[0])), slices.Sorted(maps.Keys(got[1])))
	}
	for name, text := range got[0] {
		if got[1][name] != text {
			st.t.Errorf("%s differs: %s", name, textDiff(text, got[1][name]))
		}
	}
}

// edit replaces old with new in a file of both directories.
func (st syncTwin) edit(name, old, new string) {
	st.t.Helper()
	for _, dir := range st.dirs {
		p := filepath.Join(dir, name)
		data, err := os.ReadFile(p)
		if err != nil {
			st.t.Fatal(err)
		}
		if !strings.Contains(string(data), old) {
			st.t.Fatalf("%s has no %q", p, old)
		}
		if err := os.WriteFile(p, []byte(strings.Replace(string(data), old, new, 1)), 0o644); err != nil {
			st.t.Fatal(err)
		}
	}
}

// TestTwinSync: sync push and pull give the same answer and write the same files through a server as on this machine
// : a pull, a push that merges, one that creates a plan, one that conflicts
// and how it's settled, --all both ways, and the refusals.
func TestTwinSync(t *testing.T) {
	st := syncTwin{twin: newTwin(t, twoPlanSeed), dirs: [2]string{t.TempDir(), t.TempDir()}}
	fresh, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range st.dirs {
		if err := os.WriteFile(filepath.Join(dir, "fresh.md"), bytes.Replace(fresh, []byte("# Basic Plan"), []byte("# Fresh Plan"), 1), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		edit  [3]string // a file, and text to replace in it both sides, before the command
		args  []string
		exit  int
		files bool // compare the directories after
	}{
		{args: []string{"sync", "pull", "basic", "--dir", "{dir}"}, files: true},
		{args: []string{"sync", "pull", "nope", "--dir", "{dir}"}, exit: ExitError},
		{edit: [3]string{"basic.md", "| Write the schema |", "| Write the schema twice |"}, args: []string{"sync", "push", "{dir}/basic.md"}, files: true},
		{args: []string{"sync", "push", "{dir}/fresh.md", "--dry-run"}, files: true},
		{args: []string{"sync", "push", "{dir}/fresh.md"}, files: true},
		{args: []string{"tasks", "update", "basic:1.2", `{"title": "From a command"}`}},
		{edit: [3]string{"basic.md", "| Write the schema twice |", "| Write the schema once |"}, args: []string{"sync", "push", "{dir}/basic.md"}, files: true},
		{args: []string{"tasks", "update", "basic:1.1", `{"title": "Command"}`}},
		{edit: [3]string{"basic.md", "| Write the schema once |", "| File |"}, args: []string{"sync", "push", "{dir}/basic.md"}, exit: ExitError, files: true},
		{args: []string{"sync", "push", "{dir}/basic.md", "--resolve=db", "--dry-run"}, files: true},
		{args: []string{"sync", "push", "{dir}/basic.md", "--resolve=file"}, files: true},
		{edit: [3]string{"basic.md", "| File |", "| Unpushed |"}, args: []string{"sync", "pull", "basic", "--dir", "{dir}"}, exit: ExitError},
		{edit: [3]string{"fresh.md", "# Fresh Plan", "# Fresh Plan, again"}, args: []string{"sync", "push", "--all", "{dir}"}, files: true},
		{args: []string{"tasks", "update", "basic:1.1", `{"title": "Command"}`}},
		{edit: [3]string{"basic.md", "| Unpushed |", "| Clash |"}, args: []string{"sync", "push", "--all", "{dir}"}, exit: ExitError},
		{args: []string{"sync", "pull", "--all", "{dir}", "--discard"}, files: true},
		{args: []string{"sync", "pull", "--all", "{dir}"}, files: true},
	} {
		if c.edit[0] != "" {
			st.edit(c.edit[0], c.edit[1], c.edit[2])
		}
		if code, stderr := st.same(c.args...); code != c.exit {
			t.Errorf("gad %s: exit %d, want %d: %s", strings.Join(c.args, " "), code, c.exit, stderr)
		}
		if c.files {
			st.files()
		}
	}
	_, a, _ := st.run(false, "", "plans", "get", "--json", "basic")
	_, b, _ := st.run(true, "", "plans", "get", "--json", "basic")
	if normal(a) != normal(b) {
		t.Errorf("plan basic differs after the same pushes: %s", textDiff(normal(a), normal(b)))
	}
}

// TestRemoteSessionCheck: through a server, the client still checks a write's session against its own transcripts
// before it sends anything: the server has none of them.
func TestRemoteSessionCheck(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.vars = map[string]string{"GAD_SESSION": "4f1c9a7e-no-such-session", "AI_AGENT": "claude-code", "HOME": t.TempDir()}
	code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Sent anyway"}`)
	if code != ExitUsage || !strings.Contains(stderr, "no Claude Code transcript") {
		t.Errorf("exit %d, stderr %q; want the transcript check to refuse", code, stderr)
	}
	tw.vars = nil
	if _, out, _ := tw.run(true, "", "tasks", "get", "basic:1.2"); strings.Contains(out, "Sent anyway") {
		t.Error("the refused update reached the server")
	}
	// A transcript where Claude Code keeps them lets the same write through.
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", "-work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "4f1c9a7e-no-such-session.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tw.vars = map[string]string{"GAD_SESSION": "4f1c9a7e-no-such-session", "AI_AGENT": "claude-code", "HOME": home}
	if code, _, stderr := tw.run(true, "", "tasks", "update", "basic:1.2", `{"title": "Sent"}`); code != ExitOK {
		t.Errorf("with a transcript: exit %d, %s", code, stderr)
	}
}

// TestTwinPlanReview: gad plans review records the user's review only with their words when an agent sends it, and an
// AI's with its model, through a server as on this machine; plans list shows the review and filters by it.
func TestTwinPlanReview(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.vars = map[string]string{"GAD_SESSION": "agent-1"}
	for _, tc := range []struct {
		args []string
		exit int
		want string // in stderr, or for ExitOK in stdout
	}{
		{[]string{"plans", "list", "--all-repos", "--review", "current"}, ExitOK, `"plans": []`},
		{[]string{"plans", "review", basicID}, ExitError, "its review is the user's"},
		{[]string{"plans", "review", basicID, "--ai"}, ExitUsage, "--ai needs --model"},
		{[]string{"plans", "review", basicID, "--model", "opus_5.5"}, ExitUsage, "add --ai"},
		{[]string{"plans", "review", basicID, "--ai", "--model", "Opus 5.5"}, ExitUsage, "want a model's short name"},
		{[]string{"plans", "list", "--review", "soon"}, ExitUsage, "want none, changed, current"},
		{[]string{"plans", "review", basicID, "--ai", "--model", "opus_5.5", "--dry-run"}, ExitOK, ""},
		{[]string{"plans", "list", "--all-repos", "--review", "current"}, ExitOK, `"plans": []`}, // the dry run saved nothing
		{[]string{"plans", "review", basicID, "--user-asked", "I read the whole plan"}, ExitOK, ""},
		{[]string{"plans", "review", basicID, "--ai", "--model", "opus_5.5"}, ExitOK, ""},
		{[]string{"plans", "list", "--all-repos", "--review", "current"}, ExitOK, `"ai_model": "opus_5.5"`},
		{[]string{"plans", "list", "--all-repos", "--review", "none"}, ExitOK, `"changes_since_human": 0`},
	} {
		code, stdout, stderr := tw.same("", tc.args...)
		got := stderr
		if code == ExitOK {
			got = stdout
		}
		if code != tc.exit || !strings.Contains(got, tc.want) {
			t.Errorf("gad %s: exit %d, want %d with %q: stderr %s, stdout %.400s", strings.Join(tc.args, " "), code, tc.exit, tc.want, stderr, stdout)
		}
	}
	// The reviewed plan is the only one --review current lists.
	_, stdout, _ := tw.same("", "plans", "list", "--all-repos", "--review", "current")
	if n := strings.Count(stdout, `"slug": `); n != 1 || !strings.Contains(stdout, basicID) {
		t.Errorf("--review current lists %d plans: %.600s", n, stdout)
	}
}

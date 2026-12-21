package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// provEnv is an Env with the given variables and a fake machine: host "testhost", working
// directory home/code/gad. Stat looks at the real file system, where tests put fake transcripts.
func provEnv(vars map[string]string, home string) (Env, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, NewID: plan.NewID,
		Getenv:   func(k string) string { return vars[k] },
		Hostname: func() (string, error) { return "testhost", nil },
		Getwd:    func() (string, error) { return filepath.Join(home, "code", "gad"), nil },
		Stat:     func(p string) error { _, err := os.Stat(p); return err },
	}, &out, &errb
}

// lastChange reads the newest change's provenance straight from the database.
func lastChange(t *testing.T, db string) (agent, host, user, cwd, session string) {
	t.Helper()
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	var a, h, u, c, s *string
	err = st.DB().QueryRow(`SELECT agent, host, user, cwd, session FROM changes ORDER BY id DESC LIMIT 1`).Scan(&a, &h, &u, &c, &s)
	if err != nil {
		t.Fatal(err)
	}
	str := func(p *string) string {
		if p == nil {
			return "<null>"
		}
		return *p
	}
	return str(a), str(h), str(u), str(c), str(s)
}

// TestWriteRecordsProvenance: a write records the agent, host,
// user, working directory (home as ~) and session, once the session's transcript is found.
func TestWriteRecordsProvenance(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	const id = "11111111-2222-3333-4444-555555555555"
	transcript := filepath.Join(home, ".claude", "projects", "-some-other-dir", id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "gad.db")
	env, _, errb := provEnv(map[string]string{
		"AI_AGENT": "claude-code_9-9-9_agent", "USER": "me", "HOME": home, "CLAUDE_CODE_SESSION_ID": id,
	}, home)
	if code := Run(env, []string{"plans", "create", "--db", db, `{"title": "Provenance"}`}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	agent, host, user, cwd, session := lastChange(t, db)
	if agent != "claude-code_9-9-9_agent" || host != "testhost" || user != "me" || cwd != "~/code/gad" || session != id {
		t.Errorf("recorded agent %q, host %q, user %q, cwd %q, session %q", agent, host, user, cwd, session)
	}

	// --session wins over the environment; GAD_SESSION=human needs no transcript.
	for _, tc := range []struct {
		args []string
		vars map[string]string
		want string
	}{
		{[]string{"--session", "human"}, map[string]string{}, "human"},
		{nil, map[string]string{"GAD_SESSION": "human"}, "human"},
	} {
		tc.vars["HOME"] = home
		env, _, errb := provEnv(tc.vars, home)
		args := append([]string{"plans", "update", planIDOf(t, db), "--db", db}, tc.args...)
		args = append(args, `{"title": "Provenance `+tc.want+`"}`)
		if code := Run(env, args); code != ExitOK {
			t.Fatalf("%v: exit %d: %s", tc.args, code, errb)
		}
		if _, _, _, _, s := lastChange(t, db); s != tc.want {
			t.Errorf("%v: session %q, want %q", tc.args, s, tc.want)
		}
	}
}

// TestHumanRefusedInAgent checks the guard on GAD_SESSION=human: with a variable that shows an agent is
// running the command, a write as "human" is refused and says how a person gets past it. A dry run
// writes nothing, so it passes.
func TestHumanRefusedInAgent(t *testing.T) {
	home := t.TempDir()
	db := filepath.Join(t.TempDir(), "gad.db")
	for _, name := range []string{"CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "AI_AGENT"} {
		for _, via := range []string{"flag", "env"} {
			vars := map[string]string{"HOME": home, name: "x"}
			args := []string{"plans", "create", "--db", db, `{"title": "Mine"}`}
			if via == "flag" {
				args = append([]string{"plans", "create", "--session", "human"}, args[2:]...)
			} else {
				vars["GAD_SESSION"] = "human"
			}
			env, _, errb := provEnv(vars, home)
			if code := Run(env, args); code != ExitUsage || !strings.Contains(errb.String(), "unsets "+name) {
				t.Errorf("%s via %s: exit %d: %s", name, via, code, errb)
			}
		}
	}
	env, _, errb := provEnv(map[string]string{"HOME": home, "GAD_SESSION": "human", "AI_AGENT": "claude-code"}, home)
	if code := Run(env, []string{"plans", "create", "--db", db, "--dry-run", `{"title": "Mine"}`}); code != ExitOK {
		t.Errorf("dry run as human in an agent: exit %d: %s", code, errb)
	}
}

// planIDOf returns the only plan's ID in db.
func planIDOf(t *testing.T, db string) string {
	t.Helper()
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	var id string
	if err := st.DB().QueryRow(`SELECT id FROM plans`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// TestWriteNeedsSession: a write without a session, or with a Claude Code session whose
// transcript isn't there, is refused with exit 2 before the database is opened. Reads and dry
// runs need none.
func TestWriteNeedsSession(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := t.TempDir()
	db := filepath.Join(dir, "gad.db")
	for _, tc := range []struct {
		name  string
		vars  map[string]string
		want  string
		extra []string // more arguments
	}{
		{"no session", map[string]string{}, "every write records its session", nil},
		// --dry-run=false is a write.
		{"--dry-run=false", map[string]string{}, "every write records its session", []string{"--dry-run=false"}},
		// The flag package records the last --session; refuse rather than check the first.
		{"repeated --session", map[string]string{}, "--session is given more than once", []string{"--session", "human", "--session", "abc-123"}},
		// The same for --dry-run: the first said no write, the last wrote with no session.
		{"repeated --dry-run", map[string]string{}, "--dry-run is given more than once", []string{"--dry-run=true", "--dry-run=false"}},
		// The Claude Code session passed another way still needs its transcript.
		{"claude session as GAD_SESSION", map[string]string{"CLAUDE_CODE_SESSION_ID": "abc-123", "GAD_SESSION": "abc-123"}, "no Claude Code transcript", nil},
		{"no transcript", map[string]string{"CLAUDE_CODE_SESSION_ID": "abc-123"}, "no Claude Code transcript", nil},
		{"claude agent, GAD_SESSION", map[string]string{"AI_AGENT": "claude-code_1", "GAD_SESSION": "abc-123"}, "no Claude Code transcript", nil},
		{"missing GAD_TRANSCRIPT", map[string]string{"GAD_SESSION": "abc-123", "GAD_TRANSCRIPT": filepath.Join(home, "none.log")}, "doesn't exist", nil},
		{"bad characters", map[string]string{"GAD_SESSION": "../x"}, "want letters, digits", nil},
	} {
		tc.vars["HOME"] = home
		env, out, errb := provEnv(tc.vars, home)
		code := Run(env, append([]string{"plans", "create", "--db", db, `{"title": "X"}`}, tc.extra...))
		if code != ExitUsage || out.Len() != 0 || !strings.Contains(errb.String(), tc.want) {
			t.Errorf("%s: exit %d, stderr %q; want exit 2 and %q", tc.name, code, errb, tc.want)
		}
		if _, err := os.Stat(db); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: the database was created", tc.name)
		}
	}

	// Another agent's session is only checked for being there, unless GAD_TRANSCRIPT names a file.
	env, _, errb := provEnv(map[string]string{"AI_AGENT": "other", "GAD_SESSION": "run-7", "HOME": home}, home)
	if code := Run(env, []string{"plans", "create", "--db", db, `{"title": "Other agent"}`}); code != ExitOK {
		t.Fatalf("other agent: exit %d: %s", code, errb)
	}

	// Reads and dry runs need no session.
	for _, args := range [][]string{
		{"plans", "list", "--db", db},
		{"plans", "create", "--db", db, "--dry-run", `{"title": "Dry"}`},
		{"tasks", "next", planIDOf(t, db), "--db", db, "--dry-run"},
	} {
		env, _, errb := provEnv(map[string]string{"HOME": home}, home)
		if code := Run(env, args); code != ExitOK {
			t.Errorf("%v: exit %d: %s", args, code, errb)
		}
	}
}

func TestTildeHome(t *testing.T) {
	t.Parallel()
	for _, tc := range [][3]string{
		{"/Users/me/code/gad", "/Users/me", "~/code/gad"},
		{"/Users/me", "/Users/me/", "~"},
		{"/Users/meadow/x", "/Users/me", "/Users/meadow/x"},
		{"/srv/x", "", "/srv/x"},
	} {
		if got := tildeHome(tc[0], tc[1]); got != tc[2] {
			t.Errorf("tildeHome(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

// TestWritesReview: plans replace and plans copy write, so they need a session as the other writes do.
func TestWritesReview(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		noun, verb string
		args       []string
		want       bool
	}{
		{"plans", "replace", nil, true},
		{"plans", "replace", []string{"--dry-run"}, false},
		{"plans", "copy", nil, true},
		{"plans", "get", nil, false},
	} {
		if got := writes(c.noun, c.verb, c.args); got != c.want {
			t.Errorf("writes(%s %s %v) = %v, want %v", c.noun, c.verb, c.args, got, c.want)
		}
	}
}

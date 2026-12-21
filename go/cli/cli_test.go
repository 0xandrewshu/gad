package cli

import (
	"bytes"
	"strings"
	"testing"
)

func run(t *testing.T, env map[string]string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	e := Env{
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(k string) string {
			if v, ok := env[k]; ok || k != "GAD_SESSION" {
				return v
			}
			return "human" // every write needs a session; tests that check that set it
		},
	}
	code = Run(e, args)
	return code, out.String(), errb.String()
}

// TestUsageErrors: a mistake exits 2 with one line and the help to read next, never the whole
// help. A noun alone, or nothing at all, prints that level's help.
func TestUsageErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string // in stderr
	}{
		{nil, "usage: gad <noun> <verb>"},
		{[]string{"plans"}, "details: gad plans <verb> --help"},
		{[]string{"tasks"}, "details: gad tasks <verb> --help"},
		{[]string{"foo", "convert"}, "see: gad --help"},
		{[]string{"convert", "plan"}, "see: gad --help"}, // the old verb-first order
		{[]string{"plan", "list"}, "see: gad --help"},    // the old singular noun
		{[]string{"plans", "bogus"}, "see: gad plans --help"},
		{[]string{"plans", "write"}, "see: gad plans --help"}, // renamed to create
		{[]string{"plans", "read"}, "see: gad plans --help"},  // renamed to get
		{[]string{"plans", "get"}, "see: gad plans get --help"},
		{[]string{"plans", "create", "--nope"}, "gad: plans create: flag provided but not defined: -nope\n  see: gad plans create --help\n"},
		{[]string{"plans", "update"}, "see: gad plans update --help"},
		{[]string{"plans", "get", "a", "b"}, "see: gad plans get --help"},
		{[]string{"plans", "get", "basic"}, "gad: plans get prints the plan as JSON, for scripts and jq. To read a plan, use gad plans render <plan> (markdown"},
		{[]string{"tasks", "get"}, "see: gad tasks get --help"},
		{[]string{"tasks", "update"}, "see: gad tasks update --help"},
		{[]string{"tasks", "create", "{}", "{}"}, "see: gad tasks create --help"},
		{[]string{"tasks", "list", "x", "--status", "nope"}, "see: gad tasks list --help"},
		{[]string{"plans", "apply", "x.md"}, "plans apply is retired; use gad sync push <dir>/<slug>.md\n  see: gad sync push --help\n"},
		{[]string{"help", "nope"}, "see: gad --help"},
		{[]string{"upgrade"}, "gad: unknown command \"upgrade\". Did you mean gad update?\n  see: gad update --help\n"},
		{[]string{"update", "--list", "rc"}, "--list moved: to list the builds of each channel, or of one: gad version --list [release|rc|dev]\n  see: gad version --help\n"},
		{[]string{"version", "rc"}, "takes no arguments; to list the builds of each channel, or of one: gad version --list"},
		{[]string{"version", "--list", "beta"}, "--list takes a channel (release, rc or dev)"},
		{[]string{"version", "--list", "rc", "dev"}, "--list takes a channel (release, rc or dev)"},
	} {
		code, _, stderr := run(t, nil, tc.args...)
		if code != ExitUsage {
			t.Errorf("gad %v: exit %d, want %d", tc.args, code, ExitUsage)
		}
		if !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: stderr %q, want %q in it", tc.args, stderr, tc.want)
		}
		if strings.Contains(tc.want, "see: ") && len(stderr) > 300 {
			t.Errorf("gad %v: %d bytes on stderr, want a short error (at most 300)", tc.args, len(stderr))
		}
	}
}

// TestHelpLevels: each way of asking for help exits 0 with its level's text, on stderr.
func TestHelpLevels(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "[Verbs: push pull]"},
		{[]string{"-h"}, "parts of a plan:"},
		{[]string{"help"}, "gad help <topic>: refs, json-input"},
		{[]string{"tasks", "--help"}, "next [<plan>] [--dry-run]"},
		{[]string{"help", "tasks"}, "next [<plan>] [--dry-run]"},
		{[]string{"tasks", "update", "--help"}, "usage: gad tasks update <task>"},
		{[]string{"tasks", "update", "x", "-h"}, "usage: gad tasks update <task>"},
		{[]string{"help", "tasks", "update"}, "usage: gad tasks update <task>"},
		{[]string{"help", "refs"}, "References:"},
		{[]string{"help", "exit-codes"}, "0  done"},
	} {
		code, stdout, stderr := run(t, nil, tc.args...)
		if code != ExitOK || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: exit %d, stdout %q, stderr %q; want exit 0 and %q on stderr", tc.args, code, stdout, stderr, tc.want)
		}
	}
	// Asking for help needs no session, even on a command that writes.
	noSession := map[string]string{"GAD_SESSION": ""}
	if code, _, stderr := run(t, noSession, "tasks", "update", "--help"); code != ExitOK || !strings.Contains(stderr, "usage: gad tasks update") {
		t.Errorf("tasks update --help with no session: exit %d, stderr %q", code, stderr)
	}
	// A "--help" inside a JSON argument is data, not a request for help.
	if code, _, stderr := run(t, noSession, "tasks", "update", "x", `{"title": "--help"}`); code != ExitUsage || !strings.Contains(stderr, "see: gad help session") {
		t.Errorf("--help inside JSON: exit %d, stderr %q; want the session refusal", code, stderr)
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	if code, _, stderr := run(t, nil, "--help"); code != ExitOK || !strings.Contains(stderr, "usage: gad") {
		t.Fatalf("--help: exit %d, stderr %q", code, stderr)
	}
}

func TestDBFlagDefault(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		env  map[string]string
		args []string
		want string
	}{
		{nil, nil, "gad.db"},
		{map[string]string{"GAD_DB": "/x/env.db"}, nil, "/x/env.db"},
		{map[string]string{"GAD_DB": "/x/env.db"}, []string{"--db", "flag.db"}, "flag.db"},
	} {
		e := Env{Stderr: &bytes.Buffer{}, Getenv: func(k string) string { return tc.env[k] }}
		fs := newFlagSet(e, "t")
		db := dbFlag(e, fs)
		if err := fs.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if *db != tc.want {
			t.Errorf("env %v args %v: db %q, want %q", tc.env, tc.args, *db, tc.want)
		}
	}
}

func TestParseFlagsInterspersed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		pos  string
		x    string
	}{
		{[]string{"a", "--x", "1", "b"}, "a b", "1"},
		{[]string{"--x", "1", "a", "b"}, "a b", "1"},
		{[]string{"a", "b", "--x", "1"}, "a b", "1"},
		{[]string{"a", "--", "--x", "b"}, "a --x b", ""},
		{[]string{"--x", "-1", "a"}, "a", "-1"},
	} {
		fs := newFlagSet(Env{Stderr: &bytes.Buffer{}}, "t")
		x := fs.String("x", "", "")
		pos, _, done := parseFlags(fs, tc.args)
		if done || strings.Join(pos, " ") != tc.pos || *x != tc.x {
			t.Errorf("%q: pos %q x %q done %v, want pos %q x %q", tc.args, pos, *x, done, tc.pos, tc.x)
		}
	}
}

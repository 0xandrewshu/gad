package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/plan"
	"gad/internal/skills"
)

// respondRig is a machine for gad respond: a stand-in claude and gad on PATH, the skill installed in a home folder, a
// terminal, and an Exec that records what it would start.
type respondRig struct {
	t                 *testing.T
	vars              map[string]string
	home, bin, gadDir string
	cwd, exe          string
	terminal          bool
	cfg               *config.Resolved
	started           []string // the path and argv Exec got
	environ           []string
}

func newRespondRig(t *testing.T) *respondRig {
	t.Helper()
	r := &respondRig{t: t, home: t.TempDir(), bin: t.TempDir(), gadDir: t.TempDir(), terminal: true}
	for _, p := range []string{filepath.Join(r.bin, "claude"), filepath.Join(r.gadDir, "gad")} {
		if err := os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil { //nolint:gosec // a test's stand-in program
			t.Fatal(err)
		}
	}
	r.exe = filepath.Join(r.gadDir, "gad")
	r.cwd = filepath.Join(r.home, "code", "shop")
	if err := os.MkdirAll(r.cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	r.vars = map[string]string{"PATH": r.bin + ":" + r.gadDir, "HOME": r.home}
	r.install(filepath.Join(r.home, ".claude", "skills"))
	return r
}

// install writes gad's skills into dir.
func (r *respondRig) install(dir string) {
	r.t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := writeSkill(skills.FS(), respondSkill, dir, true); err != nil {
		r.t.Fatal(err)
	}
}

func (r *respondRig) run(args ...string) (int, string, string) {
	r.t.Helper()
	r.started, r.environ = nil, nil
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, NewID: plan.NewID,
		Getenv:     func(k string) string { return r.vars[k] },
		Getwd:      func() (string, error) { return r.cwd, nil },
		Executable: func() (string, error) { return r.exe, nil },
		Terminal:   func() bool { return r.terminal },
		Config:     r.cfg,
		Exec: func(path string, argv, environ []string) error {
			r.started, r.environ = append([]string{path}, argv...), environ
			return nil
		},
	}
	code := Run(env, append([]string{"respond"}, args...))
	return code, out.String(), errb.String()
}

// path is the PATH the session would get, or "" when gad left it alone.
func (r *respondRig) path() string {
	for _, kv := range r.environ {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok && v != os.Getenv("PATH") {
			return v
		}
	}
	return ""
}

// It becomes claude in this folder, with the skill as its first prompt, the window and the scope its flags give, and
// claude's own arguments after --.
func TestRespondStartsClaude(t *testing.T) {
	t.Parallel()
	r := newRespondRig(t)
	claude := filepath.Join(r.bin, "claude")
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{nil, []string{claude, "claude", "--autocompact", "200000", "/gad-respond"}},
		{[]string{"--scope", "repo"}, []string{claude, "claude", "--autocompact", "200000", "/gad-respond repo"}},
		{[]string{"--compact", "120000", "--", "--model", "sonnet"}, []string{claude, "claude", "--autocompact", "120000", "/gad-respond", "--model", "sonnet"}},
		{[]string{"--compact", "auto", "--scope", "global", "--"}, []string{claude, "claude", "--autocompact", "auto", "/gad-respond"}},
		{[]string{"--", "--scope", "repo"}, []string{claude, "claude", "--autocompact", "200000", "/gad-respond", "--scope", "repo"}}, // claude's, not gad's
	} {
		code, out, errOut := r.run(tc.args...)
		if code != ExitOK || out != "" || !slices.Equal(r.started, tc.want) {
			t.Errorf("gad respond %v: exit %d, stdout %q, started %q, want %q\n%s", tc.args, code, out, r.started, tc.want, errOut)
		}
		if r.path() != "" {
			t.Errorf("gad respond %v: PATH changed, though gad on it is this one: %s", tc.args, r.path())
		}
		if !strings.Contains(errOut, r.cwd) || !strings.Contains(errOut, r.exe) {
			t.Errorf("gad respond %v: doesn't say where and with which gad: %s", tc.args, errOut)
		}
	}
}

// A checkout's own gad, which the gad on PATH isn't, goes first on PATH, so the session listens on its database.
func TestRespondUsesThisGad(t *testing.T) {
	t.Parallel()
	r := newRespondRig(t)
	checkout := filepath.Join(r.home, "code", "gad", "bin")
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	r.exe = filepath.Join(checkout, "gad")
	if err := os.WriteFile(r.exe, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // a test's stand-in program
		t.Fatal(err)
	}
	code, _, errOut := r.run()
	if code != ExitOK || r.path() != checkout+":"+r.vars["PATH"] {
		t.Fatalf("exit %d, PATH %q: %s", code, r.path(), errOut)
	}
	if !strings.Contains(errOut, "PATH="+checkout+":$PATH claude") {
		t.Errorf("doesn't show the PATH it sets: %s", errOut)
	}
}

// --dry-run prints the command and starts nothing, also where it couldn't start one.
func TestRespondDryRun(t *testing.T) {
	t.Parallel()
	r := newRespondRig(t)
	r.terminal = false
	r.vars["CLAUDECODE"] = "1"
	code, out, errOut := r.run("--dry-run", "--scope", "repo", "--", "--model", "sonnet")
	if code != ExitOK || out != "claude --autocompact 200000 '/gad-respond repo' --model sonnet\n" || r.started != nil {
		t.Errorf("exit %d, stdout %q, started %q: %s", code, out, r.started, errOut)
	}
	if !strings.Contains(errOut, "dry run: nothing started") {
		t.Errorf("stderr: %s", errOut)
	}
}

// It refuses, before it starts anything, what would leave a session that can't listen, and says what to do.
func TestRespondRefuses(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		set  func(r *respondRig)
		args []string
		code int
		want string
	}{
		"no claude":   {func(r *respondRig) { r.vars["PATH"] = r.gadDir }, nil, ExitError, "claude isn't on PATH"},
		"no skill":    {func(r *respondRig) { r.vars["HOME"] = r.t.TempDir() }, nil, ExitError, "skill isn't installed: gad skills install --yes"},
		"no terminal": {func(r *respondRig) { r.terminal = false }, nil, ExitError, "wants a terminal"},
		"an agent":    {func(r *respondRig) { r.vars["CLAUDE_CODE_SESSION_ID"] = "x" }, nil, ExitError, "an agent is running it ($CLAUDE_CODE_SESSION_ID is set)"},
		"a server": {func(r *respondRig) {
			r.cfg = &config.Resolved{DBPath: filepath.Join(r.home, "gad.db"), Server: "box"}
		}, nil, ExitError, "uses a gad server"},
		"an argument":   {nil, []string{"now"}, ExitUsage, "takes no argument; put claude's after --"},
		"a bad scope":   {nil, []string{"--scope", "all"}, ExitUsage, "--scope is global or repo"},
		"a small one":   {nil, []string{"--compact", "50000"}, ExitUsage, "100000 or more, or auto"},
		"not a number":  {nil, []string{"--compact", "100k"}, ExitUsage, "100000 or more, or auto"},
		"unknown flag":  {nil, []string{"--model", "sonnet"}, ExitUsage, "flag provided but not defined"},
		"help is fine":  {nil, []string{"--help"}, ExitOK, "gad respond [--scope"},
		"dry run, help": {nil, []string{"--dry-run", "--help"}, ExitOK, "gad respond [--scope"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newRespondRig(t)
			if tc.set != nil {
				tc.set(r)
			}
			code, out, errOut := r.run(tc.args...)
			if code != tc.code || out != "" || r.started != nil || !strings.Contains(errOut, tc.want) {
				t.Errorf("exit %d (want %d), stdout %q, started %q, stderr: %s", code, tc.code, out, r.started, errOut)
			}
		})
	}
}

// The skill is looked for where Claude Code looks: the repo's own first, then the user's. One that isn't this gad's
// is warned of, and used.
func TestRespondSkill(t *testing.T) {
	t.Parallel()
	r := newRespondRig(t)
	if err := os.WriteFile(filepath.Join(r.home, ".claude", "skills", respondSkill, "SKILL.md"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The screen clears as claude opens, so a skill that isn't this gad's is refused, not warned about.
	code, _, errOut := r.run()
	if code != ExitError || r.started != nil || !strings.Contains(errOut, "isn't this gad's: gad skills install --yes --replace, or --any-skill") {
		t.Errorf("a skill that differs: exit %d, started %q: %s", code, r.started, errOut)
	}
	if code, _, errOut = r.run("--any-skill"); code != ExitOK || r.started == nil {
		t.Errorf("--any-skill: exit %d, started %q: %s", code, r.started, errOut)
	}

	// In a repo with the skill of its own (a worktree's .git is a file), Claude Code still takes the user's first.
	repo := filepath.Join(r.home, "code", "gad")
	r.cwd = filepath.Join(repo, "go")
	if err := os.MkdirAll(r.cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".git"), []byte("gitdir: elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.install(filepath.Join(repo, ".claude", "skills"))
	code, _, errOut = r.run()
	if code != ExitError || !strings.Contains(errOut, "Claude Code takes your own before the repo's") {
		t.Errorf("the user's older skill over the repo's: exit %d: %s", code, errOut)
	}

	// Without the user's, the repo's is the one.
	r.vars["HOME"] = t.TempDir()
	code, _, errOut = r.run()
	if code != ExitOK || r.started == nil {
		t.Errorf("the repo's skill: exit %d, started %q: %s", code, r.started, errOut)
	}
	if err := os.WriteFile(filepath.Join(repo, ".claude", "skills", respondSkill, "SKILL.md"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut = r.run(); code != ExitError || !strings.Contains(errOut, "rebuild gad if you changed the skill") {
		t.Errorf("a repo skill that differs: exit %d: %s", code, errOut)
	}

	// One in the folder it starts in, below the repo's root, is found first, as Claude Code loads it.
	r.install(filepath.Join(r.cwd, ".claude", "skills"))
	if code, _, errOut = r.run(); code != ExitOK || r.started == nil {
		t.Errorf("the skill in the folder it starts in: exit %d, started %q: %s", code, r.started, errOut)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fake puts a `claude` that runs script on the PATH, and returns a checkout for it to run in.
func fake(t *testing.T, script string) (dir string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return checkout(t)
}

func checkout(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q", dir)
	cmd.Env = environ(os.Environ(), dir) // in a git hook, GIT_DIR names the hook's repo
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return dir
}

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const good = `{"type":"result","subtype":"success","is_error":false,"result":"x","structured_output":{"reply":"hi"},"session_id":"s-1"}`

func TestRun(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		problem      Problem
		detail       string
	}{
		{"a reply", "echo '" + good + "'", "", ""},
		{"no reply that fits", `echo '{"is_error":false,"result":"I can not say","session_id":"s"}'`, BadReply, "I can not say"},
		{"a null reply", `echo '{"is_error":false,"result":"","structured_output":null}'`, BadReply, ""},
		{"not JSON", "echo hello", BadReply, "its output isn't JSON"},
		{"not logged in", `echo '{"is_error":true,"subtype":"success","result":"Not logged in · Please run /login"}'; exit 1`, NotLoggedIn, "Not logged in · Please run /login"},
		{"usage limit", `echo '{"is_error":true,"result":"You have hit your session limit · resets 3pm"}'; exit 1`, UsageLimit, "You have hit your session limit · resets 3pm"},
		{"usage limit by status", `echo '{"is_error":true,"api_error_status":429,"result":"Try later"}'; exit 1`, UsageLimit, "Try later"},
		{"an error in JSON", `echo '{"is_error":true,"result":"No such model"}'; exit 1`, Failed, "No such model"},
		{"a reply with an error", `echo '{"is_error":true,"result":"Odd","structured_output":{"reply":"hi"}}'`, Failed, "Odd"},
		{"an error without JSON", "echo 'bad schema' >&2; exit 1", Failed, "bad schema"},
		{"no words at all", "exit 3", Failed, "exit status 3"},
		{"too old", `echo "error: unknown option '--restricted'" >&2; exit 1`, Outdated, "error: unknown option '--restricted'"},
		{"too much output", "cat >/dev/null; yes", BadReply, "it wrote too much"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fake(t, tc.script)
			got, err := Claude{}.Run(context.Background(), Request{Dir: dir, Prompt: "p", Schema: "{}"})
			if tc.problem == "" {
				if err != nil || string(got.Output) != `{"reply":"hi"}` || got.Session != "s-1" {
					t.Errorf("got %s %q, %v", got.Output, got.Session, err)
				}
				return
			}
			var e *Error
			if !errors.As(err, &e) || *e != (Error{tc.problem, tc.detail}) {
				t.Errorf("got %v", err)
			}
		})
	}
}

// TestCommand: the exact flags, folder, environment, stdin and settings of a run, and that nothing of it stays.
func TestCommand(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `
printf '%s\n' "$@" > "$SAW/args"; env > "$SAW/env"; pwd -P > "$SAW/pwd"; cat > "$SAW/stdin"
cp "${12}" "$SAW/settings"; cp "${14}" "$SAW/instructions"
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	for k, v := range map[string]string{
		"CLAUDECODE": "1", "CLAUDE_CODE_SESSION_ID": "other", "GAD_SESSION": "human", "AI_AGENT": "claude-code",
		"GIT_DIR": "/nowhere", "CLAUDE_CONFIG_DIR": "/conf",
	} {
		t.Setenv(k, v)
	}
	write(t, dir, map[string]string{
		".gitignore": "/.env\ntmp/\nsecret*\n", ".env": "K=1", "tmp/a/b": "x", "secret (1) *.txt": "x", "secretclé": "x", "kept.txt": "x",
		"AGENTS.md": "Be brief.", "CLAUDE.md": "No.",
	})
	prompt := "$(touch pwned) --dangerously-skip-permissions\n'quoted'"
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Prompt: prompt, Schema: `{"type":"object"}`}); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(saw, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	args := strings.Split(strings.TrimSpace(read("args")), "\n")
	if len(args) != 19 {
		t.Fatalf("%d arguments: %q", len(args), args)
	}
	settingsFile, instructionsFile := args[11], args[13]
	want := []string{
		"-p", "--restricted", "--strict-mcp-config", "--disable-slash-commands", "--tools", "Read,Grep,Glob",
		"--permission-mode", "dontAsk", "--permission-prompts", "none", "--settings", settingsFile, "--append-system-prompt-file", instructionsFile,
		"--output-format", "json", "--json-schema", `{"type":"object"}`, "--no-session-persistence",
	}
	if !slices.Equal(args, want) {
		t.Errorf("args\n%q\nwant\n%q", args, want)
	}
	for _, f := range []string{settingsFile, instructionsFile} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there", f)
		}
	}
	if got := read("stdin"); got != prompt {
		t.Errorf("stdin %q", got)
	}
	if got := strings.TrimSpace(read("pwd")); got != dir {
		t.Errorf("ran in %s", got)
	}
	if got := read("instructions"); got != "Be brief." {
		t.Errorf("instructions %q", got)
	}
	env := strings.Split(read("env"), "\n")
	for _, kv := range env {
		if k, _, _ := strings.Cut(kv, "="); slices.Contains([]string{"CLAUDECODE", "CLAUDE_CODE_SESSION_ID", "GAD_SESSION", "AI_AGENT", "GIT_DIR"}, k) {
			t.Errorf("the agent has %s", kv)
		}
	}
	if !slices.Contains(env, "CLAUDE_CONFIG_DIR=/conf") || !slices.Contains(env, "PWD="+dir) {
		t.Errorf("env %q", env)
	}
	var s struct {
		Permissions struct{ Deny []string }
	}
	if err := json.Unmarshal([]byte(read("settings")), &s); err != nil {
		t.Fatal(err)
	}
	d := literal(dir)
	if want := []string{
		"Read(/" + d + "/**/.env)", "Read(/" + d + "/**/.env.*)", "Read(/" + d + "/.git)", "Read(/" + d + "/.git/**)",
		"Read(/" + d + "/.env)", "Read(/" + d + "/secret??1???.txt)", "Read(/" + d + "/secretcl*)", "Read(/" + d + "/tmp/**)",
	}; !reflect.DeepEqual(s.Permissions.Deny, want) {
		t.Errorf("deny\n%q\nwant\n%q", s.Permissions.Deny, want)
	}
}

// TestInstructions: a project without AGENTS.md has CLAUDE.md, and a link out of the checkout isn't read.
func TestInstructions(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, out, map[string]string{"key": "secret"})
	if got := instructions(dir, nil); got != nil {
		t.Errorf("none: %q", got)
	}
	if err := os.Symlink(filepath.Join(out, "key"), filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if got := instructions(dir, nil); got != nil {
		t.Errorf("a link out: %q", got)
	}
	write(t, dir, map[string]string{"CLAUDE.md": "Hi"})
	if got := instructions(dir, nil); string(got) != "Hi" {
		t.Errorf("CLAUDE.md: %q", got)
	}
}

// TestIgnoredInstructions: the ones that git ignores aren't sent, also through a link that it doesn't ignore.
func TestIgnoredInstructions(t *testing.T) {
	dir := checkout(t)
	write(t, dir, map[string]string{".gitignore": "/AGENTS.md\n/private/\n", "AGENTS.md": "secret", "private/me.md": "secret"})
	if err := os.Symlink("private/me.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	closed, err := ignored(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := instructions(dir, closed); got != nil {
		t.Errorf("sent %q", got)
	}
	write(t, dir, map[string]string{".gitignore": "/private/\n"})
	if closed, err = ignored(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	if got := instructions(dir, closed); string(got) != "secret" {
		t.Errorf("not ignored anymore: %q", got)
	}
}

// TestInnerRepos: what a repo inside the checkout ignores is closed too, whether it's a submodule or not. One
// that git can't read stops the run.
func TestInnerRepos(t *testing.T) {
	dir := checkout(t)
	git := func(in string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", in, "-c", "user.name=x", "-c", "user.email=x@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = environ(os.Environ(), in)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v: %s", args, err, out)
		}
	}
	for _, name := range []string{"sub", "loose", "sub/deep"} {
		write(t, dir, map[string]string{name + "/.gitignore": "key.pem\n", name + "/key.pem": "secret", name + "/kept.txt": "x"})
		git(filepath.Join(dir, name), "init", "-q")
		git(filepath.Join(dir, name), "add", "kept.txt")
		git(filepath.Join(dir, name), "commit", "-q", "--no-verify", "-m", "x")
	}
	git(dir, "-c", "advice.addEmbeddedRepo=false", "add", "sub")
	closed, err := ignored(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sub/key.pem", "sub/.git/", "loose/key.pem", "sub/deep/key.pem"} {
		if !slices.Contains(closed, want) {
			t.Errorf("%s isn't closed: %q", want, closed)
		}
	}
	if slices.ContainsFunc(closed, func(s string) bool { return strings.HasSuffix(s, "kept.txt") || s == "sub/" || s == "loose/" }) {
		t.Errorf("too much is closed: %q", closed)
	}
	if err := os.Remove(filepath.Join(dir, "sub", ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	if closed, err := ignored(context.Background(), dir); err == nil {
		t.Errorf("a broken repo: %q", closed)
	}
	if err := os.RemoveAll(filepath.Join(dir, "sub", ".git")); err != nil {
		t.Fatal(err)
	}
	if closed, err := ignored(context.Background(), dir); err != nil || !slices.Contains(closed, "sub/") {
		t.Errorf("a submodule without its repo: %q, %v", closed, err)
	}
}

// TestNoRun: without claude, or when git can't say what it ignores, nothing is started.
func TestNoRun(t *testing.T) {
	dir := fake(t, "touch ran; echo '"+good+"'")
	plain := t.TempDir()
	var e *Error
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: plain, Schema: "{}"}); !errors.As(err, &e) || e.Problem != Failed || !strings.Contains(e.Detail, "not a git repository") {
		t.Errorf("outside a repo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(plain, "ran")); err == nil {
		t.Error("it ran anyway")
	}
	if !(Claude{}).Installed() {
		t.Error("not installed")
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Schema: "{}"}); !errors.As(err, &e) || e.Problem != NotInstalled {
		t.Errorf("no claude: %v", err)
	}
	if (Claude{}).Installed() {
		t.Error("installed")
	}
}

// TestStop: a run that's stopped, or takes too long, leaves no process behind, also one that ignores being asked.
func TestStop(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trap    string
		timeout time.Duration
		want    Problem
	}{
		{"stopped", "", time.Minute, Stopped},
		{"too slow", "", 2 * time.Second, TooSlow},
		{"one that won't stop", "trap '' TERM", time.Minute, Stopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pids := filepath.Join(t.TempDir(), "pids")
			t.Setenv("PIDS", pids)
			dir := fake(t, tc.trap+"\nsleep 60 &\necho $$ $! > $PIDS.new; mv $PIDS.new $PIDS\nwait; sleep 60\n")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				for i := 0; i < 200; i++ {
					if _, err := os.Stat(pids); err == nil {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				if tc.want == Stopped {
					cancel()
				}
			}()
			var e *Error
			if _, err := (Claude{Timeout: tc.timeout}).Run(ctx, Request{Dir: dir, Schema: "{}"}); !errors.As(err, &e) || e.Problem != tc.want {
				t.Fatalf("got %v", err)
			}
			b, err := os.ReadFile(pids)
			if tc.want == TooSlow && errors.Is(err, os.ErrNotExist) {
				t.Skip("this machine is so slow that the time was up before the agent had started")
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range strings.Fields(string(b)) {
				pid, err := strconv.Atoi(f)
				if err != nil {
					t.Fatal(err)
				}
				gone := false
				for i := 0; i < 100 && !gone; i++ { // a killed orphan is there until init collects it
					gone = errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
					time.Sleep(20 * time.Millisecond)
				}
				if !gone {
					t.Errorf("process %d is still there", pid)
				}
			}
		})
	}
}

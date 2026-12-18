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

	"github.com/google/uuid"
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
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Prompt: prompt, Schema: `{"type":"object"}`, Model: Model{Name: "claude-opus-5-5", Effort: "high"}}); err != nil {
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
	if len(args) != 24 {
		t.Fatalf("%d arguments: %q", len(args), args)
	}
	settingsFile, instructionsFile := args[11], args[13]
	want := []string{
		"-p", "--restricted", "--strict-mcp-config", "--disable-slash-commands", "--tools", "Read,Grep,Glob,Bash",
		"--permission-mode", "dontAsk", "--permission-prompts", "none", "--settings", settingsFile, "--append-system-prompt-file", instructionsFile,
		"--model", "claude-opus-5-5", "--effort", "high",
		"--output-format", "json", "--json-schema", `{"type":"object"}`, "--session-id", args[23],
	}
	if _, err := uuid.Parse(args[23]); err != nil {
		t.Errorf("session ID %q: %v", args[23], err)
	}
	if !slices.Equal(args, want) {
		t.Errorf("args\n%q\nwant\n%q", args, want)
	}
	for _, f := range []string{settingsFile, instructionsFile} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s is still there", f)
		}
	}
	if got := read("stdin"); got != prompt+shellPrompt {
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
		Permissions struct{ Allow, Deny []string }
	}
	if err := json.Unmarshal([]byte(read("settings")), &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Permissions.Allow, []string{"Bash"}) {
		t.Errorf("allow %q", s.Permissions.Allow)
	}
	d := literal(dir)
	if want := []string{
		"Read(/" + d + "/**/.env)", "Read(/" + d + "/**/.env.*)", "Read(/" + d + "/**/.git/**)", "Read(/" + d + "/.git)", "Read(/" + d + "/.git/**)",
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

// TestAddDirs: a run over two checkouts reads the second with --add-dir, is kept out of what's closed in each,
// and has both instructions, each under its folder.
func TestAddDirs(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `
printf '%s\n' "$@" > "$SAW/args"; cp "${12}" "$SAW/settings"; cp "${14}" "$SAW/instructions"
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	other := checkout(t)
	write(t, dir, map[string]string{".gitignore": "tmp/\n", "AGENTS.md": "Here."})
	write(t, other, map[string]string{".gitignore": "build/\n", "build/x": "x", "AGENTS.md": "There."})
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, AddDirs: []string{other, dir}, Schema: "{}"}); err != nil {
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
	if i := slices.Index(args, "--add-dir"); i < 0 || args[i+1] != other || slices.Index(args[i+1:], "--add-dir") >= 0 {
		t.Errorf("args %q: want one --add-dir %s", args, other)
	}
	var s struct {
		Permissions struct{ Deny []string }
	}
	if err := json.Unmarshal([]byte(read("settings")), &s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Read(/" + literal(dir) + "/.git/**)", "Read(/" + literal(dir) + "/**/.env)",
		"Read(/" + literal(other) + "/.git/**)", "Read(/" + literal(other) + "/**/.env)", "Read(/" + literal(other) + "/build/**)",
	} {
		if !slices.Contains(s.Permissions.Deny, want) {
			t.Errorf("deny lacks %s: %q", want, s.Permissions.Deny)
		}
	}
	want := "# The instructions of " + dir + "\n\nHere.\n\n# The instructions of " + other + "\n\nThere.\n\n"
	if got := read("instructions"); got != want {
		t.Errorf("instructions %q, want %q", got, want)
	}
}

// TestReadDirs: a folder opened to agents is read with --add-dir and kept out of what's closed in it, as a
// checkout is, but its AGENTS.md isn't given to the agent; one that's gone is left out.
func TestReadDirs(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `
printf '%s\n' "$@" > "$SAW/args"; cp "${12}" "$SAW/settings"; cp "${14}" "$SAW/instructions" 2>/dev/null; true
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	other := checkout(t)
	write(t, dir, map[string]string{"AGENTS.md": "Here."})
	write(t, other, map[string]string{".gitignore": "build/\n", "build/x": "x", "AGENTS.md": "There."})
	gone := filepath.Join(t.TempDir(), "gone")
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, ReadDirs: []string{other, gone, dir}, Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(saw, "args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSpace(string(b)), "\n")
	if i := slices.Index(args, "--add-dir"); i < 0 || args[i+1] != other || slices.Index(args[i+1:], "--add-dir") >= 0 {
		t.Errorf("args %q: want one --add-dir %s", args, other)
	}
	if b, _ := os.ReadFile(filepath.Join(saw, "settings")); !strings.Contains(string(b), "Read(/"+literal(other)+"/build/**)") {
		t.Errorf("settings don't close %s/build: %s", other, b)
	}
	if b, _ := os.ReadFile(filepath.Join(saw, "instructions")); string(b) != "Here." {
		t.Errorf("instructions %q, want only this checkout's", b)
	}
}

// TestFolders: a folder read whole is read with --add-dir, with the .git and git-ignored files of every repo in it
// closed, however deep, and none of its AGENTS.md given.
func TestFolders(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `
printf '%s\n' "$@" > "$SAW/args"; cp "${12}" "$SAW/settings"; true
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(folder, "a", "b", "c", "d")
	pkg := filepath.Join(folder, "node_modules", "pkg") // a checkout there has ignored files too
	for _, d := range []string{filepath.Join(folder, "loose"), deep, pkg} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, repo := range []string{deep, pkg} {
		git := exec.Command("git", "init", "-q", repo)
		git.Env = environ(os.Environ(), repo) // in a git hook, GIT_DIR names the hook's repo
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		write(t, repo, map[string]string{".gitignore": "secret/\n", "secret/key": "k", "AGENTS.md": "Deep."})
	}
	write(t, folder, map[string]string{"notes.txt": "n", "AGENTS.md": "Folder."})
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Folders: []string{folder}, Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(saw, "args"))
	if args := strings.Split(strings.TrimSpace(string(b)), "\n"); !slices.Contains(args, folder) {
		t.Errorf("args %q: want --add-dir %s", args, folder)
	}
	b, _ = os.ReadFile(filepath.Join(saw, "settings"))
	for _, want := range []string{
		"Read(/" + literal(folder) + "/**/.git/**)", "Read(/" + literal(deep) + "/secret/**)", "Read(/" + literal(pkg) + "/secret/**)",
		"Read(/" + literal(folder) + "/**/.env)",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("settings lack %s: %s", want, b)
		}
	}
	if strings.Contains(string(b), "notes.txt") {
		t.Errorf("a loose file is closed: %s", b)
	}
}

// TestFoldersInCheckout: a folder read whole inside a checkout has what that checkout ignores in it closed, and one
// that git ignores is left out of the run.
func TestFoldersInCheckout(t *testing.T) {
	saw := t.TempDir()
	dir := fake(t, `cp "${12}" "$SAW/settings"; echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	repo := checkout(t)
	write(t, repo, map[string]string{".gitignore": "*.key\nbuild/\n", "docs/a.md": "a", "docs/x.key": "k", "build/docs/b.md": "b"})
	docs := filepath.Join(repo, "docs")
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Folders: []string{docs}, Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(saw, "settings"))
	if want := "Read(/" + literal(docs) + "/x.key)"; !strings.Contains(string(b), want) {
		t.Errorf("settings lack %s: %s", want, b)
	}
	if strings.Contains(string(b), "a.md") {
		t.Errorf("a file git doesn't ignore is closed: %s", b)
	}

	ignoredDir := filepath.Join(repo, "build", "docs")
	if _, err := (Claude{}).Run(context.Background(), Request{Dir: dir, Folders: []string{ignoredDir}, Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(saw, "settings"))
	if want := "Read(/" + literal(ignoredDir) + "/**)"; !strings.Contains(string(b), want) {
		t.Errorf("an ignored folder: settings lack %s: %s", want, b)
	}
}

// TestEnv: with Env, claude is found on the PATH it gives for the checkout, not this process's, and runs with its
// variables, gad's own bin first on that PATH, and still without those that would tie it to another session.
func TestEnv(t *testing.T) {
	saw, bin := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\nenv > \"$SAW/env\"\necho '" + good + "'\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil { //nolint:gosec // a test's program
		t.Fatal(err)
	}
	dir := checkout(t)
	t.Setenv("PATH", "/usr/bin:/bin") // no claude here
	var asked []string
	c := Claude{Gad: "/opt/gad", DB: "/data/gad.db", Env: func(_ context.Context, d string) []string {
		asked = append(asked, d)
		return []string{"PATH=" + bin + ":/usr/bin:/bin", "SAW=" + saw, "FROM_SHELL=yes", "CLAUDE_SESSION=old", "GIT_DIR=/x"}
	}}
	if !c.Installed() {
		t.Error("not installed, with claude on Env's PATH")
	}
	if (Claude{}).Installed() {
		t.Error("installed, without claude on this process's PATH")
	}
	if _, err := c.Run(context.Background(), Request{Dir: dir, Prompt: "p", Schema: "{}"}); err != nil {
		t.Fatal(err)
	}
	if home, _ := os.UserHomeDir(); !slices.Equal(asked, []string{home, dir}) {
		t.Errorf("Env was asked for %q, want the home folder, then %s", asked, dir)
	}
	b, err := os.ReadFile(filepath.Join(saw, "env"))
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Split(strings.TrimSpace(string(b)), "\n")
	if !slices.Contains(env, "FROM_SHELL=yes") {
		t.Errorf("FROM_SHELL isn't there: %q", env)
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "CLAUDE_SESSION=") || strings.HasPrefix(kv, "GIT_DIR=") {
			t.Errorf("%s is there", kv)
		}
		if p, ok := strings.CutPrefix(kv, "PATH="); ok {
			if first, rest, _ := strings.Cut(p, ":"); filepath.Base(first) != "bin" || rest != bin+":/usr/bin:/bin" {
				t.Errorf("PATH = %s, want gad's bin, then Env's PATH", p)
			}
		}
	}
}

// TestModelLeftOut: without a model or an effort, Claude Code picks its own.
func TestModelLeftOut(t *testing.T) {
	got := args("s", "", Request{Schema: "{}"}, nil)
	if slices.Contains(got, "--model") || slices.Contains(got, "--effort") {
		t.Errorf("args %q", got)
	}
	if got := args("s", "", Request{Schema: "{}", Model: Model{Effort: "max"}}, nil); slices.Contains(got, "--model") || !slices.Contains(got, "max") {
		t.Errorf("args %q", got)
	}
}

// TestReadOnly: an agent that only reads gets no shell, and isn't told that it has one.
func TestReadOnly(t *testing.T) {
	got := args("s", "", Request{Schema: "{}", ReadOnly: true}, nil)
	if i := slices.Index(got, "--tools"); i < 0 || got[i+1] != "Read,Grep,Glob" {
		t.Errorf("args %q", got)
	}
}

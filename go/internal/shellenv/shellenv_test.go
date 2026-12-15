package shellenv

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// fakeShell writes a shell named name that, like a user's, prints something from its rc file and changes the
// environment, then runs the script gad gives it. ARGS records the flags it was given, and RUNS counts its starts in
// the file count.
func fakeShell(t *testing.T, name, rc string) (shell, count string) {
	t.Helper()
	dir := t.TempDir()
	shell, count = filepath.Join(dir, name), filepath.Join(dir, "count")
	body := `#!/bin/sh
echo "Welcome from the rc file"
echo "a warning from the rc file" >&2
echo x >> '` + count + `'
export FROM_RC=yes
export PATH="/from/rc:$PATH"
export WHERE="$(pwd -P)"
flags=""; i=1
for a; do
  if [ "$i" -lt "$#" ]; then flags="$flags $a"; fi
  last=$a; i=$((i+1))
done
export ARGS="${flags# }"
` + rc + `
eval "$last"
echo "Bye from the rc file"
`
	if err := os.WriteFile(shell, []byte(body), 0o700); err != nil { //nolint:gosec // a test's shell, to run
		t.Fatal(err)
	}
	return shell, count
}

func base(shell string) func() []string {
	return func() []string {
		return []string{"SHELL=" + shell, "PATH=/usr/bin:/bin", "HOME=/home/u", "KEPT=1", "PWD=/somewhere", "__MISE_DIFF=x"}
	}
}

func starts(t *testing.T, count string) int {
	t.Helper()
	b, err := os.ReadFile(count)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "x")
}

func TestForReadsTheShellsEnvironmentInTheFolder(t *testing.T) {
	shell, _ := fakeShell(t, "zsh", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &Resolver{Base: base(shell)}
	env := r.For(context.Background(), dir)

	want := map[string]string{
		"FROM_RC": "yes",
		"PATH":    "/from/rc:/usr/bin:/bin",
		"WHERE":   dir,
		"ARGS":    "-i -l -c",
		"KEPT":    "1",
	}
	for k, v := range want {
		if got := Get(env, k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains([]string{"PWD", "OLDPWD", "SHLVL", "_", "__MISE_DIFF"}, k) {
			t.Errorf("%s is in the environment: %v", k, env)
		}
		if strings.Contains(kv, "rc file") {
			t.Errorf("what the rc file printed is in the environment: %q", kv)
		}
	}
}

func TestReadStartsAnUnknownShellAsALoginShellOnly(t *testing.T) {
	shell, _ := fakeShell(t, "sh", "")
	env, err := Read(context.Background(), shell, t.TempDir(), base(shell)(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := Get(env, "ARGS"); got != "-l -c" {
		t.Errorf("ARGS = %q, want -l -c", got)
	}
}

func TestForFallsBackToTheBaseEnvironment(t *testing.T) {
	failing, _ := fakeShell(t, "zsh", "exit 3")
	noPath, _ := fakeShell(t, "zsh", "unset PATH")
	slow, _ := fakeShell(t, "zsh", "sleep 30")
	for _, tc := range []struct {
		name, shell string
	}{
		{"it fails", failing},
		{"it sets no PATH", noPath},
		{"it takes too long", slow},
		{"there's no SHELL", ""},
		{"SHELL is relative", "zsh"},
		{"SHELL isn't there", "/nowhere/zsh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := base(tc.shell)
			r := &Resolver{Base: b, Timeout: 300 * time.Millisecond}
			start := time.Now()
			env := r.For(context.Background(), t.TempDir())
			if !slices.Equal(env, b()) {
				t.Errorf("got %v, want the base environment %v", env, b())
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("it took %s", took)
			}
		})
	}
}

func TestForKeepsAFoldersEnvironmentForTheTTL(t *testing.T) {
	shell, count := fakeShell(t, "zsh", "")
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	r := &Resolver{Base: base(shell), Now: func() time.Time { return now }}
	dir, other := t.TempDir(), t.TempDir()
	ctx := context.Background()

	r.For(ctx, dir)
	r.For(ctx, dir+"/")
	if n := starts(t, count); n != 1 {
		t.Fatalf("the shell started %d times for one folder, want 1", n)
	}
	r.For(ctx, other)
	if n := starts(t, count); n != 2 {
		t.Fatalf("the shell started %d times for two folders, want 2", n)
	}
	now = now.Add(DefaultTTL - time.Second)
	r.For(ctx, dir)
	if n := starts(t, count); n != 2 {
		t.Fatalf("the shell started %d times before the TTL ran out, want 2", n)
	}
	now = now.Add(2 * time.Second)
	r.For(ctx, dir)
	if n := starts(t, count); n != 3 {
		t.Fatalf("the shell started %d times after the TTL ran out, want 3", n)
	}
}

func TestForKeepsAFailureForTheTTL(t *testing.T) {
	shell, count := fakeShell(t, "zsh", "exit 3")
	r := &Resolver{Base: base(shell)}
	dir := t.TempDir()
	r.For(context.Background(), dir)
	r.For(context.Background(), dir)
	if n := starts(t, count); n != 1 {
		t.Fatalf("the shell started %d times, want 1", n)
	}
}

func TestForStartsOneShellForRunsAtOnce(t *testing.T) {
	shell, count := fakeShell(t, "zsh", "sleep 0.2")
	r := &Resolver{Base: base(shell)}
	dir := t.TempDir()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if got := Get(r.For(context.Background(), dir), "FROM_RC"); got != "yes" {
				t.Errorf("FROM_RC = %q, want yes", got)
			}
		})
	}
	wg.Wait()
	if n := starts(t, count); n != 1 {
		t.Fatalf("the shell started %d times, want 1", n)
	}
}

func TestForGivesUpWaitingWhenTheCallerDoes(t *testing.T) {
	shell, _ := fakeShell(t, "zsh", "sleep 1")
	r := &Resolver{Base: base(shell)}
	dir := t.TempDir()
	go r.For(context.Background(), dir)
	time.Sleep(100 * time.Millisecond) // the first one is reading it
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if env := r.For(ctx, dir); !slices.Equal(env, base(shell)()) {
		t.Errorf("got %v, want the base environment", env)
	}
}

func TestLookPath(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	write := func(path string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(a, "tool"), 0o600) // not executable: passed over
	write(filepath.Join(b, "tool"), 0o700) //nolint:gosec // a test's program
	if err := os.Mkdir(filepath.Join(a, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=/nowhere", "PATH=relative:" + a + "::" + b}

	if got, err := LookPath("tool", env); err != nil || got != filepath.Join(b, "tool") {
		t.Errorf("LookPath(tool) = %q, %v; want %s", got, err, filepath.Join(b, "tool"))
	}
	if got, err := LookPath(filepath.Join(b, "tool"), nil); err != nil || got != filepath.Join(b, "tool") {
		t.Errorf("LookPath(an absolute path) = %q, %v", got, err)
	}
	for _, name := range []string{"dir", "missing"} {
		if _, err := LookPath(name, env); !errors.Is(err, exec.ErrNotFound) {
			t.Errorf("LookPath(%s) = %v, want exec.ErrNotFound", name, err)
		}
	}
	if _, err := LookPath(filepath.Join(a, "tool"), nil); err == nil {
		t.Error("LookPath(a file that isn't executable) found it")
	}
}

// TestReadRunsThePromptHooks: what bash and zsh run before a prompt (direnv's hook, say) runs before the environment is
// read, and what it prints is left out.
func TestReadRunsThePromptHooks(t *testing.T) {
	for name, rc := range map[string]string{
		"bash": `PROMPT_COMMAND='echo hooking; export HOOKED=bash'`,
		"zsh":  `hook() { echo hooking; export HOOKED=zsh; }; precmd_functions=hook`,
	} {
		shell, _ := fakeShell(t, name, rc)
		env, err := Read(context.Background(), shell, t.TempDir(), base(shell)(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if got := Get(env, "HOOKED"); got != name {
			t.Errorf("%s: HOOKED = %q", name, got)
		}
	}
}

// TestReadRunsARealBashsPromptCommand: a real bash, with a prompt hook in its profile the way direnv's is.
func TestReadRunsARealBashsPromptCommand(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("PROMPT_COMMAND='export HOOKED=\"$PWD\"'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env, err := Read(context.Background(), bash, dir, []string{"SHELL=" + bash, "PATH=/usr/bin:/bin", "HOME=" + home}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := Get(env, "HOOKED"); got != dir {
		t.Errorf("HOOKED = %q, want %q", got, dir)
	}
}

// TestReadStartsTheShellInItsOwnSession: a session has no controlling terminal until it opens one. In the server's
// session, an interactive zsh of a gad serve run in a terminal is a background job there, and is stopped when it reaches
// for the terminal, until the timeout.
func TestReadStartsTheShellInItsOwnSession(t *testing.T) {
	dir := t.TempDir()
	pidFile, release := filepath.Join(dir, "pid"), filepath.Join(dir, "release")
	shell, _ := fakeShell(t, "zsh", "echo $$ > '"+pidFile+"'; until [ -e '"+release+"' ]; do sleep 0.01; done")
	done := make(chan error, 1)
	go func() {
		_, err := Read(context.Background(), shell, dir, base(shell)(), time.Minute)
		done <- err
	}()
	var pid int
	for deadline := time.Now().Add(30 * time.Second); pid == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the shell didn't start")
		}
		b, err := os.ReadFile(pidFile)
		if err == nil && strings.HasSuffix(string(b), "\n") {
			if pid, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
				t.Fatal(err)
			}
		}
	}
	sid, err := unix.Getsid(pid)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	if sid != pid {
		t.Errorf("the shell %d is in session %d, not its own", pid, sid)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

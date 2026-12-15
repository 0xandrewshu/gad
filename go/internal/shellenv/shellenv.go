// Package shellenv reads the environment the user's login shell sets up in a folder, for the programs gad serve starts
// there. A server started by the service manager, or by hand in another folder, has another one: the PATH that
// `gad daemon start` saved, with the tool versions of the folder it ran in, and none of the shell's other variables
package shellenv

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// DefaultTTL is how long a folder's environment is kept: short enough to pick up a version that changed there, long
	// enough that a burst of runs doesn't start a shell each.
	DefaultTTL = 5 * time.Minute
	// DefaultTimeout is far more than a shell takes to start (0.1 s to 1 s); an rc file that waits for input hits it.
	DefaultTimeout = 10 * time.Second

	maxOutput = 4 << 20
	maxErrors = 4 << 10
	stopGrace = time.Second // between asking the shell to stop and killing it
)

// Resolver reads and keeps each folder's environment. The zero value is ready to use. It's safe for concurrent use.
type Resolver struct {
	Base    func() []string // the environment the shell starts from; nil is os.Environ
	TTL     time.Duration   // 0 is DefaultTTL
	Timeout time.Duration   // 0 is DefaultTimeout
	Log     *slog.Logger    // where it says what it read, and why it couldn't; nil says nothing
	Now     func() time.Time

	mu    sync.Mutex
	cache map[string]*entry
}

// entry is one folder's environment. done closes once env and at are set.
type entry struct {
	done chan struct{}
	env  []string
	at   time.Time
}

// For returns the environment for a program started in dir: what the user's shell sets up there, or, when that can't
// be read, the Base one. Runs for the same folder at once start one shell. A failure is kept as long as an environment
// is, so that a broken rc file doesn't hold up every run.
func (r *Resolver) For(ctx context.Context, dir string) []string {
	dir = filepath.Clean(dir)
	now := r.now()
	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]*entry{}
	}
	e := r.cache[dir]
	if e != nil && closed(e.done) && now.Sub(e.at) >= r.ttl() {
		e = nil
	}
	if e == nil {
		e = &entry{done: make(chan struct{})}
		r.cache[dir] = e
		// Not cut short by the caller, who waits as the others do: the result is kept for the next ones.
		go func(ctx context.Context) {
			e.env = r.resolve(ctx, dir)
			e.at = r.now()
			close(e.done)
		}(context.WithoutCancel(ctx))
	}
	r.mu.Unlock()
	select {
	case <-e.done:
		return slices.Clone(e.env)
	case <-ctx.Done():
		return r.base()
	}
}

func closed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func (r *Resolver) resolve(ctx context.Context, dir string) []string {
	base := r.base()
	start := time.Now()
	shell := Get(base, "SHELL")
	env, err := Read(ctx, shell, dir, base, r.timeout())
	if err != nil {
		if r.Log != nil {
			r.Log.Warn("gad couldn't read your shell's environment: what it starts there gets gad's own", "folder", dir, "shell", shell, "why", err.Error())
		}
		return base
	}
	if r.Log != nil {
		r.Log.Info("Read your shell's environment", "folder", dir, "shell", shell, "duration_ms", time.Since(start).Milliseconds())
	}
	return env
}

func (r *Resolver) base() []string {
	if r.Base == nil {
		return os.Environ()
	}
	return r.Base()
}

func (r *Resolver) now() time.Time {
	if r.Now == nil {
		return time.Now()
	}
	return r.Now()
}

func (r *Resolver) ttl() time.Duration {
	if r.TTL == 0 {
		return DefaultTTL
	}
	return r.TTL
}

func (r *Resolver) timeout() time.Duration {
	if r.Timeout == 0 {
		return DefaultTimeout
	}
	return r.Timeout
}

// interactive are the shells whose rc file, which the user's PATH and version manager are usually set up in, is read
// only by an interactive shell. Any other is started as a login shell only.
var interactive = []string{"zsh", "bash", "fish"}

// promptHooks run what each shell runs before its first prompt, which -c skips: direnv, and mise without its shims, set
// up a folder there (PROMPT_COMMAND, precmd_functions, the fish_prompt event). What they print is left out.
var promptHooks = map[string]string{
	"bash": `{ eval "${PROMPT_COMMAND:-}"; } >/dev/null 2>&1; `,
	"zsh":  `{ for __gad_hook in $precmd_functions; do "$__gad_hook"; done; } >/dev/null 2>&1; `,
	"fish": `emit fish_prompt >/dev/null 2>&1; `,
}

// Read starts shell in dir, from the environment base, and returns the environment it then has. It's the user's login
// shell, so it reads their rc files, and a version manager there (mise, asdf, direnv) sets up dir as it would in a
// terminal. What the rc files print is left out. It gives up after timeout.
func Read(ctx context.Context, shell, dir string, base []string, timeout time.Duration) ([]string, error) {
	if shell == "" {
		return nil, errors.New("SHELL isn't set")
	}
	if !filepath.IsAbs(shell) {
		return nil, fmt.Errorf("SHELL isn't an absolute path: %s", shell)
	}
	marker := "__GAD_ENV_" + rand.Text() + "__"
	script := promptHooks[filepath.Base(shell)] + "printf '\\n%s\\n' " + marker + "; command env -0; printf '\\n%s\\n' " + marker
	args := []string{"-l", "-c", script}
	if slices.Contains(interactive, filepath.Base(shell)) {
		args = []string{"-i", "-l", "-c", script}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, args...) //nolint:gosec // the user's own login shell, with a fixed script
	cmd.Dir = dir
	cmd.Env = starting(base)
	// stdin is /dev/null: an rc file that asks something gets no answer. Its own session, so that it has no terminal: a
	// server run in one would have its interactive shell stopped for reaching for it. A session is a process group too,
	// so that stopping the shell also stops what the rc files started.
	stdout, stderr := &capped{max: maxOutput}, &capped{max: maxErrors}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = stopGrace
	runErr := cmd.Run()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("it took more than %s", timeout)
	}
	env, ok := between(stdout.Bytes(), marker)
	switch {
	case ok && Get(env, "PATH") != "":
		return env, nil // also when the shell exited with an error after printing it: an rc file's logout step, say
	case ok:
		return nil, errors.New("it has no PATH")
	case runErr != nil:
		if said := lastLine(stderr.Bytes()); said != "" {
			return nil, fmt.Errorf("%w: %s", runErr, said)
		}
		return nil, runErr
	case stdout.over:
		return nil, errors.New("it printed too much")
	}
	return nil, errors.New("it didn't print its environment")
}

// starting is base as the shell starts from it: without the folder it was in, and without mise's session, which would
// otherwise tell mise that a folder is already set up.
func starting(base []string) []string {
	return slices.DeleteFunc(slices.Clone(base), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return k == "PWD" || k == "OLDPWD" || strings.HasPrefix(k, "__MISE_")
	})
}

// dropped are the variables that describe the shell gad read, not the environment it set up.
var dropped = []string{"PWD", "OLDPWD", "SHLVL", "_"}

// between parses what env -0 printed between the two markers.
func between(out []byte, marker string) ([]string, bool) {
	m := []byte("\n" + marker + "\n")
	_, rest, ok := bytes.Cut(out, m)
	if !ok {
		return nil, false
	}
	body, _, ok := bytes.Cut(rest, m)
	if !ok {
		return nil, false
	}
	var env []string
	for kv := range bytes.SplitSeq(body, []byte{0}) {
		k, _, ok := bytes.Cut(kv, []byte("="))
		if !ok || len(k) == 0 || slices.Contains(dropped, string(k)) {
			continue
		}
		env = append(env, string(kv))
	}
	return env, true
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Get is key's value in env, the last one when it's there twice, as exec.Cmd uses it; "" when it isn't there.
func Get(env []string, key string) string {
	for _, kv := range slices.Backward(env) {
		if k, v, ok := strings.Cut(kv, "="); ok && k == key {
			return v
		}
	}
	return ""
}

// LookPath finds the program name on env's PATH, as exec.LookPath does on the process's own. A name with a slash in it
// is used as it is. The path it returns is absolute.
func LookPath(name string, env []string) (string, error) {
	if strings.Contains(name, "/") {
		if err := executable(name); err != nil {
			return "", &exec.Error{Name: name, Err: err}
		}
		return filepath.Abs(name)
	}
	for _, dir := range filepath.SplitList(Get(env, "PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue // the working folder, or one relative to it: not where a program gad starts should come from
		}
		path := filepath.Join(dir, name)
		if executable(path) == nil {
			return path, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

func executable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return fs.ErrPermission
	}
	return nil
}

// capped keeps the first max bytes written to it, and notes that there were more.
type capped struct {
	bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); len(p) > room {
		c.over = true
		if room > 0 {
			c.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// Package service has the system's own service manager run gad in the background: launchd on a Mac, and
// systemd --user on Linux, WSL included. It starts gad at login and
// again after a crash. gad never puts itself in the background.
package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ErrUnavailable is for a machine with no service manager that gad can use. The error around it says why.
var ErrUnavailable = errors.New("no service manager")

// marker is in each file gad writes, so it never replaces or deletes one that someone else wrote.
const marker = "Written by gad daemon start"

// EnvDaemon is set for the gad that the service manager runs.
const EnvDaemon = "GAD_DAEMON"

// Spec is what to run.
type Spec struct {
	Exe  string // gad's absolute path
	Port int
	// APIPort is the port gad serve answers other machines on.
	APIPort int
	Home    string // the global config directory: GAD_HOME
	ErrLog  string // what gad prints before its log is open, where the manager doesn't keep that itself
	// Poll runs a client machine's poller, gad daemon poll, in place of gad serve; Port and APIPort are then unused.
	Poll bool
	// Path is the PATH it gets: the manager's own is too short to find claude. "" keeps the manager's.
	Path string
}

// State is what's there now.
type State struct {
	File      string // the service file's path, whether it's there or not
	Installed bool   // it's there
	Port      int    // the page's port in it; 0 when there's none
	APIPort   int    // the API's port in it; 0 when there's none, as in a service written before there were two
	PID       int    // 0 when it isn't running, also while the manager waits to start it again
}

// Run runs a program and returns what it printed. The exit code is 0 unless it ran and failed; err is for one that
// couldn't run.
type Run func(ctx context.Context, name string, args ...string) (out string, code int, err error)

// Manager is one user's service manager.
type Manager struct {
	file string
	home string
	sys  system
	wait time.Duration // between looks at whether the service is gone
}

// system is what differs between launchd and systemd.
type system interface {
	render(s Spec) string
	// start loads the file and runs it. Nothing is loaded before.
	start(ctx context.Context) error
	// stop ends it and unloads the file, which someone may have deleted. The service is loaded.
	stop(ctx context.Context) error
	// removed is called once the file is gone.
	removed(ctx context.Context) error
	look(ctx context.Context) (loaded, error)
}

// loaded is the service that the manager knows by gad's name.
type loaded struct {
	is   bool
	pid  int    // 0 when it isn't running
	from string // the file it was loaded from, which may be gone
}

// New is the service manager of goos. home is the user's home directory.
func New(goos, home string, uid int, getenv func(string) string, run Run) (*Manager, error) {
	if home == "" {
		return nil, errors.New("can't find your home directory: HOME isn't set")
	}
	switch goos {
	case "darwin":
		file := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
		return &Manager{file, home, launchd{file, "gui/" + strconv.Itoa(uid), run}, 100 * time.Millisecond}, nil
	case "linux":
		dir := getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(home, ".config")
		}
		file := filepath.Join(dir, "systemd", "user", unit)
		return &Manager{file, home, systemd{file, run}, 100 * time.Millisecond}, nil
	}
	return nil, fmt.Errorf("%w: gad knows launchd (Mac) and systemd (Linux), and this is %s: run gad serve under your own supervisor", ErrUnavailable, goos)
}

var (
	portArg    = regexp.MustCompile(`--port=(\d+)`)
	apiPortArg = regexp.MustCompile(`--api-port=(\d+)`)
)

// State looks at the service file and asks the manager.
func (m *Manager) State(ctx context.Context) (State, error) {
	s, err := m.OnDisk()
	if err != nil {
		return s, err
	}
	l, err := m.look(ctx)
	s.PID = l.pid
	return s, err
}

// look refuses a service that has gad's name but comes from another file: it isn't this gad's to stop.
func (m *Manager) look(ctx context.Context) (loaded, error) {
	l, err := m.sys.look(ctx)
	if err == nil && l.is && l.from != "" && resolved(l.from) != resolved(m.file) {
		return loaded{}, fmt.Errorf("a service with the daemon's name is loaded from %s, not %s, so gad leaves it alone: remove it first", l.from, m.file)
	}
	return l, err
}

// resolved is path without symlinks in its directory. The file itself may be gone.
func resolved(path string) string {
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path))
	}
	return filepath.Clean(path)
}

// Lock keeps other gads from changing the service until unlock: one that cleans up after a failed start would
// remove what another just installed. It locks the home directory itself, so that no file is left.
func (m *Manager) Lock() (unlock func(), err error) {
	f, err := os.Open(m.home)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
	if errors.Is(err, syscall.EWOULDBLOCK) {
		_ = f.Close()
		return nil, errors.New("another gad is starting or stopping the daemon: try again when it's done")
	}
	return func() { _ = f.Close() }, nil // a file system without locks isn't a reason to refuse
}

// OnDisk is State without asking the manager, so without PID.
func (m *Manager) OnDisk() (State, error) {
	s := State{File: m.file}
	b, err := os.ReadFile(m.file)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if !strings.Contains(string(b), marker) {
		return s, fmt.Errorf("gad didn't write %s, so it leaves it alone: move it away first", m.file)
	}
	s.Installed = true
	if p := portArg.FindSubmatch(b); p != nil {
		s.Port, _ = strconv.Atoi(string(p[1])) //nolint:errcheck // digits; 0 if there are too many
	}
	if p := apiPortArg.FindSubmatch(b); p != nil {
		s.APIPort, _ = strconv.Atoi(string(p[1])) //nolint:errcheck // as above
	}
	return s, nil
}

// Install writes the service and starts it, in place of the one that's there. If that fails, none is left.
func (m *Manager) Install(ctx context.Context, s Spec) error {
	for _, v := range []string{s.Exe, s.Home, s.ErrLog} {
		if strings.ContainsFunc(v, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return fmt.Errorf("%q can't go in a service file", v)
		}
	}
	if _, err := m.Remove(ctx); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(m.file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(m.file, []byte(m.sys.render(s)), 0o600); err != nil {
		return err
	}
	if err := m.sys.start(ctx); err != nil {
		if _, undo := m.Remove(context.WithoutCancel(ctx)); undo != nil {
			return fmt.Errorf("%w (and %s is still there: %w)", err, m.file, undo)
		}
		return err
	}
	return nil
}

// Remove stops the service and deletes its file. It returns whether there was one.
func (m *Manager) Remove(ctx context.Context) (bool, error) {
	s, err := m.OnDisk()
	if err != nil {
		return false, err
	}
	l, err := m.look(ctx)
	if err != nil {
		return false, err
	}
	if !l.is && !s.Installed {
		return false, nil
	}
	if l.is {
		if err := m.sys.stop(ctx); err != nil {
			return false, err
		}
	}
	if err := os.Remove(m.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := m.sys.removed(ctx); err != nil {
		return false, err
	}
	// A manager may answer before the process has ended, and then refuses to start another.
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(m.wait) {
		l, err := m.look(ctx)
		if err != nil || !l.is {
			return true, err
		}
		if time.Now().After(end) {
			return true, errors.New("the service is still stopping after 10 seconds")
		}
	}
}

// failed is an error for a program that ran and didn't succeed.
func failed(out string, code int, name string, args ...string) error {
	return fmt.Errorf("%s %s: exit %d: %s", name, strings.Join(args, " "), code, strings.Join(strings.Fields(out), " "))
}

// Exec is the Run for real use. What programs say is matched, so it's asked for in English.
func Exec(ctx context.Context, name string, args ...string) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // launchctl or systemctl
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && ctx.Err() == nil {
		return string(out), exit.ExitCode(), nil
	}
	return string(out), 0, err
}

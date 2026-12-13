package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gad/internal/agent"
	"gad/internal/release"
)

// A running gad serve keeps up with the installed gad: after an update it becomes the new one

const (
	// lookEvery is how often the server looks whether its gad was replaced.
	lookEvery = 2 * time.Second
	// restartWithin is what the user is told, also by gad update. drainFor leaves some of it for the rest.
	restartWithin = agent.DefaultTimeout
	drainFor      = restartWithin - 20*time.Second
	// tryFor is how long the new gad may take to open the database, which it may first have to upgrade.
	tryFor = 2 * time.Minute
)

// envRestart is set for the gad that a server runs to try it, and for the one it becomes: neither is a command of
// the user's, so they don't start an update or show what the last one did.
const envRestart = "GAD_SERVE_RESTART"

// drainer is the server's agents: *api.Agents.
type drainer interface {
	Drain()
	Resume()
	Running() int
}

// follow is what a running server needs to know to follow its gad.
type follow struct {
	exe      string      // its gad
	started  os.FileInfo // the file that was there when it started
	agents   drainer
	try      func(ctx context.Context) error // whether the gad that's there now can serve this database
	say      func(format string, a ...any)
	every    time.Duration
	drainFor time.Duration
}

// wait returns true when the server should restart, as the gad that's at exe by then, and false when ctx ends. It
// lets the agents finish first, for at most drainFor. A gad that can't start is passed over: the old one goes on.
func (f follow) wait(ctx context.Context) bool {
	tick := time.NewTicker(f.every)
	defer tick.Stop()
	next := func() bool {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			return true
		}
	}
	was := f.started
	for next() {
		is, err := os.Stat(f.exe)
		if err != nil || os.SameFile(was, is) {
			continue
		}
		was = is
		v, err := release.Installed(ctx, f.exe)
		if err != nil {
			f.say("gad was replaced by one that doesn't start, so this one goes on: %v", err)
			continue
		}
		f.agents.Drain()
		if n := f.agents.Running(); n > 0 {
			f.say("gad is now %s: restarting as soon as the agents are done (%d running), in at most %d minutes", v, n, int(restartWithin.Minutes()))
		}
		for end := time.Now().Add(f.drainFor); f.agents.Running() > 0 && time.Now().Before(end); {
			if !next() {
				return false
			}
		}
		if err := f.try(ctx); err != nil {
			f.agents.Resume()
			f.say("gad is now %s, which can't serve this database, so this one goes on: %v", v, err)
			continue
		}
		f.say("gad is now %s: restarting", v)
		return true
	}
	return false
}

// tryGad has the gad at exe open the database at db, as the server it's to become would.
func tryGad(ctx context.Context, exe, db string) error {
	ctx, cancel := context.WithTimeout(ctx, tryFor)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "plans", "list", "--db", db) //nolint:gosec // the installed gad
	cmd.Env = append(os.Environ(), "GAD_DELEGATED=1", envRestart+"=1")
	cmd.WaitDelay = 5 * time.Second
	var errs strings.Builder
	cmd.Stderr = &errs
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(errs.String()))
	}
	return nil
}

// become replaces this process with the gad at exe, in the same terminal and directory and with the same
// arguments. It returns only if that fails.
func become(exe string, args []string, port, apiPort int) error {
	return syscall.Exec(exe, restartArgs(args, port, apiPort), append(os.Environ(), envRestart+"=1")) //nolint:gosec // the installed gad
}

// restartArgs are args with the ports that the server has, since --port 0 or a changed config would give others.
func restartArgs(args []string, port, apiPort int) []string {
	last := []string{"--port=" + strconv.Itoa(port), "--api-port=" + strconv.Itoa(apiPort)}
	if len(args) >= len(last) && slices.Equal(args[len(args)-len(last):], last) {
		return args
	}
	return slices.Concat(args, last)
}

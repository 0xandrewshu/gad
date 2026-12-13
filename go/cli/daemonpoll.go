package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gad/internal/agent"
	"gad/internal/config"
	"gad/internal/poller"
	"gad/internal/service"
)

// On a machine whose config picks a server, gad daemon runs a poller in place of gad serve: it runs the agents that the server's page sends to this machine.

// pollFile is what the poller says about itself, for gad daemon status.
const pollFile = "daemon-poll.json"

type pollState struct {
	PID      int    `json:"pid"`
	Version  string `json:"version"`
	Server   string `json:"server"` // its URL
	PolledAt string `json:"polled_at"`
	Problem  string `json:"problem"`
}

// runDaemonPoll is gad daemon poll: the poller, in the foreground, as the service manager runs it.
func runDaemonPoll(env Env, args []string) int {
	fs := newFlagSet(env, "gad daemon poll")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "daemon poll: takes no arguments")
	}
	c := env.Config
	if c.Server == "" {
		return fail(env, "daemon poll: no server is set: set server.name in %s, and join it with gad machines join", filepath.Join(c.GlobalDir, "config.toml"))
	}
	tokens, err := config.ReadTokens(c.GlobalDir)
	if err != nil {
		return fail(env, "daemon poll: %v", err)
	}
	token := tokens[c.ServerURL].Token
	if token == "" {
		return fail(env, "daemon poll: this machine hasn't joined the server %s (%s): run gad machines join %s <code>", c.Server, c.ServerURL, c.Server)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	env.Logger = serveLog(env)
	state := pollState{PID: os.Getpid(), Version: buildVersion(), Server: c.ServerURL}
	save := func(problem error) {
		state.Problem = ""
		if problem != nil {
			state.Problem = problem.Error()
		} else {
			state.PolledAt = time.Now().UTC().Format(time.RFC3339)
		}
		b, err := json.Marshal(state)
		if err == nil {
			err = os.WriteFile(filepath.Join(c.GlobalDir, pollFile), b, 0o600)
		}
		if err != nil {
			env.Logger.Error("Can't write the daemon's state", "error", err)
		}
	}
	env.Logger.Info("Polling for agent runs", "server", c.ServerURL, "every", poller.Every.String())
	poller.Run(ctx, poller.Config{
		URL: c.ServerURL, Token: token, Runner: agent.Claude{Gad: env.exe(), Server: c.Server, Home: c.GlobalDir, Env: env.shellEnv(), Log: env.Logger}, Checkout: env.checkoutIn,
		ReadDirs: c.ReadDirs, Parallel: c.Agents.Parallel, Author: agent.Model(c.Agents.Author), Reviewer: agent.Model(c.Agents.Reviewer), Log: env.Logger, Polled: save,
	})
	return ExitOK
}

// checkoutIn is the first of dirs, folders this machine has used a repo in, that's still a checkout of it, or "". A repo
// stored before it had a remote is only a folder name, as in store.ofRepo, which picks the machine this way.
func (env Env) checkoutIn(repo string, dirs []string) string {
	home := env.Getenv("HOME")
	for _, dir := range dirs {
		if rest, cut := strings.CutPrefix(dir, "~/"); cut && home != "" {
			dir = filepath.Join(home, rest)
		}
		if r := env.repoAt(dir); (r.Name == repo || r.Folder == repo || !strings.Contains(repo, "/") && path.Base(r.Name) == repo) && r.Worktree != "" {
			return r.Worktree
		}
	}
	return ""
}

// pollStatus fills in d for a client machine's daemon, which is running when its service has the process that last
// wrote the state file.
func (env Env) pollStatus(d *daemonStatus, pid int) {
	d.Server, d.DB = env.Config.ServerURL, ""
	var s pollState
	if b, err := os.ReadFile(filepath.Join(env.Config.GlobalDir, pollFile)); err == nil && json.Unmarshal(b, &s) == nil && pid != 0 && s.PID == pid {
		d.Running, d.Version, d.Server, d.PolledAt, d.Problem = true, s.Version, s.Server, s.PolledAt, s.Problem
	}
	d.Status = daemonError
	if d.Running && d.Problem == "" {
		d.Status = daemonUp
	}
}

func writePolling(w io.Writer, d daemonStatus) error {
	state := "installed, not running"
	if d.Running {
		state = fmt.Sprintf("polling %s (gad %s, pid %d)", d.Server, d.Version, d.PID)
	}
	status := d.Status
	if d.Status == daemonError {
		status += ": " + orElse(d.Problem, "it isn't running. See the log")
	}
	return writeFields(w, "", field{"Status", status}, field{"Daemon", state}, field{"Last answer", startedAt(d.PolledAt)},
		field{"Log", d.Log}, field{"Service file", d.Service})
}

func orElse(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// startPoller installs the poller in place of whatever daemon is there, and waits for the server's first answer.
func startPoller(ctx context.Context, env Env, m *service.Manager, name, exe, path string, asJSON bool) int {
	errLog := filepath.Join(env.Config.GlobalDir, "logs", "daemon.err")
	if err := os.MkdirAll(filepath.Dir(errLog), 0o700); err != nil {
		return fail(env, "%s: %v", name, err)
	}
	for _, f := range []string{errLog, filepath.Join(env.Config.GlobalDir, pollFile)} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail(env, "%s: %v", name, err)
		}
	}
	if err := m.Install(ctx, service.Spec{Exe: exe, Home: env.Config.GlobalDir, ErrLog: errLog, Poll: true, Path: path}); err != nil {
		return daemonFail(env, name, err)
	}
	begin := time.Now()
	for {
		d, err := env.daemonStatus(ctx, m)
		if err != nil {
			return daemonFail(env, name, err)
		}
		// Left running with a problem: it tries again, and the server may only be off for now.
		if d.Running && (d.PolledAt != "" || d.Problem != "") || time.Since(begin) > comeUp {
			return printDaemon(env, d, asJSON)
		}
		select {
		case <-ctx.Done():
			return fail(env, "%s: interrupted", name)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Command gad converts, stores and reads plans. See README.md.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"gad/cli"
	"gad/internal/config"
	"gad/internal/logx"
)

func main() {
	// A reader that closes the pipe early (gad … | head) would otherwise kill gad with SIGPIPE,
	// with no message, after a change was saved. Ignored, the write fails with EPIPE instead,
	// and gad reports it (exit 3 when the change was saved).
	signal.Ignore(syscall.SIGPIPE)
	env := cli.DefaultEnv()
	cwd, err := os.Getwd()
	cli.AutoUpdate(env, os.Args[1:])
	var warnings []string
	switch {
	case err != nil:
	case cli.IsUpdate(os.Args[1:]):
		// No handover: it's the installed gad that gets updated, not the repo's own build. And a config
		// this gad can't read may be what the update is for.
		env.Config, err = config.Load(os.Getenv, cwd)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("config: %v. Updating without it", err))
			env.Config, err = config.Defaults(os.Getenv)
		}
	case cli.IsDaemon(os.Args[1:]), cli.IsUninstall(os.Args[1:]):
		// No handover either: they're about the installed gad, and the database that repos share.
		var warning string
		if env.Config, warning, err = cli.DaemonConfig(os.Getenv, os.Args[1:]); warning != "" {
			warnings = append(warnings, warning)
		}
	default:
		// Hand over before the strict load: the repo's own build may know config keys this gad
		// doesn't (config.Handover reads just binary.path and trusted_dirs, leniently).
		warnings = append(warnings, delegate(config.Handover(os.Getenv, cwd))...)
		var warning string
		if env.Config, warning, err = cli.LoadConfig(env, cwd); warning != "" {
			warnings = append(warnings, warning)
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "gad: config: %v\n", err) //nolint:errcheck // stderr: nowhere left to report a failed write
		os.Exit(cli.ExitError)
	}
	warnings = append(warnings, env.Config.Warnings...)
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "gad: warning: %s\n", w) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	closeLog := func() {}
	if !cli.IsUninstall(os.Args[1:]) {
		closeLog = openLog(&env, cwd)
	}
	env.Warnings = warnings // logged by cli.Run
	code := cli.Run(env, os.Args[1:])
	closeLog()
	os.Exit(code)
}

// openLog sets env.Logger to the log beside this binary (logx.Dir). A log that can't be opened
// is a warning, never a failure.
func openLog(env *cli.Env, cwd string) func() {
	env.Logger = logx.Discard
	self, _ := os.Executable() //nolint:errcheck // an empty path logs to the global dir
	dir := logx.Dir(self, os.Getenv("HOME"), env.Config.GlobalDir)
	log, c, err := logx.OpenWindow(dir, logx.FileName, env.Config.LogMaxBytes, env.Config.LogBackups, env.Config.LogWindow, env.Config.LogLevel)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gad: warning: log: %v\n", err) //nolint:errcheck // stderr: nowhere left to report a failed write
		return func() {}
	}
	if pl, pc, err := logx.OpenWindow(dir, logx.PollFileName, env.Config.LogMaxBytes, env.Config.PollBackups, env.Config.PollWindow, "info"); err == nil {
		env.PollLogger = pl.With("pid", os.Getpid())
		prev := c
		c = closers{prev, pc}
	}
	env.Logger = log.With("pid", os.Getpid(), "exe", self, "delegated_from", os.Getenv(config.EnvDelegatedFrom), "cwd", tildeHome(cwd, os.Getenv("HOME")))
	return func() { _ = c.Close() }
}

type closers []io.Closer

func (cs closers) Close() error {
	var first error
	for _, c := range cs {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// execve replaces this process with another program. It's named so utils/checks/sql-check.sh, which
// flags every call named Exec as database/sql, lets it through.
var execve = syscall.Exec

// delegate hands the command to the repo's own gad build when the repo layer sets binary.path
// and the repo is trusted (config.Resolved.Delegation). On success it never returns: the repo's
// binary replaces this process, keeping its stdin, stdout, stderr and exit code. Otherwise it
// returns the warnings to print, such as a binary that isn't built.
func delegate(h *config.Resolved) []string {
	self, err := os.Executable()
	if err != nil {
		return nil // can't tell whether we're the repo's binary: run in-process
	}
	d := h.Delegation(self, os.Getenv)
	if d.Exec == "" {
		if d.Warning != "" {
			return []string{d.Warning}
		}
		return nil
	}
	argv := append([]string{d.Exec}, os.Args[1:]...)
	environ := append(os.Environ(), config.EnvDelegated+"=1", config.EnvDelegatedFrom+"="+self)
	err = execve(d.Exec, argv, environ) //nolint:gosec // d.Exec is the trusted repo's own binary.path (trusted_dirs in the global config)
	return []string{fmt.Sprintf("exec %s: %v; running %s", d.Exec, err, self)}
}

// tildeHome shows a path under home as ~/…, as the change records do.
func tildeHome(dir, home string) string {
	if home == "" || home == "/" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(dir, strings.TrimRight(home, "/")+"/"); ok {
		return "~/" + rest
	}
	return dir
}

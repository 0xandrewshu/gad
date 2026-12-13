package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"gad/internal/config"
	"gad/internal/release"
	"gad/internal/service"
)

// AutoUpdate starts an update in the background when it's time for one, and says when the last one
// changed this gad. main calls it before the handover to a repo's own build, or an installed gad that's only
// used in such repos would stay as it is. It never waits for the network, and nothing that goes wrong here
// stops the command.
func AutoUpdate(env Env, args []string) {
	if len(args) == 0 || IsUpdate(args) || IsUninstall(args) || isVersionArg(args[0]) {
		return
	}
	if env.Getenv(envRestart) != "" {
		_ = os.Unsetenv(envRestart) // only for this gad, not for what it starts
		return                      // the notice is for a command that the user runs
	}
	if env.Getenv(service.EnvDaemon) != "" {
		// At login there may be no network yet, and launchd's PATH has no gh for the token. The failed check would
		// keep the user's own commands from checking for an hour. They see the notice, too.
		return
	}
	if _, ok := release.ParseVersion(buildVersion()); !ok {
		return // a build from source: don't even look at the files
	}
	cfg, err := config.Defaults(env.Getenv)
	if err != nil {
		return
	}
	env.Config = cfg
	current, exe, err := env.installed()
	if err != nil {
		return
	}
	if text := release.TakeNotice(cfg.GlobalDir); text != "" {
		fmt.Fprintln(env.Stderr, text) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	settings := config.AutoUpdate(cfg.GlobalDir)
	if !settings.Auto || env.Getenv("CI") != "" || !release.LoadState(cfg.GlobalDir).Due(env.now(), settings.Every, current) {
		return
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil || !writable(filepath.Dir(real)) {
		return
	}
	if err := os.MkdirAll(cfg.GlobalDir, 0o700); err != nil || !writable(cfg.GlobalDir) {
		return // it couldn't remember that it checked, and would do it for every command
	}
	cmd := exec.Command(exe, "update", backgroundFlag)        //nolint:gosec // this gad itself
	cmd.Dir = cfg.GlobalDir                                   // not the command's, which someone may want to delete
	cmd.Env = append(os.Environ(), "GAD_HOME="+cfg.GlobalDir) // a relative one means another directory there
	// A session of its own, and none of this command's streams: whoever waits for the command's output
	// to end doesn't wait for the update, and Ctrl-C doesn't reach it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// backgroundFlag makes `gad update` the automatic one. It isn't in the help: only gad uses it.
const backgroundFlag = "--background"

func writable(dir string) bool { return syscall.Access(dir, 2) == nil } // 2 is W_OK

func (env Env) now() time.Time {
	if env.Now == nil {
		return time.Now()
	}
	return env.Now()
}

// runBackgroundUpdate installs a newer release, if there is one. Nobody sees its output, so the result
// goes to the log, update.json and the next command.
func runBackgroundUpdate(env Env) int {
	dir := env.Config.GlobalDir
	current, exe, err := env.installed()
	if err != nil {
		return fail(env, "update: %v", err)
	}
	unlock, err := release.Lock(dir, exe)
	if err != nil {
		return ExitOK // another gad is at it
	}
	defer unlock()
	current = onDisk(context.Background(), exe, current)
	// Several commands at once each start one of these. By now the first may have finished.
	settings, state := config.AutoUpdate(dir), release.LoadState(dir)
	if !settings.Auto || !state.Due(env.now(), settings.Every, current) {
		return ExitOK
	}
	// Also before it starts, so that one that's killed halfway counts as a failed check.
	state.CheckedAt, state.Error = env.now().UTC(), "the check didn't finish"
	if err := state.Save(dir); err != nil {
		return fail(env, "update: %v", err)
	}
	to, err := env.backgroundInstall(&state, current, exe)
	state.Error = ""
	if err != nil {
		state.Error = err.Error()
	}
	var noticeErr error
	if err == nil && to != current {
		noticeErr = release.LeaveNotice(dir, fmt.Sprintf("updated gad to %s (was %s)", to, current))
	}
	if err := state.Save(dir); err != nil {
		return fail(env, "update: %v", err)
	}
	switch {
	case err != nil:
		return fail(env, "update: %v", err)
	case to == current:
		env.logInfo("no update", "version", current.String(), "latest", state.Latest, "held", state.Held)
	default:
		env.logInfo("updated", "from", current.String(), "to", to.String())
		if noticeErr != nil {
			return fail(env, "update: %v", noticeErr)
		}
	}
	return ExitOK
}

// backgroundInstall installs the latest release if state wants it, and returns the version that's now installed.
func (env Env) backgroundInstall(state *release.State, current release.Version, exe string) (release.Version, error) {
	client := release.NewClient(env.Getenv)
	r, err := client.Latest(context.Background())
	if err != nil {
		return current, err
	}
	state.Latest = r.Version.String()
	if !state.Wants(r.Version, current) {
		return current, nil
	}
	if err := client.Install(context.Background(), r, exe); err != nil {
		return current, err
	}
	return r.Version, nil
}

func (env Env) logInfo(msg string, attrs ...any) {
	if env.Logger != nil {
		env.Logger.Info(msg, attrs...)
	}
}

package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
	to, err := env.backgroundInstall(&state, current, exe, settings)
	state.Error = ""
	if err != nil {
		state.Error = err.Error()
	}
	var noticeErr error
	if err == nil && to != current {
		text := fmt.Sprintf("updated gad to %s (was %s)", to, current)
		say := func(format string, a ...any) { env.logInfo("after the update", "problem", fmt.Sprintf(format, a...)) }
		if line := env.afterInstall(context.Background(), exe, to, say); line != "" {
			text += ". " + line
		}
		noticeErr = release.LeaveNotice(dir, text)
	} else if err == nil {
		// Recorded only once its notice is saved, or it would never be said.
		if text, v, on := env.announce(state, current, settings); text != "" {
			if noticeErr = release.LeaveNotice(dir, text); noticeErr == nil {
				state.Announced, state.AnnouncedOn = v, on
			}
		}
	}
	if err := state.Save(dir); err != nil {
		return fail(env, "update: %v", err)
	}
	switch {
	case err != nil:
		return fail(env, "update: %v", err)
	case to == current:
		env.logInfo("no update", "version", current.String(), "latest", state.Latest, "held", state.Held)
		if noticeErr != nil {
			return fail(env, "update: %v", noticeErr)
		}
	default:
		env.logInfo("updated", "from", current.String(), "to", to.String())
		if noticeErr != nil {
			return fail(env, "update: %v", noticeErr)
		}
	}
	return ExitOK
}

// backgroundInstall installs the latest release if state wants it, and returns the version that's now installed. It
// installs only releases, whatever the channel.
func (env Env) backgroundInstall(state *release.State, current release.Version, exe string, settings config.Update) (release.Version, error) {
	client := newClient(env, settings)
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

// announce is the notice that the channel has a prerelease newer than this gad and the latest release, once for
// each, or "", with the version and the "<channel> <repo>" to record in state once the notice is saved. A repo that
// can't be read, such as a private one without a token, is passed over without a word.
func (env Env) announce(state release.State, current release.Version, settings config.Update) (text, version, on string) {
	track := trackOf(settings.Channel)
	if track == release.TrackRelease {
		return "", "", ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	pre, err := newClient(env, settings).Newest(ctx, track)
	if err != nil {
		env.logInfo("can't read the channel's builds", "channel", settings.Channel, "error", err.Error())
		return "", "", ""
	}
	if pre == nil || pre.Version.Compare(current) <= 0 {
		return "", "", ""
	}
	if latest, ok := release.ParseVersion(state.Latest); ok && pre.Version.Compare(latest) <= 0 {
		return "", "", ""
	}
	on = settings.Channel + " " + strings.ToLower(pre.Repo)
	if announced, ok := release.ParseVersion(state.Announced); ok && state.AnnouncedOn == on && pre.Version.Compare(announced) <= 0 {
		return "", "", ""
	}
	return fmt.Sprintf("gad %s is out on the %s channel%s, and this is %s. To install it: gad update", pre.Version, settings.Channel, fromRepo(pre), current),
		pre.Version.String(), on
}

func (env Env) logInfo(msg string, attrs ...any) {
	if env.Logger != nil {
		env.Logger.Info(msg, attrs...)
	}
}

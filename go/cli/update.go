package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"gad/internal/config"
	"gad/internal/release"
)

// IsUpdate reports whether args run `gad update`, which main treats apart from other commands.
func IsUpdate(args []string) bool { return len(args) > 0 && args[0] == "update" }

// installed is this gad's version and path when it's one that an update may replace: a release, outside
// any checkout. Otherwise the error says what to do instead.
func (env Env) installed() (release.Version, string, error) {
	exe := env.exe()
	if exe == "" || env.Config == nil {
		return release.Version{}, "", errors.New("can't tell where this gad is installed")
	}
	root, ok, err := env.Config.BuiltIn(exe, env.Getenv("HOME"))
	if err != nil {
		return release.Version{}, "", fmt.Errorf("can't tell if this is an installed gad: %w", err)
	}
	if ok {
		return release.Version{}, "", fmt.Errorf("%s belongs to the checkout %s, so it isn't replaced: build it again there (in gad's repo, make gad). "+
			"The gad on your PATH updates itself with: gad update", exe, root)
	}
	v, ok := release.ParseVersion(buildVersion())
	if !ok {
		return release.Version{}, "", fmt.Errorf("%s is a build from source (%s), not a release, so it isn't replaced. To install a release: docs/releasing.md", exe, buildVersion())
	}
	return v, exe, nil
}

// onDisk is the version of the gad at exe, which another update may have replaced while this one waited to
// start, or current if it can't tell.
func onDisk(ctx context.Context, exe string, current release.Version) release.Version {
	if v, err := release.Installed(ctx, exe); err == nil {
		return v
	}
	return current
}

// held is the release that automatic updates must not bring back after the user went from one version to
// another: the newest one known, if they went back.
func held(s release.State, from, to release.Version) string {
	if to.Compare(from) >= 0 {
		if h, ok := release.ParseVersion(s.Held); ok && to.Compare(h) < 0 {
			return s.Held // still below the one they left
		}
		return ""
	}
	for _, known := range []string{s.Latest, s.Held} {
		if v, ok := release.ParseVersion(known); ok && v.Compare(from) > 0 {
			from = v
		}
	}
	return from.String()
}

// runUpdate is `gad update`: it replaces the installed gad with the latest release, or the one asked for.
func runUpdate(env Env, args []string) int {
	env.cmd = "update"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("update"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad update")
	check := fs.Bool("check", false, "only look for a newer release")
	list := fs.Bool("list", false, "moved to gad version --list") // not in the help: only to name where it went
	background := fs.Bool(backgroundFlag[2:], false, "the automatic update, which gad starts itself")
	want := fs.String("version", "", "the release to install, such as 0.2.0 (default: the latest)")
	asJSON := jsonFlag(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if *list {
		env.cmd = "version" // its help is the one to read
		return usageError(env, "update: --list moved: to list the builds of each channel, or of one: gad version --list [release|rc|dev]")
	}
	if len(pos) > 0 {
		return usageError(env, "update: takes no arguments; for a given release: gad update --version 0.2.0")
	}
	version, named := release.ParseVersion(*want)
	if *want != "" && !named {
		return usageError(env, "update: --version %q: want a release, such as 0.2.0", *want)
	}
	if *check && named {
		return usageError(env, "update: --check looks for the latest release, so it takes no --version")
	}
	if *background {
		if env.Config == nil {
			return fail(env, "update: no config loaded")
		}
		return runBackgroundUpdate(env)
	}
	settings := env.updateSettings()
	from, exe, err := env.installed()
	if err != nil {
		return fail(env, "update: %v", err)
	}

	// An interrupted update removes its temporary file.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	client := newClient(env, settings)
	dir := env.Config.GlobalDir
	unlock, lockErr := release.Lock(dir, exe)
	if lockErr == nil {
		defer unlock()
		from = onDisk(ctx, exe, from)
	} else if !*check {
		return fail(env, "update: %v. If it's the automatic one, it takes a few seconds: see gad version", lockErr)
	}
	var r, latest *release.Release
	if named {
		r, err = client.Get(ctx, version)
	} else {
		r, latest, err = channelNewest(ctx, client, settings.Channel)
	}
	if err != nil {
		return fail(env, "update: %v", err)
	}

	// say is progress and warnings, on stderr. tell is the outcome: the text that's printed, or with --json, also stderr.
	say := func(format string, a ...any) { fmt.Fprintf(env.Stderr, format+"\n", a...) } //nolint:errcheck // stderr: nowhere left to report a failed write
	var outcome []string
	tell := func(format string, a ...any) { outcome = append(outcome, fmt.Sprintf(format, a...)) }
	state := release.LoadState(dir)
	newer := r.Version.Compare(from)
	newest := newestOn(settings.Channel)
	install := !*check && (newer > 0 || named && newer != 0)
	switch {
	case install:
		if newer < 0 {
			say("gad: warning: %s is older than %s, and refuses a database that %s has upgraded. "+
				"The backup from before that is beside the database, or in db.backup_folder: %s.bak-migration-* (or .bak-v*, from an older gad)", r.Version, from, from, env.Config.SharedDB)
		}
		before := state
		state.Held = held(state, from, r.Version)
		if newer < 0 {
			// First, so that an update that's stopped halfway can't leave the older gad without it.
			if err := state.Save(dir); err != nil {
				return fail(env, "update: can't save that automatic updates pass over %s: %v. %s is still %s", state.Held, err, exe, from)
			}
		}
		say("installing gad %s...", r.Version)
		if err := client.Install(ctx, r, exe); err != nil {
			if newer < 0 {
				if err := before.Save(dir); err != nil {
					say("gad: warning: can't save that automatic updates no longer pass over %s: %v", state.Held, err)
				}
			}
			return fail(env, "update: %v. %s is still %s", err, exe, from)
		}
		tell("updated gad from %s to %s%s", from, r.Version, fromRepo(r))
		if newer > 0 {
			if line := env.afterInstall(ctx, exe, r.Version, say); line != "" {
				tell("%s", line)
			}
		}
		tell("if gad serve is running, it restarts by itself as %s within %d minutes", r.Version, int(restartWithin.Minutes()))
		release.TakeNotice(dir) // about an automatic update that this one replaces
		if state.Held != "" && config.AutoUpdate(dir).Auto {
			tell("automatic updates pass over %s, and go on with the release after it", state.Held)
		}
	case newer > 0 && named:
		tell("gad %s%s is newer than this, %s. To install it: gad update --version %s", r.Version, fromRepo(r), from, plainVersion(r.Version))
	case newer > 0:
		tell("gad %s%s is out, and this is %s. To install it: gad update", r.Version, fromRepo(r), from)
	case newer < 0:
		tell("this gad, %s, is newer than %s, %s", from, newest, r.Version)
	case named:
		tell("this gad already is %s", from)
	default:
		tell("this gad, %s, is %s", from, newest)
	}
	if lockErr == nil { // a --check while another gad updates leaves this to that one
		if !named {
			state.Latest = latest.Version.String() // the background check installs only releases
			state.CheckedAt, state.Error = env.now().UTC(), ""
			if !*check {
				state.Held = "" // asking for the latest takes it back
			}
		}
		if err := state.Save(dir); err != nil {
			say("gad: warning: can't save what this found: %v", err)
		}
	}
	result := updateResult{From: from.String(), To: r.Version.String(), Repo: r.Repo, Exe: exe, Updated: install, Outcome: outcome}
	if *asJSON {
		for _, l := range outcome {
			say("%s", l)
		}
	}
	out, err := encoded(presented(*asJSON, result, func(w io.Writer, u updateResult) error { return writeLines(w, u.Outcome) }))
	if err != nil {
		return fail(env, "update: %v", err)
	}
	// Once the new gad is installed, a failed write is ExitSaved, which says so, and not a failure to install.
	return writeSaved(env, out, install, fmt.Sprintf("%s is now %s: see gad version", exe, r.Version))
}

// updateResult is what `gad update` prints.
type updateResult struct {
	From    string   `json:"from"`
	To      string   `json:"to"`
	Repo    string   `json:"repo"` // the GitHub repo that to is in
	Exe     string   `json:"exe"`
	Updated bool     `json:"updated"`
	Outcome []string `json:"-"` // the text; with --json, it goes to stderr
}

// updateSettings is the global config's [update], or its defaults when there's no config.
func (env Env) updateSettings() config.Update {
	if env.Config == nil {
		return config.DefaultUpdate()
	}
	return env.Config.Update
}

// newClient asks GitHub for gad's releases, and for the prereleases of the repos that settings name.
func newClient(env Env, settings config.Update) *release.Client {
	return release.NewClient(env.Getenv).Sources(settings.RCRepo, settings.DevRepo)
}

// trackOf is the track whose builds a channel adds to the releases: none for the release channel.
func trackOf(channel string) string {
	switch channel {
	case config.ChannelRC:
		return release.TrackRC
	case config.ChannelDev:
		return release.TrackDev
	}
	return release.TrackRelease
}

// newestOn names what gad update looks for on channel: the latest release, or on a prerelease channel its newest
// build, which may be a release too.
func newestOn(channel string) string {
	if trackOf(channel) == release.TrackRelease {
		return "the latest release"
	}
	return "the newest build on the " + channel + " channel"
}

// channelNewest is the newest build of a channel, and the latest release, which it's newer than or is.
func channelNewest(ctx context.Context, client *release.Client, channel string) (newest, latest *release.Release, err error) {
	latest, err = client.Latest(ctx)
	if err != nil {
		return nil, nil, err
	}
	track := trackOf(channel)
	if track == release.TrackRelease {
		return latest, latest, nil
	}
	pre, err := client.Newest(ctx, track)
	if err != nil {
		return nil, nil, fmt.Errorf("the %s channel: %w", channel, err)
	}
	if pre != nil && pre.Version.Compare(latest.Version) > 0 {
		return pre, latest, nil
	}
	return latest, latest, nil
}

// fromRepo names the repo a build came from, when it isn't gad's own.
func fromRepo(r *release.Release) string {
	if r.Repo == "" || release.Own(r.Repo) {
		return ""
	}
	return " (from " + r.Repo + ")"
}

// afterInstall is what follows installing v at exe, a newer gad than before. A release migrates the shared database, as
// its first command would, and a prerelease only says whether it needs gad db migrate. It's the new gad that does it:
// this one doesn't have its migrations. It returns a line for the outcome, or "", and warns with say when it fails:
// the update itself is done by then.
func (env Env) afterInstall(ctx context.Context, exe string, v release.Version, say func(string, ...any)) string {
	if env.Config == nil || env.Config.Server != "" { // commands go to a server, whose machine has the database
		return ""
	}
	if fi, err := os.Stat(env.Config.SharedDB); err != nil || fi.Size() == 0 {
		if v.Prerelease() && errors.Is(err, os.ErrNotExist) {
			return fmt.Sprintf("there's no shared database yet: %s creates one only with gad db migrate", v)
		}
		return "" // a release creates it at its first command
	}
	args := []string{"db", "migrate", "--db", "global", "--json"}
	if v.Prerelease() {
		args = append(args, "--check")
	}
	m, err := runNewGad(ctx, exe, env.Config.GlobalDir, args...)
	switch {
	case err != nil && v.Prerelease():
		say("gad: warning: can't tell whether %s needs gad db migrate: %v", v, err)
	case err != nil:
		say("gad: warning: %s is installed, but migrating the shared database failed: %v. Its next command tries again", v, err)
	case m.Pending:
		return fmt.Sprintf("%s needs database version %d, and the shared database is at %d. A prerelease doesn't migrate it by itself: "+
			"to apply them, after a backup: gad db migrate. Until then, it refuses the database", v, m.To, m.From)
	case m.Migrated:
		return fmt.Sprintf("migrated the shared database from version %d to %d. The backup from before is %s. To go back to a gad from before: %s",
			m.From, m.To, m.Backup, m.GoBack)
	}
	return ""
}

// runNewGad runs the gad at exe with args, which print JSON, as the gad that's installed: in a directory of its own, so
// that no repo's config applies and no command is handed over to a repo's own build, and with this gad's global
// directory, home, so that it finds the same shared database (a relative GAD_HOME would mean another one there).
func runNewGad(ctx context.Context, exe, home string, args ...string) (migrateOut, error) {
	var m migrateOut
	dir, err := os.MkdirTemp("", "gad-update-")
	if err != nil {
		return m, err
	}
	defer os.RemoveAll(dir) //nolint:errcheck // a temporary directory
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// exe is the gad this update just installed, after its checksum and a trial run; args are fixed. No shell runs it.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(ctx, exe, args...) //nolint:gosec // as above
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GAD_HOME="+home, "GAD_DELEGATED=1", release.EnvNoCheck+"=1", "CI=1") // CI: no update check of its own
	cmd.WaitDelay = 5 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return m, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(out, &m); err != nil {
		return m, fmt.Errorf("gad db migrate printed %q: %w", out, err)
	}
	return m, nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/signal"
	"syscall"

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
	background := fs.Bool(backgroundFlag[2:], false, "the automatic update, which gad starts itself")
	want := fs.String("version", "", "the release to install, such as 0.2.0 (default: the latest)")
	asJSON := jsonFlag(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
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
	from, exe, err := env.installed()
	if err != nil {
		return fail(env, "update: %v", err)
	}

	// An interrupted update removes its temporary file.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	client := release.NewClient(env.Getenv)
	dir := env.Config.GlobalDir
	unlock, lockErr := release.Lock(dir, exe)
	if lockErr == nil {
		defer unlock()
		from = onDisk(ctx, exe, from)
	} else if !*check {
		return fail(env, "update: %v. If it's the automatic one, it takes a few seconds: see gad version", lockErr)
	}
	var r *release.Release
	if named {
		r, err = client.Get(ctx, version)
	} else {
		r, err = client.Latest(ctx)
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
	install := !*check && (newer > 0 || named && newer != 0)
	switch {
	case install:
		if newer < 0 {
			say("gad: warning: %s is older than %s, and refuses a database that %s has upgraded. "+
				"The backup from before that is beside the database: %s.bak-*", r.Version, from, from, env.Config.SharedDB)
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
		tell("updated gad from %s to %s", from, r.Version)
		tell("if gad serve is running, it restarts by itself as %s within %d minutes", r.Version, int(restartWithin.Minutes()))
		release.TakeNotice(dir) // about an automatic update that this one replaces
		if state.Held != "" && config.AutoUpdate(dir).Auto {
			tell("automatic updates pass over %s, and go on with the release after it", state.Held)
		}
	case newer > 0:
		tell("gad %s is out, and this is %s. To install it: gad update", r.Version, from)
	case newer < 0:
		tell("this gad, %s, is newer than the latest release, %s", from, r.Version)
	case named:
		tell("this gad already is %s", from)
	default:
		tell("this gad, %s, is the latest release", from)
	}
	if lockErr == nil { // a --check while another gad updates leaves this to that one
		if !named {
			state.Latest = r.Version.String()
			state.CheckedAt, state.Error = env.now().UTC(), ""
			if !*check {
				state.Held = "" // asking for the latest takes it back
			}
		}
		if err := state.Save(dir); err != nil {
			say("gad: warning: can't save what this found: %v", err)
		}
	}
	result := updateResult{From: from.String(), To: r.Version.String(), Exe: exe, Updated: install, Outcome: outcome}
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
	Exe     string   `json:"exe"`
	Updated bool     `json:"updated"`
	Outcome []string `json:"-"` // the text; with --json, it goes to stderr
}

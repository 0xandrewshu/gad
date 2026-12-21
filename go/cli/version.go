package cli

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"gad/internal/config"
	"gad/internal/release"
)

// version is set by release builds (utils/release/internal/release-build.sh) and the setup action (utils/release/external/action.yml)
// with -ldflags "-X gad/cli.version=v1.2.3". Empty in any other build.
var version string

// buildVersion is version, else the one infoVersion finds in what the go command recorded.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return infoVersion(info)
	}
	return develVersion
}

const develVersion = "(devel)"

// infoVersion is the module version in info, else a pseudo-version made from the commit, such as
// v0.0.0-20261202162535-e44635e6a288 (with +dirty for uncommitted changes), else "(devel)". The go
// command makes the pseudo-version itself only for a go.mod at the repo root, and gad's is in go/.
func infoVersion(info *debug.BuildInfo) string {
	if v := info.Main.Version; v != "" && v != develVersion {
		return v
	}
	vcs := map[string]string{}
	for _, s := range info.Settings {
		vcs[s.Key] = s.Value
	}
	rev := vcs["vcs.revision"]
	at, err := time.Parse(time.RFC3339, vcs["vcs.time"])
	if len(rev) < 12 || err != nil {
		return develVersion
	}
	v := "v0.0.0-" + at.UTC().Format("20060102150405") + "-" + rev[:12]
	if vcs["vcs.modified"] == "true" {
		v += "+dirty"
	}
	return v
}

// isVersionArg reports whether a asks for the version: gad version, or the usual --version.
func isVersionArg(a string) bool { return a == "version" || a == "--version" || a == "-version" }

// versionInfo is what `gad version` prints.
type versionInfo struct {
	Upgrade *upgradeCheck `json:"upgrade,omitempty"` // nil when GAD_NO_UPGRADE_CHECK is set
	Channel string        `json:"channel"`           // update.channel
	From    string        `json:"from,omitempty"`    // where the channel's prereleases come from, if it has any
	Exe     string        `json:"exe"`
	Version string        `json:"version"`
}

// upgradeCheck is whether the global gad, the installed one that gad update replaces, is the latest release.
type upgradeCheck struct {
	Global    string `json:"global,omitempty"` // "" when it can't tell
	Latest    string `json:"latest,omitempty"` // the newest build of the channel; "" when GitHub didn't say
	Repo      string `json:"repo,omitempty"`   // the GitHub repo latest is in
	Available bool   `json:"available"`
	Ahead     bool   `json:"ahead"`             // the global gad is newer than the latest release
	Problem   string `json:"problem,omitempty"` // why it can't tell
	// ChannelProblem is why the channel's prereleases couldn't be read, when the releases could: latest is then the
	// latest release.
	ChannelProblem string `json:"channel_problem,omitempty"`
}

// runVersion is `gad version`: whether the global gad has a newer release, which gad this is, and where it's
// installed; with --list, the builds each channel can install. Text, or JSON with --json.
func runVersion(env Env, args []string) int {
	env.cmd = "version"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("version"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad version")
	list := fs.Bool("list", false, "list the builds of each channel's repo, newest first; with a channel after it, only that one")
	asJSON := jsonFlag(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 && !*list {
		return usageError(env, "version: takes no arguments; to list the builds of each channel, or of one: gad version --list [release|rc|dev]")
	}
	if len(pos) > 1 || len(pos) == 1 && !slices.Contains(channels, pos[0]) {
		return usageError(env, "version: --list takes a channel (release, rc or dev), or none for all of them: not %q",
			strings.Join(pos, " "))
	}
	settings := env.updateSettings()
	if *list {
		return env.listBuilds(settings, pos, *asJSON)
	}
	info := versionInfo{Exe: env.exe(), Version: buildVersion(), Channel: settings.Channel}
	if track := trackOf(settings.Channel); track != release.TrackRelease {
		info.From = newClient(env, settings).RepoOf(track)
	}
	if v, released := release.ParseVersion(info.Version); released {
		info.Version = plainVersion(v)
	}
	if env.Getenv(release.EnvNoCheck) == "" {
		u := env.checkUpgrade(settings)
		info.Upgrade = &u
	}
	return output(env, presented(*asJSON, info, writeVersion))
}

func writeVersion(w io.Writer, info versionInfo) error {
	if u := info.Upgrade; u != nil {
		line := u.Problem
		switch {
		case u.Problem != "":
		case u.Available && u.Repo != "" && !release.Own(u.Repo):
			line = fmt.Sprintf("Upgrade available (%s, from %s, and the global gad is %s). To install it: gad update", u.Latest, u.Repo, u.Global)
		case u.Available:
			line = fmt.Sprintf("Upgrade available (%s, and the global gad is %s). To install it: gad update", u.Latest, u.Global)
		case u.Ahead:
			line = fmt.Sprintf("You're ahead of the latest release (%s, and the latest is %s).", u.Global, u.Latest)
		default:
			line = fmt.Sprintf("You're on the latest version (%s).", u.Global)
		}
		if u.ChannelProblem != "" {
			line += fmt.Sprintf(" Can't read the %s channel's builds: %s", info.Channel, u.ChannelProblem)
		}
		if _, err := fmt.Fprintf(w, "Checking upgrade: %s\n", line); err != nil {
			return err
		}
	}
	if info.From != "" {
		if _, err := fmt.Fprintf(w, "Channel: %s, with builds from %s\n", info.Channel, info.From); err != nil {
			return err
		}
	}
	// release.Client.Install reads the last line of the gad it downloaded.
	_, err := fmt.Fprintf(w, "Current binary: %s\nCurrent version: %s\n", info.Exe, info.Version)
	return err
}

// checkUpgrade asks GitHub whether the global gad, the installed one that gad update replaces, is the latest
// release. In a repo with its own build, that's the gad that handed the command over.
func (env Env) checkUpgrade(settings config.Update) upgradeCheck {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	global, released := release.ParseVersion(buildVersion())
	if from := env.Getenv(config.EnvDelegatedFrom); from != "" {
		v, err := release.Installed(ctx, from)
		if err != nil {
			return upgradeCheck{Problem: fmt.Sprintf("can't tell which version %s is: %v", from, err)}
		}
		global, released = v, true
	}
	if !released {
		return upgradeCheck{Problem: fmt.Sprintf("this is a build from source, %s, not a release. To install a release: docs/releasing.md", buildVersion())}
	}
	u := upgradeCheck{Global: plainVersion(global)}
	client := newClient(env, settings)
	latest, err := client.Latest(ctx)
	if err != nil {
		u.Problem = fmt.Sprintf("can't reach GitHub: %v", err)
		return u
	}
	if track := trackOf(settings.Channel); track != release.TrackRelease {
		switch pre, err := client.Newest(ctx, track); {
		case err != nil:
			u.ChannelProblem = err.Error()
		case pre != nil && pre.Version.Compare(latest.Version) > 0:
			latest = pre
		}
	}
	newer := latest.Version.Compare(global)
	u.Latest, u.Repo, u.Available, u.Ahead = plainVersion(latest.Version), latest.Repo, newer > 0, newer < 0
	return u
}

// plainVersion is v as `gad version` prints it: 0.2.0.
func plainVersion(v release.Version) string { return strings.TrimPrefix(v.String(), "v") }

// channels are the values of update.channel, in the order gad version --list shows them.
var channels = []string{config.ChannelRelease, config.ChannelRC, config.ChannelDev}

// build is one line of gad version --list.
type build struct {
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
}

// source is a channel's part of gad version --list: the builds its repo gives it, or why they couldn't be read.
type source struct {
	Channel string  `json:"channel"`
	Repo    string  `json:"repo"`
	Builds  []build `json:"builds"`
	Error   string  `json:"error,omitempty"`
}

// buildList is what gad version --list prints: channel is this machine's (update.channel).
type buildList struct {
	Channel string   `json:"channel"`
	Sources []source `json:"sources"`
}

// listBuilds is gad version --list: for each channel, or the one in only, the builds of its repo, newest first. The
// release channel's are the releases, and rc's and dev's only their own builds, which they add to the releases. A
// repo that can't be read leaves its error in its part, and fails the command once every part is printed.
func (env Env) listBuilds(settings config.Update, only []string, asJSON bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client := newClient(env, settings)
	current, _ := release.ParseVersion(buildVersion())
	list := buildList{Channel: settings.Channel, Sources: []source{}}
	var failed []string
	for _, ch := range channels {
		if len(only) > 0 && only[0] != ch {
			continue
		}
		track := trackOf(ch)
		src := source{Channel: ch, Repo: client.RepoOf(track), Builds: []build{}}
		all, err := client.List(ctx, track)
		if err != nil {
			src.Error = err.Error()
			failed = append(failed, fmt.Sprintf("the %s channel: %v", ch, err))
		}
		for _, r := range all {
			src.Builds = append(src.Builds, build{Version: plainVersion(r.Version), Installed: r.Version == current})
		}
		list.Sources = append(list.Sources, src)
	}
	code := output(env, presented(asJSON, list, func(w io.Writer, l buildList) error {
		for _, src := range l.Sources {
			mine := ""
			if src.Channel == l.Channel {
				mine = " (this machine's channel)"
			}
			if _, err := fmt.Fprintf(w, "%s, from %s%s:\n", src.Channel, src.Repo, mine); err != nil {
				return err
			}
			if src.Error != "" || len(src.Builds) == 0 {
				line := "none"
				if src.Error != "" {
					line = "can't be read: see below"
				}
				if _, err := fmt.Fprintf(w, "  %s\n", line); err != nil {
					return err
				}
			}
			for _, b := range src.Builds {
				mark := ""
				if b.Installed {
					mark = "  (this gad)"
				}
				if _, err := fmt.Fprintf(w, "  %s%s\n", b.Version, mark); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	if code == ExitOK && len(failed) > 0 {
		return fail(env, "version: %s", strings.Join(failed, "; "))
	}
	return code
}

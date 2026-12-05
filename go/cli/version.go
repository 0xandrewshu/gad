package cli

import (
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"time"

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

// runVersion is `gad version`: which gad this is, where it's installed, and a newer release if the last check
// found one. It's for people, so it prints lines and not JSON. It never asks GitHub.
func runVersion(env Env, args []string) int {
	env.cmd = "version"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("version"))
		return printHelp(env, text, ExitOK)
	}
	if len(args) > 0 {
		return usageError(env, "version: takes no arguments")
	}
	current := buildVersion()
	v, released := release.ParseVersion(current)
	return output(env, func(w io.Writer) error {
		if released {
			current = plainVersion(v)
			if env.Config != nil {
				if newer, ok := release.LoadState(env.Config.GlobalDir).Newer(v); ok {
					if _, err := fmt.Fprintf(w, "New version available: %s\n", plainVersion(newer)); err != nil {
						return err
					}
				}
			}
		}
		// release.Client.Install reads the last line of the gad it downloaded.
		_, err := fmt.Fprintf(w, "Current binary: %s\nCurrent version: %s\n", env.exe(), current)
		return err
	})
}

// plainVersion is v as `gad version` prints it: 0.2.0.
func plainVersion(v release.Version) string { return strings.TrimPrefix(v.String(), "v") }

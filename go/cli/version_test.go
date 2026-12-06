package cli

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"gad/internal/release/releasetest"
)

func TestVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	const lines = "Current binary: /opt/gad\nCurrent version: "
	for _, tc := range []struct {
		name, version, published string // published is the latest release, "" for none
		vars                     map[string]string
		want                     string
	}{
		{
			"a newer release", "v0.1.0", "v0.2.0", nil,
			"Checking upgrade: Upgrade available (0.2.0, and the global gad is 0.1.0). To install it: gad update\n" + lines + "0.1.0\n",
		},
		{"the latest release", "v0.2.0", "v0.2.0", nil, "Checking upgrade: You're on the latest version (0.2.0).\n" + lines + "0.2.0\n"},
		{"newer than the latest", "v0.3.0", "v0.2.0", nil, "Checking upgrade: You're ahead of the latest release (0.3.0, and the latest is 0.2.0).\n" + lines + "0.3.0\n"},
		{"no release", "v0.1.0", "", nil, "Checking upgrade: can't reach GitHub: "},
		{
			"a build from source", "v0.0.0-20261202184900-58bd92c4928c", "v0.2.0", nil,
			"Checking upgrade: this is a build from source, v0.0.0-20261202184900-58bd92c4928c, not a release. To install a release: docs/releasing.md\n" +
				lines + "v0.0.0-20261202184900-58bd92c4928c\n",
		},
		{"no check", "v0.1.0", "v0.2.0", map[string]string{"GAD_NO_UPGRADE_CHECK": "1"}, lines + "0.1.0\n"},
	} {
		for _, arg := range []string{"version", "--version"} {
			t.Run(tc.name+", "+arg, func(t *testing.T) {
				version = tc.version
				gh := releasetest.New(t)
				if tc.published != "" {
					gh.Publish(t, tc.published, []byte("#!/bin/sh\n"))
				}
				vars := map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": releasetest.Token}
				for k, v := range tc.vars {
					vars[k] = v
				}
				env, out, errb := configEnv(t, t.TempDir(), t.TempDir(), vars)
				env.Executable = func() (string, error) { return "/opt/gad", nil }
				if code := Run(env, []string{arg}); code != ExitOK || !strings.HasPrefix(out.String(), tc.want) || errb.String() != "" {
					t.Errorf("exit %d, stdout %q, stderr %q; want %q", code, out, errb, tc.want)
				}
			})
		}
	}
	version = ""
	if buildVersion() == "" {
		t.Error("a build with no version set has no version")
	}
}

// TestVersionDelegated: in a repo with its own build, the check is about the installed gad that handed over.
func TestVersionDelegated(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.0.0-20261202184900-58bd92c4928c"
	gh := releasetest.New(t)
	gh.Publish(t, "v0.3.0", []byte("#!/bin/sh\n"))
	installed := filepath.Join(t.TempDir(), "gad")
	writeCfg(t, installed, "#!/bin/sh\necho 'Current version: 0.2.0'\n")
	if err := os.Chmod(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	env, out, errb := configEnv(t, t.TempDir(), t.TempDir(),
		map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": releasetest.Token, "GAD_DELEGATED_FROM": installed})
	want := "Checking upgrade: Upgrade available (0.3.0, and the global gad is 0.2.0). To install it: gad update\n"
	if code := Run(env, []string{"version"}); code != ExitOK || !strings.HasPrefix(out.String(), want) {
		t.Errorf("exit %d, stdout %q, stderr %q; want %q", code, out, errb, want)
	}
}

func TestInfoVersion(t *testing.T) {
	t.Parallel()
	vcs := func(modified string) []debug.BuildSetting {
		return []debug.BuildSetting{
			{Key: "vcs.revision", Value: "58bd92c4928ccd86d7bc2d35626288b70843583d"},
			{Key: "vcs.time", Value: "2026-12-02T18:49:00Z"},
			{Key: "vcs.modified", Value: modified},
		}
	}
	for _, tc := range []struct {
		name, main string
		settings   []debug.BuildSetting
		want       string
	}{
		{"module version", "v1.2.3", vcs("false"), "v1.2.3"},
		{"commit", "(devel)", vcs("false"), "v0.0.0-20261202184900-58bd92c4928c"},
		{"uncommitted changes", "(devel)", vcs("true"), "v0.0.0-20261202184900-58bd92c4928c+dirty"},
		{"no commit", "(devel)", nil, "(devel)"},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: tc.main}, Settings: tc.settings}
		if got := infoVersion(info); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestVersionUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"version", "--help"}, ExitOK, "gad version "},
		{[]string{"help", "version"}, ExitOK, "gad version "},
		{[]string{"version", "x"}, ExitUsage, "version: takes no arguments"},
	} {
		code, _, stderr := run(t, nil, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: exit %d, stderr %q; want exit %d and %q", tc.args, code, stderr, tc.code, tc.want)
		}
	}
}

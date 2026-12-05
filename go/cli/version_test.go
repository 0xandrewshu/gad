package cli

import (
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	for _, tc := range []struct{ name, version, state, want string }{
		{"never checked", "v0.1.0", "", "Current binary: /opt/gad\nCurrent version: 0.1.0\n"},
		{"a newer release", "v0.1.0", `{"latest": "v0.2.0"}`, "New version available: 0.2.0\nCurrent binary: /opt/gad\nCurrent version: 0.1.0\n"},
		{"the latest release", "v0.2.0", `{"latest": "v0.2.0"}`, "Current binary: /opt/gad\nCurrent version: 0.2.0\n"},
		{"a broken update.json", "v0.1.0", `{"latest"`, "Current binary: /opt/gad\nCurrent version: 0.1.0\n"},
		{"a build from source", "v0.0.0-20261202184900-58bd92c4928c", `{"latest": "v0.2.0"}`, "Current binary: /opt/gad\nCurrent version: v0.0.0-20261202184900-58bd92c4928c\n"},
	} {
		for _, arg := range []string{"version", "--version"} {
			t.Run(tc.name+", "+arg, func(t *testing.T) {
				version = tc.version
				global := t.TempDir()
				if tc.state != "" {
					writeCfg(t, filepath.Join(global, "update.json"), tc.state)
				}
				env, out, errb := configEnv(t, global, t.TempDir(), nil)
				env.Executable = func() (string, error) { return "/opt/gad", nil }
				if code := Run(env, []string{arg}); code != ExitOK || out.String() != tc.want || errb.String() != "" {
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

func TestInfoVersion(t *testing.T) {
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

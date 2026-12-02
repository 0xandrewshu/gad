package cli

import (
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

func TestVersion(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v1.2.3"
	for _, arg := range []string{"version", "--version"} {
		code, stdout, stderr := run(t, nil, arg)
		var got struct{ Version string }
		if err := json.Unmarshal([]byte(stdout), &got); err != nil || code != ExitOK || got.Version != "v1.2.3" {
			t.Errorf("gad %s: exit %d, stdout %q, stderr %q", arg, code, stdout, stderr)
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

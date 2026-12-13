package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUninstall: the real gad leaves nothing with --all. Its log, which every other command writes to at its end, doesn't
// bring the folder back, and neither does an automatic update.
func TestUninstall(t *testing.T) {
	t.Parallel()
	for _, all := range []bool{false, true} {
		m := newMachine(t, "v0.2.0")
		m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))
		home := filepath.Join(filepath.Dir(m.home), ".config", "gad")
		// No daemon, whatever this machine has: the service manager isn't there.
		none := t.TempDir()
		for _, name := range []string{"systemctl", "launchctl"} {
			m.write(filepath.Join(none, name), "#!/bin/sh\n[ \"$1\" = --user ] && echo LoadState=not-found && exit 0\necho 'Could not find service'\nexit 113\n", 0o755)
		}
		m.env = append(slices.DeleteFunc(m.env, func(kv string) bool { return strings.HasPrefix(kv, "CI=") }), // so it'd update itself
			"GAD_HOME="+home, "XDG_CONFIG_HOME=", "PATH="+none+":"+os.Getenv("PATH"))
		m.write(filepath.Join(home, "config.toml"), "[update]\nauto = true\n[serve]\nport = 1\napi_port = 2\n", 0o600) // no gad serve there
		m.write(filepath.Join(home, "gad.db"), "plans", 0o600)

		args := []string{"uninstall"}
		if all {
			args = append(args, "--all", "--yes")
		}
		if out, errs, code := m.run(args...); code != 0 || !strings.Contains(out, home) {
			t.Fatalf("%v: exit %d\n%s%s", args, code, out, errs)
		}
		if files, err := os.ReadDir(filepath.Dir(m.exe)); err != nil || len(files) != 0 {
			t.Errorf("%v: %v (%v) left beside gad", args, files, err)
		}
		if _, err := os.Stat(home); os.IsNotExist(err) != all {
			t.Errorf("%v: the config folder: %v", args, err)
		}
	}
}

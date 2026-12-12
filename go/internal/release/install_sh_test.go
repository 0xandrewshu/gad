package release

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/release/releasetest"
)

// fakeReleases is a GitHub with one release, v1.2.3, whose gad is script.
func fakeReleases(t *testing.T, script string, corrupt bool) *releasetest.GitHub {
	t.Helper()
	g := releasetest.New(t)
	if corrupt {
		g.Corrupt()
	}
	g.Publish(t, "v1.2.3", []byte(script))
	return g
}

// runInstall pipes install.sh to sh, as the documented command does.
func runInstall(t *testing.T, srv *releasetest.GitHub, dir string, env ...string) (string, error) {
	t.Helper()
	script, err := os.Open("../../../utils/release/external/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close() //nolint:errcheck // only read
	cmd := exec.Command("sh")
	cmd.Stdin = script
	cmd.Env = append([]string{
		"PATH=/usr/bin:/bin", "HOME=" + dir, "GITHUB_API_URL=" + srv.URL, "GH_TOKEN=test-token",
	}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestInstall(t *testing.T) {
	const gad = "#!/bin/sh\necho new\n"
	srv := fakeReleases(t, gad, false)
	srv.Publish(t, "v1.3.0-alpha.1", []byte(gad))
	if out, err := runInstall(t, srv, t.TempDir(), "GAD_VERSION=v1.3.0-alpha.1"); err != nil || !strings.Contains(out, "Installed gad v1.3.0-alpha.1 to ") {
		t.Errorf("a prerelease: %v\n%s", err, out)
	}
	for _, env := range [][]string{nil, {"GAD_VERSION=v1.2.3"}, {"GAD_VERSION=1.2.3"}} {
		home := t.TempDir()
		bin := filepath.Join(home, ".local", "bin")
		out, err := runInstall(t, srv, home, env...)
		if err != nil || !strings.Contains(out, "Installed gad v1.2.3 to "+bin+"/gad") || !strings.Contains(out, "isn't on your PATH") {
			t.Fatalf("%v: %v\n%s", env, err, out)
		}
		if got, err := exec.Command(filepath.Join(bin, "gad")).Output(); err != nil || string(got) != "new\n" {
			t.Errorf("%v: installed gad printed %q, %v", env, got, err)
		}
		// Again, over the first: nothing but gad is left in the directory.
		if out, err := runInstall(t, srv, home, append(env, "PATH="+bin+":/usr/bin:/bin")...); err != nil || strings.Contains(out, "PATH") {
			t.Errorf("%v: reinstall: %v\n%s", env, err, out)
		}
		if files, _ := os.ReadDir(bin); len(files) != 1 {
			t.Errorf("%v: %s holds %v, want only gad", env, bin, files)
		}
	}
}

// TestInstallLatestPrerelease: a prerelease that GitHub wrongly calls the latest is installed only by name.
func TestInstallLatestPrerelease(t *testing.T) {
	srv := fakeReleases(t, "old", false)
	srv.Publish(t, "v1.3.0-alpha.1", []byte("new"))
	srv.SetLatest("v1.3.0-alpha.1")
	dir := t.TempDir()
	out, err := runInstall(t, srv, dir)
	if err == nil || !strings.Contains(out, "v1.3.0-alpha.1, is a prerelease") {
		t.Errorf("err %v, want a refusal in:\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".local", "bin", "gad")); !os.IsNotExist(err) {
		t.Errorf("gad was installed: %v", err)
	}
}

// TestInstallFails: whatever goes wrong, the gad already installed stays as it was.
func TestInstallFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		corrupt bool
		env     string
		want    string
	}{
		{"checksum", true, "", "checksum mismatch"},
		{"bad token", false, "GH_TOKEN=wrong", "gh auth login"},
		{"no such version", false, "GAD_VERSION=v9.9.9", "can't read release v9.9.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			old := filepath.Join(dir, "gad")
			if err := os.WriteFile(old, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			out, err := runInstall(t, fakeReleases(t, "new", tc.corrupt), dir, "GAD_INSTALL_DIR="+dir, tc.env)
			if err == nil || !strings.Contains(out, tc.want) {
				t.Errorf("err %v, want %q in:\n%s", err, tc.want, out)
			}
			if got, _ := os.ReadFile(old); string(got) != "old" {
				t.Errorf("the old gad was replaced by %q", got)
			}
		})
	}
}

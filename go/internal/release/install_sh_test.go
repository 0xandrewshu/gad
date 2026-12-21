package release

import (
	"cmp"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		"PATH=/usr/bin:/bin", "HOME=" + dir, "GAD_GITHUB_API_URL=" + srv.URL,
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

// TestInstallLimit: a token is used once the limit for requests without one is reached, and only then (the fake GitHub
// fails the test for one it doesn't need).
func TestInstallLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit bool
		code  int // the status of a limited request; 403 if 0
		env   string
		want  string
	}{
		{"an expired token that isn't needed", false, 0, "GH_TOKEN=expired", "Installed gad v1.2.3"},
		{"a token", true, 0, "GH_TOKEN=test-token", "Installed gad v1.2.3"},
		{"a token after a 429", true, http.StatusTooManyRequests, "GH_TOKEN=test-token", "Installed gad v1.2.3"},
		{"no token", true, 0, "X=", "gh auth login"},
		{"a bad token", true, 0, "GH_TOKEN=wrong", "gh auth login"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeReleases(t, "new", false)
			if tc.limit {
				srv.LimitWith(cmp.Or(tc.code, http.StatusForbidden))
			}
			start := time.Now()
			out, err := runInstall(t, srv, t.TempDir(), tc.env)
			if !strings.Contains(out, tc.want) || (err == nil) != strings.HasPrefix(tc.want, "Installed") {
				t.Errorf("err %v, want %q in:\n%s", err, tc.want, out)
			}
			// A 429 without a token goes to the token at once: curl's retries would wait about 7 seconds.
			if d := time.Since(start); d > 4*time.Second {
				t.Errorf("took %v: the install waited out curl's retries before trying the token", d)
			}
		})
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

// TestInstallAPIURL: install.sh asks GitHub, or the address in $GAD_GITHUB_API_URL when it's safe to send a token to,
// never $GITHUB_API_URL, which other tools set. A fake curl records what it was asked, so nothing reaches the network.
func TestInstallAPIURL(t *testing.T) {
	bin := t.TempDir()
	asked := filepath.Join(bin, "asked")
	curl := "#!/bin/sh\nfor a; do last=$a; done\necho \"$last\" >>" + asked + "\nexit 22\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o700); err != nil { //nolint:gosec // a test script
		t.Fatal(err)
	}
	for _, tc := range []struct {
		env        []string
		want, asks string // want in the output; asks is the start of the URL curl gets, "" for none
	}{
		{env: []string{"GITHUB_API_URL=https://github.example.com/api/v3"}, want: "can't read release", asks: "https://api.github.com/repos/"},
		{env: []string{"GAD_GITHUB_API_URL=https://github.example.com/api/v3/"}, want: "can't read release", asks: "https://github.example.com/api/v3/repos/"},
		{env: []string{"GAD_GITHUB_API_URL=http://127.0.0.1:8080"}, want: "can't read release", asks: "http://127.0.0.1:8080/repos/"},
		{env: []string{"GAD_GITHUB_API_URL=http://github.example.com"}, want: "must be an https address"},
		{env: []string{"GAD_GITHUB_API_URL=http://localhost.example.com"}, want: "must be an https address"},
		{env: []string{"GAD_GITHUB_API_URL=http://127.0.0.1:1@example.com"}, want: "can't have an @"},
	} {
		if err := os.Remove(asked); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		script, err := os.Open("../../../utils/release/external/install.sh")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh")
		cmd.Stdin = script
		cmd.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}, tc.env...)
		out, err := cmd.CombinedOutput()
		script.Close() //nolint:errcheck,gosec // only read
		if err == nil || !strings.Contains(string(out), tc.want) {
			t.Errorf("%v: err %v, want %q in:\n%s", tc.env, err, tc.want, out)
		}
		got, _ := os.ReadFile(asked) //nolint:errcheck // missing means curl wasn't run
		if tc.asks == "" && len(got) > 0 || tc.asks != "" && !strings.HasPrefix(string(got), tc.asks) {
			t.Errorf("%v: curl was asked %q, want %q", tc.env, got, tc.asks)
		}
	}
}

// TestInstallFromAnotherRepo: an rc or dev GAD_VERSION comes from GAD_RC_REPO or GAD_DEV_REPO, asked with a token from
// the first request (the fake fails the test if gad's own repo gets one it didn't need); a release never does.
func TestInstallFromAnotherRepo(t *testing.T) {
	const dev = "acme/gad-dev"
	srv := fakeReleases(t, "#!/bin/sh\necho public\n", false)
	srv.Private(dev)
	srv.PublishIn(t, dev, "v1.3.0-rc.1", []byte("#!/bin/sh\necho rc\n"))
	srv.PublishIn(t, dev, "v1.3.0-dev.1", []byte("#!/bin/sh\necho dev\n"))
	srv.PublishIn(t, dev, "v9.0.0", []byte("#!/bin/sh\necho private release\n"))
	repos := []string{"GAD_RC_REPO=" + dev, "GAD_DEV_REPO=" + dev}
	// A gh with no login, in front of any real one, whose token would go to the fake.
	noGH := t.TempDir()
	if err := os.WriteFile(filepath.Join(noGH, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil { //nolint:gosec // a test's script
		t.Fatal(err)
	}
	repos = append(repos, "PATH="+noGH+":/usr/bin:/bin")
	for _, tc := range []struct {
		name string
		env  []string
		want string // what the installed gad prints, or in the error
		ok   bool
	}{
		{"an rc", append([]string{"GAD_VERSION=v1.3.0-rc.1", "GH_TOKEN=" + releasetest.Token}, repos...), "rc", true},
		{"a dev build, with GITHUB_TOKEN", append([]string{"GAD_VERSION=1.3.0-dev.1", "GITHUB_TOKEN=" + releasetest.Token}, repos...), "dev", true},
		{"the latest, from gad's own", append([]string{"GH_TOKEN=" + releasetest.Token}, repos...), "public", true},
		{"a release, only from gad's own", append([]string{"GAD_VERSION=v9.0.0", "GH_TOKEN=" + releasetest.Token}, repos...), "404", false},
		{"an rc without a token", append([]string{"GAD_VERSION=v1.3.0-rc.1"}, repos...), "gh auth login", false},
		{"an rc with a token that's refused", append([]string{"GAD_VERSION=v1.3.0-rc.1", "GH_TOKEN=wrong"}, repos...), "can't read release", false},
		{"a repo that isn't owner/name", []string{"GAD_VERSION=v1.3.0-rc.1", "GAD_RC_REPO=https://github.com/acme/x"}, "isn't a GitHub repo", false},
		{"a repo with no owner", []string{"GAD_VERSION=v1.3.0-dev.1", "GAD_DEV_REPO=gad"}, "isn't a GitHub repo", false},
		{"an owner that goes up", []string{"GAD_VERSION=v1.3.0-dev.1", "GAD_DEV_REPO=../x"}, "isn't a GitHub repo", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			out, err := runInstall(t, srv, home, tc.env...)
			if (err == nil) != tc.ok {
				t.Fatalf("err %v:\n%s", err, out)
			}
			if !tc.ok {
				if !strings.Contains(out, tc.want) {
					t.Errorf("want %q in:\n%s", tc.want, out)
				}
				return
			}
			if got, err := exec.Command(filepath.Join(home, ".local", "bin", "gad")).Output(); err != nil || string(got) != tc.want+"\n" {
				t.Errorf("installed gad printed %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

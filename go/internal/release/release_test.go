package release

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gad/internal/release/releasetest"
)

// client asks srv, with env as its environment and, unless it's "", a gh that has the token gh.
func client(t *testing.T, srv *releasetest.GitHub, gh string, env map[string]string) *Client {
	t.Helper()
	bin := t.TempDir()
	if gh != "" {
		// As the real one does, it prefers the variables.
		script := "#!/bin/sh\necho \"${GH_TOKEN:-${GITHUB_TOKEN:-" + gh + "}}\"\n"
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("GH_TOKEN", env["GH_TOKEN"])
	t.Setenv("GITHUB_TOKEN", env["GITHUB_TOKEN"])
	return NewClient(func(k string) string {
		if k == "GAD_GITHUB_API_URL" {
			return srv.URL
		}
		return env[k]
	})
}

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]string{
		"v1.2.3": "v1.2.3", "1.2.3": "v1.2.3", "v0.10.0": "v0.10.0",
		"": "", "v1.2": "", "v1.2.3-rc1": "", "v01.2.3": "",
		"v1.2.3-dev.1": "v1.2.3-dev.1", "1.2.3-alpha.10": "v1.2.3-alpha.10", "v1.2.3-beta.2": "v1.2.3-beta.2", "v1.2.3-rc.1": "v1.2.3-rc.1",
		"v1.2.3-alpha": "", "v1.2.3-alpha.0": "", "v1.2.3-alpha.01": "", "v1.2.3-gamma.1": "", "v1.2.3-Alpha.1": "", "v1.2.3-rc.1.2": "", "v1.2.3-rc.1+x": "",
		"(devel)": "", "v1.2.3\n": "",
		"v0.0.0-20261202184900-58bd92c4928c": "",
	} {
		v, ok := ParseVersion(in)
		if ok != (want != "") || ok && v.String() != want {
			t.Errorf("%q: got %v, %v; want %q", in, v, ok, want)
		}
	}
	var last Version
	for i, s := range []string{
		"v0.17.0", "v0.18.0-dev.1", "v0.18.0-dev.2", "v0.18.0-alpha.1", "v0.18.0-alpha.2", "v0.18.0-alpha.10",
		"v0.18.0-beta.1", "v0.18.0-rc.1", "v0.18.0", "v0.18.1-dev.1",
	} {
		v, _ := ParseVersion(s)
		if i > 0 && (last.Compare(v) != -1 || v.Compare(last) != 1) {
			t.Errorf("%s isn't before %s", last, v)
		}
		if v.Prerelease() != strings.Contains(s, "-") {
			t.Errorf("%s: prerelease %v", s, v.Prerelease())
		}
		last = v
	}
	for _, tc := range []struct {
		a, b string
		want int
	}{{"v0.9.0", "v0.10.0", -1}, {"v1.0.0", "v0.10.9", 1}, {"v1.2.3", "v1.2.3", 0}, {"v1.2.4", "v1.2.3", 1}} {
		a, _ := ParseVersion(tc.a)
		b, _ := ParseVersion(tc.b)
		if got := a.Compare(b); got != tc.want {
			t.Errorf("%s with %s: got %d", a, b, got)
		}
	}
}

// TestDownload: the latest release and a named one, without a token, and with the token from each place it can be once the
// limit without one is reached. The fake GitHub fails the test if it gets a token it doesn't need, or if the storage
// host gets one.
func TestDownload(t *testing.T) {
	for _, tc := range []struct {
		name, gh string
		env      map[string]string
		limit    bool
	}{
		{"no token", "", nil, false},
		{"tokens that aren't needed", "test-token", map[string]string{"GH_TOKEN": "expired"}, false},
		{"GH_TOKEN", "", map[string]string{"GH_TOKEN": "test-token"}, true},
		{"GITHUB_TOKEN", "", map[string]string{"GITHUB_TOKEN": "test-token"}, true},
		{"gh", "test-token", nil, true},
		{"another project's GH_TOKEN, then gh", "test-token", map[string]string{"GH_TOKEN": "other"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeReleases(t, "new gad", false)
			if tc.limit {
				srv.Limit()
			}
			c := client(t, srv, tc.gh, tc.env)
			latest, err := c.Latest(context.Background())
			if err != nil || latest.Version != (Version{1, 2, 3}) {
				t.Fatalf("latest: %v, %v", latest, err)
			}
			named, err := c.Get(context.Background(), Version{1, 2, 3})
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []*Release{latest, named} {
				if bin, err := c.Download(context.Background(), r); err != nil || string(bin) != "new gad" {
					t.Errorf("downloaded %q, %v", bin, err)
				}
			}
		})
	}
}

// TestLimitDuringDownload: the limit can be reached between finding a release and downloading it.
func TestLimitDuringDownload(t *testing.T) {
	srv := fakeReleases(t, "new gad", false)
	c := client(t, srv, "test-token", nil)
	r, err := c.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	srv.Limit()
	if bin, err := c.Download(context.Background(), r); err != nil || string(bin) != "new gad" {
		t.Errorf("downloaded %q, %v", bin, err)
	}
}

func TestDownloadFails(t *testing.T) {
	for _, tc := range []struct {
		name    string
		corrupt bool
		limit   bool
		env     map[string]string
		version Version
		drop    string // an asset the release doesn't have
		want    string
	}{
		{"checksum", true, false, nil, Version{1, 2, 3}, "", "checksum mismatch"},
		{"no checksums", false, false, nil, Version{1, 2, 3}, "checksums.txt", "has no checksums.txt"},
		{"no archive for this platform", false, false, nil, Version{1, 2, 3}, "gad_", "has no gad_"},
		{"limit, and a bad token", false, true, map[string]string{"GH_TOKEN": "wrong"}, Version{1, 2, 3}, "", "gh auth login"},
		{"limit, and no token", false, true, nil, Version{1, 2, 3}, "", "gh auth login"},
		{"no such version", false, false, nil, Version{9, 9, 9}, "", "There's no such release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeReleases(t, "new", tc.corrupt)
			if tc.limit {
				srv.Limit()
			}
			c := client(t, srv, "", tc.env)
			r, err := c.Get(context.Background(), tc.version)
			if err == nil {
				for name := range r.assets {
					if tc.drop != "" && strings.HasPrefix(name, tc.drop) {
						delete(r.assets, name)
					}
				}
				_, err = c.Download(context.Background(), r)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "test-token") {
				t.Errorf("the error has the token: %v", err)
			}
		})
	}
}

// TestLatestPrerelease: a prerelease is never the latest release, also when someone marked it so on GitHub.
func TestLatestPrerelease(t *testing.T) {
	srv := fakeReleases(t, "new", false)
	srv.Publish(t, "v1.3.0-alpha.1", []byte("alpha"))
	c := client(t, srv, "", map[string]string{"GH_TOKEN": "test-token"})
	if r, err := c.Latest(context.Background()); err != nil || r.Version.String() != "v1.2.3" {
		t.Errorf("latest: %v, %v", r, err)
	}
	srv.SetLatest("v1.3.0-alpha.1")
	if r, err := c.Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "a prerelease") {
		t.Errorf("marked as the latest: %v, %v", r, err)
	}
}

// TestSlowGitHub: a GitHub that doesn't answer is given up on.
func TestSlowGitHub(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	c := NewClient(func(string) string { return "" })
	_, err := c.get(context.Background(), srv.URL, "", "", maxJSON, 50*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "deadline exceeded") {
		t.Errorf("got %v, want a timeout", err)
	}
}

func TestTooBig(t *testing.T) {
	if _, err := readAll(strings.NewReader("12345"), 4); err == nil {
		t.Error("5 bytes passed a limit of 4")
	}
	if b, err := readAll(strings.NewReader("1234"), 4); err != nil || string(b) != "1234" {
		t.Errorf("4 bytes with a limit of 4: %q, %v", b, err)
	}
}

// TestTokenStays: the token goes to GitHub's own host, over a connection that nobody else can read.
func TestTokenStays(t *testing.T) {
	for api, want := range map[string]bool{
		"https://github.example.com/api/v3": true, "http://127.0.0.1:80": true, "http://localhost:80": true, "http://[::1]:80": true,
		"http://github.example.com": false, "http://localhost.example.com": false, "ftp://localhost": false, "github.example.com": false, "https://": false,
	} {
		c := NewClient(func(k string) string { return map[string]string{"GAD_GITHUB_API_URL": api}[k] })
		if got := c.err == nil; got != want {
			t.Errorf("%s: allowed %v, want %v", api, got, want)
		}
	}
	if c := NewClient(func(k string) string { return map[string]string{"GITHUB_API_URL": "https://github.example.com"}[k] }); c.api != defaultAPI {
		t.Errorf("another tool's GITHUB_API_URL: asks %s", c.api)
	}
	c := NewClient(func(k string) string { return map[string]string{"GAD_GITHUB_API_URL": "http://github.example.com"}[k] })
	if _, err := c.Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "GAD_GITHUB_API_URL") {
		t.Errorf("asked over http: %v", err)
	}

	for to, want := range map[string]string{
		"https://api.github.com/x": "Bearer t", "https://storage.api.github.com/x": "", "https://example.com/x": "", "http://api.github.com/x": "",
	} {
		first := httptest.NewRequest(http.MethodGet, "https://api.github.com/", nil)
		next := httptest.NewRequest(http.MethodGet, to, nil)
		next.Header.Set("Authorization", "Bearer t")
		if err := dropToken(next, []*http.Request{first}); err != nil || next.Header.Get("Authorization") != want {
			t.Errorf("redirected to %s: sends %q, %v", to, next.Header.Get("Authorization"), err)
		}
	}
}

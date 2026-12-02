// Package release tests install.sh against a fake GitHub.
package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeReleases serves one release, v1.2.3, the way GitHub does: JSON and assets
// need the token, and a download redirects to another host, which must not get the token.
func fakeReleases(t *testing.T, script string, corrupt bool) *httptest.Server {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "gad", Mode: 0o755, Size: int64(len(script))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := fmt.Sprintf("gad_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(buf.Bytes()), archive)
	if corrupt {
		sums = strings.Repeat("0", 64) + "  " + archive + "\n"
	}
	files := map[string][]byte{"11": []byte(sums), "12": buf.Bytes()}

	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the storage host")
		}
		_, _ = w.Write(files[strings.TrimPrefix(r.URL.Path, "/")])
	}))
	t.Cleanup(storage.Close)
	// A different host name, so curl treats the redirect as cross-host.
	storageURL := strings.Replace(storage.URL, "127.0.0.1", "localhost", 1)

	const base = "/repos/0xandrewshu/gad/releases"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.NotFound(w, r)
			return
		}
		if id, ok := strings.CutPrefix(r.URL.Path, base+"/assets/"); ok {
			if r.Header.Get("Accept") != "application/octet-stream" {
				t.Errorf("asset %s asked for as %q", id, r.Header.Get("Accept"))
			}
			http.Redirect(w, r, storageURL+"/"+id, http.StatusFound)
			return
		}
		if r.URL.Path != base+"/latest" && r.URL.Path != base+"/tags/v1.2.3" {
			http.NotFound(w, r)
			return
		}
		asset := func(id, name string) string {
			return fmt.Sprintf(`{"url": "https://api.github.com%s/assets/%s", "id": %s, "name": %q, "uploader": {"url": "https://api.github.com/users/x"}}`, base, id, id, name)
		}
		body := fmt.Sprintf(`{"url": "https://api.github.com%s/1", "tag_name": "v1.2.3", "name": "v1.2.3", "assets": [%s, %s], "body": "x, \"name\": \"%s\""}`,
			base, asset("11", "checksums.txt"), asset("12", archive), archive)
		if r.URL.Path != base+"/latest" { // GitHub answers pretty-printed or compact
			var b bytes.Buffer
			if err := json.Indent(&b, []byte(body), "", "  "); err != nil {
				t.Error(err)
			}
			body = b.String()
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// runInstall pipes install.sh to sh, as the documented command does.
func runInstall(t *testing.T, srv *httptest.Server, dir string, env ...string) (string, error) {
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

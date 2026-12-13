// Package releasetest is a fake GitHub with gad releases, for tests.
package releasetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Token is the only one that the fake takes. It's asked for only after Limit.
const Token = "test-token"

const base = "/repos/0xandrewshu/gad/releases"

// GitHub serves releases the way GitHub does for a public repo: to anyone, until the limit for requests without a token is
// reached (Limit). It refuses a token it doesn't know, and a download redirects to another host, which must not get the
// token.
type GitHub struct {
	URL string

	mu        sync.Mutex
	assets    [][]byte          // an asset's ID is its index
	releases  map[string]string // tag to JSON
	latest    string
	corrupt   bool
	limited   bool
	limitHTTP int // the status that a limited request gets
	hold      chan struct{}
	lookups   int
	archives  int
}

// New starts a fake with no releases.
func New(t testing.TB) *GitHub {
	t.Helper()
	g := &GitHub{releases: map[string]string{}}
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("the token was sent to the storage host")
		}
		id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/")) //nolint:errcheck // the fake's own redirect
		g.mu.Lock()
		b := g.assets[id]
		g.mu.Unlock()
		_, _ = w.Write(b)
	}))
	t.Cleanup(storage.Close)
	// A different host name, so that the redirect is to another host.
	storageURL := strings.Replace(storage.URL, "127.0.0.1", "localhost", 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		limited, limitHTTP := g.limited, g.limitHTTP
		g.mu.Unlock()
		switch auth := r.Header.Get("Authorization"); {
		case auth == "" && limited:
			http.Error(w, "API rate limit exceeded", limitHTTP)
			return
		case auth != "" && !limited:
			t.Error("a token was sent that wasn't needed")
		case auth != "" && auth != "Bearer "+Token:
			http.Error(w, "Bad credentials", http.StatusUnauthorized)
			return
		}
		if id, ok := strings.CutPrefix(r.URL.Path, base+"/assets/"); ok {
			if r.Header.Get("Accept") != "application/octet-stream" {
				t.Errorf("asset %s asked for as %q", id, r.Header.Get("Accept"))
			}
			g.mu.Lock()
			if n, err := strconv.Atoi(id); err == nil && n%2 == 1 {
				g.archives++
			}
			g.mu.Unlock()
			http.Redirect(w, r, storageURL+"/"+id, http.StatusFound) //nolint:gosec // a test's own server
			return
		}
		g.mu.Lock()
		g.lookups++
		hold := g.hold
		tag, named := strings.CutPrefix(r.URL.Path, base+"/tags/")
		if r.URL.Path == base+"/latest" {
			tag = g.latest
		}
		body, ok := g.releases[tag]
		g.mu.Unlock()
		if hold != nil {
			<-hold
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if named { // GitHub answers pretty-printed or compact
			var b bytes.Buffer
			if err := json.Indent(&b, []byte(body), "", "  "); err != nil {
				t.Error(err)
			}
			body = b.String()
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	g.URL = srv.URL
	return g
}

// Corrupt makes the checksums of releases published from now on wrong.
func (g *GitHub) Corrupt() { g.corrupt = true }

// Limit uses up the limit for requests without a token: they get a 403 from now on.
func (g *GitHub) Limit() { g.LimitWith(http.StatusForbidden) }

// LimitWith is Limit, with the given status: GitHub answers 403 or 429.
func (g *GitHub) LimitWith(status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limited, g.limitHTTP = true, status
}

// Publish adds a release for this platform, whose gad has the given content, and makes it the latest unless it's a
// prerelease.
func (g *GitHub) Publish(t testing.TB, tag string, gad []byte) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "gad", Mode: 0o755, Size: int64(len(gad))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(gad); err != nil {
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
	if g.corrupt {
		sums = strings.Repeat("0", 64) + "  " + archive + "\n"
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	id := len(g.assets) // even: the checksums; the archive, after it, is odd
	g.assets = append(g.assets, []byte(sums), buf.Bytes())
	asset := func(id int, name string) string {
		return fmt.Sprintf(`{"url": "https://api.github.com%s/assets/%d", "id": %d, "name": %q, "uploader": {"url": "https://api.github.com/users/x"}}`, base, id, id, name)
	}
	g.releases[tag] = fmt.Sprintf(`{"url": "https://api.github.com%s/1", "tag_name": %q, "name": %q, "assets": [%s, %s], "body": "x, \"name\": \"%s\""}`,
		base, tag, tag, asset(id, "checksums.txt"), asset(id+1, archive), archive)
	if !strings.Contains(tag, "-") {
		g.latest = tag
	}
}

// SetLatest makes the release tag the latest, whatever it is.
func (g *GitHub) SetLatest(tag string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.latest = tag
}

// Hold makes the fake wait before it answers about a release, until the returned function is called.
func (g *GitHub) Hold() (release func()) {
	ch := make(chan struct{})
	g.mu.Lock()
	g.hold = ch
	g.mu.Unlock()
	return sync.OnceFunc(func() {
		g.mu.Lock()
		g.hold = nil
		g.mu.Unlock()
		close(ch)
	})
}

// Requests is how many times someone asked about a release, and how many archives they downloaded.
func (g *GitHub) Requests() (lookups, archives int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lookups, g.archives
}

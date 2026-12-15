package web

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"testing/fstest"
)

var builtUI = fstest.MapFS{
	"index.html":    {Data: []byte("<title>gad</title>")},
	"assets/app.js": {Data: []byte("app()")},
}

func get(h http.Handler, method, path, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRoutes(t *testing.T) {
	h := New(Config{UI: builtUI, APIPort: 8990})
	for _, tc := range []struct {
		method, path string
		code         int
		contentType  string
		body         string
	}{
		{"GET", "/", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/assets/app.js", http.StatusOK, "text/javascript", "app()"},
		{"GET", "/config.json", http.StatusOK, "application/json", `{"api_port":8990}`},
		{"GET", "/blockers", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/inbox", http.StatusOK, "text/html", "<title>gad</title>"}, // links from when it was the Inbox
		{"GET", "/admin", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/admin/runtime", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/admin/configs", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/admin/logs", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/admin/nope", http.StatusNotFound, "text/plain", "404"},
		{"GET", "/server", http.StatusOK, "text/html", "<title>gad</title>"}, // links from before the Admin page
		{"GET", "/plans/any-plan", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/plans/demo/note-1", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/nope", http.StatusNotFound, "text/plain", "404"},
		{"GET", "/plans/a/b", http.StatusNotFound, "text/plain", "404"},
		// No part of the API is here.
		{"GET", "/api", http.StatusNotFound, "application/json", "the API is on port 8990"},
		{"GET", "/api/", http.StatusNotFound, "application/json", "the API is on port 8990"},
		{"GET", "/api/version", http.StatusNotFound, "application/json", "the API is on port 8990"},
		{"GET", "/api/plans", http.StatusNotFound, "application/json", "the API is on port 8990"},
		// A machine that still points here keeps what it has to send.
		{"GET", "/api/v1/plans/demo", http.StatusServiceUnavailable, "application/json", "the API, on port 8990"},
		{"POST", "/api/undo", http.StatusNotFound, "application/json", "the API is on port 8990"},
	} {
		w := get(h, tc.method, tc.path, "localhost")
		if w.Code != tc.code || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.contentType) || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s %s: %d %s %q; want %d %s with %q", tc.method, tc.path, w.Code,
				w.Header().Get("Content-Type"), w.Body, tc.code, tc.contentType, tc.body)
		}
	}
}

func TestUndotted(t *testing.T) {
	h := New(Config{UI: builtUI})
	w := get(h, "GET", "/plans/demo?x=1", "LocalHost.:8989")
	if got := w.Header().Get("Location"); w.Code != http.StatusFound || got != "//localhost:8989/plans/demo?x=1" {
		t.Errorf("%d to %q", w.Code, got)
	}
}

func TestHost(t *testing.T) {
	h := New(Config{UI: builtUI, Hosts: []string{"box.example"}})
	for host, want := range map[string]int{
		"127.0.0.1:8989": http.StatusOK, "LOCALHOST": http.StatusOK, "box.example": http.StatusOK,
		"evil.example": http.StatusForbidden, "localhost.evil.example": http.StatusForbidden, "": http.StatusForbidden,
	} {
		for _, path := range []string{"/", "/config.json"} {
			if got := get(h, "GET", path, host).Code; got != want {
				t.Errorf("Host %q, GET %s: %d, want %d", host, path, got, want)
			}
		}
	}
}

// TestPolicy: the page may load from the API's port at the host name it was opened at.
func TestPolicy(t *testing.T) {
	h := New(Config{UI: builtUI, APIPort: 8990})
	for host, at := range map[string]string{"localhost:8989": "http://localhost:8990", "127.0.0.1:8989": "http://127.0.0.1:8990"} {
		csp := get(h, "GET", "/blockers", host).Header().Get("Content-Security-Policy")
		for _, d := range []string{"connect-src 'self' " + at, "img-src 'self' data: " + at, "frame-src 'self' " + at} {
			if !strings.Contains(csp, d+";") {
				t.Errorf("%s: policy %q has no %q", host, csp, d)
			}
		}
	}
}

// TestNoUI: a gad built without Node says how to build the page, and where the API is.
func TestNoUI(t *testing.T) {
	h := New(Config{UI: fstest.MapFS{".gitkeep": {}}, APIPort: 8990})
	w := get(h, "GET", "/", "localhost")
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "make ui gad") || !strings.Contains(w.Body.String(), "port 8990") {
		t.Errorf("GET /: %d %q", w.Code, w.Body)
	}
}

// TestCached: a browser keeps the files named after their contents, and asks again for the page that names them.
func TestCached(t *testing.T) {
	h := New(Config{UI: builtUI, APIPort: 8990})
	for path, want := range map[string]string{
		"/assets/app.js":  "public, max-age=31536000, immutable",
		"/assets/gone.js": "",
		"/":               "",
		"/plans/any-plan": "",
	} {
		if got := get(h, "GET", path, "localhost").Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control %q, want %q", path, got, want)
		}
	}
}

// TestImports: the page's package stays apart from the API and the database.
func TestImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep == "gad/api" || strings.HasPrefix(dep, "gad/internal/store") || dep == "database/sql" || strings.Contains(dep, "sqlite") {
			t.Errorf("gad/web depends on %s", dep)
		}
	}
}

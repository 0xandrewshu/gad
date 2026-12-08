package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func request(h http.Handler, method, target, host string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

var builtUI = fstest.MapFS{
	"index.html":    {Data: []byte("<title>gad</title>")},
	"assets/app.js": {Data: []byte("app()")},
}

func TestHost(t *testing.T) {
	h := New(Config{Store: newStore(t), UI: builtUI})
	for host, want := range map[string]int{
		"127.0.0.1:8989":           http.StatusOK,
		"localhost:8989":           http.StatusOK,
		"LOCALHOST":                http.StatusOK,
		"evil.example":             http.StatusForbidden,
		"evil.example:8989":        http.StatusForbidden,
		"localhost.evil.example":   http.StatusForbidden,
		"127.0.0.1.evil.example:1": http.StatusForbidden,
		"":                         http.StatusForbidden,
	} {
		for _, path := range []string{"/", "/api/plans"} {
			if got := request(h, "GET", path, host).Code; got != want {
				t.Errorf("Host %q, GET %s: %d, want %d", host, path, got, want)
			}
		}
	}
}

func TestRoutes(t *testing.T) {
	h := New(Config{Store: newStore(t), UI: builtUI})
	for _, tc := range []struct {
		method, path string
		code         int
		contentType  string
		body         string
	}{
		{"GET", "/", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/assets/app.js", http.StatusOK, "text/javascript", "app()"},
		{"GET", "/nope", http.StatusNotFound, "text/plain", "404"},
		{"GET", "/api/plans", http.StatusOK, "application/json", `"plans":[]`},
		{"GET", "/api/inbox", http.StatusOK, "application/json", `"plans":[]`},
		{"GET", "/inbox", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/server", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/api/server", http.StatusOK, "application/json", `"pid":`},
		{"GET", "/api/nope", http.StatusNotFound, "application/json", `"error"`},
		{"GET", "/api/", http.StatusNotFound, "application/json", `"error"`},
		{"GET", "/plans/any-plan", http.StatusOK, "text/html", "<title>gad</title>"},
		{"GET", "/plans/a/b", http.StatusNotFound, "text/plain", "404"},
		{"GET", "/api/plans/nope", http.StatusNotFound, "application/json", `{"error":"no plan \"nope\""}`},
		{"POST", "/api/plans", http.StatusNotFound, "application/json", `"error"`},
	} {
		w := request(h, tc.method, tc.path, "localhost")
		if w.Code != tc.code || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.contentType) || !strings.Contains(w.Body.String(), tc.body) {
			t.Errorf("%s %s: %d %s %q; want %d %s with %q", tc.method, tc.path, w.Code,
				w.Header().Get("Content-Type"), w.Body, tc.code, tc.contentType, tc.body)
		}
	}
}

// TestNoUI: a gad built without Node says how to build the page, and its API still works.
func TestNoUI(t *testing.T) {
	h := New(Config{Store: newStore(t), UI: fstest.MapFS{".gitkeep": {}}})
	if w := request(h, "GET", "/", "localhost"); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "make ui gad") {
		t.Errorf("GET /: %d %q", w.Code, w.Body)
	}
	if w := request(h, "GET", "/api/plans", "localhost"); w.Code != http.StatusOK {
		t.Errorf("GET /api/plans: %d %q", w.Code, w.Body)
	}
}

type brokenStore struct{}

func (brokenStore) List(context.Context) ([]plan.StoredPlan, error) {
	return nil, errors.New("disk on fire")
}

func (brokenStore) Version(context.Context) (string, error) {
	return "", errors.New("disk on fire")
}

func (brokenStore) LoadUpdated(context.Context, string) (plan.Document, map[string]plan.Stamp, error) {
	return plan.Document{}, nil, errors.New("disk on fire")
}

func (brokenStore) View(context.Context, func(*store.Tx) error) error {
	return errors.New("disk on fire")
}

func (brokenStore) Update(context.Context, func(*store.Tx) error) error {
	return errors.New("disk on fire")
}

func (b brokenStore) UpdateAs(ctx context.Context, _ store.Change, fn func(*store.Tx) error) error {
	return b.Update(ctx, fn)
}

func (brokenStore) DryRun(context.Context, func(*store.Tx) error) error {
	return errors.New("disk on fire")
}

func TestStoreError(t *testing.T) {
	for _, path := range []string{"/api/version", "/api/plans", "/api/plans/x"} {
		w := request(New(Config{Store: brokenStore{}, UI: builtUI}), "GET", path, "localhost")
		if want := `{"error":"disk on fire"}` + "\n"; w.Code != http.StatusInternalServerError || w.Body.String() != want {
			t.Errorf("GET %s: %d %q, want 500 %q", path, w.Code, w.Body, want)
		}
	}
}

// TestCreatedTime: a plan's ID gives the time it was made, when that's on its Created day; else there's none.
func TestCreatedTime(t *testing.T) {
	id := "01a24337-fb40-7000-8000-000000000000" // 2026-12-04T22:41:12Z
	day := func(s string) *string { return &s }
	if got := createdTime(plan.Plan{ID: id, CreatedAt: day("2026-12-04")}, time.UTC); got == nil || *got != "2026-12-04T22:41:12Z" {
		t.Errorf("same day: %v", got)
	}
	for _, p := range []plan.Plan{{ID: id, CreatedAt: day("2026-11-28")}, {ID: id}, {ID: "not-a-uuid", CreatedAt: day("2026-12-04")}} {
		if got := createdTime(p, time.UTC); got != nil {
			t.Errorf("%+v: %s, want none", p, *got)
		}
	}
}

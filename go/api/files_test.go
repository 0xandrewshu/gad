package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// filesServer is a stored plan with one artifact for each of targets, in a checkout with files in it, a
// secret beside the checkout, and links to that secret.
func filesServer(t *testing.T, files Files, targets ...string) (http.Handler, func(target string) string) {
	t.Helper()
	return filesServerWithText(t, files, nil, targets...)
}

// filesServerWithText is filesServer with texts in the database, by target.
func filesServerWithText(t *testing.T, files Files, texts map[string]string, targets ...string) (http.Handler, func(target string) string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "repo")
	for name, data := range map[string]string{
		"repo/plans/notes/a.md":      "# Note\n\n[b](b.md) <script>alert(1)</script> [x](javascript:alert)\n",
		"repo/plans/mocks/m.html":    "<script>alert(1)</script>",
		"repo/plans/logs/l.log":      "<b>log</b>",
		"repo/plans/logs/bin.dat":    "\x00\xff",
		"repo/plans/notes/secret.md": "never registered",
		"repo/docs/d.md":             "docs",
		"secret.md":                  "SECRET",
		"out/s.md":                   "SECRET",
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{
		"plans/notes/link.md": "../../../secret.md", "plans/away": filepath.Join(dir, "out"),
	} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	st := newStore(t)
	d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: "demo", Title: "Demo"}}
	for _, target := range targets {
		d.Artifacts = append(d.Artifacts, plan.Artifact{ID: plan.NewID(), PlanID: d.Plan.ID, Title: "T `x` <b>", Kind: plan.ArtifactNote, Target: target})
	}
	err := st.Update(context.Background(), func(tx *store.Tx) error {
		res, err := tx.Save(context.Background(), d)
		d = res.Doc
		if err != nil {
			return err
		}
		for _, a := range d.Artifacts {
			if text, ok := texts[a.Target]; ok {
				if err := tx.SetArtifactText(context.Background(), a.ID, text); err != nil {
					return err
				}
			}
		}
		return tx.SetPlanOrigin(context.Background(), d.Plan.ID, "github.com/acme/shop", "feat/x", "~/code/shop")
	})
	if err != nil {
		t.Fatal(err)
	}
	files.Root, files.Plans = root, "plans"
	slug := func(target string) string {
		i := slices.IndexFunc(d.Artifacts, func(a plan.Artifact) bool { return a.Target == target })
		return d.Artifacts[i].Slug
	}
	return New(Config{Store: st, UI: builtUI, Files: files}), slug
}

func TestArtifactViews(t *testing.T) {
	targets := map[string]string{ // target -> view
		"notes/a.md": "markdown", "mocks/m.html": "page", "logs/l.log": "text", "logs/bin.dat": "none",
		"../docs/d.md": "markdown", "https://example.com/x": "url", "notes/gone.md": "missing", "notes": "none",
	}
	var all []string
	for target := range targets {
		all = append(all, target)
	}
	h, slug := filesServer(t, Files{}, all...)
	for target, view := range targets {
		w := request(h, "GET", "/api/plans/demo/artifacts/"+slug(target), "localhost")
		var a artifactPage
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != http.StatusOK || a.View != view {
			t.Errorf("%s: %d %s, want view %s", target, w.Code, w.Body, view)
		}
		if a.Branch != "feat/x" || a.TitleHTML != "T <code>x</code> &lt;b&gt;" {
			t.Errorf("%s: %+v", target, a)
		}
		if target == "notes/a.md" && (strings.Contains(a.HTML, "<script") || strings.Contains(a.HTML, "javascript:") || strings.Contains(a.HTML, "b.md")) {
			t.Errorf("unsafe or dead links: %s", a.HTML)
		}
	}

	// An HTML file's scripts run, but as another site's, even when it's opened by itself. Anything but a page or an image is text.
	w := request(h, "GET", "/api/plans/demo/artifacts/"+slug("mocks/m.html")+"/raw", "localhost")
	if csp := w.Header().Get("Content-Security-Policy"); w.Code != http.StatusOK || !strings.HasPrefix(csp, "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline';") ||
		strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "connect-src") || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("mock: %d, policy %q", w.Code, csp)
	}
	w = request(h, "GET", "/api/plans/demo/artifacts/"+slug("logs/l.log")+"/raw", "localhost")
	if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("log: %v", w.Header())
	}
	if w := request(h, "GET", "/plans/demo/note-1", "localhost"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "<title>gad") {
		t.Errorf("a file's page: %d", w.Code)
	}
}

// TestArtifactsStayInRepo: nothing outside the checkout is served, nor a file that isn't an artifact.
func TestArtifactsStayInRepo(t *testing.T) {
	outside := []string{"../../secret.md", "notes/link.md", "away/s.md", "../../out/s.md"}
	h, slug := filesServer(t, Files{}, append(outside, "notes/a.md")...)
	var paths []string
	for _, target := range outside {
		paths = append(paths, "/api/plans/demo/artifacts/"+slug(target), "/api/plans/demo/artifacts/"+slug(target)+"/raw")
	}
	for _, p := range append(
		paths, "/api/plans/demo/artifacts/note-99", "/api/plans/demo/artifacts/notes%2Fsecret.md", "/api/plans/demo/artifacts/notes%2Fsecret.md/raw",
		"/api/plans/demo/artifacts/..%2F..%2Fsecret.md/raw", "/api/plans/nope/artifacts/note-1",
	) {
		w := request(h, "GET", p, "localhost")
		if strings.Contains(w.Body.String(), "SECRET") || strings.Contains(w.Body.String(), "never registered") {
			t.Errorf("GET %s served it: %s", p, w.Body)
		}
		if w.Code == http.StatusOK && strings.HasSuffix(p, "/raw") {
			t.Errorf("GET %s: 200", p)
		}
	}
	if w := request(h, "GET", "/api/plans/demo/artifacts/"+slug("notes/a.md")+"/raw", "evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("another host: %d", w.Code)
	}
}

// TestArtifactOtherRepo: a plan of another repo doesn't show this one's file of the same name.
func TestArtifactOtherRepo(t *testing.T) {
	for _, tc := range []struct {
		repos []string
		code  int
	}{{[]string{"github.com/acme/shop"}, http.StatusOK}, {[]string{"github.com/acme/other"}, http.StatusNotFound}} {
		h, slug := filesServer(t, Files{Repos: tc.repos}, "notes/a.md")
		if w := request(h, "GET", "/api/plans/demo/artifacts/"+slug("notes/a.md")+"/raw", "localhost"); w.Code != tc.code {
			t.Errorf("served from %v: %d, want %d", tc.repos, w.Code, tc.code)
		}
	}
}

// TestArtifactFromDatabase: a file's text in the database is served in place of the checkout's, in any checkout, and the
// page shows it as there.
func TestArtifactFromDatabase(t *testing.T) {
	texts := map[string]string{"notes/shared.md": "# Shared\n", "notes/a.md": "# From the database\n"}
	h, slug := filesServerWithText(t, Files{}, texts, "notes/shared.md", "notes/a.md", "notes/gone.md")
	for target, want := range map[string]string{"notes/shared.md": "# Shared", "notes/a.md": "# From the database", "notes/gone.md": ""} {
		w := request(h, "GET", "/api/plans/demo/artifacts/"+slug(target)+"/raw", "localhost")
		if want == "" && w.Code != http.StatusNotFound || want != "" && (w.Code != http.StatusOK || !strings.Contains(w.Body.String(), want)) {
			t.Errorf("%s: %d %s", target, w.Code, w.Body)
		}
	}
	w := request(h, "GET", "/api/plans/demo/artifacts/"+slug("notes/shared.md"), "localhost")
	var a artifactPage
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || a.View != "markdown" || !strings.Contains(a.HTML, "Shared") {
		t.Errorf("page view: %s", w.Body)
	}
}

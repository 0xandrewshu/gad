package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// A plan's files. A file's text is in the database; one gad has no text of is read from the checkout the server runs in. It serves only files that are artifacts of a
// stored plan: a request names a plan and a label, never a path.

// Files is the checkout plans' files are read from when the database has no text of them.
type Files struct {
	Root  string   // the repo's root; nothing outside it is served. "" for no checkout
	Plans string   // the plans directory, relative to Root, with forward slashes
	Repos []string // what the repo is called; none when it isn't known
}

// maxFile is the biggest file shown.
const maxFile = 5 << 20

// path is where a plan's artifact would be, relative to Root.
func (f Files) path(a plan.Artifact) string { return path.Join(f.Plans, a.Target) }

// open opens an artifact's file. Every failure is fs.ErrNotExist or says why it can't be shown. os.Root
// refuses a path that leaves Root, through a symlink too.
func (f Files) open(p plan.StoredPlan, a plan.Artifact) (*os.File, error) {
	if f.Root == "" || plan.IsURL(a.Target) {
		return nil, os.ErrNotExist
	}
	// Another repo's plan can name a file this one happens to have.
	if !store.InRepo(p.Repo, f.Repos) {
		return nil, os.ErrNotExist
	}
	return openIn(f.Root, f.path(a))
}

// openIn opens the file name under dir. os.Root refuses a path that leaves dir, through a symlink too.
func openIn(dir, name string) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()           //nolint:errcheck // opened for reading
	info, err := root.Stat(name) // before opening it: opening a pipe would wait for a writer
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("it isn't a regular file")
	}
	if info.Size() > maxFile {
		return nil, fmt.Errorf("it's too big to show here (%d MB; the limit is %d)", info.Size()>>20, maxFile>>20)
	}
	return root.Open(name)
}

// fileText is an artifact's text: from the database, else from the checkout.
func (c Config) fileText(ctx context.Context, p plan.StoredPlan, a plan.Artifact) ([]byte, error) {
	var t *string
	err := c.Store.View(ctx, func(tx *store.Tx) (err error) {
		t, err = tx.ArtifactText(ctx, a.ID)
		return err
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if t != nil {
		return []byte(*t), nil
	}
	return c.Files.read(p, a)
}

func (f Files) has(p plan.StoredPlan, a plan.Artifact) bool {
	file, err := f.open(p, a)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	_ = file.Close()
	return true
}

func (f Files) read(p plan.StoredPlan, a plan.Artifact) ([]byte, error) {
	file, err := f.open(p, a)
	if err != nil {
		return nil, err
	}
	defer file.Close() //nolint:errcheck // opened for reading
	return io.ReadAll(io.LimitReader(file, maxFile))
}

// artifactPage is GET /api/plans/{slug}/artifacts/{artifact}: a file for the web page to show.
type artifactPage struct {
	PlanSlug   string   `json:"plan_slug"`
	PlanStatus string   `json:"plan_status"`
	Label      string   `json:"label"`
	Title      string   `json:"title"`
	TitleHTML  string   `json:"title_html"`
	Path       string   `json:"path"` // relative to the repo's root, or a URL
	Tasks      []string `json:"tasks"`
	// View is how to show it: markdown (html), text (text), page or image (the raw address), url,
	// missing (not in this checkout), or none (why).
	View string `json:"view"`
	// Version changes with the file's content, so the page loads a page or an image again when it does.
	Version string `json:"version"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
	Why     string `json:"why"`
	// Where the plan was first stored from, "" when it isn't known.
	Branch   string `json:"branch"`
	Worktree string `json:"worktree"`
}

// find is the artifact a request names. It answers the request itself when there's none.
func (c Config) find(w http.ResponseWriter, r *http.Request) (doc plan.Document, p plan.StoredPlan, a plan.Artifact, ok bool) {
	slug, label := r.PathValue("slug"), r.PathValue("artifact")
	doc, _, err := c.Store.LoadUpdated(r.Context(), slug)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no plan %q", slug))
		return doc, p, a, false
	}
	if err == nil {
		p, err = c.origin(r.Context(), doc.Plan.Slug)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return doc, p, a, false
	}
	i := slices.IndexFunc(doc.Artifacts, func(a plan.Artifact) bool { return a.Slug == label })
	if i < 0 {
		writeError(w, http.StatusNotFound, fmt.Sprintf("plan %s has no artifact %q", slug, label))
		return doc, p, a, false
	}
	return doc, p, doc.Artifacts[i], true
}

func (c Config) getArtifact(w http.ResponseWriter, r *http.Request) {
	doc, p, a, ok := c.find(w, r)
	if !ok {
		return
	}
	out := artifactPage{
		PlanSlug: doc.Plan.Slug, PlanStatus: string(doc.Plan.Status), Label: a.Label(), Title: a.Title,
		TitleHTML: mdplan.TitleHTML(a.Title), Path: c.Files.path(a), Tasks: []string{},
	}
	for _, t := range doc.Tasks {
		if slices.Contains(a.TaskIDs, t.ID) {
			out.Tasks = append(out.Tasks, t.Slug)
		}
	}
	if p.Branch != nil {
		out.Branch = *p.Branch
	}
	if p.Worktree != nil {
		out.Worktree = *p.Worktree
	}
	if plan.IsURL(a.Target) {
		out.Path, out.View = a.Target, "url"
	} else {
		c.view(r.Context(), &out, p, a)
	}
	var body bytes.Buffer
	if err := json.NewEncoder(&body).Encode(out); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, &body)
}

// view fills in how a file is shown, and its contents when they go in the page itself.
func (c Config) view(ctx context.Context, out *artifactPage, p plan.StoredPlan, a plan.Artifact) {
	src, err := c.fileText(ctx, p, a)
	switch ext := strings.ToLower(path.Ext(a.Target)); {
	case errors.Is(err, os.ErrNotExist):
		out.View = "missing"
	case err != nil:
		out.View, out.Why = "none", err.Error()
	case ext == ".html" || ext == ".htm":
		out.View, out.Version = "page", plan.FileVersion(src)
	case imageTypes[ext] != "":
		out.View, out.Version = "image", plan.FileVersion(src)
	case !utf8.Valid(src) || bytes.IndexByte(src, 0) >= 0:
		out.View, out.Why = "none", "it isn't text, HTML or an image"
	case ext == ".md" || ext == ".markdown":
		if out.HTML, err = mdplan.FileHTML(src); err != nil {
			out.View, out.Why = "none", err.Error()
			return
		}
		out.View = "markdown"
	default:
		out.View, out.Text = "text", string(src)
	}
}

var imageTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".svg": "image/svg+xml",
}

// rawPolicy keeps a file that's a web page of its own away from gad. Its own scripts
// run, since mocks often draw themselves, but it counts as another site even when it's opened by
// itself, so they can't read gad's pages or API, and it loads nothing from anywhere. Never add
// allow-same-origin: that would undo it. Only gad's page can put it in a frame: from this port, or from its own
// (Config.PageOrigins).
const rawPolicy = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; font-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

// rawPolicyFor is rawPolicy, with the page's addresses added to who may frame the file: frame-ancestors ends it.
func rawPolicyFor(page []string) string {
	return strings.Join(append([]string{rawPolicy}, page...), " ")
}

// rawArtifact is GET /api/plans/{slug}/artifacts/{artifact}/raw: an HTML file or an image as it is, for
// a frame or an <img>. Anything else is sent as text.
func (c Config) rawArtifact(w http.ResponseWriter, r *http.Request) {
	_, p, a, ok := c.find(w, r)
	if !ok {
		return
	}
	src, err := c.fileText(r.Context(), p, a)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, os.ErrNotExist) {
			msg = a.Label() + " isn't a file in this checkout"
		}
		writeError(w, http.StatusNotFound, msg)
		return
	}
	typ := "text/plain; charset=utf-8"
	switch ext := strings.ToLower(path.Ext(a.Target)); {
	case ext == ".html" || ext == ".htm":
		typ = "text/html; charset=utf-8"
	case imageTypes[ext] != "":
		typ = imageTypes[ext]
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", rawPolicyFor(c.PageOrigins))
	_, _ = w.Write(src) //nolint:gosec // the policy above keeps the file's own scripts away from gad
}

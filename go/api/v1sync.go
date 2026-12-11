package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"

	"gad/internal/cache"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// gad sync push and pull through a server. The plan files stay the
// client's: it reads each file and its base copy and sends their bytes, and writes back what the server saved. The
// paths it sends are only names, for the messages; the server reads no paths.

// PushFile is one plan file a push sends.
type PushFile struct {
	Path     string          `json:"path"` // as the client names it
	Slug     string          `json:"slug"` // the file's name without .md
	BasePath string          `json:"base_path"`
	Markdown string          `json:"markdown"`
	Base     json.RawMessage `json:"base"` // the base copy's file; null when there's none
}

// PushRequest is the body of POST /api/v1/sync/push.
type PushRequest struct {
	Files   []PushFile `json:"files"`
	Resolve string     `json:"resolve,omitempty"`
	All     bool       `json:"all,omitempty"`
	Dir     string     `json:"dir"`
	Origin  ops.Origin `json:"origin"`
	// Targets asks for the targets of the stored plans' artifacts in Repos (store.InRepo; every repo's when empty), to
	// look for files no plan links.
	Targets bool     `json:"targets,omitempty"`
	Repos   []string `json:"repos,omitempty"`
}

// PushedPlan is what a push saved of one file, in the order sent.
type PushedPlan struct {
	Document json.RawMessage `json:"document"` // the plan as saved
	Version  string          `json:"version"`
	Stderr   []string        `json:"stderr"` // what the push says of it, whole lines
	Created  int             `json:"created"`
	Updated  int             `json:"updated"`
	Deleted  int             `json:"deleted"`
}

// PushAnswer answers POST /api/v1/sync/push.
type PushAnswer struct {
	Plans   []PushedPlan        `json:"plans"`
	Targets map[string][]string `json:"targets,omitempty"`
	// TargetsError is why Targets couldn't be read: the client warns, and doesn't take that for no targets.
	TargetsError string `json:"targets_error,omitempty"`
}

// PulledPlan is a plan to write to its files.
type PulledPlan struct {
	Document json.RawMessage `json:"document"`
	Version  string          `json:"version"`
}

// PullAnswer answers GET /api/v1/sync/pull.
type PullAnswer struct {
	Plans  []PulledPlan `json:"plans"`
	Closed int          `json:"closed"` // with all=1, the paused, completed or archived plans left out
}

// encodedPlan is a plan document as gad writes it.
func encodedPlan(doc plan.Document) (json.RawMessage, error) {
	var b bytes.Buffer
	err := plan.Encode(&b, doc)
	return bytes.TrimSpace(b.Bytes()), err
}

// v1SyncRoutes adds the sync endpoints to mux.
func (c Config) v1SyncRoutes(mux *http.ServeMux) {
	// POST /api/v1/sync/push: gad sync push, of one file or with all, every file of a directory.
	mux.HandleFunc("POST /api/v1/sync/push", func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, _ *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			var req PushRequest
			if err := json.Unmarshal(body, &req); err != nil {
				return nil, ops.Usage(fmt.Sprintf("the push: %v", err))
			}
			in := ops.PushInput{
				Resolve: cache.Resolve(req.Resolve), All: req.All, Dir: req.Dir, Origin: req.Origin, NewID: plan.NewID,
				Discard: func(id string) string {
					cmd := "gad sync pull " + id
					if path.Clean(req.Dir) != "plans" {
						cmd += " --dir " + ops.ShellArg(req.Dir)
					}
					return cmd + " --discard"
				},
			}
			for _, f := range req.Files {
				var base []byte
				if len(f.Base) > 0 && string(f.Base) != "null" {
					base = f.Base
				}
				p, err := ops.NewPush(f.Path, f.Slug, f.BasePath, []byte(f.Markdown), base, plan.NewID)
				if err != nil {
					return nil, err
				}
				in.Files = append(in.Files, p)
			}
			if err := ops.PushFiles(ctx, tx, c.deps(), in); err != nil {
				return nil, err
			}
			var a PushAnswer
			for _, p := range in.Files {
				doc, err := encodedPlan(p.Saved)
				if err != nil {
					return nil, err
				}
				created, updated, deleted := ops.CountChanges(p.Before, p.Saved)
				a.Plans = append(a.Plans, PushedPlan{
					Document: doc, Version: p.Version, Stderr: p.Report(in.Resolve), Created: created, Updated: updated, Deleted: deleted,
				})
			}
			if req.Targets {
				// Only for a warning about unlinked files: the plans are saved whatever becomes of it, as locally.
				var err error
				if a.Targets, err = tx.ArtifactTargets(ctx, req.Repos); err != nil {
					a.Targets, a.TargetsError = nil, err.Error()
				}
			}
			return nil, encodeJSON(out, a)
		})
	})

	// GET /api/v1/sync/pull?plan=<ref>, or ?all=1&repo=…: the plans gad sync pull writes.
	mux.HandleFunc("GET /api/v1/sync/pull", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (in ops.PullInput, err error) {
			if err := r.ParseForm(); err != nil {
				return in, ops.Usage(err.Error())
			}
			in.All, in.Repos = r.Form.Get("all") == "1", r.Form["repo"]
			if !in.All {
				in.ID, err = lk.Ref("plan", r.Form.Get("plan"))
			}
			return in, err
		}, ops.PullPlans, func(w io.Writer, out ops.PullOut) error {
			a := PullAnswer{Plans: []PulledPlan{}, Closed: out.Closed}
			for _, p := range out.Plans {
				doc, err := encodedPlan(p.Doc)
				if err != nil {
					return err
				}
				a.Plans = append(a.Plans, PulledPlan{Document: doc, Version: p.Version})
			}
			return encodeJSON(w, a)
		})
	})
}

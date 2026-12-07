package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// A request's artifacts (migration 00014) are what its agent wrote or linked to:
// a note, with its text in gad, or a link to a web page. They're numbered within the request (Note 1, Link 1), and tied
// to no task. The plans it read or made are in its plans, not here.

// RequestArtifactKinds are the kinds a request's artifact can be.
var RequestArtifactKinds = []plan.ArtifactKind{plan.ArtifactNote, plan.ArtifactLink}

// RequestArtifact is a note or a link of a request.
type RequestArtifact struct {
	ID        string            `json:"id"`
	RequestID string            `json:"request_id"`
	Slug      string            `json:"slug"`  // note-1
	Label     string            `json:"label"` // Note 1
	Title     string            `json:"title"`
	Kind      plan.ArtifactKind `json:"kind"`
	Target    string            `json:"target"`   // a note's name ("note-1.md"), or a link's URL
	HasText   bool              `json:"has_text"` // a note whose text is in gad
	CreatedAt string            `json:"created_at"`
	UpdatedAt string            `json:"updated_at"`
}

// NewRequestArtifact is what AddRequestArtifact is asked for.
type NewRequestArtifact struct {
	Kind   plan.ArtifactKind
	Title  string
	Target string  // a link's URL; a note's is made from its label
	Text   *string // a note's text, as markdown
}

func requestArtifact(a db.Artifact) RequestArtifact {
	return RequestArtifact{
		ID: a.ID, RequestID: a.RequestID.String, Slug: a.Slug, Label: plan.Artifact{Slug: a.Slug}.Label(), Title: a.Title,
		Kind: plan.ArtifactKind(a.Kind), Target: a.Target, HasText: a.Text.Valid, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

// RequestArtifacts returns a request's artifacts, oldest first.
func (t *Tx) RequestArtifacts(ctx context.Context, requestID string) ([]RequestArtifact, error) {
	rows, err := t.q.ListArtifactsByRequest(ctx, nullID(requestID))
	if err != nil {
		return nil, err
	}
	out := make([]RequestArtifact, len(rows))
	for i, r := range rows {
		out[i] = requestArtifact(r)
	}
	return out, nil
}

// RequestArtifact returns one artifact of a request, by its ID, its slug (note-1) or its label (Note 1).
func (t *Tx) RequestArtifact(ctx context.Context, ref, artifact string) (RequestArtifact, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return RequestArtifact{}, err
	}
	if slug, _, ok := plan.ArtifactSlug(artifact); ok {
		artifact = slug
	}
	i := slices.IndexFunc(r.Artifacts, func(a RequestArtifact) bool { return a.ID == artifact || a.Slug == artifact })
	if i < 0 {
		return RequestArtifact{}, fmt.Errorf("request %s has no artifact %s: %w", r.Slug, artifact, ErrNotFound)
	}
	return r.Artifacts[i], nil
}

// AddRequestArtifact adds a note or a link to a request, with its kind's next number.
func (t *Tx) AddRequestArtifact(ctx context.Context, ref string, in NewRequestArtifact) (RequestArtifact, error) {
	r, err := t.Request(ctx, ref)
	if err != nil {
		return RequestArtifact{}, err
	}
	if !slices.Contains(RequestArtifactKinds, in.Kind) {
		return RequestArtifact{}, fmt.Errorf("a request's artifact is a %s or a %s, not %q", plan.ArtifactNote, plan.ArtifactLink, in.Kind)
	}
	if in.Title = strings.TrimSpace(in.Title); in.Title == "" {
		return RequestArtifact{}, errors.New("title is required")
	}
	n := 0
	for _, a := range r.Artifacts {
		if k, ok := plan.ArtifactNumber(a.Slug, in.Kind); ok {
			n = max(n, k)
		}
	}
	slug := fmt.Sprintf("%s-%d", in.Kind, n+1)
	text := sql.NullString{}
	switch in.Kind {
	case plan.ArtifactNote:
		if in.Target != "" {
			return RequestArtifact{}, errors.New("a note has its text, not a target")
		}
		if in.Text == nil {
			return RequestArtifact{}, errors.New("a note needs its text")
		}
		if len(*in.Text) > MaxArtifactText {
			return RequestArtifact{}, fmt.Errorf("the text is %d KB, over the limit of %d KB", len(*in.Text)>>10, MaxArtifactText>>10)
		}
		in.Target, text = slug+".md", sql.NullString{String: *in.Text, Valid: true}
	case plan.ArtifactLink:
		if !strings.HasPrefix(in.Target, "https://") && !strings.HasPrefix(in.Target, "http://") {
			return RequestArtifact{}, fmt.Errorf("a link's target is an http(s) URL, not %q", in.Target)
		}
		if in.Text != nil {
			return RequestArtifact{}, errors.New("a link has no text")
		}
	}
	id := t.newID()
	err = t.q.InsertRequestArtifact(ctx, db.InsertRequestArtifactParams{
		ID: id, RequestID: nullID(r.ID), Slug: slug, Title: in.Title, Kind: string(in.Kind), Target: in.Target, Text: text,
		CreatedAt: t.now, UpdatedAt: t.now,
	})
	if err != nil {
		return RequestArtifact{}, err
	}
	// No change records a request's artifact: the request's updated_at is what tells an open page to load it again.
	if err := t.q.TouchRequest(ctx, db.TouchRequestParams{UpdatedAt: t.now, ID: r.ID}); err != nil {
		return RequestArtifact{}, err
	}
	return t.RequestArtifact(ctx, r.ID, id)
}

// saveCheckArtifacts adds the notes and links a check wrote to its request. A note with the title of one the request has
// gets the new text, so a second check updates "What changes, plan by plan" rather than add another; a link to a page
// the request links to already is left out.
func (t *Tx) saveCheckArtifacts(ctx context.Context, r Request, in []NewRequestArtifact) error {
	for _, a := range in {
		i := slices.IndexFunc(r.Artifacts, func(x RequestArtifact) bool {
			return x.Kind == a.Kind && (a.Kind == plan.ArtifactNote && x.Title == strings.TrimSpace(a.Title) || a.Kind == plan.ArtifactLink && x.Target == a.Target)
		})
		switch {
		case i >= 0 && a.Kind == plan.ArtifactNote && a.Text != nil:
			if err := t.SetArtifactText(ctx, r.Artifacts[i].ID, *a.Text); err != nil {
				return fmt.Errorf("%s: %w", r.Artifacts[i].Label, err)
			}
		case i >= 0:
		default:
			made, err := t.AddRequestArtifact(ctx, r.ID, a)
			if err != nil {
				return fmt.Errorf("the check's %s %q: %w", a.Kind, a.Title, err)
			}
			r.Artifacts = append(r.Artifacts, made)
		}
	}
	return nil
}

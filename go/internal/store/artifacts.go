package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Artifacts: a plan's files and web pages, and the tasks each one
// matters to. They save like the plan's other rows, matched by ID and then (unless byID) by slug,
// with two differences. A new artifact with no slug gets its kind's next number, and a stored one's
// kind never changes, since its label, which is how people refer to it, says the kind. The commands
// don't change its number either; a push may, when two branches each gave it out.

// artifactRows are the stored artifacts of the plan being saved, and how the document's match them.
type artifactRows struct {
	byID  map[string]db.Artifact
	match matching
}

func (sv *saver) matchArtifacts(ctx context.Context, planID string, artifacts []plan.Artifact) (artifactRows, error) {
	q := sv.q
	r := artifactRows{byID: map[string]db.Artifact{}}
	rows, err := q.ListArtifactsByPlan(ctx, planID)
	if err != nil {
		return r, err
	}
	for _, a := range rows {
		r.byID[a.ID] = a
	}
	r.match, err = match(ctx, artifacts, r.byID,
		func(a plan.Artifact) (string, string) { return a.ID, a.Slug },
		func(a db.Artifact) string { return a.Slug },
		func(id string) (string, error) { x, err := q.GetArtifactByID(ctx, id); return x.PlanID.String, err },
		"artifact", sv.byID)
	sv.kept += r.match.kept
	return r, err
}

// deleteDroppedArtifacts deletes the stored artifacts the document no longer has, and their ties.
func (sv *saver) deleteDroppedArtifacts(ctx context.Context, r artifactRows) error {
	for id := range r.byID {
		if !r.match.claimed[id] {
			if err := sv.q.DeleteArtifact(ctx, id); err != nil {
				return err
			}
			sv.changed = true
		}
	}
	return nil
}

// saveArtifacts inserts and updates the document's artifacts, after its tasks are saved. taskID maps
// incoming task IDs to stored ones.
func (sv *saver) saveArtifacts(ctx context.Context, planID string, artifacts []plan.Artifact, r artifactRows, taskID map[string]string) error {
	// Move changing targets and slugs out of the way, so two artifacts can trade them without tripping UNIQUE.
	for _, a := range artifacts {
		if st, ok := r.byID[r.match.storedID(a.ID)]; ok && (st.Target != a.Target || a.Slug != "" && st.Slug != a.Slug) {
			if err := sv.q.UpdateArtifact(ctx, db.UpdateArtifactParams{Slug: tempSlug(st.ID), Title: st.Title, Target: tempSlug(st.ID), UpdatedAt: sv.now, ID: st.ID}); err != nil {
				return err
			}
		}
	}
	rows, err := sv.q.ListArtifactTasksByPlan(ctx, planID)
	if err != nil {
		return err
	}
	ties := map[string][]db.ArtifactTask{} // by artifact
	for _, t := range rows {
		ties[t.ArtifactID] = append(ties[t.ArtifactID], t)
	}
	next, err := sv.artifactNumbers(ctx, planID, artifacts)
	if err != nil {
		return err
	}
	for _, a := range artifacts {
		id := r.match.storedID(a.ID)
		st, ok := r.byID[id]
		slug := a.Slug
		if ok {
			if string(a.Kind) != st.Kind {
				return fmt.Errorf("artifact %s: its kind can't change (got %s); delete it and add it again", st.Slug, a.Kind)
			}
			if slug == "" {
				slug = st.Slug
			}
		} else {
			if slug == "" {
				slug = next(a.Kind)
			}
			if err := sv.q.InsertArtifact(ctx, db.InsertArtifactParams{
				ID: id, PlanID: nullID(planID), Slug: slug, Title: a.Title, Kind: string(a.Kind), Target: a.Target,
				CreatedAt: sv.now, UpdatedAt: sv.now,
			}); err != nil {
				return fmt.Errorf("artifact %s: %w", slug, err)
			}
			sv.changed = true
		}
		tied, err := sv.saveArtifactTasks(ctx, planID, id, a.TaskIDs, ties[id], taskID)
		if err != nil {
			return fmt.Errorf("artifact %s: %w", slug, err)
		}
		if ok && (tied || st.Slug != slug || st.Title != a.Title || st.Target != a.Target) {
			if err := sv.q.UpdateArtifact(ctx, db.UpdateArtifactParams{Slug: slug, Title: a.Title, Target: a.Target, UpdatedAt: sv.now, ID: id}); err != nil {
				return fmt.Errorf("artifact %s: %w", st.Slug, err)
			}
			sv.changed = true
		}
	}
	return nil
}

// saveArtifactTasks makes an artifact's ties match the document's tasks, and reports whether any changed.
func (sv *saver) saveArtifactTasks(ctx context.Context, planID, artifactID string, tasks []string, stored []db.ArtifactTask, taskID map[string]string) (changed bool, err error) {
	want := make([]string, len(tasks))
	for i, t := range tasks {
		want[i] = taskID[t]
	}
	have := map[string]bool{}
	for _, t := range stored {
		have[t.TaskID] = true
		if !slices.Contains(want, t.TaskID) {
			if err := sv.q.DeleteArtifactTask(ctx, t.ID); err != nil {
				return false, err
			}
			changed = true
		}
	}
	for _, t := range want {
		if have[t] {
			continue
		}
		if err := sv.q.InsertArtifactTask(ctx, db.InsertArtifactTaskParams{
			ID: sv.newID(), PlanID: planID, ArtifactID: artifactID, TaskID: t, CreatedAt: sv.now, UpdatedAt: sv.now,
		}); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// artifactNumbers returns a function that gives out each kind's next slug in a plan: one more than
// the highest it has had, counting deleted artifacts (from the history) and the document's own. A
// database built from markdown has no history, so there a deleted file's number can come back if it
// was the highest.
func (sv *saver) artifactNumbers(ctx context.Context, planID string, artifacts []plan.Artifact) (func(plan.ArtifactKind) string, error) {
	slugs, err := sv.q.ListArtifactSlugsEver(ctx, planID)
	if err != nil {
		return nil, err
	}
	for _, a := range artifacts {
		slugs = append(slugs, a.Slug)
	}
	highest := map[plan.ArtifactKind]int{}
	return func(k plan.ArtifactKind) string {
		if _, ok := highest[k]; !ok {
			highest[k] = 0
			for _, s := range slugs {
				if n, ok := plan.ArtifactNumber(s, k); ok {
					highest[k] = max(highest[k], n)
				}
			}
		}
		highest[k]++
		return fmt.Sprintf("%s-%d", k, highest[k])
	}, nil
}

// buildArtifacts converts artifacts rows and their ties to the document's. Sort puts them in order.
func buildArtifacts(d *plan.Document, artifacts []db.Artifact, ties []db.ArtifactTask) {
	tasks := map[string][]string{}
	for _, t := range ties {
		tasks[t.ArtifactID] = append(tasks[t.ArtifactID], t.TaskID)
	}
	d.Artifacts = make([]plan.Artifact, 0, len(artifacts))
	for _, a := range artifacts {
		d.Artifacts = append(d.Artifacts, plan.Artifact{
			ID: a.ID, PlanID: a.PlanID.String, Slug: a.Slug, Title: a.Title, Kind: plan.ArtifactKind(a.Kind),
			Target: a.Target, TaskIDs: append([]string{}, tasks[a.ID]...),
		})
	}
}

// ArtifactStamps returns the timestamps of every artifact of a plan, by artifact ID.
func (t *Tx) ArtifactStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListArtifactsByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// ArtifactPlanID returns the ID of the plan the artifact with the given ID belongs to.
func (t *Tx) ArtifactPlanID(ctx context.Context, id string) (string, error) {
	a, err := t.q.GetArtifactByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !a.PlanID.Valid { // a request's
		return "", ErrNotFound
	}
	return a.PlanID.String, err
}

// ArtifactTargets returns the targets of every plan's artifacts, by plan slug, for the plans of repos, a
// repo's names (InRepo). Targets are paths relative to each plan's file, so another repo's say nothing
// about this one's files.
func (s *Store) ArtifactTargets(ctx context.Context, repos []string) (out map[string][]string, err error) {
	err = s.View(ctx, func(tx *Tx) error {
		out, err = tx.ArtifactTargets(ctx, repos)
		return err
	})
	return out, err
}

// ArtifactTargets is Store.ArtifactTargets in t.
func (t *Tx) ArtifactTargets(ctx context.Context, repos []string) (map[string][]string, error) {
	out := map[string][]string{}
	rows, err := t.q.ListArtifactTargets(ctx)
	for _, r := range rows {
		if InRepo(strPtr(r.Repo), repos) {
			out[r.Slug] = append(out[r.Slug], r.Target)
		}
	}
	return out, err
}

// MaxArtifactText is the largest text a plan's file may have in the database. Each edit copies the whole text into
// history, so a pasted log mustn't make every change that big.
const MaxArtifactText = 1 << 20

// ArtifactText is the text of an artifact's file, nil when gad has none (a web page, or a file it was never given).
func (t *Tx) ArtifactText(ctx context.Context, id string) (*string, error) {
	a, err := t.q.GetArtifactByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil || !a.Text.Valid {
		return nil, err
	}
	return &a.Text.String, nil
}

// SetArtifactText gives an artifact's file its text. A text over MaxArtifactText is refused.
func (t *Tx) SetArtifactText(ctx context.Context, id string, text string) error {
	if len(text) > MaxArtifactText {
		return fmt.Errorf("the text is %d KB, over the limit of %d KB", len(text)>>10, MaxArtifactText>>10)
	}
	if err := t.q.SetArtifactText(ctx, db.SetArtifactTextParams{Text: sql.NullString{String: text, Valid: true}, UpdatedAt: t.now, ID: id}); err != nil {
		return err
	}
	// A request's note moves its request, so an open page loads the new text.
	return t.q.TouchRequestOfArtifact(ctx, db.TouchRequestOfArtifactParams{UpdatedAt: t.now, ArtifactID: id})
}

// ArtifactsWithText are the IDs of a plan's artifacts whose files have text in the database.
func (t *Tx) ArtifactsWithText(ctx context.Context, planID string) (map[string]bool, error) {
	ids, err := t.q.ListArtifactIDsWithText(ctx, planID)
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}

// CopyArtifactTexts gives a plan's copy the texts of the original's files, by label.
func (t *Tx) CopyArtifactTexts(ctx context.Context, fromPlanID, toPlanID string) error {
	return t.q.CopyArtifactTexts(ctx, db.CopyArtifactTextsParams{FromPlanID: fromPlanID, ToPlanID: toPlanID})
}

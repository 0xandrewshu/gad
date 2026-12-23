package store

import (
	"context"
	"fmt"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// tempSlug is the slug a row holds while its final one is set: new notes, blockers and links are
// inserted with it, and renamed rows pass through it, so UNIQUE (plan_id, slug) never sees two
// rows trade slugs.
func tempSlug(id string) string { return "\x00" + id }

// setSlugs is a save's last row write before the plan's own: it derives the slug of each of the
// plan's notes, blockers and links (plan.Document.DeriveSlugs) from the plan as now stored, and
// renames the rows whose slug changed, in two passes. planSlug is the plan's slug as saved (its
// row is updated after this).
func (sv *saver) setSlugs(ctx context.Context, planID, planSlug string) error {
	q := sv.q
	p, err := q.GetPlanByID(ctx, planID)
	d, err := loadRow(ctx, q, p, err)
	if err != nil {
		return err
	}
	d.Plan.Slug = planSlug
	stored := map[string]string{} // id -> slug, before
	for _, n := range d.Notes {
		stored[n.ID] = n.Slug
	}
	for _, b := range d.Blockers {
		stored[b.ID] = b.Slug
	}
	for _, l := range d.Links {
		stored[l.ID] = l.Slug
	}
	d.DeriveSlugs()

	type rename struct{ id, slug string }
	var notes, blockers, links []rename
	for _, n := range d.Notes {
		if n.Kind == plan.NoteLog && n.Slug != stored[n.ID] { // the sections' notes have no row of their own
			notes = append(notes, rename{n.ID, n.Slug})
		}
	}
	own := map[string]string{}
	for _, t := range d.Tasks {
		own[t.ID] = t.Slug
	}
	for _, b := range d.Blockers {
		if b.Kind.OnUser() && b.Slug != stored[b.ID] { // the others are waits, which have no slug
			blockers = append(blockers, rename{b.ID, b.Slug})
		}
	}
	for _, l := range d.Links {
		if l.Slug != stored[l.ID] {
			links = append(links, rename{l.ID, l.Slug})
		}
	}
	tables := []struct {
		rows []rename
		set  func(id, slug string) error
	}{
		{notes, func(id, slug string) error { return q.SetWorkLogSlug(ctx, db.SetWorkLogSlugParams{Slug: slug, ID: id}) }},
		{blockers, func(id, slug string) error { return q.SetBlockerSlug(ctx, db.SetBlockerSlugParams{Slug: slug, ID: id}) }},
		{links, func(id, slug string) error { return q.SetLinkSlug(ctx, db.SetLinkSlugParams{Slug: slug, ID: id}) }},
	}
	for _, t := range tables {
		for _, r := range t.rows {
			if err := t.set(r.id, tempSlug(r.id)); err != nil {
				return err
			}
		}
		for _, r := range t.rows {
			if err := t.set(r.id, r.slug); err != nil {
				return fmt.Errorf("slug %s: %w", r.slug, err)
			}
		}
		if len(t.rows) > 0 {
			sv.changed = true
		}
	}
	return sv.blockerSlugs(ctx, planID, own, d)
}

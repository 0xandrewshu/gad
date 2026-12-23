package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"gad/internal/plan"
	"gad/internal/rank"
	"gad/internal/store/db"
)

// A plan keeps its Project Background and Agent Instructions as text, in plans.background and plans.instructions,
// and its Work Log as rows of work_log (mdplan.Keep). A document still has them as notes: each section loads as one
// note, whose ID is made from the plan's (plan.SectionNoteID), and each Work Log entry as a note with its row's ID.

// noteRow is a note as rows hold it: a Work Log entry, one of a plan's sections, or a notes row from history before
// the sections had columns (history.go).
type noteRow struct {
	ID, PlanID  string
	TaskID      sql.NullString
	Slug, Title string
	Kind, Body  string
	Rank        string
	CreatedAt   string
	UpdatedAt   string
}

// planNoteRows are the notes of a plan as stored: its sections, then its Work Log.
func planNoteRows(p db.Plan, log []db.WorkLog) []noteRow {
	var out []noteRow
	out = append(out, sectionRows(p.ID, p.Background, p.Instructions)...)
	for _, l := range log {
		out = append(out, logRow(l))
	}
	return out
}

// sectionRows are a plan's sections as notes.
func sectionRows(planID string, background, instructions sql.NullString) []noteRow {
	var out []noteRow
	for _, s := range []struct {
		kind plan.NoteKind
		text sql.NullString
	}{{plan.NoteInstructions, instructions}, {plan.NoteBackground, background}} {
		if s.text.Valid {
			out = append(out, noteRow{ID: plan.SectionNoteID(planID, s.kind), PlanID: planID, Kind: string(s.kind), Body: s.text.String})
		}
	}
	return out
}

func logRow(l db.WorkLog) noteRow {
	return noteRow{
		ID: l.ID, PlanID: l.PlanID, TaskID: l.TaskID, Slug: l.Slug, Title: l.Title, Kind: string(plan.NoteLog),
		Body: l.Body, Rank: l.Rank, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}

// matchLog pairs incoming Work Log entries with stored ones of the same plan: by id first, then (unless idOnly) by
// content among the stored entries no id claimed: same title and body, in rank order. Entries have no human key, so
// content is what a re-import of the same markdown keeps stable. An incoming id that belongs to another plan's entry is
// an error.
func matchLog(ctx context.Context, q *db.Queries, incoming []plan.Note, stored []db.WorkLog, byID map[string]db.WorkLog, idOnly bool) (matching, error) {
	m := matching{toStored: map[string]string{}, claimed: map[string]bool{}}
	var rest []plan.Note
	for _, n := range incoming {
		if _, ok := byID[n.ID]; ok {
			m.claimed[n.ID] = true
			continue
		}
		r, err := q.GetWorkLogByID(ctx, n.ID)
		switch {
		case err == nil:
			return m, fmt.Errorf("the Work Log entry %s: id %s belongs to another plan (%s)", n.Slug, n.ID, r.PlanID)
		case !errors.Is(err, sql.ErrNoRows):
			return m, err
		}
		rest = append(rest, n)
	}
	if idOnly {
		return m, nil
	}
	byContent := map[string][]string{}
	for _, st := range stored { // in rank order
		if !m.claimed[st.ID] {
			k := st.Title + "\x00" + st.Body
			byContent[k] = append(byContent[k], st.ID)
		}
	}
	for _, n := range rest {
		k := n.Title + "\x00" + n.Body
		if ids := byContent[k]; len(ids) > 0 {
			m.toStored[n.ID] = ids[0]
			m.claimed[ids[0]] = true
			byContent[k] = ids[1:]
			m.kept++
		}
	}
	return m, nil
}

// saveSections writes the plan's Project Background and Agent Instructions when they changed.
func (sv *saver) saveSections(ctx context.Context, planID string, stored db.Plan, found bool, background, instructions *string) error {
	bg, in := nullStr(background), nullStr(instructions)
	if found && stored.Background == bg && stored.Instructions == in {
		return nil
	}
	if !found && !bg.Valid && !in.Valid {
		return nil
	}
	if err := sv.q.SetPlanSections(ctx, db.SetPlanSectionsParams{Background: bg, Instructions: in, ID: planID}); err != nil {
		return err
	}
	sv.changed = true
	return nil
}

// saveLog inserts and updates the plan's Work Log entries (deletes ran first, in save). The document's slugs are
// ignored: a new entry is inserted with a temporary slug, and setSlugs gives every entry its slug at the end of the
// save. Ranks come from document order.
func (sv *saver) saveLog(ctx context.Context, planID string, log []plan.Note, byID map[string]db.WorkLog, m matching, taskID map[string]string) error {
	q := sv.q
	ids := make([]string, len(log))
	old := make([]string, len(log))
	for i, n := range log {
		ids[i] = m.storedID(n.ID)
		old[i] = byID[ids[i]].Rank
	}
	ranks := map[string]string{}
	for i, r := range rank.Assign(old) {
		ranks[ids[i]] = r
	}
	for _, n := range log {
		id := m.storedID(n.ID)
		var tid sql.NullString
		if n.TaskID != "" {
			tid = sql.NullString{String: taskID[string(n.TaskID)], Valid: true}
		}
		st, ok := byID[id]
		var err error
		switch {
		case !ok:
			err = q.InsertWorkLog(ctx, db.InsertWorkLogParams{
				ID: id, PlanID: planID, TaskID: tid, Slug: tempSlug(id), Title: n.Title, Body: n.Body,
				Rank: ranks[id], CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case st.TaskID != tid || st.Title != n.Title || st.Body != n.Body:
			err = q.UpdateWorkLog(ctx, db.UpdateWorkLogParams{TaskID: tid, Title: n.Title, Body: n.Body, UpdatedAt: sv.now, ID: id})
			if err == nil && st.Rank != ranks[id] {
				err = q.SetWorkLogRank(ctx, db.SetWorkLogRankParams{Rank: ranks[id], ID: id})
			}
		case st.Rank != ranks[id]:
			err = q.SetWorkLogRank(ctx, db.SetWorkLogRankParams{Rank: ranks[id], ID: id})
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("the Work Log entry %s: %w", n.Slug, err)
		}
		sv.changed = true
	}
	return nil
}

// sectionsStamps are the times of a plan's section notes: the plan's own, since the plan's row holds them.
func sectionStamps(p db.Plan, m map[string]Stamps) {
	created := p.UpdatedAt
	if p.InsertedAt.Valid {
		created = p.InsertedAt.String
	}
	for _, k := range []plan.NoteKind{plan.NoteBackground, plan.NoteInstructions} {
		m[plan.SectionNoteID(p.ID, k)] = Stamps{CreatedAt: created, UpdatedAt: p.UpdatedAt}
	}
}

// planOfSectionNote finds the plan whose section note has the given ID, while that section has text: the ID starts
// with the plan's time.
func planOfSectionNote(ctx context.Context, q *db.Queries, id string) (string, bool, error) {
	if len(id) < 13 {
		return "", false, nil
	}
	plans, err := q.ListPlans(ctx)
	if err != nil {
		return "", false, err
	}
	for _, p := range plans {
		if strings.HasPrefix(p.ID, id[:13]) {
			if k, ok := plan.IsSectionNoteID(p.ID, id); ok && (k == plan.NoteBackground && p.Background.Valid || k == plan.NoteInstructions && p.Instructions.Valid) {
				return p.ID, true, nil
			}
		}
	}
	return "", false, nil
}

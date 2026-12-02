package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/rank"
	"gad/internal/store/db"
)

// matchNotes pairs incoming notes with stored notes of the same plan: by id first, then (unless
// byID) by content among the stored notes no id claimed: same kind, title and body, in rank
// order. Notes have no human key, so content is what a re-import of the same markdown keeps
// stable. An incoming id that belongs to another plan's note is an error.
func matchNotes(ctx context.Context, q *db.Queries, incoming []plan.Note, stored []db.Note, byID map[string]db.Note, idOnly bool) (matching, error) {
	m := matching{toStored: map[string]string{}, claimed: map[string]bool{}}
	var rest []plan.Note
	for _, n := range incoming {
		if _, ok := byID[n.ID]; ok {
			m.claimed[n.ID] = true
			continue
		}
		r, err := q.GetNoteByID(ctx, n.ID)
		switch {
		case err == nil:
			return m, fmt.Errorf("note %s: id %s belongs to another plan (%s)", n.Slug, n.ID, r.PlanID)
		case !errors.Is(err, sql.ErrNoRows):
			return m, err
		}
		rest = append(rest, n)
	}
	if idOnly {
		return m, nil
	}
	slices.SortFunc(stored, func(a, b db.Note) int { return strings.Compare(a.Rank, b.Rank) })
	byContent := map[string][]string{}
	for _, st := range stored {
		if !m.claimed[st.ID] {
			k := noteKey(st.Kind, st.Title, st.Body)
			byContent[k] = append(byContent[k], st.ID)
		}
	}
	for _, n := range rest {
		k := noteKey(string(n.Kind), n.Title, n.Body)
		if ids := byContent[k]; len(ids) > 0 {
			m.toStored[n.ID] = ids[0]
			m.claimed[ids[0]] = true
			byContent[k] = ids[1:]
			m.kept++
		}
	}
	return m, nil
}

func noteKey(kind, title, body string) string { return kind + "\x00" + title + "\x00" + body }

// saveNotes inserts and updates the document's notes (deletes ran first, in save). The document's
// slugs are ignored: a new note is inserted with a temporary slug, and setSlugs gives every note
// its slug at the end of the save. Ranks come from document order within each kind.
func (sv *saver) saveNotes(ctx context.Context, planID string, notes []plan.Note, byID map[string]db.Note, m matching, taskID map[string]string) error {
	q := sv.q

	// Ranks, per kind, in document order.
	ranks := map[string]string{}
	byKind := map[plan.NoteKind][]string{}
	for _, n := range notes {
		byKind[n.Kind] = append(byKind[n.Kind], m.storedID(n.ID))
	}
	for _, ids := range byKind {
		old := make([]string, len(ids))
		for i, id := range ids {
			old[i] = byID[id].Rank
		}
		for i, r := range rank.Assign(old) {
			ranks[ids[i]] = r
		}
	}

	for _, n := range notes {
		id := m.storedID(n.ID)
		var tid sql.NullString
		if n.TaskID != "" {
			tid = sql.NullString{String: taskID[string(n.TaskID)], Valid: true}
		}
		st, ok := byID[id]
		var err error
		switch {
		case !ok:
			err = q.InsertNote(ctx, db.InsertNoteParams{
				ID: id, PlanID: planID, TaskID: tid, Slug: tempSlug(id), Title: n.Title, Kind: string(n.Kind),
				Body: n.Body, Rank: ranks[id], CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case st.TaskID != tid || st.Title != n.Title || st.Kind != string(n.Kind) || st.Body != n.Body:
			err = q.UpdateNote(ctx, db.UpdateNoteParams{
				TaskID: tid, Title: n.Title, Kind: string(n.Kind), Body: n.Body, UpdatedAt: sv.now, ID: id,
			})
			if err == nil && st.Rank != ranks[id] {
				err = q.SetNoteRank(ctx, db.SetNoteRankParams{Rank: ranks[id], ID: id})
			}
		case st.Rank != ranks[id]:
			err = q.SetNoteRank(ctx, db.SetNoteRankParams{Rank: ranks[id], ID: id})
		default:
			continue
		}
		if err != nil {
			return fmt.Errorf("note %s: %w", n.Slug, err)
		}
		sv.changed = true
	}
	return nil
}

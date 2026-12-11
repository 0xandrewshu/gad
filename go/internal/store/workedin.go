package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"gad/internal/store/db"
)

// Where a task was worked, recorded after the fact:
// for work gad didn't see, such as a plan's before it was imported, or a machine's that wasn't connected. Otherwise a
// task's worked_in comes from the history (workedIn).

// WorkedInRecord is where a task was worked, as gad tasks update's worked_in gives it.
type WorkedInRecord struct {
	Machine   string  // the machine's slug or ID; it must have a row
	Repo      string  // as plans.repo
	Directory string  // the checkout's root, home written as ~
	Branch    *string // nil for a detached HEAD
	At        string  // when, as a date (2006-01-02) or an RFC 3339 time; "" when not known
}

// ErrNoMachine is a WorkedInRecord's machine that has no row.
var ErrNoMachine = errors.New("no such machine")

// RecordWorkedIn stores where task id was worked, finding or adding its workspace, or clears it with a nil r.
func (t *Tx) RecordWorkedIn(ctx context.Context, planID, id string, r *WorkedInRecord) error {
	if err := t.recordWorkedIn(ctx, id, r); err != nil {
		return err
	}
	// The plan's updated_at covers its tasks, so a plan whose only change is this one isn't stale.
	return t.q.TouchPlan(ctx, db.TouchPlanParams{UpdatedAt: t.now, ID: planID})
}

func (t *Tx) recordWorkedIn(ctx context.Context, id string, r *WorkedInRecord) error {
	if r == nil {
		return t.q.SetTaskWorkedIn(ctx, db.SetTaskWorkedInParams{ID: id, UpdatedAt: t.now})
	}
	at, err := workedAt(r.At)
	if err != nil {
		return err
	}
	machines, err := t.Machines(ctx)
	if err != nil {
		return err
	}
	var m *MachineRow
	for i := range machines {
		if machines[i].Slug == r.Machine || machines[i].ID == r.Machine {
			m = &machines[i]
		}
	}
	if m == nil {
		return fmt.Errorf("%w %q (gad machines list)", ErrNoMachine, r.Machine)
	}
	branch := ""
	if r.Branch != nil {
		branch = *r.Branch
	}
	ws, err := t.placeWorkspace(ctx, Place{Host: m.Host, Repo: r.Repo, Directory: r.Directory, Branch: branch},
		machineRef{id: sql.NullString{String: m.ID, Valid: true}, slug: m.Slug}, t.newID)
	if err != nil {
		return err
	}
	return t.q.SetTaskWorkedIn(ctx, db.SetTaskWorkedInParams{WorkedInWorkspaceID: ws, WorkedInAt: at, UpdatedAt: t.now, ID: id})
}

// workedAt is a recorded time as stored: RFC 3339 in UTC, NULL for "".
func workedAt(s string) (sql.NullString, error) {
	if s == "" {
		return sql.NullString{}, nil
	}
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		if at, err = time.Parse(time.DateOnly, s); err != nil {
			return sql.NullString{}, fmt.Errorf("at %q: want a date (2006-01-02) or an RFC 3339 time", s)
		}
	}
	return sql.NullString{String: at.UTC().Format(timeFormat), Valid: true}, nil
}

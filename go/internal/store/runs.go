package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// The log of what agents start on. An agent
// says what it starts on before it works, and is stopped when another one has started on the same thing and hasn't
// finished. Rows are only added: what's finished follows from the task or question itself (the view unfinished_runs).

// What a run can be about: the table of the row.
const (
	RunTask     = "tasks"
	RunQuestion = "blockers"
)

// What a row of the log says.
const (
	runStarted  = "started"
	runEnded    = "ended"
	runReopened = "reopened" // the user reopened a request that had finished
	// gad serve's start took back a question that a stopped server's agent was on (api.RecoverRuns). It ends that run,
	// under its session, also when the server that stopped had logged its end already.
	runRecovered = "recovered"
)

// CommandRecover is the command of the change that gad serve's start makes when it takes back a question whose agent a
// stopped server was running (api.RecoverRuns).
const CommandRecover = "serve recover"

// RunRecent is how long after a start others are told to leave it. After that they have to ask the user, since the
// agent may have stopped, or may still be at work.
const RunRecent = 5 * time.Minute

// Unfinished is the last start on a task or question that isn't finished.
type Unfinished struct {
	ID, Entity, RowID string
	Session           string
	Agent             string // "" when not known
	Directory, Branch string // where it runs; "" when not known
	StartedAt         string
	LastWrite         string        // when its session last wrote to the plan; "" when it hasn't
	Machine           *plan.Machine // the machine it runs on; nil when not known
}

// Where says where it runs: " in ~/code/shop on feat/search". It's "" when that isn't known.
func (u Unfinished) Where() string {
	switch {
	case u.Directory == "":
		return ""
	case u.Branch == "":
		return " in " + u.Directory
	}
	return " in " + u.Directory + " on " + u.Branch
}

// TakenError is the refusal to start on what another session started on and hasn't finished.
type TakenError struct {
	Unfinished
	Plan   string // its slug
	now    string
	Recent bool // at most RunRecent ago
}

func (e *TakenError) Error() string {
	who := "another agent"
	if person(e.Session) {
		who = "the user"
	}
	s := fmt.Sprintf("%s started on this %s ago (session %s%s), and hasn't finished.", who, ago(e.StartedAt, e.now), e.Session, e.Where())
	if e.Recent {
		return s + " Leave it, and take something else: gad tasks next " + e.Plan
	}
	wrote := " It hasn't written to this plan."
	if e.LastWrite != "" {
		wrote = fmt.Sprintf(" It last wrote to this plan %s ago.", ago(e.LastWrite, e.now))
	}
	return s + wrote + " Work may still go on. Stop, and ask the user if you should take it over. Only if they say so, run this again with --take-over"
}

// ago is the time between two timestamps in words: "40 seconds", "3 hours".
func ago(from, to string) string {
	a, errA := time.Parse(time.RFC3339Nano, from)
	b, errB := time.Parse(time.RFC3339Nano, to)
	if errA != nil || errB != nil {
		return "some time"
	}
	d := max(b.Sub(a), 0)
	n, unit := int(d/time.Second), "second"
	switch {
	case d >= 48*time.Hour:
		n, unit = int(d/(24*time.Hour)), "day"
	case d >= 2*time.Hour:
		n, unit = int(d/time.Hour), "hour"
	case d >= 2*time.Minute:
		n, unit = int(d/time.Minute), "minute"
	}
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// UnfinishedRuns returns the last start on each task and question of a plan that isn't finished, by the row's ID.
func (t *Tx) UnfinishedRuns(ctx context.Context, planID string) (map[string]Unfinished, error) {
	rows, err := t.q.ListUnfinishedRuns(ctx, nullID(planID))
	if err != nil {
		return nil, err
	}
	out := map[string]Unfinished{}
	for _, r := range rows {
		out[r.RowID] = Unfinished{
			ID: r.ID, Entity: r.Entity, RowID: r.RowID, Session: r.Session, Agent: r.Agent.String,
			Directory: r.Directory, Branch: r.Branch, StartedAt: r.CreatedAt, LastWrite: r.LastWrite,
		}
		if r.MachineID != "" {
			u := out[r.RowID]
			u.Machine = &plan.Machine{ID: r.MachineID, Name: r.MachineTitle}
			out[r.RowID] = u
		}
	}
	return out, nil
}

// person reports whether a session is the user's own, who is never held up by the log.
func person(session string) bool { return session == "human" }

// OthersRun reports whether an unfinished start is one that this transaction's session has to leave alone.
func (t *Tx) OthersRun(u Unfinished) bool { return u.Session != t.by.Session && !person(t.by.Session) }

// StartRun logs that this transaction's session starts on a row of a plan: a task or a question. It's a *TakenError when
// another session has started on it and hasn't finished, unless takeOver is set or it's a person. The transaction has
// the write lock, so of two that start at once, one is refused. A task has to be put in progress in the same
// transaction, or it counts as finished at once.
func (t *Tx) StartRun(ctx context.Context, entity, rowID string, p plan.Plan, takeOver bool) error {
	if t.by.Session == "" {
		return nil // the store's own writes, and a dry run with no session
	}
	runs, err := t.UnfinishedRuns(ctx, p.ID)
	if err != nil {
		return err
	}
	if u, ok := runs[rowID]; ok {
		if u.Session == t.by.Session {
			return nil
		}
		if t.OthersRun(u) && !takeOver {
			started, err := time.Parse(time.RFC3339Nano, u.StartedAt)
			if err != nil {
				return err
			}
			now, err := time.Parse(time.RFC3339Nano, t.now)
			if err != nil {
				return err
			}
			return &TakenError{Unfinished: u, Plan: p.Slug, now: t.now, Recent: now.Sub(started) <= RunRecent}
		}
	}
	return t.logRun(ctx, runStarted, entity, rowID, p.ID)
}

// EndRun logs that this transaction's session stopped working on a row that it started on, for any reason. It's only for
// the agents that gad runs itself: for others it can't know. It does nothing when someone else has started on it since.
func (t *Tx) EndRun(ctx context.Context, entity, rowID, planID string) error {
	last, err := t.q.LastRun(ctx, db.LastRunParams{Entity: entity, RowID: rowID})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (last.Action != runStarted || last.Session != t.by.Session)) {
		return nil
	}
	if err != nil {
		return err
	}
	return t.logRun(ctx, runEnded, entity, rowID, planID)
}

// CutOffRun is the start of a gad serve's agent on a question that it didn't finish: the server stopped. Ended says
// whether that server logged the run's end. When it didn't, it crashed, or it's another server that's still running it.
type CutOffRun struct {
	ID, PlanID, RowID, Session string
	StartedAt                  time.Time
	Since                      time.Time // when the stage it was in began (RunStage); StartedAt for a run from before gad kept them
	Ended                      bool
}

// CutOffServeRuns are the questions that a gad serve's agent started on before a time, and that are still with the
// agents, unchanged and with no other run since: the server that ran it stopped, or still runs it.
func (t *Tx) CutOffServeRuns(ctx context.Context, before time.Time) ([]CutOffRun, error) {
	rows, err := t.q.ListCutOffServeRuns(ctx, before.UTC().Format(timeFormat))
	if err != nil {
		return nil, err
	}
	out := make([]CutOffRun, 0, len(rows))
	for _, r := range rows {
		at, err := time.Parse(time.RFC3339Nano, r.CreatedAt)
		if err != nil {
			return nil, fmt.Errorf("run %s: %w", r.ID, err)
		}
		since, err := time.Parse(time.RFC3339Nano, r.Since)
		if err != nil {
			return nil, fmt.Errorf("run %s: %w", r.ID, err)
		}
		out = append(out, CutOffRun{ID: r.ID, PlanID: r.PlanID, RowID: r.RowID, Session: r.Session, StartedAt: at, Since: since, Ended: r.Ended != 0})
	}
	return out, nil
}

// RecoverRun logs that gad serve's start took back a cut-off run, under that run's session, so the log says whose run it
// was. After it, the question isn't cut off anymore (ListCutOffServeRuns): of two servers that start at once, only one
// takes it back.
func (t *Tx) RecoverRun(ctx context.Context, r CutOffRun) error {
	by := t.by
	t.by.Session = r.Session
	defer func() { t.by = by }()
	return t.logRun(ctx, runRecovered, RunQuestion, r.RowID, r.PlanID)
}

func (t *Tx) logRun(ctx context.Context, action, entity, rowID, planID string) error {
	machine, err := t.machine(ctx, t.by.Machine)
	if err != nil {
		return err
	}
	workspace, err := t.workspaceID(ctx, t.place, t.by.Machine, plan.NewID)
	if err != nil {
		return err
	}
	return t.q.InsertRun(ctx, db.InsertRunParams{
		ID: plan.NewID(), PlanID: nullID(planID), WorkspaceID: workspace, MachineID: machine.id, Entity: entity, RowID: rowID,
		Action: action, Session: t.by.Session, Agent: nullStr(nonEmpty(t.by.Agent)), CreatedAt: t.now,
	})
}

// Run is a row of the log as printed by `gad runs list`.
type Run struct {
	ID          string  `json:"id"`
	PlanID      *string `json:"plan_id"`
	WorkspaceID *string `json:"workspace_id"`
	Entity      string  `json:"entity"`
	RowID       string  `json:"row_id"`
	Ref         *string `json:"ref"` // "<plan>:<number>", as it's called now; nil when it was deleted
	Action      string  `json:"action"`
	Session     string  `json:"session"`
	Agent       *string `json:"agent"`
	Workspace   *string `json:"workspace"` // its slug
	Unfinished  bool    `json:"unfinished"`
	CreatedAt   string  `json:"created_at"`

	Repo *string `json:"-"` // the plan's
}

// Runs returns the whole log, newest first.
func (t *Tx) Runs(ctx context.Context) ([]Run, error) {
	rows, err := t.q.ListRuns(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Run, 0, len(rows))
	for _, r := range rows {
		run := Run{
			ID: r.ID, PlanID: strPtr(r.PlanID), WorkspaceID: strPtr(r.WorkspaceID), Entity: r.Entity, RowID: r.RowID,
			Action: r.Action, Session: r.Session, Agent: strPtr(r.Agent), Workspace: nonEmpty(r.Workspace),
			Unfinished: r.Unfinished != 0, CreatedAt: r.CreatedAt, Repo: strPtr(r.PlanRepo),
		}
		if r.PlanSlug != "" && r.RowSlug != "" {
			run.Ref = nonEmpty(strings.Join([]string{r.PlanSlug, r.RowSlug}, ":"))
		}
		out = append(out, run)
	}
	return out, nil
}

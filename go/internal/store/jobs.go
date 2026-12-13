package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"gad/internal/store/db"
)

// Agent runs that gad serve sends to a client machine.

// DaemonSilence is how long after its last poll a machine's daemon still counts as up.
const DaemonSilence = time.Minute

// Job is one send of a blocker or request to an agent.
type Job struct {
	PlanID        string // "" for a request's
	Entity        string // blockers or requests
	RowID         string
	MachineID     string // "" when no machine could take it
	Kind          string // clarify, review, check or reply
	CommentID     string // the user's comment that the reply goes under; "" when there's none
	SentUpdatedAt string // the row's updated_at as sent
	TakeOver      bool
	Error         string // why no machine took it; a job with one is over at once
}

// SendJob records a send, in place of whatever was live for the same thing, and returns its ID.
func (t *Tx) SendJob(ctx context.Context, j Job) (string, error) {
	if err := t.EndJobs(ctx, j.Entity, j.RowID); err != nil {
		return "", err
	}
	var ended *string
	if j.Error != "" {
		ended = &t.now
	}
	takeOver := int64(0)
	if j.TakeOver {
		takeOver = 1
	}
	id := t.newID()
	return id, t.q.InsertJob(ctx, db.InsertJobParams{
		ID: id, PlanID: nullStr(nonEmpty(j.PlanID)), Entity: j.Entity, RowID: j.RowID,
		MachineID: nullStr(nonEmpty(j.MachineID)), Kind: j.Kind, CommentID: nullStr(nonEmpty(j.CommentID)),
		SentUpdatedAt: j.SentUpdatedAt, TakeOver: takeOver, EndedAt: nullStr(ended), Error: nullStr(nonEmpty(j.Error)),
		CreatedAt: t.now, UpdatedAt: t.now,
	})
}

// EndJobs ends what's live for one blocker or request, and the stages of its runs as stopped.
func (t *Tx) EndJobs(ctx context.Context, entity, rowID string) error {
	if err := t.endJobStages(ctx, entity, rowID, StageStopped, ""); err != nil {
		return err
	}
	return t.q.EndJobs(ctx, db.EndJobsParams{EndedAt: nullStr(&t.now), UpdatedAt: t.now, Entity: entity, RowID: rowID})
}

// AnyDaemon reports whether some machine has run a client daemon here, and isn't revoked.
func (t *Tx) AnyDaemon(ctx context.Context) (bool, error) {
	n, err := t.q.AnyDaemon(ctx)
	return n, err
}

// Pick is the machine a plan's agent run goes to.
type Pick struct {
	ID, Name string
}

// ofRepo reports whether a workspace is of a plan's repo, as gad serve finds a checkout: a plan stored before its repo
// had a remote is of the folder name.
func ofRepo(w Workspace, repo string) bool {
	return w.Repo == repo || !strings.Contains(repo, "/") && path.Base(w.Repo) == repo
}

func lastUsed(w Workspace) string {
	if w.LastUsedAt != nil {
		return *w.LastUsedAt
	}
	return w.CreatedAt
}

// Checkouts are the folders where a machine has used a repo, the latest first, with ~ for its home directory.
func (t *Tx) Checkouts(ctx context.Context, machineID, repo string) ([]string, error) {
	all, err := t.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(all, func(a, b Workspace) int { return cmp.Compare(lastUsed(b), lastUsed(a)) })
	dirs := []string{}
	for _, w := range all {
		if w.MachineID != nil && *w.MachineID == machineID && ofRepo(w, repo) && !slices.Contains(dirs, w.Directory) {
			dirs = append(dirs, w.Directory)
		}
	}
	return dirs, nil
}

// PickMachine chooses among the machines whose daemon is up at now and that have a checkout of repo: the one that last
// changed the plan, else the one that used the repo last, but not one of skip (those that already turned it down). ok is
// false when none can take it.
func (t *Tx) PickMachine(ctx context.Context, planID, repo string, now time.Time, skip ...string) (p Pick, ok bool, err error) {
	since := now.Add(-DaemonSilence).UTC().Format(timeFormat)
	up, err := t.q.PollingMachines(ctx, nullStr(&since))
	if err != nil || len(up) == 0 || repo == "" {
		return Pick{}, false, err
	}
	all, err := t.Workspaces(ctx)
	if err != nil {
		return Pick{}, false, err
	}
	used := map[string]string{} // machine ID -> when it last used the repo
	for _, w := range all {
		if w.MachineID == nil || !ofRepo(w, repo) {
			continue
		}
		used[*w.MachineID] = max(used[*w.MachineID], lastUsed(w))
	}
	var can []Pick
	for _, m := range up {
		if used[m.ID] != "" && !slices.Contains(skip, m.ID) {
			can = append(can, Pick{m.ID, m.Title})
		}
	}
	if len(can) == 0 {
		return Pick{}, false, nil
	}
	changed, err := t.q.PlanMachines(ctx, planID)
	if err != nil {
		return Pick{}, false, err
	}
	for _, id := range changed {
		if i := slices.IndexFunc(can, func(p Pick) bool { return id.Valid && p.ID == id.String }); i >= 0 {
			return can[i], true, nil
		}
	}
	return slices.MaxFunc(can, func(a, b Pick) int { return cmp.Compare(used[a.ID], used[b.ID]) }), true, nil
}

// SentJob is a job as stored.
type SentJob struct {
	ID string
	Job
	ClaimedAt, SeenAt string // "" until a daemon has it
	CreatedAt         string
	Live              bool
}

func sentJob(r db.AgentJob) SentJob {
	return SentJob{
		ID: r.ID, ClaimedAt: r.ClaimedAt.String, SeenAt: r.SeenAt.String, CreatedAt: r.CreatedAt, Live: !r.EndedAt.Valid,
		Job: Job{
			PlanID: r.PlanID.String, Entity: r.Entity, RowID: r.RowID, MachineID: r.MachineID.String, Kind: r.Kind,
			CommentID: r.CommentID.String, SentUpdatedAt: r.SentUpdatedAt, TakeOver: r.TakeOver != 0, Error: r.Error.String,
		},
	}
}

// Job returns one job, or ErrNotFound.
func (t *Tx) Job(ctx context.Context, id string) (SentJob, error) {
	r, err := t.q.GetJob(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return SentJob{}, ErrNotFound
	}
	if err != nil {
		return SentJob{}, err
	}
	return sentJob(r), nil
}

// LiveJobs returns every job that isn't over, oldest first.
func (t *Tx) LiveJobs(ctx context.Context) ([]SentJob, error) {
	rows, err := t.q.LiveJobs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SentJob, 0, len(rows))
	for _, r := range rows {
		out = append(out, sentJob(r))
	}
	return out, nil
}

// SeePoll records that a machine's daemon polled.
func (t *Tx) SeePoll(ctx context.Context, machineID string) error {
	return t.q.SeePoll(ctx, db.SeePollParams{PolledAt: nullStr(&t.now), ID: machineID})
}

// ClaimJob records that its machine's daemon was handed a job.
func (t *Tx) ClaimJob(ctx context.Context, id string) error {
	return t.q.ClaimJob(ctx, db.ClaimJobParams{ClaimedAt: nullStr(&t.now), SeenAt: nullStr(&t.now), UpdatedAt: t.now, ID: id})
}

// SeeJob records that a job's daemon is still running it.
func (t *Tx) SeeJob(ctx context.Context, id string) error {
	return t.q.SeeJob(ctx, db.SeeJobParams{SeenAt: nullStr(&t.now), ID: id})
}

func (t *Tx) endJobStages(ctx context.Context, entity, rowID, outcome, note string) error {
	return t.q.EndJobStages(ctx, db.EndJobStagesParams{EndedAt: nullStr(&t.now), Outcome: nullStr(&outcome), Note: nullStr(nonEmpty(note)), Entity: entity, RowID: rowID})
}

// EndJob ends one job, with why it came back to the user, if it did. The stage its run is in ends with it: as failed
// when there's a why, else as about something that changed. One that went well is ended before (EndRunStage).
func (t *Tx) EndJob(ctx context.Context, id, why string) error {
	j, err := t.Job(ctx, id)
	if err != nil {
		return err
	}
	if j.Live {
		outcome := StageChanged
		if why != "" {
			outcome = StageFailed
		}
		if err := t.q.EndJobStage(ctx, db.EndJobStageParams{
			EndedAt: nullStr(&t.now), Outcome: nullStr(&outcome), Note: nullStr(nonEmpty(why)), Entity: j.Entity, RowID: j.RowID, Session: "serve-" + id,
		}); err != nil {
			return err
		}
	}
	return t.q.EndJob(ctx, db.EndJobParams{EndedAt: nullStr(&t.now), Error: nullStr(nonEmpty(why)), UpdatedAt: t.now, ID: id})
}

// Silent reports whether a job's daemon hasn't been heard from since now less DaemonSilence, and its machine's name:
// for one it was handed, since it last said it's running it, and else since the daemon last polled.
func (t *Tx) Silent(ctx context.Context, j SentJob, now time.Time) (name string, silent bool, err error) {
	m, err := t.q.SilentMachine(ctx, j.MachineID)
	if err != nil {
		return "", false, err
	}
	last := j.SeenAt
	if last == "" {
		last = m.PolledAt.String
	}
	return m.Title, last < now.Add(-DaemonSilence).UTC().Format(timeFormat), nil
}

// BlockerJob is the latest send of one of a plan's blockers, and how the blocker stands now.
type BlockerJob struct {
	SentJob
	Number, Status, Step string
	Machine              string // its name; "" when no machine took it
	LastUpdated          bool   // the machine is the one that changed the plan last
}

// PlanJobs returns the latest send of each of a plan's blockers that was ever sent to a machine, or couldn't be.
func (t *Tx) PlanJobs(ctx context.Context, planID string) ([]BlockerJob, error) {
	rows, err := t.q.PlanJobs(ctx, nullStr(&planID))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	changed, err := t.q.PlanMachines(ctx, planID)
	if err != nil {
		return nil, err
	}
	at := map[string]int{} // blocker ID -> its place in out
	var out []BlockerJob
	for _, r := range rows {
		j := BlockerJob{SentJob: sentJob(r.AgentJob), Number: r.Slug, Status: r.Status, Step: r.Step.String}
		if j.MachineID != "" {
			m, err := t.q.SilentMachine(ctx, j.MachineID)
			if err != nil {
				return nil, err
			}
			j.Machine = m.Title
			j.LastUpdated = len(changed) > 0 && changed[0].String == j.MachineID
		}
		if i, ok := at[j.RowID]; ok {
			out[i] = j
			continue
		}
		at[j.RowID] = len(out)
		out = append(out, j)
	}
	return out, nil
}

// Attempt is one machine that a send was tried on, and why it came back, "" for one that is still live or came back
// with no reason.
type Attempt struct {
	MachineID, Machine, Why string
}

// Attempts returns the machines a row was sent to as it stood, the first first, for those that are over.
func (t *Tx) Attempts(ctx context.Context, entity, rowID, sentUpdatedAt string) ([]Attempt, error) {
	rows, err := t.q.TriedJobs(ctx, db.TriedJobsParams{Entity: entity, RowID: rowID, SentUpdatedAt: sentUpdatedAt})
	if err != nil {
		return nil, err
	}
	out := []Attempt{}
	for _, r := range rows {
		if !r.MachineID.Valid {
			continue
		}
		m, err := t.q.SilentMachine(ctx, r.MachineID.String)
		if err != nil {
			return nil, err
		}
		out = append(out, Attempt{MachineID: r.MachineID.String, Machine: m.Title, Why: r.Error.String})
	}
	return out, nil
}

// LastPlanJobEnd is when the last of a plan's jobs of these kinds ended, "" for none.
func (t *Tx) LastPlanJobEnd(ctx context.Context, planID string, kinds ...string) (string, error) {
	return t.q.LastPlanJobEnd(ctx, db.LastPlanJobEndParams{PlanID: sql.NullString{String: planID, Valid: true}, Kinds: kinds})
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Tx is a transaction on the store. Its reads and writes see one consistent database, so a
// command can load a plan, change it and save it without another writer slipping in between.
type Tx struct {
	q     *db.Queries
	write bool          // a read-write transaction: Try can take a step back
	now   string        // created_at and updated_at for rows this transaction writes
	warns []string      // statuses the blocked sync moved (blocked.go), reported once fn succeeds
	force bool          // --force: save statuses that disagree with the blockers (blocked.go)
	ids   func() string // new row IDs the store makes itself (a task's Breakdown heading)
	by    Change        // who the change is recorded as; see As
	place Place         // where it's made; see Change.Place

	planIDs  []string        // the plans this change touched, deleted ones too
	saved    func([]string)  // see OnSaved
	undoes   []string        // the changes that this one undoes; see Undo
	changeID string          // the ID this change gets, when Undo already gave it one
	request  string          // the request this change is made for; see UndoRequest
	allowed  map[string]bool // see AllowBlockerChange
	rewords  string          // the blocker that RewriteQuestion gives new words

	stale map[string]db.BlockersStaleStatus // see staleStatuses

	machineOf  *Machine   // the machine that machineRef is of, once machine has looked it up
	machineRef machineRef // see machine
}

// As records this transaction's change as made by c, and not by the Store's own Change: an agent that
// gad serve started isn't the user.
func (t *Tx) As(c Change) { t.by, t.place = c, c.place() }

// Try runs fn, and when it fails takes back everything fn wrote, history included, and returns its error: the rest
// of the transaction goes on as if fn hadn't run. It's for a step that's all or nothing within a larger save, such as
// an agent's changes.
func (t *Tx) Try(ctx context.Context, fn func() error) error {
	if !t.write {
		return errors.New("a read-only transaction can't try a change")
	}
	if err := t.q.Savepoint(ctx); err != nil {
		return err
	}
	allowed, changeID, request, undoes := maps.Clone(t.allowed), t.changeID, t.request, slices.Clone(t.undoes)
	planIDs, warns := len(t.planIDs), len(t.warns)
	err := fn()
	if err == nil {
		return t.q.ReleaseSavepoint(ctx)
	}
	if e := t.q.RollbackToSavepoint(ctx); e != nil {
		return errors.Join(err, e)
	}
	if e := t.q.ReleaseSavepoint(ctx); e != nil {
		return errors.Join(err, e)
	}
	t.allowed, t.changeID, t.request, t.undoes = allowed, changeID, request, undoes
	t.planIDs, t.warns = t.planIDs[:planIDs], t.warns[:warns]
	return err
}

// newID makes an ID for a row the store adds itself.
func (t *Tx) newID() string {
	if t.ids != nil {
		return t.ids()
	}
	return plan.NewID()
}

// Update runs fn in a read-write transaction and commits it if fn returns nil. Whatever fn
// wrote is recorded as one change (history.go), with the Store's Change as its actor and command.
//
// The transaction starts with BEGIN IMMEDIATE (the DSN sets _txlock=immediate), so it takes the
// database's write lock before its first read. Another writer waits for it (up to busy_timeout)
// instead of reading the same rows and saving over its changes, and a read that is later
// followed by a write can't fail with SQLITE_BUSY on the upgrade to a write lock.
func (s *Store) Update(ctx context.Context, fn func(*Tx) error) error {
	return s.update(ctx, s.change, fn)
}

// UpdateAs is Update recorded as made by c from the start, as Tx.As does, so that what the transaction tells c about
// other sessions' changes (othersChanged) is about c's session, not the Store's: a server's call from another machine.
func (s *Store) UpdateAs(ctx context.Context, c Change, fn func(*Tx) error) error {
	return s.update(ctx, c, fn)
}

func (s *Store) update(ctx context.Context, by Change, fn func(*Tx) error) (err error) {
	s.dailyBackup(ctx)
	place := by.place() // before the write lock: it runs git
	locked, free, done := s.timeWrite()
	defer func() { done(by, err) }() // deferred first, so it runs after the rollback
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	locked()
	defer tx.Rollback()
	if err := s.checkStill(ctx, tx); err != nil {
		return err
	}
	t := &Tx{q: db.New(tx), write: true, now: s.now(), force: s.force, ids: s.newID, by: by, place: place}
	if err := t.startHistory(ctx, s.newID); err != nil {
		return err
	}
	notices, err := t.othersChanged(ctx, t.by.Session)
	if err != nil {
		return err
	}
	if err := fn(t); err != nil {
		return err
	}
	if err := t.syncBlockers(ctx); err != nil {
		return err
	}
	if err := t.tellOthersChanged(ctx, notices); err != nil {
		return err
	}
	if err := t.recordChange(ctx, t.by, s.newID); err != nil {
		return err
	}
	if s.beforeCommit != nil {
		if err := s.beforeCommit(); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	free()
	by = t.by
	s.report(t)
	if s.saved != nil {
		s.saved(t.planIDs)
	}
	if t.saved != nil {
		t.saved(slices.Clone(t.planIDs))
	}
	return nil
}

// OnSaved sets what Update calls after this transaction commits, with the plans it touched, as SetSaved does for every
// transaction: for a server, whose transactions are different commands'.
func (t *Tx) OnSaved(fn func(planIDs []string)) { t.saved = fn }

// SetSaved sets what Update calls after each commit, with the plans that the change touched.
func (s *Store) SetSaved(fn func(planIDs []string)) { s.saved = fn }

// report passes the warnings a transaction collected to the warn hook.
func (s *Store) report(t *Tx) {
	if s.warn != nil {
		for _, w := range t.warns {
			s.warn(w)
		}
	}
}

// DryRun runs fn exactly as Update would, write lock and all, then rolls back whatever fn wrote,
// even when fn returns nil. Documents fn got back from Tx.Save show the result as it would have
// been stored. It's for --dry-run: the checks and writes are the real ones, but nothing is kept.
func (s *Store) DryRun(ctx context.Context, fn func(*Tx) error) (err error) {
	locked, _, done := s.timeWrite()
	defer func() { done(s.change, err) }()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	locked()
	defer tx.Rollback()
	if err := s.checkStill(ctx, tx); err != nil {
		return err
	}
	t := &Tx{q: db.New(tx), write: true, now: s.now(), force: s.force, ids: s.newID, by: s.change}
	if err := fn(t); err != nil {
		return err
	}
	s.report(t)
	return nil
}

// View runs fn in a read-only transaction, so its reads see one snapshot of the database. It
// takes no write lock; in WAL mode it doesn't block writers, and they don't block it. What fn
// warns about (Tx.Warn) goes to the warn hook once it returns.
func (s *Store) View(ctx context.Context, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t := &Tx{q: db.New(tx), now: s.now()}
	if err := fn(t); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.report(t)
	return nil
}

// Save stores doc as Store.Save does, inside this transaction, and returns the plan as stored.
// It fails in a View.
func (t *Tx) Save(ctx context.Context, doc plan.Document) (SaveResult, error) {
	if err := t.unlinkDropped(ctx, &doc); err != nil {
		return SaveResult{}, err
	}
	if err := doc.Validate(); err != nil {
		return SaveResult{}, err
	}
	doc.AddBreakdownHeadings(t.newID)
	doc.TitleLogEntries()
	sv := &saver{q: t.q, tx: t, now: t.now, newID: t.newID, warn: t.warnf}
	slug, err := sv.save(ctx, doc)
	if err != nil {
		return SaveResult{}, err
	}
	if err := t.syncStatuses(ctx, sv, doc, sv.planID); err != nil {
		return SaveResult{}, err
	}
	if linked, err := t.resolveOrphans(ctx, sv.planID, slug); err != nil {
		return SaveResult{}, err
	} else if linked {
		sv.changed = true
	}
	stored, err := t.Load(ctx, slug)
	if err != nil {
		return SaveResult{}, err
	}
	// Slug matching swaps in stored IDs, which can collide with an incoming ID of another row.
	if err := stored.Validate(); err != nil {
		return SaveResult{}, fmt.Errorf("plan as saved: %w", err)
	}
	return SaveResult{Doc: stored, KeptIDs: sv.kept, Changed: sv.changed}, nil
}

// SaveByID stores doc like Save, but matches rows by ID only: an incoming row whose ID isn't
// stored is new, even if a stored row has its slug (or, for a note, its content), and stored rows
// the document lacks are deleted. It's for `sync push`, whose documents keep every ID.
func (t *Tx) SaveByID(ctx context.Context, doc plan.Document) (SaveResult, error) {
	if err := t.unlinkDropped(ctx, &doc); err != nil {
		return SaveResult{}, err
	}
	if err := doc.Validate(); err != nil {
		return SaveResult{}, err
	}
	doc.AddBreakdownHeadings(t.newID)
	doc.TitleLogEntries()
	sv := &saver{q: t.q, tx: t, now: t.now, newID: t.newID, byID: true, warn: t.warnf}
	slug, err := sv.save(ctx, doc)
	if err != nil {
		return SaveResult{}, err
	}
	if err := t.syncStatuses(ctx, sv, doc, sv.planID); err != nil {
		return SaveResult{}, err
	}
	if linked, err := t.resolveOrphans(ctx, sv.planID, slug); err != nil {
		return SaveResult{}, err
	} else if linked {
		sv.changed = true
	}
	stored, err := t.Load(ctx, slug)
	if err != nil {
		return SaveResult{}, err
	}
	// Slug matching swaps in stored IDs, which can collide with an incoming ID of another row.
	if err := stored.Validate(); err != nil {
		return SaveResult{}, fmt.Errorf("plan as saved: %w", err)
	}
	return SaveResult{Doc: stored, Changed: sv.changed}, nil
}

// Load reads the plan with the given slug, with phases and tasks in slug order.
func (t *Tx) Load(ctx context.Context, slug string) (plan.Document, error) {
	p, err := t.q.GetPlanBySlug(ctx, slug)
	return loadRow(ctx, t.q, p, err)
}

// LoadByID reads the plan with the given ID, with phases and tasks in slug order.
func (t *Tx) LoadByID(ctx context.Context, id string) (plan.Document, error) {
	p, err := t.q.GetPlanByID(ctx, id)
	return loadRow(ctx, t.q, p, err)
}

// PlanIDBySlug returns the ID of the plan with the given slug.
func (t *Tx) PlanIDBySlug(ctx context.Context, slug string) (string, error) {
	p, err := t.q.GetPlanBySlug(ctx, slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return p.ID, err
}

// TaskPlanID returns the ID of the plan the task with the given ID belongs to.
func (t *Tx) TaskPlanID(ctx context.Context, taskID string) (string, error) {
	r, err := t.q.GetTaskByID(ctx, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return r.PlanID, err
}

// PhasePlanID returns the ID of the plan the phase with the given ID belongs to.
func (t *Tx) PhasePlanID(ctx context.Context, phaseID string) (string, error) {
	p, err := t.q.GetPhaseByID(ctx, phaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return p.PlanID, err
}

// notFound is ErrNotFound naming what wasn't found: "plan not found: <id>".
type notFound struct{ kind, id string }

func (e notFound) Error() string        { return e.kind + " not found: " + e.id }
func (e notFound) Is(target error) bool { return target == ErrNotFound }

// DeletePlans deletes the plans with the given IDs, in order, with their phases and tasks, and
// returns them as they were. An unknown ID is an ErrNotFound naming it ("plan not found: <id>"), and a repeated ID is an error, and then nothing
// is deleted once the caller's transaction rolls back.
func (t *Tx) DeletePlans(ctx context.Context, ids []string) ([]plan.Document, error) {
	seen := map[string]bool{}
	out := make([]plan.Document, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			return nil, fmt.Errorf("plan %s given twice", id)
		}
		seen[id] = true
		doc, err := t.deleteAmong(ctx, id, ids)
		if errors.Is(err, ErrNotFound) {
			return nil, notFound{"plan", id}
		}
		if err != nil {
			return nil, err
		}
		out = append(out, doc)
	}
	return out, nil
}

// Stamps are a row's created_at and updated_at.
type Stamps struct {
	CreatedAt, UpdatedAt string
	WorkedIn             *plan.WorkedIn // only a task's: see TaskStamps
	Status, Step         string         // only a blocker's: see states.go
}

// ErrStale is a row that changed after the caller read it.
var ErrStale = errors.New("changed since you read it")

// Unchanged is an ErrStale unless updatedAt, as the caller read it, is still the stored one.
func (s Stamps) Unchanged(updatedAt string) error {
	if updatedAt != s.UpdatedAt {
		return fmt.Errorf("%w (updated_at stored %s, got %s)", ErrStale, s.UpdatedAt, updatedAt)
	}
	return nil
}

// TaskStamps returns the timestamps of every task of a plan, by task ID.
func (t *Tx) TaskStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListTasksByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	worked, err := t.workedIn(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, WorkedIn: worked[r.ID]}
	}
	return m, nil
}

// PhaseStamps returns the timestamps of every phase of a plan, by phase ID.
func (t *Tx) PhaseStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListPhasesByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows))
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	return m, nil
}

// NoteStamps returns the timestamps of every note of a plan, by note ID: its Work Log entries', and its sections',
// which are the plan's own.
func (t *Tx) NoteStamps(ctx context.Context, planID string) (map[string]Stamps, error) {
	rows, err := t.q.ListWorkLogByPlan(ctx, planID)
	if err != nil {
		return nil, err
	}
	m := make(map[string]Stamps, len(rows)+2)
	for _, r := range rows {
		m[r.ID] = Stamps{CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	}
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	sectionStamps(p, m)
	return m, nil
}

// NotePlanID returns the ID of the plan the note with the given ID belongs to: a Work Log entry, or one of a plan's
// sections.
func (t *Tx) NotePlanID(ctx context.Context, noteID string) (string, error) {
	n, err := t.q.GetWorkLogByID(ctx, noteID)
	if errors.Is(err, sql.ErrNoRows) {
		id, ok, err := planOfSectionNote(ctx, t.q, noteID)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", ErrNotFound
		}
		return id, nil
	}
	return n.PlanID, err
}

// Delete removes the plan with the given ID and, by cascade, its phases and tasks. It returns the
// plan as it was, or ErrNotFound.
func (t *Tx) Delete(ctx context.Context, id string) (plan.Document, error) {
	return t.deleteAmong(ctx, id, []string{id})
}

// deleteAmong deletes one of the plans that are to go together.
func (t *Tx) deleteAmong(ctx context.Context, id string, going []string) (plan.Document, error) {
	doc, err := t.LoadByID(ctx, id)
	if err != nil {
		return plan.Document{}, err
	}
	if err := t.refuseHeldElsewhere(ctx, doc, going); err != nil {
		return plan.Document{}, err
	}
	if err := t.keepAskedPlan(doc); err != nil {
		return plan.Document{}, err
	}
	if _, err := t.q.DeletePlan(ctx, id); err != nil {
		return plan.Document{}, err
	}
	return doc, nil
}

// keepAskedPlan refuses to delete a plan that still has a question or an action open for the user, unless the user makes the change (ForUser). Deleting a plan deletes its questions, which only the user
// may delete one by one (keepAsked), and the user may be about to answer one. Archive the plan instead.
func (t *Tx) keepAskedPlan(doc plan.Document) error {
	if t.ForUser() {
		return nil
	}
	for _, b := range doc.Blockers {
		if onUser(string(b.Kind)) && b.ResolvedAt == nil {
			return fmt.Errorf("plan %s can't be deleted: %s %s is open for the user. Archive it instead "+
				"(gad plans update <plan> '{\"status\": \"archived\"}'), or ask the user to delete it", doc.Plan.Slug, b.Kind, b.Slug)
		}
	}
	return nil
}

// unlinkDropped does to the document what deleting the tasks it drops (stored tasks of this plan
// that it no longer has) would do to the rows, so the rest of the document still validates:
//   - a note about a dropped task loses its task_id (ON DELETE SET NULL);
//   - an artifact is no longer tied to a dropped task (ON DELETE CASCADE on the tie);
//   - blockers held by a dropped task, and links from one, go (ON DELETE CASCADE);
//   - a question or an action no longer waits on a dropped task, or holds it up (ON DELETE CASCADE);
//   - a blocker waiting on a dropped task becomes an open external one, and a link to one becomes
//     an orphan, named "<plan-slug>:<task-slug>" (the tasks_before_delete trigger).
//
// A reference to anything else is left for Validate to report.
func (t *Tx) unlinkDropped(ctx context.Context, doc *plan.Document) error {
	in := map[string]bool{}
	for _, tk := range doc.Tasks {
		in[tk.ID] = true
	}
	var dropped map[string]string // stored task id -> "<plan-slug>:<slug>", for this plan's tasks
	isDropped := func(id plan.NullID) (string, bool, error) {
		if id == "" || in[string(id)] {
			return "", false, nil
		}
		if dropped == nil {
			dropped = map[string]string{}
			p, err := t.q.GetPlanByID(ctx, doc.Plan.ID)
			if errors.Is(err, sql.ErrNoRows) {
				return "", false, nil // a new plan: nothing stored to drop
			}
			if err != nil {
				return "", false, err
			}
			rows, err := t.q.ListTasksByPlan(ctx, p.ID)
			if err != nil {
				return "", false, err
			}
			for _, r := range rows {
				dropped[r.ID] = plan.TaskRef(p.Slug, r.Slug)
			}
		}
		name, ok := dropped[string(id)]
		return name, ok, nil
	}

	// doc came by value, but its slices are still the caller's: change copies.
	notes := slices.Clone(doc.Notes)
	for i := range notes {
		if _, ok, err := isDropped(notes[i].TaskID); err != nil {
			return err
		} else if ok {
			notes[i].TaskID = ""
		}
	}
	var blockers []plan.Blocker
	for _, b := range doc.Blockers {
		if _, ok, err := isDropped(b.TaskID); err != nil {
			return err
		} else if ok {
			continue
		}
		if name, ok, err := isDropped(b.BlockingTaskID); err != nil {
			return err
		} else if ok && b.Kind == plan.BlockerTask {
			b.Kind, b.Title, b.BlockingTaskID, b.BlockingTaskRef = plan.BlockerExternal, name+" (deleted)", "", nil
		}
		blockers = append(blockers, b)
	}
	var waits []plan.Wait
	for _, w := range doc.Waits {
		_, gone, err := isDropped(w.TaskID)
		if err != nil {
			return err
		}
		_, done, err := isDropped(w.BlockingTaskID)
		if err != nil {
			return err
		}
		if !gone && !done {
			waits = append(waits, w)
		}
	}
	doc.Waits = waits
	var links []plan.Link
	for _, l := range doc.Links {
		if _, ok, err := isDropped(l.FromTaskID); err != nil {
			return err
		} else if ok {
			continue
		}
		if name, ok, err := isDropped(l.ToTaskID); err != nil {
			return err
		} else if ok && !l.Orphan {
			l.Orphan, l.ToRef, l.ToPlanID, l.ToTaskID = true, &name, "", ""
		}
		links = append(links, l)
	}
	artifacts := slices.Clone(doc.Artifacts)
	for i := range artifacts {
		var ids []string
		for _, id := range artifacts[i].TaskIDs {
			if _, ok, err := isDropped(plan.NullID(id)); err != nil {
				return err
			} else if !ok {
				ids = append(ids, id)
			}
		}
		artifacts[i].TaskIDs = ids
	}
	doc.Artifacts = artifacts
	if doc.Notes != nil {
		doc.Notes = notes
	}
	if doc.Blockers != nil {
		doc.Blockers = blockers
		if blockers == nil {
			doc.Blockers = []plan.Blocker{}
		}
	}
	if doc.Links != nil {
		doc.Links = links
		if links == nil {
			doc.Links = []plan.Link{}
		}
	}
	return nil
}

// SetPlanStatus sets a stored plan's status: the only way it
// changes, since saving a document leaves it alone. It reports whether it changed.
func (t *Tx) SetPlanStatus(ctx context.Context, planID string, status plan.PlanStatus) (bool, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil || p.Status == string(status) {
		return false, err
	}
	return true, t.q.SetPlanStatus(ctx, db.SetPlanStatusParams{Status: string(status), UpdatedAt: t.now, ID: planID})
}

// PlanTags reads a stored plan's tags, sorted; nil when it has none.
func (t *Tx) PlanTags(ctx context.Context, planID string) ([]string, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return plan.SortTags(planTags(p.Tags)), nil
}

// SetPlanTags sets a stored plan's tags, sorted and each once; none clears them. Like
// the status, a save leaves them alone. It reports whether they changed. The caller checks each against plan.TagRule.
func (t *Tx) SetPlanTags(ctx context.Context, planID string, tags []string) (bool, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, err
	}
	col, err := tagsColumn(tags)
	if err != nil || col == p.Tags {
		return false, err
	}
	return true, t.q.SetPlanTags(ctx, db.SetPlanTagsParams{Tags: col, UpdatedAt: t.now, ID: planID})
}

// SetPlanPriority sets a stored plan's priority. Like the status, a save leaves it alone.
// It reports whether it changed. The caller checks it's one of plan.Priorities.
func (t *Tx) SetPlanPriority(ctx context.Context, planID string, priority plan.Priority) (bool, error) {
	p, err := t.q.GetPlanByID(ctx, planID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil || p.Priority == string(priority) {
		return false, err
	}
	return true, t.q.SetPlanPriority(ctx, db.SetPlanPriorityParams{Priority: string(priority), UpdatedAt: t.now, ID: planID})
}

// SetBlockerPriority sets the priority of a blocker of a plan or a request, by its ID; for one that a document has as a
// task's wait, that's the wait's. A question or an action can have it changed at any time, also once it's asked. It
// reports whether it changed. The caller checks it's one of plan.Priorities.
func (t *Tx) SetBlockerPriority(ctx context.Context, id string, priority plan.Priority) (bool, error) {
	b, err := t.q.GetBlockerByID(ctx, id)
	// A document's task blocker goes by its wait's ID, which the blocker for another task can have too (docRows), also once
	// that task is deleted and its blocker external: the document says which one it is.
	if errors.Is(err, sql.ErrNoRows) || err == nil && !onUser(b.Kind) {
		row, rerr := docBlockerByID(ctx, t.q, id)
		if rerr == nil {
			b, err = t.q.GetBlockerByID(ctx, row.blockerID)
		} else if !errors.Is(rerr, sql.ErrNoRows) {
			return false, rerr
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil || b.Priority == string(priority) {
		return false, err
	}
	return true, t.q.SetBlockerPriority(ctx, db.SetBlockerPriorityParams{Priority: string(priority), ID: b.ID})
}

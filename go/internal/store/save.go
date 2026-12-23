package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/rank"
	"gad/internal/store/db"
)

// ErrNotFound is returned by the lookups (Load, LoadByID, PlanIDBySlug, PhasePlanID, TaskPlanID) when nothing
// has the slug or ID.
var ErrNotFound = errors.New("not found")

// SaveResult reports what Save did.
type SaveResult struct {
	Doc     plan.Document // the plan as stored, with the IDs that were kept
	KeptIDs int           // incoming IDs replaced by a stored row's ID (matched by slug)
	Changed bool          // false when the save changed nothing
}

func nullStr(s *string) sql.NullString {
	if s == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *s, Valid: true}
}

// tagsColumn is plans.tags for a plan's tags: a JSON array, sorted and each once, or NULL for none.
func tagsColumn(tags []string) (sql.NullString, error) {
	tags = plan.SortTags(tags)
	if len(tags) == 0 {
		return sql.NullString{}, nil
	}
	b, err := json.Marshal(tags)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(b), Valid: true}, nil
}

// planTags reads plans.tags. A column that isn't a JSON array of strings reads as no tags, as gad never writes one.
func planTags(col sql.NullString) []string {
	var tags []string
	if col.Valid {
		_ = json.Unmarshal([]byte(col.String), &tags) //nolint:errcheck // see above
	}
	return tags
}

func strPtr(n sql.NullString) *string {
	if !n.Valid {
		return nil
	}
	s := n.String
	return &s
}

func eqPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// timeFormat is RFC 3339 in UTC with fixed-width microseconds, so two writes in one second get
// different updated_at values (the stale-write check compares them), and values sort as text.
// Rows written before it have whole seconds until they next change.
const timeFormat = "2006-01-02T15:04:05.000000Z07:00"

// now returns the time used for created_at and updated_at.
func (s *Store) now() string {
	t := time.Now()
	if s.clock != nil {
		t = s.clock()
	}
	return s.last.after(t).UTC().Format(timeFormat)
}

// clockStep is the most that a clock is set back by to keep it right. WSL does that by 0.1 s, every 30 s.
const clockStep = 5 * time.Second

// lastTime keeps the times that one gad saves in order when the clock is set back a little: what's written later has a
// later time. Otherwise an agent's start can look older than the answer it's about, and its reply is thrown away
// (unfinished_runs). One that's set back further was wrong, and counts as it is.
type lastTime struct {
	mu sync.Mutex
	t  time.Time
}

func (l *lastTime) after(t time.Time) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	t = t.Round(0) // the wall clock alone: it's what is saved
	if back := l.t.Sub(t); back >= 0 && back < clockStep {
		t = l.t.Add(time.Microsecond)
	}
	l.t = t
	return t
}

// Save stores doc in one transaction and returns the plan as stored.
//
// Each incoming plan, phase and task is matched to a stored row by id first; then, among the
// stored rows not already claimed by id, by slug (the plan's slug, or the phase or task slug
// within the plan). A row matched by slug keeps its stored ID, and plan_id and phase_id
// references to the incoming ID are rewritten. Anything unmatched is inserted with its ID; stored
// phases and tasks the document no longer has are deleted. updated_at moves only on rows that
// changed. An ID that belongs to a phase or task of a different plan is an error.
//
// Save is for a whole document the caller didn't load from the store (create, re-import). To
// load a plan, change it and save it, do all three in one Update, or a concurrent edit is lost.
func (s *Store) Save(ctx context.Context, doc plan.Document) (res SaveResult, err error) {
	err = s.Update(ctx, func(tx *Tx) error {
		res, err = tx.Save(ctx, doc)
		return err
	})
	return res, err
}

type saver struct {
	q       *db.Queries
	now     string
	newID   plan.IDGen // IDs for an artifact's ties, which the document has none for
	byID    bool       // match rows by ID only: no slug or content matching (SaveByID)
	kept    int
	changed bool

	// For the status sync after the save (blocked.go): stored IDs.
	planID      string
	taskIDs     map[string]string // incoming task id -> stored id
	touched     map[string]bool   // tasks this save created or changed
	statusFrom  map[string]string // tasks whose status this save changed -> the status before
	newBlockers map[string]bool   // blockers this save created, and "<blocker>/<task>" for each new wait of a task
	wrote       []string          // blockers this save created or changed, and "<blocker>/<task>" for each wait of a task it wrote
	pending     []pendingWait     // waits saveBlockers adds last
	tx          *Tx               // who the save is for (frozen.go)

	warn func(format string, a ...any) // reported once the transaction commits
}

func (sv *saver) save(ctx context.Context, doc plan.Document) (string, error) {
	q := sv.q
	// The document's own note, blocker and link slugs are placeholders (setSlugs sets the stored
	// ones); derive them on a copy, so errors and warnings before then name rows readably.
	doc.Notes, doc.Blockers, doc.Links = slices.Clone(doc.Notes), slices.Clone(doc.Blockers), slices.Clone(doc.Links)
	// A target in another plan is named in a slug by its display ref, which the stored rows got
	// from fillRefs; take it from there too, so a row that names its target by ID alone (or by a
	// stale ref) derives the same slug as its stored row and the slug match finds it.
	if err := fillTargetRefs(ctx, q, &doc); err != nil {
		return "", err
	}
	if err := waitOnBlockers(ctx, q, &doc); err != nil {
		return "", err
	}
	doc.DeriveSlugs()
	in := doc.Plan
	// Plan: by id, then by slug.
	stored, err := q.GetPlanByID(ctx, in.ID)
	found := err == nil
	if errors.Is(err, sql.ErrNoRows) {
		stored, err = q.GetPlanBySlug(ctx, in.Slug)
		found = err == nil
		if found {
			sv.kept++
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	planID := in.ID
	planChanged := false
	defer func() { sv.planID = planID }()
	if found {
		planID = stored.ID
		planChanged = stored.Slug != in.Slug || stored.Title != in.Title ||
			!eqPtr(strPtr(stored.Objective), in.Objective) || !eqPtr(strPtr(stored.CreatedAt), in.CreatedAt)
	} else {
		err := q.InsertPlan(ctx, db.InsertPlanParams{
			ID: planID, Slug: in.Slug, Title: in.Title, Status: string(cmp.Or(in.Status, plan.PlanActive)),
			Objective: nullStr(in.Objective), CreatedAt: nullStr(in.CreatedAt), InsertedAt: nullStr(&sv.now), UpdatedAt: sv.now,
		})
		if err != nil {
			return "", fmt.Errorf("insert plan %s: %w", in.Slug, err)
		}
		sv.changed = true
	}

	storedPhases, err := q.ListPhasesByPlan(ctx, planID)
	if err != nil {
		return "", err
	}
	storedTasks, err := q.ListTasksByPlan(ctx, planID)
	if err != nil {
		return "", err
	}

	// Match phases, then tasks: id first, then slug among unclaimed rows.
	phaseByID := map[string]db.Phase{}
	for _, p := range storedPhases {
		phaseByID[p.ID] = p
	}
	phaseMatch, err := match(ctx, doc.Phases, phaseByID,
		func(p plan.Phase) (string, string) { return p.ID, p.Slug },
		func(p db.Phase) string { return p.Slug },
		func(id string) (string, error) { r, err := q.GetPhaseByID(ctx, id); return r.PlanID, err },
		"phase", sv.byID)
	if err != nil {
		return "", err
	}
	taskByID := map[string]db.Task{}
	for _, t := range storedTasks {
		taskByID[t.ID] = t
	}
	taskMatch, err := match(ctx, doc.Tasks, taskByID,
		func(t plan.Task) (string, string) { return t.ID, t.Slug },
		func(t db.Task) string { return t.Slug },
		func(id string) (string, error) { r, err := q.GetTaskByID(ctx, id); return r.PlanID, err },
		"task", sv.byID)
	if err != nil {
		return "", err
	}
	// The text a plan keeps: its two sections and its Work Log (mdplan.Keep). Any other is refused, so nothing is lost.
	kept := mdplan.Keep(doc)
	if len(kept.Unkept) > 0 {
		return "", mdplan.UnkeptError(in.Slug, kept.Unkept)
	}
	storedLog, err := q.ListWorkLogByPlan(ctx, planID)
	if err != nil {
		return "", err
	}
	logByID := map[string]db.WorkLog{}
	for _, l := range storedLog {
		logByID[l.ID] = l
	}
	logMatch, err := matchLog(ctx, q, kept.Log, storedLog, logByID, sv.byID)
	if err != nil {
		return "", err
	}
	if found {
		if err := sv.tx.keepInstructions(stored.Slug, stored.Instructions, kept.Instructions); err != nil {
			return "", err
		}
	}
	sv.kept += phaseMatch.kept + taskMatch.kept + logMatch.kept
	refs, err := sv.matchRefs(ctx, planID, doc)
	if err != nil {
		return "", err
	}

	artifacts, err := sv.matchArtifacts(ctx, planID, doc.Artifacts)
	if err != nil {
		return "", err
	}

	// The ID each incoming phase ends up with, for rewriting tasks' phase_id.
	phaseID := map[string]string{}
	for _, p := range doc.Phases {
		phaseID[p.ID] = phaseMatch.storedID(p.ID)
	}

	// 1. Delete the blockers and links the document dropped, before any task: deleting a task
	// would first turn them external or orphan (the schema's BEFORE DELETE triggers). Then Work Log entries, which
	// frees their slugs. Then tasks, before their phases can cascade to tasks that only moved to
	// another phase.
	refs.keptTasks = taskMatch.claimed
	if err := sv.deleteDroppedRefs(ctx, refs, taskMatch.claimed); err != nil {
		return "", err
	}
	if err := sv.deleteDroppedArtifacts(ctx, artifacts); err != nil {
		return "", err
	}
	for id := range logByID {
		if !logMatch.claimed[id] {
			if err := q.DeleteWorkLog(ctx, id); err != nil {
				return "", err
			}
			sv.changed = true
		}
	}
	for id := range taskByID {
		if !taskMatch.claimed[id] {
			if err := q.DeleteTask(ctx, id); err != nil {
				return "", err
			}
			sv.changed = true
		}
	}

	// 2. Move changing slugs out of the way, so swapping 1.1 and 1.2 doesn't trip UNIQUE.
	for _, p := range doc.Phases {
		if st, ok := phaseByID[phaseMatch.storedID(p.ID)]; ok && st.Slug != p.Slug {
			if err := q.SetPhaseSlug(ctx, db.SetPhaseSlugParams{Slug: "\x00" + st.ID, ID: st.ID}); err != nil {
				return "", err
			}
		}
	}
	for _, t := range doc.Tasks {
		if st, ok := taskByID[taskMatch.storedID(t.ID)]; ok && st.Slug != t.Slug {
			if err := q.SetTaskSlug(ctx, db.SetTaskSlugParams{Slug: "\x00" + st.ID, ID: st.ID}); err != nil {
				return "", err
			}
		}
	}

	// 3. Phases.
	for _, p := range doc.Phases {
		id := phaseMatch.storedID(p.ID)
		st, ok := phaseByID[id]
		switch {
		case !ok:
			err = q.InsertPhase(ctx, db.InsertPhaseParams{
				ID: id, PlanID: planID, Slug: p.Slug, Title: p.Title, CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case st.Slug != p.Slug || st.Title != p.Title:
			err = q.UpdatePhase(ctx, db.UpdatePhaseParams{Slug: p.Slug, Title: p.Title, UpdatedAt: sv.now, ID: id})
		default:
			continue
		}
		if err != nil {
			return "", fmt.Errorf("phase %s: %w", p.Slug, err)
		}
		sv.changed = true
	}

	// 4. Tasks. To-dos get ranks from their order in the document.
	todoRank := map[string]string{}
	{
		var ids, old []string
		for _, t := range doc.Tasks {
			if t.Kind != plan.KindTodo {
				continue
			}
			id := taskMatch.storedID(t.ID)
			ids = append(ids, id)
			old = append(old, taskByID[id].Rank.String)
		}
		for i, r := range rank.Assign(old) {
			todoRank[ids[i]] = r
		}
	}
	taskID := map[string]string{} // incoming task id -> stored id, for Work Log entries' task_id
	sv.taskIDs, sv.touched, sv.statusFrom = taskID, map[string]bool{}, map[string]string{}
	for _, t := range doc.Tasks {
		id := taskMatch.storedID(t.ID)
		taskID[t.ID] = id
		var pid sql.NullString
		if t.Kind.InTaskList() {
			pid = sql.NullString{String: phaseID[string(t.PhaseID)], Valid: true}
		}
		var rk sql.NullString
		if r, ok := todoRank[id]; ok {
			rk = sql.NullString{String: r, Valid: true}
		}
		st, ok := taskByID[id]
		contentChanged := ok && (st.PhaseID != pid || st.Slug != t.Slug || st.Title != t.Title ||
			st.Kind != string(t.Kind.Or()) || st.Status != string(t.Status) || st.Priority != string(t.Priority) ||
			!eqPtr(strPtr(st.Comments), t.Comments) || !eqPtr(strPtr(st.Design), t.Design) ||
			!eqPtr(strPtr(st.RelevantFiles), t.RelevantFiles) || !eqPtr(strPtr(st.Unknowns), t.Unknowns) ||
			!eqPtr(strPtr(st.Verification), t.Verification))
		switch {
		case !ok:
			err = q.InsertTask(ctx, db.InsertTaskParams{
				ID: id, PlanID: planID, PhaseID: pid, Slug: t.Slug, Title: t.Title, Kind: string(t.Kind.Or()),
				Status: string(t.Status), Priority: string(t.Priority), Comments: nullStr(t.Comments),
				Design: nullStr(t.Design), RelevantFiles: nullStr(t.RelevantFiles), Unknowns: nullStr(t.Unknowns),
				Verification: nullStr(t.Verification), Rank: rk, CreatedAt: sv.now, UpdatedAt: sv.now,
			})
		case contentChanged:
			err = q.UpdateTask(ctx, db.UpdateTaskParams{
				PhaseID: pid, Slug: t.Slug, Title: t.Title, Kind: string(t.Kind.Or()), Status: string(t.Status),
				Priority: string(t.Priority), Comments: nullStr(t.Comments),
				Design: nullStr(t.Design), RelevantFiles: nullStr(t.RelevantFiles), Unknowns: nullStr(t.Unknowns),
				Verification: nullStr(t.Verification), UpdatedAt: sv.now, ID: id,
			})
			if err == nil && st.Rank != rk {
				err = q.SetTaskRank(ctx, db.SetTaskRankParams{Rank: rk, ID: id})
			}
			// A recorded worked-in is where the status it has was worked. A new status is worked
			// where gad sees it, so the record goes.
			if err == nil && st.Status != string(t.Status) && (st.WorkedInWorkspaceID.Valid || st.WorkedInAt.Valid) {
				err = q.SetTaskWorkedIn(ctx, db.SetTaskWorkedInParams{ID: id, UpdatedAt: sv.now})
			}
		case st.Rank != rk:
			err = q.SetTaskRank(ctx, db.SetTaskRankParams{Rank: rk, ID: id})
		default:
			continue
		}
		if err != nil {
			return "", fmt.Errorf("task %s: %w", t.Slug, err)
		}
		sv.changed = true
		if !ok || contentChanged {
			sv.touched[id] = true
		}
		if ok && st.Status != string(t.Status) {
			sv.statusFrom[id] = st.Status
		}
	}

	// 4b. The sections, and the Work Log after tasks so task_id can point to a new task.
	if err := sv.saveSections(ctx, planID, stored, found, kept.Background, kept.Instructions); err != nil {
		return "", err
	}
	if err := sv.saveLog(ctx, planID, kept.Log, logByID, logMatch, taskID); err != nil {
		return "", err
	}

	// 4c. Blockers, links and artifacts, after tasks too; then loops through other plans.
	if err := sv.saveBlockers(ctx, planID, doc.Blockers, refs, taskID); err != nil {
		return "", err
	}
	if err := sv.saveWaits(ctx, planID, doc.Waits, refs, taskID); err != nil {
		return "", err
	}
	if err := sv.saveLinks(ctx, planID, in.ID, doc.Links, refs, taskID); err != nil {
		return "", err
	}
	if err := sv.saveArtifacts(ctx, planID, doc.Artifacts, artifacts, taskID); err != nil {
		return "", err
	}
	// 4d. Every note's, blocker's and link's slug, from the rows as now stored; before the loop
	// check, whose error names a blocker by its slug.
	if err := sv.setSlugs(ctx, planID, in.Slug); err != nil {
		return "", err
	}
	if err := sv.checkLoops(ctx, planID); err != nil {
		return "", err
	}

	// 5. Delete phases the document dropped; no remaining task points to them now.
	for id := range phaseByID {
		if !phaseMatch.claimed[id] {
			if err := q.DeletePhase(ctx, id); err != nil {
				return "", err
			}
			sv.changed = true
		}
	}

	// 6. The plan row last, so its updated_at covers changes to its phases and tasks. A save never
	// changes a stored plan's status, even one the document names: a document loaded before the
	// status changed would undo it. Only Tx.SetPlanStatus does.
	if found && (planChanged || sv.changed) {
		err := q.UpdatePlan(ctx, db.UpdatePlanParams{
			Slug: in.Slug, Title: in.Title, Objective: nullStr(in.Objective),
			CreatedAt: nullStr(in.CreatedAt), UpdatedAt: sv.now, ID: planID,
		})
		if err != nil {
			return "", fmt.Errorf("update plan %s: %w", in.Slug, err)
		}
		sv.changed = true
	}
	return in.Slug, nil
}

// matching maps incoming IDs to stored IDs.
type matching struct {
	toStored map[string]string // incoming id -> stored id, for rows matched by slug
	claimed  map[string]bool   // stored ids matched by some incoming row
	kept     int
}

func (m matching) storedID(incoming string) string {
	if id, ok := m.toStored[incoming]; ok {
		return id
	}
	return incoming
}

// match pairs incoming rows with stored rows of the same plan: by id first, then by slug among
// the stored rows no id claimed. An incoming id that isn't in this plan but exists in another
// plan is an error.
func match[In any, St any](
	ctx context.Context,
	incoming []In,
	stored map[string]St,
	key func(In) (id, slug string),
	storedSlug func(St) string,
	ownerOf func(id string) (planID string, err error),
	kind string,
	byID bool,
) (matching, error) {
	m := matching{toStored: map[string]string{}, claimed: map[string]bool{}}
	var rest []In
	for _, r := range incoming {
		id, slug := key(r)
		if _, ok := stored[id]; ok {
			m.claimed[id] = true
			continue
		}
		owner, err := ownerOf(id)
		switch {
		case err == nil:
			return m, fmt.Errorf("%s %s: id %s belongs to another plan (%s)", kind, slug, id, owner)
		case !errors.Is(err, sql.ErrNoRows):
			return m, err
		}
		rest = append(rest, r)
	}
	if byID {
		return m, nil
	}
	bySlug := map[string]string{}
	for id, st := range stored {
		if !m.claimed[id] {
			bySlug[storedSlug(st)] = id
		}
	}
	for _, r := range rest {
		id, slug := key(r)
		if sid, ok := bySlug[slug]; ok {
			m.toStored[id] = sid
			m.claimed[sid] = true
			delete(bySlug, slug)
			m.kept++
		}
	}
	return m, nil
}

// Load reads the plan with the given slug, with phases and tasks in slug order.
func (s *Store) Load(ctx context.Context, slug string) (d plan.Document, err error) {
	err = s.View(ctx, func(tx *Tx) error { d, err = tx.Load(ctx, slug); return err })
	return d, err
}

// LoadUpdated is Load, with the created_at and updated_at of the plan's tasks and blockers, by ID, from
// the same moment.
func (s *Store) LoadUpdated(ctx context.Context, slug string) (d plan.Document, updated map[string]plan.Stamp, err error) {
	err = s.View(ctx, func(tx *Tx) error { d, updated, err = tx.LoadUpdated(ctx, slug); return err })
	return d, updated, err
}

// LoadUpdated is Store.LoadUpdated in this transaction.
func (t *Tx) LoadUpdated(ctx context.Context, slug string) (plan.Document, map[string]plan.Stamp, error) {
	d, err := t.Load(ctx, slug)
	if err != nil {
		return d, nil, err
	}
	updated := map[string]plan.Stamp{}
	for _, stamps := range []func(context.Context, string) (map[string]Stamps, error){t.TaskStamps, t.BlockerStamps} {
		m, err := stamps(ctx, d.Plan.ID)
		if err != nil {
			return d, nil, err
		}
		for id, st := range m {
			updated[id] = plan.Stamp{CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt, Status: st.Status, Step: st.Step}
		}
	}
	return d, updated, nil
}

// LoadByID reads the plan with the given ID, with phases and tasks in slug order.
func (s *Store) LoadByID(ctx context.Context, id string) (d plan.Document, err error) {
	err = s.View(ctx, func(tx *Tx) error { d, err = tx.LoadByID(ctx, id); return err })
	return d, err
}

// PlanIDBySlug returns the ID of the plan with the given slug.
func (s *Store) PlanIDBySlug(ctx context.Context, slug string) (string, error) {
	return (&Tx{q: db.New(s.db)}).PlanIDBySlug(ctx, slug)
}

// TaskPlanID returns the ID of the plan the task with the given ID belongs to.
func (s *Store) TaskPlanID(ctx context.Context, taskID string) (string, error) {
	return (&Tx{q: db.New(s.db)}).TaskPlanID(ctx, taskID)
}

// PhasePlanID returns the ID of the plan the phase with the given ID belongs to.
func (s *Store) PhasePlanID(ctx context.Context, phaseID string) (string, error) {
	return (&Tx{q: db.New(s.db)}).PhasePlanID(ctx, phaseID)
}

// Delete removes the plan with the given ID and, by cascade, its phases and tasks. It returns the
// plan as it was, or ErrNotFound.
func (s *Store) Delete(ctx context.Context, id string) (d plan.Document, err error) {
	err = s.Update(ctx, func(tx *Tx) error { d, err = tx.Delete(ctx, id); return err })
	return d, err
}

// loadRow reads the phases, tasks, notes, blockers, links and artifacts of a plan row fetched with q (Load, LoadByID, Delete).
func loadRow(ctx context.Context, q *db.Queries, p db.Plan, err error) (plan.Document, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return plan.Document{}, ErrNotFound
	}
	if err != nil {
		return plan.Document{}, err
	}
	phases, err := q.ListPhasesByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	tasks, err := q.ListTasksByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	log, err := q.ListWorkLogByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	blockers, err := q.ListBlockersByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	waits, err := q.ListBlockerWaitsByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	links, err := q.ListLinksByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	artifacts, err := q.ListArtifactsByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	ties, err := q.ListArtifactTasksByPlan(ctx, p.ID)
	if err != nil {
		return plan.Document{}, err
	}
	d := buildDoc(p, phases, tasks, planNoteRows(p, log), blockers, waits, links, artifacts, ties)
	if err := fillRefs(ctx, q, &d); err != nil {
		return d, err
	}
	docSlugs(&d)
	return d, nil
}

// buildDoc makes a plan document from its rows, in plan order.
func buildDoc(
	p db.Plan, phases []db.Phase, tasks []db.Task, notes []noteRow, blockers []db.Blocker, waits []db.BlockerWait, links []db.Link,
	artifacts []db.Artifact, ties []db.ArtifactTask,
) plan.Document {
	// Rank order first; Sort then groups by phase and kind, keeping it within a group.
	slices.SortFunc(tasks, func(a, b db.Task) int { return strings.Compare(a.Rank.String, b.Rank.String) })
	slices.SortFunc(notes, func(a, b noteRow) int { return strings.Compare(a.Rank, b.Rank) })
	d := plan.Document{
		Plan: plan.Plan{
			ID: p.ID, Slug: p.Slug, Title: p.Title,
			Objective: strPtr(p.Objective), CreatedAt: strPtr(p.CreatedAt), Status: plan.PlanStatus(p.Status), Tags: planTags(p.Tags),
			Priority: plan.Priority(p.Priority),
		},
		Phases: make([]plan.Phase, 0, len(phases)),
		Tasks:  make([]plan.Task, 0, len(tasks)),
		Notes:  make([]plan.Note, 0, len(notes)),
	}
	for _, ph := range phases {
		d.Phases = append(d.Phases, plan.Phase{ID: ph.ID, PlanID: ph.PlanID, Slug: ph.Slug, Title: ph.Title})
	}
	for _, t := range tasks {
		d.Tasks = append(d.Tasks, storedTask(t))
	}
	for _, n := range notes {
		d.Notes = append(d.Notes, plan.Note{
			ID: n.ID, PlanID: n.PlanID, TaskID: plan.NullID(n.TaskID.String), Slug: n.Slug,
			Title: n.Title, Kind: plan.NoteKind(n.Kind), Body: n.Body,
		})
	}
	buildRefs(&d, blockers, waits, links)
	buildArtifacts(&d, artifacts, ties)
	d.Sort()
	return d
}

// storedTask converts a tasks row to a plan.Task.
func storedTask(t db.Task) plan.Task {
	return plan.Task{
		ID: t.ID, PlanID: t.PlanID, PhaseID: plan.NullID(t.PhaseID.String), Slug: t.Slug, Title: t.Title,
		Kind: plan.TaskKind(t.Kind), Status: plan.Status(t.Status), Priority: plan.Priority(t.Priority),
		Comments: strPtr(t.Comments), Design: strPtr(t.Design), RelevantFiles: strPtr(t.RelevantFiles),
		Unknowns: strPtr(t.Unknowns), Verification: strPtr(t.Verification),
	}
}

// List returns every stored plan's header with its updated_at, task counts and open blockers, oldest
// created_at first, plans without a created_at last, ties by slug. Stale is left for the caller,
// which knows the threshold and the time. The reads see one snapshot, so the counts match the
// updated_at.
func (s *Store) List(ctx context.Context) (out []plan.StoredPlan, err error) {
	err = s.View(ctx, func(tx *Tx) (err error) {
		out, err = tx.List(ctx)
		return err
	})
	return out, err
}

// List is Store.List in this transaction.
func (t *Tx) List(ctx context.Context) ([]plan.StoredPlan, error) {
	copies, err := t.q.ListCopies(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := t.q.ListPlans(ctx)
	if err != nil {
		return nil, err
	}
	counts, err := t.q.CountTasksByPlan(ctx)
	if err != nil {
		return nil, err
	}
	open, err := t.q.CountOpenBlockersByPlan(ctx)
	if err != nil {
		return nil, err
	}
	byPlan := map[string]*plan.TaskCounts{}
	for _, c := range counts {
		if byPlan[c.PlanID] == nil {
			byPlan[c.PlanID] = &plan.TaskCounts{}
		}
		byPlan[c.PlanID].Add(plan.Status(c.Status), int(c.N))
	}
	blockers := map[string]int{}
	for _, o := range open {
		blockers[o.PlanID] = int(o.N)
	}
	copyOf := map[string]string{}
	for _, c := range copies {
		copyOf[c.PlanID] = c.CopyOf
	}
	out := make([]plan.StoredPlan, 0, len(rows))
	for _, p := range rows {
		sp := plan.StoredPlan{
			Plan: plan.Plan{
				ID: p.ID, Slug: p.Slug, Title: p.Title,
				Objective: strPtr(p.Objective), CreatedAt: strPtr(p.CreatedAt), Status: plan.PlanStatus(p.Status), Tags: planTags(p.Tags),
				Priority: plan.Priority(p.Priority),
			},
			Repo: strPtr(p.Repo), Branch: strPtr(p.Branch), Worktree: strPtr(p.Worktree),
			UpdatedAt: p.UpdatedAt, OpenBlockers: blockers[p.ID],
		}
		if c := byPlan[p.ID]; c != nil {
			sp.Counts = *c
		}
		if of, ok := copyOf[p.ID]; ok {
			sp.CopyOf = &of
		}
		r, err := t.reviewOfRow(ctx, p)
		if err != nil {
			return nil, err
		}
		sp.Review = &r
		out = append(out, sp)
	}
	return out, nil
}

// Pointer is something in another plan that points at a plan: a blocker that waits on one of its tasks, or a link.
type Pointer struct{ PlanSlug, What, Slug string }

// PointingAt lists what other plans have that points at a plan or its tasks. A task that waits on one of its tasks is
// named by its blocker in its plan's document, and a question by its number: what an agent updates.
func (t *Tx) PointingAt(ctx context.Context, planID string) ([]Pointer, error) {
	rows, err := t.q.ListPointingAt(ctx, planID)
	if err != nil {
		return nil, err
	}
	out := make([]Pointer, 0, len(rows))
	for _, r := range rows {
		out = append(out, Pointer{r.PlanSlug, "link", r.Slug})
	}
	waits, err := t.q.ListWaitsPointingAt(ctx, planID)
	if err != nil {
		return nil, err
	}
	var doc plan.Document
	for _, w := range waits {
		if doc.Plan.ID != w.PlanID {
			if doc, err = t.LoadByID(ctx, w.PlanID); err != nil {
				return nil, err
			}
		}
		what, id := "blocker", w.ID // a task's wait is its document blocker, under the wait's ID
		if w.WaitingBlockerID.Valid {
			id = w.WaitingBlockerID.String
		}
		if k := slices.IndexFunc(doc.Blockers, func(b plan.Blocker) bool { return b.ID == id }); k >= 0 {
			switch doc.Blockers[k].Kind {
			case plan.BlockerQuestion:
				what = "question"
			case plan.BlockerAction:
				what = "action"
			}
			out = append(out, Pointer{doc.Plan.Slug, what, doc.Blockers[k].Slug})
		}
	}
	slices.SortFunc(out, func(a, b Pointer) int {
		return cmp.Or(strings.Compare(a.PlanSlug, b.PlanSlug), strings.Compare(a.What, b.What), strings.Compare(a.Slug, b.Slug))
	})
	return out, nil
}

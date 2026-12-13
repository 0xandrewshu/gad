package api

import (
	"context"
	"net/http"
	"slices"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// How far agents are, for the page: the stages that the runs on a plan's
// questions and actions, or on a request, went through (store.RunStage). They're in the database, so this is also said
// of another server's runs, of a client machine's, and after a restart.
//
// A stage isn't in store.DataVersion: one that begins would make every open page load all it shows again. A page hears of
// a run's start and end that way, and asks for the stages in between on a small route, only while there's work.

// PageStage is one stage of a run.
type PageStage struct {
	Stage     string `json:"stage"`  // queued, drafting, checking or rewriting
	Model     string `json:"model"`  // "" while it's queued, and when the model is left to Claude Code
	Effort    string `json:"effort"` // "" as for model
	StartedAt string `json:"started_at"`
	EndedAt   string `json:"ended_at"` // "" while it's live
	Outcome   string `json:"outcome"`  // done, passed, flagged, failed, stopped, changed or lost; "" while it's live
	Note      string `json:"note"`     // what a check found, or why the stage failed
}

// PageWork is a run on one thing, with its stages.
type PageWork struct {
	Task   string      `json:"task"` // the question's or action's number; of a request, check or reply
	Kind   string      `json:"kind"` // clarify, review, other, check or reply; filed for one that's read before the user is asked
	Live   bool        `json:"live"`
	Ahead  int         `json:"ahead"`  // while it's queued: how many runs wait before it
	Until  string      `json:"until"`  // of a live filed one: when the user is asked at the latest
	Stages []PageStage `json:"stages"` // oldest first. Empty for a filed one that no server has taken yet
	// Review is what came of the reviewer's look: passed, rewritten, flagged (it still found a problem in what the user
	// got), failed, or "" when there was none. Why is what it found, or why it failed. Of a live run, it's as of now: one
	// that's being rewritten is flagged.
	Review string `json:"review"`
	Why    string `json:"why"`
	Reply  string `json:"reply"` // of one that ended: the ID of the comment it left; "" for none
	First  string `json:"first"` // of a filed one that was rewritten: the title it was filed with, when that's not the one it has

	row, session, batch string
}

// PageBatch is what a Submit sent, to say how much of it is ready. Submits that overlap are one.
type PageBatch struct {
	SentAt  string      `json:"sent_at"`
	EndedAt string      `json:"ended_at"` // "" while an agent works on any of it
	Items   []BatchItem `json:"items"`    // in the order of the plan's questions
}

// BatchItem is one question or action of a batch.
type BatchItem struct {
	Task   string `json:"task"`
	State  string `json:"state"`  // a live stage, as in PageStage; else ready, failed, stopped or changed
	Review string `json:"review"` // as in PageWork
}

// The states of a batch's item whose run ended.
const (
	itemReady   = "ready"
	itemFailed  = "failed"
	itemStopped = "stopped"
	itemChanged = "changed"
)

// What came of a review (PageWork.Review).
const (
	reviewPassed    = "passed"
	reviewRewritten = "rewritten"
	reviewFlagged   = "flagged"
	reviewFailed    = "failed"
)

// liveWork is what's known of the live runs, on any plan or request.
type liveWork struct {
	stages []store.RunStage       // oldest first, of runs that still go on
	filed  map[string]store.Filed // by the question's ID
}

// liveWork reads it. A run whose server went away keeps its live stage: it's left out once no run takes that long
// (recoverAfter), or when it's a client machine's, with its job.
func (c Config) liveWork(ctx context.Context, tx *store.Tx) (l liveWork, err error) {
	if l.stages, err = tx.AllLiveRunStages(ctx); err != nil {
		return l, err
	}
	jobs, err := tx.LiveJobs(ctx)
	if err != nil {
		return l, err
	}
	l.stages = slices.DeleteFunc(l.stages, func(s store.RunStage) bool {
		return !s.Claimed(c.Now(), recoverAfter) && !c.Agents.isOn(s) &&
			!slices.ContainsFunc(jobs, func(j store.SentJob) bool { return s.Session == "serve-"+j.ID })
	})
	filed, err := tx.Filed(ctx)
	if err != nil {
		return l, err
	}
	l.filed = map[string]store.Filed{}
	for _, f := range filed {
		l.filed[f.ID] = f
	}
	return l, nil
}

// has reports whether a run goes on, on the thing it's about.
func (l liveWork) has(rowID, session string) bool {
	return slices.ContainsFunc(l.stages, func(s store.RunStage) bool { return s.RowID == rowID && s.Session == session })
}

// ahead is how many runs of the same machine wait before one that's queued, the first first. A session isn't one run: all
// that a Submit sends shares it.
func (l liveWork) ahead(of store.RunStage) int {
	name := func(s store.RunStage) string {
		if s.Kind == filedKind {
			return s.Session // one run reads several questions
		}
		return s.Session + s.RowID
	}
	before := map[string]bool{}
	for _, s := range l.stages {
		if name(s) == name(of) {
			break
		}
		if s.Stage == store.StageQueued && s.MachineID == of.MachineID {
			before[name(s)] = true
		}
	}
	return len(before)
}

// work makes runs of the stages of one plan or request, oldest first. name is what to call the thing a run is about, ""
// for one that's gone.
func (l liveWork) work(stages []store.RunStage, name func(store.RunStage) string) []PageWork {
	type key struct{ row, session string }
	out, at := []PageWork{}, map[key]int{}
	for _, s := range stages {
		k := key{s.RowID, s.Session}
		i, ok := at[k]
		if !ok {
			task := name(s)
			if task == "" {
				continue
			}
			i, at[k] = len(out), len(out)
			out = append(out, PageWork{Task: task, Kind: s.Kind, Live: l.has(s.RowID, s.Session), Stages: []PageStage{}, row: s.RowID, session: s.Session, batch: s.Batch})
		}
		w := &out[i]
		p := PageStage{
			Stage: s.Stage, Model: s.Model, Effort: s.Effort, StartedAt: s.StartedAt.UTC().Format(time.RFC3339Nano),
			EndedAt: s.EndedAt, Outcome: s.Outcome, Note: s.Note,
		}
		if p.EndedAt == "" && !w.Live {
			p.Outcome, p.EndedAt = store.StageLost, p.StartedAt // its server went away, nobody knows when
		}
		if p.EndedAt == "" && s.Stage == store.StageQueued {
			w.Ahead = l.ahead(s)
		}
		w.Stages = append(w.Stages, p)
	}
	for i := range out {
		out[i].Review, out[i].Why = reviewOf(out[i].Stages)
	}
	return out
}

// reviewOf is what came of the reviewer's look at what the agent wrote last.
func reviewOf(stages []PageStage) (review, why string) {
	rewritten := false
	for _, s := range stages {
		switch {
		case s.Stage == store.StageDrafting:
			review, why, rewritten = "", "", false // it was asked again, as what it went by had changed
		case s.Stage == store.StageRewriting && s.Outcome == store.StageDone && review == reviewFlagged:
			review, rewritten = reviewRewritten, true // of questions read together, only those with a problem are rewritten
		case s.Stage != store.StageChecking:
		case s.Outcome == store.StagePassed && !rewritten:
			review, why = reviewPassed, ""
		case s.Outcome == store.StageFlagged:
			review, why = reviewFlagged, s.Note
		case s.Outcome == store.StageFailed && !rewritten:
			review, why = reviewFailed, s.Note
		}
	}
	return review, why
}

// planWork is the runs on a plan's questions and actions, oldest first, and what's filed and waits for one.
func (c Config) planWork(ctx context.Context, tx *store.Tx, doc plan.Document) ([]PageWork, error) {
	l, err := c.liveWork(ctx, tx)
	if err != nil {
		return nil, err
	}
	stages, err := tx.PlanRunStages(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, b := range doc.Blockers {
		names[b.ID] = b.Slug
	}
	out := l.work(stages, func(s store.RunStage) string { return names[s.RowID] })
	if err := firstTitles(ctx, tx, doc, out); err != nil {
		return nil, err
	}
	return l.withFiled(out, func(f store.Filed) bool { return f.PlanID == doc.Plan.ID }), nil
}

// firstTitles fills in what the filed ones that were rewritten were first called.
func firstTitles(ctx context.Context, tx *store.Tx, doc plan.Document, runs []PageWork) error {
	ids := []string{}
	for _, w := range runs {
		if w.Kind == filedKind && slices.ContainsFunc(w.Stages, func(s PageStage) bool { return s.Stage == store.StageRewriting && s.Outcome == store.StageDone }) {
			ids = append(ids, w.row)
		}
	}
	first, err := tx.FirstTitles(ctx, doc.Plan.ID, ids)
	if err != nil {
		return err
	}
	for i := range runs {
		for _, b := range doc.Blockers {
			if b.ID == runs[i].row && runs[i].Kind == filedKind && first[b.ID] != b.Title {
				runs[i].First = first[b.ID]
			}
		}
	}
	return nil
}

// withFiled puts right what's said of the filed ones that of picks: a live run on one that the user has by now isn't
// shown, and one that no server has taken yet is.
func (l liveWork) withFiled(runs []PageWork, of func(store.Filed) bool) []PageWork {
	runs = slices.DeleteFunc(runs, func(w PageWork) bool {
		_, waits := l.filed[w.row]
		return w.Kind == filedKind && w.Live && !waits
	})
	ids := []string{}
	for id, f := range l.filed {
		if of(f) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids) // as they were filed
	for _, id := range ids {
		f := l.filed[id]
		i := slices.IndexFunc(runs, func(w PageWork) bool { return w.Live && w.row == id })
		if i < 0 {
			i = len(runs)
			runs = append(runs, PageWork{Task: f.Slug, Kind: filedKind, Live: true, Stages: []PageStage{}, row: id})
		}
		runs[i].Until = f.Limit.UTC().Format(time.RFC3339Nano)
	}
	return runs
}

// filedWork is the questions and actions that are read before the user is asked, by their plan's ID, for the Blockers page. Each
// has only the stage it's in.
func (c Config) filedWork(ctx context.Context, tx *store.Tx) (map[string][]PageWork, error) {
	l, err := c.liveWork(ctx, tx)
	if err != nil {
		return nil, err
	}
	out := map[string][]PageWork{}
	for _, f := range l.filed {
		if out[f.PlanID] != nil {
			continue
		}
		of := func(o store.Filed) bool { return o.PlanID == f.PlanID }
		stages := slices.DeleteFunc(slices.Clone(l.stages), func(s store.RunStage) bool { return s.Kind != filedKind || !of(l.filed[s.RowID]) })
		out[f.PlanID] = c.Agents.inLine(l.withFiled(l.work(stages, func(s store.RunStage) string { return l.filed[s.RowID].Slug }), of))
	}
	return out, nil
}

// live are the runs that go on.
func live(runs []PageWork) []PageWork {
	return slices.DeleteFunc(slices.Clone(runs), func(w PageWork) bool { return !w.Live })
}

// batchOf is the batch that agents work on, or the last one when they're done. It's nil when nothing was submitted. order
// is the plan's questions and actions, by ID.
func batchOf(runs []PageWork, order []string) *PageBatch {
	last := "" // the batch sent last
	on := map[string]bool{}
	newest := map[string]PageWork{}
	for _, w := range runs {
		if w.Kind == filedKind || w.batch == "" || len(w.Stages) == 0 {
			continue
		}
		last, newest[w.row] = w.batch, w
	}
	for _, w := range newest {
		if w.Live {
			on[w.batch] = true
		}
	}
	if last == "" {
		return nil
	}
	if len(on) == 0 {
		on[last] = true
	}
	b := &PageBatch{Items: []BatchItem{}}
	ended, going := "", false
	for _, id := range order {
		w, ok := newest[id]
		if !ok || !on[w.batch] {
			continue
		}
		end := w.Stages[len(w.Stages)-1]
		if at := w.Stages[0].StartedAt; b.SentAt == "" || earlier(at, b.SentAt) {
			b.SentAt = at
		}
		if earlier(ended, end.EndedAt) {
			ended = end.EndedAt
		}
		going = going || w.Live
		b.Items = append(b.Items, BatchItem{w.Task, itemState(w, end), w.Review})
	}
	if len(b.Items) == 0 {
		return nil
	}
	if !going {
		b.EndedAt = ended
	}
	return b
}

// itemState is where a run is, end being its last stage.
func itemState(w PageWork, end PageStage) string {
	switch {
	case w.Live:
		return end.Stage
	case end.Outcome == store.StageFailed:
		return itemFailed
	case end.Outcome == store.StageStopped, end.Outcome == store.StageLost:
		return itemStopped
	case end.Outcome == store.StageChanged:
		return itemChanged
	}
	return itemReady
}

// withReplies are the runs that ended, each with the comment it left: the first that an agent of gad's wrote on the thing
// while the run went on. Only one run at a time is on a thing. A run that a reply of replies isn't of has none.
func withReplies(runs []PageWork, replies map[string][]posted) []PageWork {
	out := []PageWork{}
	for _, w := range runs {
		if w.Live || len(w.Stages) == 0 {
			continue
		}
		from, to := w.Stages[0].StartedAt, w.Stages[len(w.Stages)-1].EndedAt
		for _, r := range replies[w.row] {
			if !earlier(r.at, from) && !earlier(to, r.at) {
				w.Reply = r.id
				break
			}
		}
		out = append(out, w)
	}
	return out
}

// requestWork is the runs on a request, oldest first.
func (c Config) requestWork(ctx context.Context, tx *store.Tx, id string) ([]PageWork, error) {
	l, err := c.liveWork(ctx, tx)
	if err != nil {
		return nil, err
	}
	stages, err := tx.RowRunStages(ctx, store.RunRequest, id)
	if err != nil {
		return nil, err
	}
	return l.work(stages, func(s store.RunStage) string { return s.Kind }), nil
}

// requestReplies are the replies of gad's agents to the user's messages on a request, oldest first, by its ID.
func requestReplies(ctx context.Context, tx *store.Tx, id string) (map[string][]posted, error) {
	comments, err := tx.RequestComments(ctx, id)
	if err != nil {
		return nil, err
	}
	out := map[string][]posted{}
	for _, x := range comments {
		if x.Actor == "agent" && !x.Kind.Entry() {
			out[id] = append(out[id], posted{x.ID, x.CreatedAt})
		}
	}
	return out, nil
}

// posted is a comment that an agent of gad's left, and when.
type posted struct{ id, at string }

// earlier compares two saved times. One that isn't a time is earlier than any other.
func earlier(a, b string) bool {
	x, _ := time.Parse(time.RFC3339Nano, a) //nolint:errcheck // the zero time
	y, _ := time.Parse(time.RFC3339Nano, b) //nolint:errcheck // the zero time
	return x.Before(y)
}

// planReplies are the replies of gad's agents on a plan's page, oldest first, by the question's or action's ID.
func planReplies(doc plan.Document, page mdplan.Page) map[string][]posted {
	out := map[string][]posted{}
	page.Threads(doc, func(id string, replies *[]mdplan.PageComment) {
		var walk func(cs []mdplan.PageComment)
		walk = func(cs []mdplan.PageComment) {
			for _, x := range cs {
				if x.StartedAt != "" && x.Entry == nil {
					out[id] = append(out[id], posted{x.ID, x.CreatedAt})
				}
				walk(x.Replies)
			}
		}
		walk(*replies)
		slices.SortStableFunc(out[id], func(a, b posted) int {
			if earlier(a.at, b.at) {
				return -1
			}
			return 1
		})
	})
	// A run that replaced its question left its reply on the new one.
	for i := range doc.Blockers {
		for _, old := range replacedBy(doc, &doc.Blockers[i]) {
			out[old.ID] = append(out[old.ID], out[doc.Blockers[i].ID]...)
		}
	}
	return out
}

// on reports whether a run is the one that a thing's run of a session and kind is.
func (r *run) on(session, kind, rowID string) bool {
	return r.session() == session && (r.id == rowID || kind == filedKind) // one run reads several filed questions
}

// isOn reports whether this server has the live run that a stage is of.
func (a *Agents) isOn(s store.RunStage) bool {
	if a == nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.runs {
		if r.live() && r.on(s.Session, s.Kind, s.RowID) {
			return true
		}
	}
	return false
}

// inLine puts right how many runs wait before each one that this server has in its queue, which also has what the
// database doesn't: a request's runs.
func (a *Agents) inLine(runs []PageWork) []PageWork {
	if a == nil {
		return runs
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, w := range runs {
		if at := slices.IndexFunc(a.queue, func(r *run) bool { return r.on(w.session, w.Kind, w.row) }); at >= 0 {
			runs[i].Ahead = at
		}
	}
	return runs
}

// getBlockersWork is GET /api/blockers/work: the questions and actions of each plan, by slug, that are read before the user is
// asked, which the Blockers page asks every few seconds while there are some.
func (c Config) getBlockersWork(w http.ResponseWriter, r *http.Request) {
	plans, err := c.Store.List(r.Context())
	out := map[string][]PageWork{}
	if err == nil {
		err = c.Store.View(r.Context(), func(tx *store.Tx) error {
			work, err := c.filedWork(r.Context(), tx)
			for _, p := range plans {
				if len(work[p.ID]) > 0 && p.Status.Worked() {
					out[p.Slug] = work[p.ID]
				}
			}
			return err
		})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, map[string]any{"work": out})
}

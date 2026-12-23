package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The blockers commands' work on the database.

// blockerFields are the keys a blocker item may have: a stored blocker's fields, as `blockers get`
// prints them, and review, which closes an answered question or action, or with "outcome": null asks it again.
// blockerReadOnly's fields are read-only: sent back as printed, they're ignored, and changed, refused.
var blockerFields = []string{
	"id", "plan_id", "task_id", "blocking_task_id", "slug", "title", "kind", "body", "relevant_files", "holds", "waits_on",
	"outcome", "resolved_at", "priority", "blocking_task_ref", "blocking_task_status", "created_at", "updated_at", "open", "task_ref",
	"status", "step", "review", "replaces", "why", "user_asked",
}

// reply is a question or action as an item left it, for what's written once its plan is saved: its status, and the
// review's comment.
type reply struct {
	planID, id      string
	outcome         *string       // the user's reply that a review is about; nil with no review
	verdict, review string        // "" with no review
	state, step     string        // the status and step to set; "" to leave them to the store
	theirs          *plan.Blocker // as the user left it, when they replied from a shell
	was             plan.Blocker  // as it was before, with theirs: what finds the answer comment to replace
}

// BlockerBatch applies blocker items to the plans they touch, in one transaction.
type BlockerBatch struct {
	RefPlans
	in        BulkInput
	newID     func() string
	claims    []claim
	resolved  []string       // blockers this batch resolved: each gets a Work Log entry
	removed   []plan.Blocker // blockers this batch deleted
	replies   []reply        // questions and actions whose outcome this batch changed or reviewed
	person    bool           // run by the user, not an agent
	filing    bool           // its items are new blockers
	replacing []replaced     // see replacement
}

// NewBlockerBatch starts a batch of blocker items in tx. newID makes the IDs of what it adds; person says the user runs
// it, not an agent.
func NewBlockerBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string, person bool) *BlockerBatch {
	return &BlockerBatch{RefPlans: RefPlans{Ctx: ctx, Tx: tx, Docs: map[string]*plan.Document{}}, in: in, newID: newID, person: person}
}

// blocker returns the batch's copy of the plan holding a stored blocker, and its index there.
func (b *BlockerBatch) blocker(id string) (*plan.Document, int, error) {
	pid, err := b.Tx.BlockerPlanID(b.Ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.Plan(pid); err == nil {
			for i, x := range d.Blockers {
				if x.ID == id {
					return d, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("blocker not found: %s", id)
	}
	return nil, -1, err
}

// StoredNow returns a blocker as it's stored now (before this batch's edits are saved).
func (b *BlockerBatch) StoredNow(id string) (plan.StoredBlocker, error) {
	pid, err := b.Tx.BlockerPlanID(b.Ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredBlocker{}, fmt.Errorf("blocker not found: %s", id)
	}
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	doc, err := LoadPlan(b.Ctx, b.Tx, pid)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	bs, err := StoredBlockers(b.Ctx, b.Tx, doc)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	for _, x := range bs {
		if x.ID == id {
			return x, nil
		}
	}
	return plan.StoredBlocker{}, fmt.Errorf("blocker not found: %s", id)
}

func (b *BlockerBatch) lookupID(i int) (string, error) {
	id := b.in.IDs[i]
	if !b.in.Args && !plan.ValidID(id) {
		return "", BadID(id)
	}
	return id, nil
}

func (b *BlockerBatch) backstop(i int, op string) error {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return CheckItemSchema(obj, "blockers", op)
}

// Create adds item i as a new blocker on its task's plan, and returns its ID.
func (b *BlockerBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(blockerFields...); err != nil {
		return "", err
	}
	kind, ok, err := obj.Str("kind")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("kind is required")
	}
	onUser := plan.BlockerKind(kind).OnUser()
	field := "task_id"
	var taskID string
	if onUser {
		field = "holds"
		held, _, err := obj.List("holds")
		if err != nil {
			return "", err
		}
		if _, ok := obj["task_id"]; ok && string(obj["task_id"]) != "null" {
			return "", fmt.Errorf("a %s blocker takes no task_id: list the tasks that wait on it in holds", kind)
		}
		if len(held) > 0 {
			taskID = held[0]
		}
	} else if _, ok := obj["task_id"]; !ok {
		return "", errors.New("task_id is required")
	} else if taskID, _, err = obj.Str("task_id"); err != nil {
		return "", err
	}
	var doc *plan.Document
	pid, named, err := obj.Str("plan_id")
	if old, ok, oerr := obj.Str("replaces"); err == nil && oerr == nil && ok && !named && onUser {
		pid, err = b.Tx.BlockerPlanID(b.Ctx, old) // a replacement goes where the old one is
		named = true
	}
	switch {
	case err != nil:
		return "", err
	case onUser && named: // it can hold up tasks of other plans too, or none
		doc, err = b.Plan(pid)
	case onUser && taskID == "":
		return "", errors.New("give holds (the tasks that wait on it), or plan_id")
	default:
		doc, _, err = b.TaskOf(field, taskID)
	}
	if err != nil {
		return "", err
	}
	if named && pid != doc.Plan.ID {
		return "", fmt.Errorf("plan_id %s is not the plan of task_id %s (%s)", pid, taskID, doc.Plan.ID)
	}
	bl := plan.Blocker{PlanID: doc.Plan.ID, Kind: plan.BlockerKind(kind)}
	if !onUser {
		bl.TaskID = plan.NullID(taskID)
	}
	if id, ok, err := obj.Str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", BadID(id)
		}
		if _, err := b.Tx.BlockerPlanID(b.Ctx, id); err == nil {
			return "", fmt.Errorf("blocker %s already exists; to change it: gad blockers update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		bl.ID = id
	} else {
		bl.ID = b.newID()
	}
	if _, ok := obj["review"]; ok {
		return "", errors.New("review is for blockers update: add the blocker first")
	}
	if obj, err = b.replacement(obj, doc, &bl); err != nil {
		return "", err
	}
	if _, err := b.apply(obj, doc, &bl); err != nil {
		return "", err
	}
	// So is where a reply stood: delete output mustn't send one that the user hadn't sent.
	if bl.Replied() {
		status, _, err := obj.Str("status")
		if err != nil {
			return "", err
		}
		step, _, err := obj.Nullable("step")
		if err != nil {
			return "", err
		}
		switch {
		case status == store.StatusReady:
			b.replies = append(b.replies, reply{planID: bl.PlanID, id: bl.ID, state: store.StatusReady})
		case status == store.StatusOpen && step != nil && *step == store.StepFailed:
			b.replies = append(b.replies, reply{planID: bl.PlanID, id: bl.ID, state: store.StatusOpen, step: store.StepFailed})
		}
	}
	// A number is kept, so that delete output restores the blocker under the one it had.
	if slug, _, err := obj.Str("slug"); err != nil {
		return "", err
	} else if onUser {
		bl.Slug = slug
	}
	if err := b.backstop(i, OpCreate); err != nil {
		return "", err
	}
	doc.Blockers = append(doc.Blockers, bl)
	if err := b.setWaits(obj, doc, bl); err != nil {
		return "", err
	}
	return bl.ID, doc.Validate()
}

// Update applies item i's fields to its stored blocker. id, plan_id, slug and created_at may only
// be sent equal to the stored value.
func (b *BlockerBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(blockerFields...); err != nil {
		return err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.blocker(id)
	if err != nil {
		return err
	}
	bl := &doc.Blockers[k]
	st, err := b.stamps(doc.Plan.ID, id)
	if err != nil {
		return err
	}
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &bl.ID}, {"plan_id", &bl.PlanID}, {"slug", &bl.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.Unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	if err := b.readOnly(obj, id); err != nil {
		return err
	}
	if err := b.asked(obj, bl.PlanID, id); err != nil {
		return err
	}
	if _, ok := obj["replaces"]; ok {
		return errors.New("replaces is for blockers create")
	}
	_, read := obj["updated_at"]
	sentBack, before := bl.SentBack(), *bl
	resolved, err := b.apply(obj, doc, bl)
	if err != nil {
		return err
	}
	if err := b.reply(obj, doc, before, *bl); err != nil {
		return err
	}
	if sentBack && !read && bl.ResolvedAt == nil && !bl.SentBack() && !b.person {
		return errors.New("the user sent this question back, so asking it again needs the updated_at that you read: without it, you could overwrite what someone else made of it since")
	}
	if resolved {
		b.resolved = append(b.resolved, id)
	}
	if err := b.setWaits(obj, doc, *bl); err != nil {
		return err
	}
	if err := b.backstop(i, OpUpdate); err != nil {
		return err
	}
	return doc.Validate()
}

// blockerReadOnly are the fields gad works out for a blocker, which blockers get prints and an update doesn't take.
var blockerReadOnly = []string{"status", "step", "open", "task_ref", "blocking_task_ref", "blocking_task_status"}

// readOnly refuses blockerReadOnly fields sent with other values than the stored blocker's. {"status": "done"} would
// otherwise do nothing: outcome and review close a blocker.
func (b *BlockerBatch) readOnly(obj Object, id string) error {
	if !slices.ContainsFunc(blockerReadOnly, func(k string) bool { _, ok := obj[k]; return ok }) {
		return nil
	}
	printed, err := b.StoredNow(id)
	if err != nil {
		return err
	}
	return obj.ReadOnly(printed, blockerReadOnly...)
}

// Remove deletes item i's stored blocker and returns it as it was.
func (b *BlockerBatch) Remove(i int) (plan.StoredBlocker, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(blockerFields...); err != nil {
		return plan.StoredBlocker{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	was, err := b.StoredNow(id)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	doc, k, err := b.blocker(id)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	if err := CheckStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredBlocker{}, err
	}
	for _, f := range []struct{ key, stored string }{{"plan_id", was.PlanID}, {"task_id", string(was.TaskID)}} {
		if got, ok, err := obj.Str(f.key); err != nil {
			return plan.StoredBlocker{}, err
		} else if ok && got != f.stored {
			return plan.StoredBlocker{}, fmt.Errorf("%s %s doesn't match the stored blocker's %s", f.key, got, f.stored)
		}
	}
	if err := b.backstop(i, OpDelete); err != nil {
		return plan.StoredBlocker{}, err
	}
	b.removed = append(b.removed, doc.Blockers[k])
	doc.Blockers = slices.Delete(doc.Blockers, k, k+1)
	doc.Waits = slices.DeleteFunc(doc.Waits, func(w plan.Wait) bool { return w.Waiting() == id || w.On() == id })
	return was, nil
}

func (b *BlockerBatch) stamps(planID, id string) (store.Stamps, error) {
	m, err := b.Tx.BlockerStamps(b.Ctx, planID)
	return m[id], err
}

// apply sets the fields obj gives on bl. Sending an outcome to a blocker that isn't resolved resolves
// it now; resolved_at: null opens it again (and drops the outcome). It reports whether bl went
// from open to resolved.
func (b *BlockerBatch) apply(obj Object, doc *plan.Document, bl *plan.Blocker) (bool, error) {
	wasResolved, storedOutcome, storedResolved := bl.ResolvedAt != nil, bl.Outcome, bl.ResolvedAt
	if v, ok, err := obj.Nullable("task_id"); err != nil {
		return false, err
	} else if ok && v != nil && *v != string(bl.TaskID) {
		if TaskSlugIn(*doc, *v) == "" {
			return false, fmt.Errorf("task_id %s is not a task of plan %s (a blocker can move only within its plan)", *v, doc.Plan.ID)
		}
		bl.TaskID = plan.NullID(*v)
	}
	if v, ok, err := obj.Nullable("blocking_task_id"); err != nil {
		return false, err
	} else if ok {
		bl.BlockingTaskID, bl.BlockingTaskRef = "", nil
		if v != nil {
			if _, _, err := b.TaskOf("blocking_task_id", *v); err != nil {
				return false, err
			}
			bl.BlockingTaskID = plan.NullID(*v)
		}
	}
	if v, ok, err := obj.Str("title"); err != nil {
		return false, err
	} else if ok {
		bl.Title = v
	}
	if v, ok, err := obj.Str("kind"); err != nil {
		return false, err
	} else if ok {
		if !plan.BlockerKind(v).Valid() {
			return false, BadKind(plan.BlockerKinds, v)
		}
		if k := plan.BlockerKind(v); k.OnUser() != bl.Kind.OnUser() && bl.Kind != "" {
			return false, fmt.Errorf("kind can't change from %s to %s: delete it and add it again", bl.Kind, v)
		}
		bl.Kind = plan.BlockerKind(v)
	}
	if v, ok, err := obj.Str("priority"); err != nil {
		return false, err
	} else if ok {
		if !plan.Priority(v).Valid() {
			return false, fmt.Errorf("priority %q: want %s", v, plan.PriorityNames)
		}
		bl.Priority = plan.Priority(v)
	}
	for _, f := range []struct {
		key string
		dst **string
	}{{"body", &bl.Body}, {"relevant_files", &bl.RelevantFiles}, {"outcome", &bl.Outcome}, {"resolved_at", &bl.ResolvedAt}} {
		if v, ok, err := obj.Nullable(f.key); err != nil {
			return false, err
		} else if ok {
			*f.dst = v
		}
	}
	// A question's or action's new outcome is the user's reply: it stays open until a review closes it, unless the resolved_at that's sent with it is new. "Dropped:" closes it, since nobody needs it anymore.
	// Anything else is resolved by its outcome. resolved_at: null with no new outcome opens it again.
	_, hasResolved := obj["resolved_at"]
	_, hasOutcome := obj["outcome"]
	outcomeChanged := !eqStr(bl.Outcome, storedOutcome)
	resolveNow := func() {
		if bl.ResolvedAt == nil {
			now := b.Tx.Now()
			bl.ResolvedAt = &now
		}
	}
	switch {
	case bl.Outcome != nil && plan.SendsBack(bl.Kind, *bl.Outcome):
		bl.ResolvedAt = nil
	case bl.Kind.OnUser() && outcomeChanged && bl.Outcome != nil:
		if strings.HasPrefix(*bl.Outcome, plan.MarkDropped) {
			resolveNow()
		} else if eqStr(bl.ResolvedAt, storedResolved) {
			bl.ResolvedAt = nil
		}
	case outcomeChanged && bl.Outcome != nil:
		resolveNow()
	case hasResolved && bl.ResolvedAt == nil && (wasResolved || !hasOutcome):
		bl.Outcome = nil
	}
	if bl.Kind.OnUser() && outcomeChanged && bl.Outcome != nil && strings.TrimSpace(*bl.Outcome) == "" {
		return false, errors.New("outcome is blank: give the reply, or null for none")
	}
	review, _, err := obj.Str("review")
	if err != nil {
		return false, err
	}
	switch review = strings.TrimSpace(review); {
	case review == "":
		if _, ok := obj["review"]; ok {
			return false, errors.New("review is empty: say what you checked")
		}
	case !bl.Kind.OnUser():
		return false, fmt.Errorf("a %s blocker has no review: its outcome resolves it", bl.Kind)
	case wasResolved && !outcomeChanged:
		return false, errors.New("it's closed already")
	case bl.Outcome == nil && storedOutcome == nil:
		return false, errors.New("there's nothing to review: it has no answer")
	case bl.Outcome == nil && plan.SendsBack(bl.Kind, *storedOutcome):
		return false, errors.New("the user sent it back: do what they asked, reply with gad comments create, and send {\"outcome\": null} without a review")
	case bl.Outcome != nil && plan.SendsBack(bl.Kind, *bl.Outcome):
		return false, errors.New("the user sent it back, which isn't an answer to close: do what they asked, then send {\"outcome\": null}")
	case bl.Outcome != nil:
		resolveNow()
	}
	return !wasResolved && bl.ResolvedAt != nil, nil
}

// reply notes what Finish writes for a question or action whose outcome an update changed or reviewed.
func (b *BlockerBatch) reply(obj Object, doc *plan.Document, before, after plan.Blocker) error {
	if !after.Kind.OnUser() {
		return nil
	}
	review, _, err := obj.Str("review")
	if err != nil {
		return err
	}
	changed := !eqStr(before.Outcome, after.Outcome)
	r := reply{planID: doc.Plan.ID, id: after.ID, review: strings.TrimSpace(review)}
	// Their reply from a shell goes in the thread as the page's does (store.Tx.RecordAnswer): the thread keeps who said
	// it, which is what queues it for a listener (gad inbox wait), and what lets an agent replace the question or let it
	// go after their "Request changes:" or "Other:" (store.Tx.mayLetGo). An answer taken back takes back its comment.
	if b.person && changed {
		r.theirs, r.was = &after, before
	}
	switch {
	case after.ResolvedAt != nil:
	case after.Outcome == nil:
		r.state = store.StatusOpen
	case changed:
		r.state = store.StatusReview
	}
	if r.review != "" {
		r.outcome, r.verdict = after.Outcome, plan.VerdictFine
		if after.Outcome == nil { // asked again, with what's wrong
			r.outcome, r.verdict = before.Outcome, plan.VerdictConcern
		}
	} else if changed && after.ResolvedAt == nil && after.Outcome != nil && !after.SentBack() {
		b.Tx.Warn("%s %s: recorded. Its tasks wait until it's reviewed: check it, then gad blockers update %s:%s '{\"review\": \"what you checked\"}'",
			doc.Plan.Slug, after.Slug, doc.Plan.Slug, after.Slug)
	}
	if r.state != "" || r.review != "" || r.theirs != nil {
		b.replies = append(b.replies, r)
	}
	return nil
}

// replaced is a question or action that a new one takes the place of, once the new one is saved and has its number.
type replaced struct{ planID, old, next, why string }

// replacement reads what a new blocker replaces, and gives it the old one's relevant files when it has none of its own.
func (b *BlockerBatch) replacement(obj Object, doc *plan.Document, bl *plan.Blocker) (Object, error) {
	old, ok, err := obj.Str("replaces")
	if err != nil {
		return obj, err
	}
	why, _, err := obj.Str("why")
	if err != nil {
		return obj, err
	}
	why = strings.TrimSpace(why)
	if !ok {
		if why != "" || obj["user_asked"] != nil {
			return obj, errors.New("why and user_asked are for a new blocker that replaces one: give replaces")
		}
		return obj, nil
	}
	if why == "" || !bl.Kind.OnUser() {
		return obj, errors.New("replaces is for a user_question or user_action, with why the old one is no longer right")
	}
	i := slices.IndexFunc(doc.Blockers, func(x plan.Blocker) bool { return x.ID == old })
	if i < 0 {
		return obj, fmt.Errorf("replaces: no question or action %s in plan %s", old, doc.Plan.Slug)
	}
	if _, ok := obj["relevant_files"]; !ok {
		bl.RelevantFiles = doc.Blockers[i].RelevantFiles
	}
	if err := b.asked(obj, doc.Plan.ID, old); err != nil {
		return obj, err
	}
	b.replacing = append(b.replacing, replaced{doc.Plan.ID, old, bl.ID, why})
	return obj, nil
}

// asked lets this call drop, replace or free blocker id of plan planID, when user_asked quotes what the user wrote on
// it (store.Quotes, as the page's check does). One the user hasn't written on needs no quote, but an empty one is refused.
func (b *BlockerBatch) asked(obj Object, planID, id string) error {
	said, ok, err := obj.Str("user_asked")
	if err != nil || !ok {
		return err
	}
	if strings.TrimSpace(said) == "" {
		return errors.New("user_asked is empty: give the user's words")
	}
	cs, err := b.Tx.Comments(b.Ctx, planID)
	if err != nil {
		return err
	}
	var theirs []string
	for _, c := range cs {
		if string(c.BlockerID) == id && (c.Kind == plan.CommentAnswer || c.Kind == plan.CommentSendBack || store.Theirs(c)) {
			theirs = append(theirs, c.Body)
		}
	}
	// What they saved as the outcome, a note or "Dropped: ...", counts as theirs when it's an outcome the gate takes (mayLetGo).
	if doc, err := b.Plan(planID); err == nil {
		if i := slices.IndexFunc(doc.Blockers, func(x plan.Blocker) bool { return x.ID == id }); i >= 0 && doc.Blockers[i].Outcome != nil && *doc.Blockers[i].Outcome != "" {
			theirs = append(theirs, *doc.Blockers[i].Outcome)
		}
	}
	if len(theirs) > 0 && !store.Quotes(said, theirs) {
		return errors.New("user_asked must quote the user's own words from the thread, at least two words, as they wrote them: read it with gad comments list")
	}
	b.Tx.AllowBlockerChange(id)
	return nil
}

// KindOnUser is --kind for every kind that waits on the user.
const KindOnUser = "user"

// setWaits makes the tasks that a user blocker holds up, and what it waits on, those of obj's holds and waits_on. One
// that isn't given stays as it is. A wait is in the plan of what waits, which can be another one.
func (b *BlockerBatch) setWaits(obj Object, doc *plan.Document, bl plan.Blocker) error {
	holds, hasHolds, err := obj.List("holds")
	if err != nil {
		return err
	}
	on, hasOn, err := obj.List("waits_on")
	if err != nil {
		return err
	}
	if !bl.Kind.OnUser() {
		if hasHolds || hasOn {
			return fmt.Errorf("a %s blocker has no holds or waits_on: it's on one task, task_id", bl.Kind)
		}
		return nil
	}
	if hasHolds {
		held, err := b.Tx.HeldTasks(b.Ctx, bl.ID)
		if err != nil {
			return err
		}
		for _, pid := range held {
			if _, err := b.Plan(pid); err != nil {
				return err
			}
		}
		want := map[string]*plan.Document{}
		for _, id := range holds {
			if want[id], _, err = b.TaskOf("holds", id); err != nil {
				return err
			}
		}
		for _, d := range b.Docs {
			d.Waits = slices.DeleteFunc(d.Waits, func(w plan.Wait) bool {
				if string(w.BlockingBlockerID) != bl.ID || w.TaskID == "" {
					return false
				}
				_, stays := want[string(w.TaskID)]
				delete(want, string(w.TaskID))
				return !stays
			})
		}
		for _, id := range holds {
			if d, ok := want[id]; ok {
				d.Waits = append(d.Waits, plan.Wait{ID: plan.WaitID(id, bl.ID), PlanID: d.Plan.ID, TaskID: plan.NullID(id), BlockingBlockerID: plan.NullID(bl.ID)})
				delete(want, id)
			}
		}
	}
	if hasOn {
		doc.Waits = slices.DeleteFunc(doc.Waits, func(w plan.Wait) bool {
			if string(w.BlockerID) != bl.ID {
				return false
			}
			i := slices.Index(on, w.On())
			if i >= 0 {
				on = slices.Delete(slices.Clone(on), i, i+1)
			}
			return i < 0
		})
		for _, id := range on {
			w := plan.Wait{ID: plan.WaitID(bl.ID, id), PlanID: doc.Plan.ID, BlockerID: plan.NullID(bl.ID)}
			if _, _, err := b.TaskOf("waits_on", id); err == nil {
				w.BlockingTaskID = plan.NullID(id)
			} else if _, _, err := b.blocker(id); err == nil {
				w.BlockingBlockerID = plan.NullID(id)
			} else {
				return fmt.Errorf("waits_on %s is not a stored task or blocker", id)
			}
			doc.Waits = append(doc.Waits, w)
		}
	}
	return nil
}

// Finish checks slugs given on create, saves each touched plan once (the store's 🚫 sync runs
// there), then adds a Work Log entry for each blocker resolved, warns about tasks a delete leaves
// 🚫 with no open blocker, and returns the blockers with the given IDs as stored.
func (b *BlockerBatch) Finish(ids []string) ([]plan.StoredBlocker, error) {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.Docs[cl.planID]
		var slug string
		for _, x := range doc.Blockers {
			if x.ID == cl.taskID {
				slug = x.Slug
			}
		}
		for _, x := range doc.Blockers {
			if x.Slug == slug && x.ID != cl.taskID {
				return nil, b.in.ItemErr(cl.item, fmt.Errorf("slug %s is taken by blocker %s", slug, x.ID))
			}
		}
	}
	// A task's wait on a task that's resolved by hand is deleted on save (a wait has no state of its own): print it
	// as it was given, resolved.
	ended := map[string]plan.StoredBlocker{}
	for _, id := range b.Order {
		if len(b.resolved) == 0 {
			break
		}
		bs, err := StoredBlockers(b.Ctx, b.Tx, *b.Docs[id])
		if err != nil {
			return nil, err
		}
		for _, x := range bs {
			if x.Kind == plan.BlockerTask && x.ResolvedAt != nil && slices.Contains(b.resolved, x.ID) {
				x.Open = false
				ended[x.ID] = x
			}
		}
	}
	for k, id := range b.Order {
		if k > 0 {
			// An earlier plan's save may have changed this one's statuses (resolving the question a task here waits on
			// unblocks it). A blocker item sets no task's status, so each is as the transaction has it now.
			if err := statusesNow(b.Ctx, b.Tx, b.Docs[id]); err != nil {
				return nil, err
			}
		}
		saved, err := b.Tx.SaveResolved(b.Ctx, *b.Docs[id], b.resolved, b.newID)
		if err != nil {
			return nil, err
		}
		*b.Docs[id] = saved
	}
	for _, r := range b.replies {
		if r.theirs != nil {
			by := plan.Comment{Actor: "user"}
			if err := b.Tx.RecordAnswer(b.Ctx, r.was, *r.theirs, by); err != nil {
				return nil, err
			}
		}
		if r.state != "" {
			if err := b.Tx.SetBlockerState(b.Ctx, r.id, r.state, r.step); err != nil {
				return nil, err
			}
		}
		if r.review != "" {
			if err := b.Tx.AddReview(b.Ctx, r.planID, r.id, *r.outcome, r.verdict, r.review); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range b.replacing {
		if err := b.Tx.ReplaceQuestion(b.Ctx, r.planID, r.old, r.next, r.why); err != nil {
			return nil, err
		}
	}
	if len(b.replacing) > 0 {
		for _, id := range b.Order {
			now, err := b.Tx.LoadByID(b.Ctx, id)
			if err != nil {
				return nil, err
			}
			*b.Docs[id] = now
		}
	}
	filed := map[string][]plan.Blocker{} // plan ID -> what this batch adds to it
	for i, id := range ids {
		_, body := b.in.Items[i]["body"]
		_, kind := b.in.Items[i]["kind"]
		if !body && !kind {
			continue
		}
		for _, d := range b.Docs {
			for _, x := range d.Blockers {
				if x.ID != id {
					continue
				}
				// One with a created_at is restored from delete output: the user was asked it before.
				_, restored := b.in.Items[i]["created_at"]
				if b.filing && !restored {
					if err := RefuseQuestion(b.Tx, *d, x); err != nil {
						return nil, b.in.ItemErr(i, err)
					}
				}
				WarnQuestion(b.Tx, *d, x)
				if b.filing && !restored {
					filed[d.Plan.ID] = append(filed[d.Plan.ID], x)
				}
			}
		}
	}
	for _, id := range b.Order {
		if err := HoldForReview(b.Ctx, b.Tx, b.Docs[id].Plan.Slug, filed[id]); err != nil {
			return nil, err
		}
	}
	for _, x := range b.removed {
		bad, err := b.Tx.InvalidBlocked(b.Ctx, x.PlanID)
		if err != nil {
			return nil, err
		}
		if slices.Contains(bad, string(x.TaskID)) {
			doc := b.Docs[x.PlanID]
			b.Tx.Warn("%s %s: stays 🚫 with no open blocker; set its status with gad tasks update", doc.Plan.Slug, TaskSlugIn(*doc, string(x.TaskID)))
		}
	}
	if ids == nil {
		return nil, nil
	}
	byID := map[string]plan.StoredBlocker{}
	for _, pid := range b.Order {
		bs, err := StoredBlockers(b.Ctx, b.Tx, *b.Docs[pid])
		if err != nil {
			return nil, err
		}
		for _, x := range bs {
			byID[x.ID] = x
		}
	}
	out := make([]plan.StoredBlocker, len(ids))
	for i, id := range ids {
		x, ok := byID[id]
		if !ok {
			x, ok = ended[id]
		}
		if !ok {
			return nil, fmt.Errorf("blocker %s missing after save", id)
		}
		out[i] = x
	}
	return out, nil
}

// BlockersListInput picks the blockers `gad blockers list` prints.
type BlockersListInput struct {
	PlanID string   // the plan; "" for every plan of Repos
	Repos  []string // with no PlanID: only plans of these repos; none for every repo
	Kind   string   // only this kind, or KindOnUser for every kind that waits on the user
	Open   bool     // only open blockers
	Task   string   // only the blockers on, or holding up, the task with this ID
}

// ListBlockers returns the blockers in picks, oldest first.
func ListBlockers(ctx context.Context, tx *store.Tx, _ Deps, in BlockersListInput) ([]plan.StoredBlocker, error) {
	ids := []string{in.PlanID}
	if in.PlanID == "" {
		var err error
		if ids, err = tx.PlanIDs(ctx, in.Repos...); err != nil {
			return nil, err
		}
	}
	var out []plan.StoredBlocker
	for _, pid := range ids {
		doc, err := LoadPlan(ctx, tx, pid)
		if err != nil {
			return nil, err
		}
		bs, err := StoredBlockers(ctx, tx, doc)
		if err != nil {
			return nil, err
		}
		for _, b := range bs {
			if (in.Kind == "" || string(b.Kind) == in.Kind || in.Kind == KindOnUser && b.Kind.OnUser()) && (!in.Open || b.Open) &&
				(in.Task == "" || string(b.TaskID) == in.Task || slices.Contains(b.Holds, in.Task)) {
				out = append(out, b)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b plan.StoredBlocker) int {
		return strings.Compare(a.CreatedAt+a.ID, b.CreatedAt+b.ID)
	})
	return out, nil
}

// IDsGetInput names the rows a get prints, in order.
type IDsGetInput struct{ IDs []string }

// GetBlockers returns the blockers with the given IDs, as stored.
func GetBlockers(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) ([]plan.StoredBlocker, error) {
	b := NewBlockerBatch(ctx, tx, BulkInput{}, nil, false)
	out := make([]plan.StoredBlocker, 0, len(in.IDs))
	for _, id := range in.IDs {
		sb, err := b.StoredNow(id)
		if err != nil {
			return nil, err
		}
		out = append(out, sb)
	}
	return out, nil
}

// CreateBlockers adds every item of b's input as a new blocker, and saves.
func CreateBlockers(b *BlockerBatch) ([]plan.StoredBlocker, error) {
	b.filing = true
	ids := make([]string, len(b.in.Items))
	for i := range b.in.Items {
		id, err := b.Create(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	return b.Finish(ids)
}

// UpdateBlockers applies every item of b's input to its stored blocker, and saves.
func UpdateBlockers(b *BlockerBatch) ([]plan.StoredBlocker, error) {
	for i := range b.in.Items {
		if err := b.Update(i); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	return b.Finish(b.in.IDs)
}

// DeleteBlockers deletes every item's blocker, saves, and returns them as they were.
func DeleteBlockers(b *BlockerBatch) ([]plan.StoredBlocker, error) {
	deleted := make([]plan.StoredBlocker, len(b.in.Items))
	for i := range b.in.Items {
		sb, err := b.Remove(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		deleted[i] = sb
	}
	if _, err := b.Finish(nil); err != nil {
		return nil, err
	}
	return deleted, nil
}

// statusesNow gives doc's tasks the statuses they have in tx now.
func statusesNow(ctx context.Context, tx *store.Tx, doc *plan.Document) error {
	cur, err := tx.LoadByID(ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	now := map[string]plan.Status{}
	for _, t := range cur.Tasks {
		now[t.ID] = t.Status
	}
	for i := range doc.Tasks {
		if s, ok := now[doc.Tasks[i].ID]; ok {
			doc.Tasks[i].Status = s
		}
	}
	return nil
}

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

// The links commands' work on the database.

// linkFields are the keys a link item may have: a stored link's fields, as `links get` prints
// them. from_ref and orphan are read-only, and so is to_ref for a stored target: sent back as printed,
// they're ignored, and changed, refused.
var linkFields = []string{
	"id", "plan_id", "from_task_id", "to_plan_id", "to_task_id", "slug", "title", "kind",
	"orphan", "to_ref", "created_at", "updated_at", "from_ref",
}

// StoredLinks returns a loaded plan's links as stored, in plan order.
func StoredLinks(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredLink, error) {
	stamps, err := tx.LinkStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredLink, len(doc.Links))
	for i, l := range doc.Links {
		from := doc.Plan.Slug
		if l.FromTaskID != "" {
			from = plan.TaskRef(from, TaskSlugIn(doc, string(l.FromTaskID)))
		}
		out[i] = plan.StoredLink{Link: l, CreatedAt: stamps[l.ID].CreatedAt, UpdatedAt: stamps[l.ID].UpdatedAt, FromRef: from}
	}
	return out, nil
}

// LinkBatch applies link items to the plans they touch, in one transaction.
type LinkBatch struct {
	RefPlans
	in     BulkInput
	newID  func() string
	claims []claim
}

// NewLinkBatch starts a batch of link items in tx; newID makes the IDs of what it adds.
func NewLinkBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string) *LinkBatch {
	return &LinkBatch{RefPlans: RefPlans{Ctx: ctx, Tx: tx, Docs: map[string]*plan.Document{}}, in: in, newID: newID}
}

func (b *LinkBatch) link(id string) (*plan.Document, int, error) {
	pid, err := b.Tx.LinkPlanID(b.Ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.Plan(pid); err == nil {
			for i, x := range d.Links {
				if x.ID == id {
					return d, i, nil
				}
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("link not found: %s", id)
	}
	return nil, -1, err
}

func (b *LinkBatch) StoredNow(id string) (plan.StoredLink, error) {
	pid, err := b.Tx.LinkPlanID(b.Ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredLink{}, fmt.Errorf("link not found: %s", id)
	}
	if err != nil {
		return plan.StoredLink{}, err
	}
	doc, err := LoadPlan(b.Ctx, b.Tx, pid)
	if err != nil {
		return plan.StoredLink{}, err
	}
	ls, err := StoredLinks(b.Ctx, b.Tx, doc)
	if err != nil {
		return plan.StoredLink{}, err
	}
	for _, x := range ls {
		if x.ID == id {
			return x, nil
		}
	}
	return plan.StoredLink{}, fmt.Errorf("link not found: %s", id)
}

func (b *LinkBatch) lookupID(i int) (string, error) {
	id := b.in.IDs[i]
	if !b.in.Args && !plan.ValidID(id) {
		return "", BadID(id)
	}
	return id, nil
}

func (b *LinkBatch) backstop(i int, op string) error {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return CheckItemSchema(obj, "links", op)
}

func (b *LinkBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(linkFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "kind"} {
		if _, ok := obj[f]; !ok {
			return "", fmt.Errorf("%s is required", f)
		}
	}
	planID, _, err := obj.Str("plan_id")
	if err != nil {
		return "", err
	}
	if !plan.ValidID(planID) {
		return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
	}
	doc, err := b.Plan(planID)
	if err != nil {
		return "", err
	}
	l := plan.Link{PlanID: planID}
	if id, ok, err := obj.Str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", BadID(id)
		}
		if _, err := b.Tx.LinkPlanID(b.Ctx, id); err == nil {
			return "", fmt.Errorf("link %s already exists; to change it: gad links update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		l.ID = id
	} else {
		l.ID = b.newID()
	}
	if err := b.apply(obj, doc, &l); err != nil {
		return "", err
	}
	if err := IgnoreSlug(obj); err != nil {
		return "", err
	}
	if err := b.backstop(i, OpCreate); err != nil {
		return "", err
	}
	doc.Links = append(doc.Links, l)
	return l.ID, doc.Validate()
}

func (b *LinkBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(linkFields...); err != nil {
		return err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.link(id)
	if err != nil {
		return err
	}
	l := &doc.Links[k]
	m, err := b.Tx.LinkStamps(b.Ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	st := m[id]
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &l.ID}, {"plan_id", &l.PlanID}, {"slug", &l.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.Unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	if err := b.readOnly(obj, id); err != nil {
		return err
	}
	before := *l
	if err := b.apply(obj, doc, l); err != nil {
		return err
	}
	// to_ref is only shown for a stored target: one still pointing where it did can't take new text.
	if !before.Orphan && !l.Orphan && l.ToTaskID == before.ToTaskID && l.ToPlanID == before.ToPlanID {
		if err := obj.ReadOnly(map[string]*string{"to_ref": before.ToRef}, "to_ref"); err != nil {
			return fmt.Errorf("%w; to point it elsewhere, give to_task_id or to_plan_id", err)
		}
	}
	if err := b.backstop(i, OpUpdate); err != nil {
		return err
	}
	return doc.Validate()
}

// readOnly refuses from_ref and orphan sent with other values than the stored link's: gad writes them from the
// link's ends. Update checks to_ref once it knows the link's target.
func (b *LinkBatch) readOnly(obj Object, id string) error {
	_, from := obj["from_ref"]
	_, orphan := obj["orphan"]
	if !from && !orphan {
		return nil
	}
	printed, err := b.StoredNow(id)
	if err != nil {
		return err
	}
	return obj.ReadOnly(printed, "from_ref", "orphan")
}

func (b *LinkBatch) Remove(i int) (plan.StoredLink, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(linkFields...); err != nil {
		return plan.StoredLink{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredLink{}, err
	}
	was, err := b.StoredNow(id)
	if err != nil {
		return plan.StoredLink{}, err
	}
	doc, k, err := b.link(id)
	if err != nil {
		return plan.StoredLink{}, err
	}
	if err := CheckStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredLink{}, err
	}
	if got, ok, err := obj.Str("plan_id"); err != nil {
		return plan.StoredLink{}, err
	} else if ok && got != was.PlanID {
		return plan.StoredLink{}, fmt.Errorf("plan_id %s doesn't match the stored link's %s", got, was.PlanID)
	}
	if err := b.backstop(i, OpDelete); err != nil {
		return plan.StoredLink{}, err
	}
	doc.Links = slices.Delete(doc.Links, k, k+1)
	return was, nil
}

// apply sets the fields obj gives on l. The target is to_task_id (in any plan; to_plan_id follows
// from it), to_plan_id alone, or, with neither, to_ref: text the store links when it names a
// stored plan or task ("plan-b", "plan-b:2.1"), and keeps as an orphan otherwise.
func (b *LinkBatch) apply(obj Object, doc *plan.Document, l *plan.Link) error {
	if v, ok, err := obj.Nullable("from_task_id"); err != nil {
		return err
	} else if ok {
		l.FromTaskID = ""
		if v != nil {
			if TaskSlugIn(*doc, *v) == "" {
				return fmt.Errorf("from_task_id %s is not a task of plan %s", *v, doc.Plan.ID)
			}
			l.FromTaskID = plan.NullID(*v)
		}
	}
	if v, ok, err := obj.Str("title"); err != nil {
		return err
	} else if ok {
		l.Title = v
	}
	if v, ok, err := obj.Str("kind"); err != nil {
		return err
	} else if ok {
		if !plan.LinkKind(v).Valid() {
			return BadKind(plan.LinkKinds, v)
		}
		l.Kind = plan.LinkKind(v)
	}
	toTask, hasTask, err := obj.Nullable("to_task_id")
	if err != nil {
		return err
	}
	toPlan, hasPlan, err := obj.Nullable("to_plan_id")
	if err != nil {
		return err
	}
	ref, hasRef, err := obj.Nullable("to_ref")
	if err != nil {
		return err
	}
	if hasTask {
		l.ToTaskID = ""
		if toTask != nil {
			d, _, err := b.TaskOf("to_task_id", *toTask)
			if err != nil {
				return err
			}
			if hasPlan && (toPlan == nil || *toPlan != d.Plan.ID) {
				return fmt.Errorf("to_plan_id %s is not the plan of to_task_id %s (%s)", Plain(toPlan), *toTask, d.Plan.ID)
			}
			l.ToTaskID, l.ToPlanID = plan.NullID(*toTask), plan.NullID(d.Plan.ID)
		}
	}
	if hasPlan && (!hasTask || toTask == nil) {
		l.ToPlanID = ""
		if toPlan != nil {
			if _, err := b.Plan(*toPlan); err != nil {
				return fmt.Errorf("to_plan_id: %w", err)
			}
			l.ToPlanID = plan.NullID(*toPlan)
		}
		if !hasTask {
			l.ToTaskID = ""
		}
	}
	switch {
	case l.ToPlanID != "" || l.ToTaskID != "":
		l.Orphan, l.ToRef = false, nil // to_ref is display only for a stored target
	case hasRef && ref != nil:
		l.Orphan, l.ToRef = true, ref
	case hasRef && l.Orphan:
		l.ToRef = nil // refused below: an orphan's text is its only target
	case l.Orphan:
	default:
		return errors.New("a link needs a target: to_task_id, to_plan_id, or to_ref (text)")
	}
	if l.Orphan && (l.ToRef == nil || strings.TrimSpace(*l.ToRef) == "") {
		return errors.New("an orphan link needs to_ref (its target as text)")
	}
	return nil
}

func (b *LinkBatch) Finish(ids []string) ([]plan.StoredLink, error) {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.Docs[cl.planID]
		var slug string
		for _, x := range doc.Links {
			if x.ID == cl.taskID {
				slug = x.Slug
			}
		}
		for _, x := range doc.Links {
			if x.Slug == slug && x.ID != cl.taskID {
				return nil, b.in.ItemErr(cl.item, fmt.Errorf("slug %s is taken by link %s", slug, x.ID))
			}
		}
	}
	for _, id := range b.Order {
		res, err := b.Tx.SaveByID(b.Ctx, *b.Docs[id])
		if err != nil {
			return nil, err
		}
		*b.Docs[id] = res.Doc
	}
	if ids == nil {
		return nil, nil
	}
	byID := map[string]plan.StoredLink{}
	for _, pid := range b.Order {
		ls, err := StoredLinks(b.Ctx, b.Tx, *b.Docs[pid])
		if err != nil {
			return nil, err
		}
		for _, x := range ls {
			byID[x.ID] = x
		}
	}
	out := make([]plan.StoredLink, len(ids))
	for i, id := range ids {
		x, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("link %s missing after save", id)
		}
		out[i] = x
	}
	return out, nil
}

// LinksListInput picks the links `gad links list` prints: those a plan starts, then the related ones other plans start
// to it.
type LinksListInput struct {
	PlanID string
	Kind   string // only this kind
	Task   string // only links from or to the task with this ID
}

// ListLinks returns the links in picks.
func ListLinks(ctx context.Context, tx *store.Tx, _ Deps, in LinksListInput) ([]plan.StoredLink, error) {
	doc, err := LoadPlan(ctx, tx, in.PlanID)
	if err != nil {
		return nil, err
	}
	own, err := StoredLinks(ctx, tx, doc)
	if err != nil {
		return nil, err
	}
	ids, planIDs, err := tx.LinksInto(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	var into []plan.StoredLink
	loaded := map[string][]plan.StoredLink{}
	for i, id := range ids {
		ls, ok := loaded[planIDs[i]]
		if !ok {
			other, err := LoadPlan(ctx, tx, planIDs[i])
			if err != nil {
				return nil, err
			}
			if ls, err = StoredLinks(ctx, tx, other); err != nil {
				return nil, err
			}
			loaded[planIDs[i]] = ls
		}
		for _, l := range ls {
			if l.ID == id && l.Kind == plan.LinkRelated {
				into = append(into, l)
			}
		}
	}
	var out []plan.StoredLink
	for _, l := range append(own, into...) {
		if (in.Kind == "" || string(l.Kind) == in.Kind) && (in.Task == "" || string(l.FromTaskID) == in.Task || string(l.ToTaskID) == in.Task) {
			out = append(out, l)
		}
	}
	return out, nil
}

// GetLinks returns the links with the given IDs, as stored.
func GetLinks(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) ([]plan.StoredLink, error) {
	b := NewLinkBatch(ctx, tx, BulkInput{}, nil)
	out := make([]plan.StoredLink, 0, len(in.IDs))
	for _, id := range in.IDs {
		sl, err := b.StoredNow(id)
		if err != nil {
			return nil, err
		}
		out = append(out, sl)
	}
	return out, nil
}

// CreateLinks adds every item of b's input as a new link, and saves.
func CreateLinks(b *LinkBatch) ([]plan.StoredLink, error) {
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

// UpdateLinks applies every item of b's input to its stored link, and saves.
func UpdateLinks(b *LinkBatch) ([]plan.StoredLink, error) {
	for i := range b.in.Items {
		if err := b.Update(i); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	return b.Finish(b.in.IDs)
}

// DeleteLinks deletes every item's link, saves, and returns them as they were.
func DeleteLinks(b *LinkBatch) ([]plan.StoredLink, error) {
	deleted := make([]plan.StoredLink, len(b.in.Items))
	for i := range b.in.Items {
		sl, err := b.Remove(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		deleted[i] = sl
	}
	if _, err := b.Finish(nil); err != nil {
		return nil, err
	}
	return deleted, nil
}

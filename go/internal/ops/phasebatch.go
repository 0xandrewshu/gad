package ops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The phases commands' work on the database.

// phaseFields are the keys a phase item may have: a stored phase's fields, as `phases get` prints them.
var phaseFields = []string{"id", "plan_id", "slug", "title", "created_at", "updated_at"}

// PhaseBatch applies phase items to the plans they touch, inside one store transaction, like
// noteBatch does for notes: each plan is loaded once, edited by every item, and saved once.
type PhaseBatch struct {
	ctx    context.Context
	tx     *store.Tx
	in     BulkInput
	newID  func() string
	docs   map[string]*plan.Document
	stamps map[string]map[string]store.Stamps // by plan ID, then phase or task ID: as stored when loaded
	order  []string
	claims []claim // creates and updates that set a slug, checked once every item has run
	stored map[string]plan.StoredPhase
	moved  []renumbered
}

// renumbered is a phase whose slug an update changed, for the warning about text that still
// names its tasks' old numbers.
type renumbered struct {
	planID, from, to string
	tasks            [][2]string // old and new task slugs
}

// NewPhaseBatch starts a batch of phase items in tx; newID makes the IDs of what it adds.
func NewPhaseBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string) *PhaseBatch {
	return &PhaseBatch{
		ctx: ctx, tx: tx, in: in, newID: newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{},
	}
}

// Plan returns the batch's copy of a stored plan, loading it and its phases' timestamps once.
func (b *PhaseBatch) Plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := LoadPlan(b.ctx, b.tx, id)
	if err != nil {
		return nil, err
	}
	if b.stamps[id], err = b.tx.PhaseStamps(b.ctx, id); err != nil {
		return nil, err
	}
	tasks, err := b.tx.TaskStamps(b.ctx, id)
	if err != nil {
		return nil, err
	}
	for k, v := range tasks {
		b.stamps[id][k] = v
	}
	b.docs[id] = &d
	b.order = append(b.order, id)
	return &d, nil
}

// Phase returns the batch's copy of the plan holding a stored phase, and the phase's index in it.
func (b *PhaseBatch) Phase(id string) (*plan.Document, int, error) {
	if !b.in.Args && !plan.ValidID(id) {
		return nil, -1, BadID(id)
	}
	planID, err := b.tx.PhasePlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.Plan(planID); err == nil {
			if i := FindPhase(*d, id); i >= 0 {
				return d, i, nil
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, notFound("phase not found: %s", id)
	}
	return nil, -1, err
}

// StoredPhase is p with its timestamps as the batch knows them.
func (b *PhaseBatch) StoredPhase(p plan.Phase) plan.StoredPhase {
	st := b.stamps[p.PlanID][p.ID]
	return plan.StoredPhase{Phase: p, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}
}

// Create adds item i as a new phase and returns its ID. A created_at or updated_at in the item
// (as in `phases delete` output) is ignored: gad sets them.
func (b *PhaseBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(phaseFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "title"} {
		if _, ok := obj[f]; !ok {
			return "", errors.New("plan_id and title are required")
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
	p := plan.Phase{PlanID: planID}
	if id, ok, err := obj.Str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", BadID(id)
		}
		if _, err := b.tx.PhasePlanID(b.ctx, id); err == nil {
			return "", fmt.Errorf("phase %s already exists; to change it: gad phases update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		p.ID = id
	} else {
		p.ID = b.newID()
	}
	if err := applyPhaseFields(obj, &p); err != nil {
		return "", err
	}
	if _, ok := obj["slug"]; ok {
		b.claims = append(b.claims, claim{i, planID, p.ID})
	} else {
		slug, err := nextPhaseSlug(*doc)
		if err != nil {
			return "", err
		}
		p.Slug = slug
	}
	if err := CheckItemSchema(b.WithID(i), "phases", OpCreate); err != nil {
		return "", err
	}
	doc.Phases = append(doc.Phases, p)
	doc.Sort()
	return p.ID, nil
}

// Update applies item i's fields to its stored phase. A new slug renumbers the phase's tasks.
func (b *PhaseBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(phaseFields...); err != nil {
		return err
	}
	doc, k, err := b.Phase(b.in.IDs[i])
	if err != nil {
		return err
	}
	p := &doc.Phases[k]
	st := b.stamps[p.PlanID][p.ID]
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &p.ID}, {"plan_id", &p.PlanID}, {"created_at", &st.CreatedAt}} {
		if err := obj.Unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	from := p.Slug
	if err := applyPhaseFields(obj, p); err != nil {
		return err
	}
	if err := CheckItemSchema(b.WithID(i), "phases", OpUpdate); err != nil {
		return err
	}
	if p.Slug != from {
		b.claims = append(b.claims, claim{i, p.PlanID, p.ID})
		b.Renumber(doc, p.ID, from, p.Slug)
	}
	return nil
}

// Renumber changes the slugs of the phase's tasks from <from>.<n> to <to>.<n>. A task whose slug
// doesn't start with the phase's old label (a hand-numbered one) keeps it. The title of each note
// about a renumbered task (its Task Breakdown or Work Log heading, "Task 2.1 — …") follows; note
// bodies and task fields are free text and stay as they are.
func (b *PhaseBatch) Renumber(doc *plan.Document, phaseID, from, to string) {
	r := renumbered{planID: doc.Plan.ID, from: from, to: to}
	newSlug := map[string][2]string{} // task ID -> old and new slug
	for j := range doc.Tasks {
		t := &doc.Tasks[j]
		if string(t.PhaseID) != phaseID {
			continue
		}
		if rest, ok := strings.CutPrefix(t.Slug, from+"."); ok {
			pair := [2]string{t.Slug, to + "." + rest}
			r.tasks = append(r.tasks, pair)
			newSlug[t.ID] = pair
			t.Slug = pair[1]
		}
	}
	for j := range doc.Notes {
		n := &doc.Notes[j]
		if pair, ok := newSlug[string(n.TaskID)]; ok {
			n.Title = slugWord(pair[0]).ReplaceAllString(n.Title, "${1}"+pair[1]+"${3}")
		}
	}
	b.moved = append(b.moved, r)
}

// slugWord matches any of the task numbers as a whole word: 2.1 in "Task 2.1 —", not in 12.1 or 2.10.
func slugWord(slugs ...string) *regexp.Regexp {
	q := make([]string, len(slugs))
	for i, s := range slugs {
		q[i] = regexp.QuoteMeta(s)
	}
	return regexp.MustCompile(`(^|[^0-9A-Za-z.])(` + strings.Join(q, "|") + `)($|[^0-9A-Za-z])`)
}

// Remove deletes item i's stored phase and returns it as it was. A phase with tasks is refused
// unless force; then its tasks go too, and are returned as they were.
func (b *PhaseBatch) Remove(i int, force bool) (plan.StoredPhase, []plan.StoredTask, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(phaseFields...); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	doc, k, err := b.Phase(b.in.IDs[i])
	if err != nil {
		return plan.StoredPhase{}, nil, err
	}
	p := doc.Phases[k]
	st := b.stamps[p.PlanID][p.ID]
	if err := CheckStale(obj, st); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	if got, ok, err := obj.Str("plan_id"); err != nil {
		return plan.StoredPhase{}, nil, err
	} else if ok && got != p.PlanID {
		return plan.StoredPhase{}, nil, fmt.Errorf("plan_id %s doesn't match the stored phase's %s", got, p.PlanID)
	}
	if err := CheckItemSchema(b.WithID(i), "phases", OpDelete); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	var tasks []plan.StoredTask
	var slugs []string
	for _, t := range doc.Tasks {
		if string(t.PhaseID) == p.ID {
			tasks = append(tasks, Stored(t, b.stamps[p.PlanID]))
			slugs = append(slugs, t.Slug)
		}
	}
	if len(tasks) > 0 && !force {
		return plan.StoredPhase{}, nil, fmt.Errorf("phase %s has tasks %s; move or delete them first, or pass --force to delete them with the phase",
			p.Slug, strings.Join(slugs, ", "))
	}
	doc.Tasks = slices.DeleteFunc(doc.Tasks, func(t plan.Task) bool { return string(t.PhaseID) == p.ID })
	doc.Phases = slices.Delete(doc.Phases, k, k+1)
	return b.StoredPhase(p), tasks, nil
}

// WithID is item i with its id filled in from the arguments, for the schema backstop.
func (b *PhaseBatch) WithID(i int) Object {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return obj
}

// Finish checks that slugs set by items are free, now that every item has run (so two items may
// swap labels), then saves each touched plan once, matching rows by ID only.
func (b *PhaseBatch) Finish() error {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.docs[cl.planID]
		var slug string
		for _, p := range doc.Phases {
			if p.ID == cl.taskID {
				slug = p.Slug
			}
		}
		for _, p := range doc.Phases {
			if p.Slug == slug && p.ID != cl.taskID {
				return b.in.ItemErr(cl.item, fmt.Errorf("slug %s is taken by phase %s", slug, p.ID))
			}
		}
		seen := map[string]string{}
		for _, t := range doc.Tasks {
			if other, ok := seen[t.Slug]; ok && (string(t.PhaseID) == cl.taskID || other == cl.taskID) {
				return b.in.ItemErr(cl.item, fmt.Errorf("renumbering phase %s's tasks would give two tasks the number %s", slug, t.Slug))
			}
			seen[t.Slug] = string(t.PhaseID)
		}
	}
	b.stored = map[string]plan.StoredPhase{}
	for _, id := range b.order {
		res, err := b.tx.SaveByID(b.ctx, *b.docs[id])
		if err != nil {
			return err
		}
		stamps, err := b.tx.PhaseStamps(b.ctx, id)
		if err != nil {
			return err
		}
		b.stamps[id] = stamps
		for _, p := range res.Doc.Phases {
			b.stored[p.ID] = b.StoredPhase(p)
		}
	}
	return nil
}

// Result returns the phases with the given IDs, as saved.
func (b *PhaseBatch) Result(ids []string) (plan.PhaseList, error) {
	var out plan.PhaseList
	for _, id := range ids {
		p, ok := b.stored[id]
		if !ok {
			return plan.PhaseList{}, fmt.Errorf("phase %s missing after save", id)
		}
		out.Phases = append(out.Phases, p)
	}
	return out, nil
}

// WarnRenumbered warns, for each phase whose tasks were renumbered, how many notes and Task
// Breakdown fields still name one of the old task numbers: gad doesn't rewrite free text.
func (b *PhaseBatch) WarnRenumbered() {
	for _, r := range b.moved {
		if len(r.tasks) == 0 {
			continue
		}
		doc := b.docs[r.planID]
		var olds, pairs []string
		for _, t := range r.tasks {
			olds = append(olds, t[0])
			pairs = append(pairs, t[0]+" → "+t[1])
		}
		re := slugWord(olds...)
		slugOf := map[string]string{}
		for _, t := range doc.Tasks {
			slugOf[t.ID] = t.Slug
		}
		texts := 0
		for _, n := range doc.Notes {
			title := n.Title
			if n.Kind == plan.NoteBreakdown && n.TaskID != "" {
				// "Task 2.1 — …" is its task's heading, which the renumber rewrote: when two phases swap numbers, its
				// new number is the other's old one, and isn't stale.
				title = strings.TrimPrefix(title, "Task "+slugOf[string(n.TaskID)])
			}
			if re.MatchString(title) || re.MatchString(n.Body) {
				texts++
			}
		}
		for _, t := range doc.Tasks {
			for _, f := range []*string{t.Comments, t.Design, t.RelevantFiles, t.Unknowns, t.Verification} {
				if f != nil && re.MatchString(*f) {
					texts++
				}
			}
		}
		msg := fmt.Sprintf("%s: phase %s is now %s: renumbered %s", doc.Plan.Slug, r.from, r.to, strings.Join(pairs, ", "))
		if texts > 0 {
			msg += fmt.Sprintf("; %d notes and task fields still name an old number (gad doesn't rewrite text)", texts)
		}
		b.tx.Warn("%s", msg)
	}
}

// applyPhaseFields sets slug and title from obj onto p, with messages for one item.
func applyPhaseFields(obj Object, p *plan.Phase) error {
	if v, ok, err := obj.Str("slug"); err != nil {
		return err
	} else if ok {
		if !plan.ValidPhaseSlug(v) {
			return fmt.Errorf("slug %q isn't a phase label such as 3 or 2B", v)
		}
		p.Slug = v
	}
	if v, ok, err := obj.Str("title"); err != nil {
		return err
	} else if ok {
		switch {
		case strings.TrimSpace(v) == "":
			return errors.New("title is empty")
		case strings.Contains(v, "\n"):
			return errors.New("title has a line break; a phase title is one line")
		}
		p.Title = v
	}
	return nil
}

// nextPhaseSlug returns the next whole number after the plan's highest phase label: 3 after 2 or
// 2B, 1 for a plan with no phases. A label too large to count past is an error: give a slug.
func nextPhaseSlug(doc plan.Document) (string, error) {
	high := 0
	for _, p := range doc.Phases {
		n, err := strconv.Atoi(strings.TrimRight(p.Slug, "ABCDEFGHIJKLMNOPQRSTUVWXYZ"))
		if err != nil || n == math.MaxInt {
			return "", fmt.Errorf("phase %s is too large a number to count past; give the new phase a slug", p.Slug)
		}
		high = max(high, n)
	}
	return strconv.Itoa(high + 1), nil
}

// EncodePhases writes one phase as phase.v1.json, or a list as phases.v1.json when list is set or the list carries
// tasks (a phases delete --force).
func EncodePhases(w io.Writer, l plan.PhaseList, list bool) error {
	if !list && len(l.Phases) == 1 && len(l.Tasks) == 0 {
		return plan.EncodePhase(w, plan.PhaseDocument{Phase: l.Phases[0]})
	}
	return plan.EncodePhaseList(w, l)
}

// ListPhases returns a plan's phases in Task List order (by label: 2B before 10).
func ListPhases(ctx context.Context, tx *store.Tx, _ Deps, in PlanGetInput) (plan.PhaseList, error) {
	b := NewPhaseBatch(ctx, tx, BulkInput{}, nil)
	doc, err := b.Plan(in.ID)
	if err != nil {
		return plan.PhaseList{}, err
	}
	var list plan.PhaseList
	for _, p := range doc.Phases {
		list.Phases = append(list.Phases, b.StoredPhase(p))
	}
	return list, nil
}

// GetPhases returns the phases with the given IDs.
func GetPhases(ctx context.Context, tx *store.Tx, _ Deps, in IDsGetInput) (plan.PhaseList, error) {
	b := NewPhaseBatch(ctx, tx, BulkInput{Args: true}, nil)
	var list plan.PhaseList
	for _, id := range in.IDs {
		doc, i, err := b.Phase(id)
		if err != nil {
			return plan.PhaseList{}, err
		}
		list.Phases = append(list.Phases, b.StoredPhase(doc.Phases[i]))
	}
	return list, nil
}

// CreatePhases adds every item of b's input as a new phase, and saves.
func CreatePhases(b *PhaseBatch) (plan.PhaseList, error) {
	ids := make([]string, len(b.in.Items))
	for i := range b.in.Items {
		id, err := b.Create(i)
		if err != nil {
			return plan.PhaseList{}, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	if err := b.Finish(); err != nil {
		return plan.PhaseList{}, err
	}
	return b.Result(ids)
}

// UpdatePhases applies every item of b's input to its stored phase, saves, and warns about renumbered tasks.
func UpdatePhases(b *PhaseBatch) (plan.PhaseList, error) {
	for i := range b.in.Items {
		if err := b.Update(i); err != nil {
			return plan.PhaseList{}, b.in.ItemErr(i, err)
		}
	}
	if err := b.Finish(); err != nil {
		return plan.PhaseList{}, err
	}
	b.WarnRenumbered()
	return b.Result(b.in.IDs)
}

// DeletePhases deletes every item's phase, saves, and returns them as they were. A phase with tasks is refused
// unless withTasks; then its tasks go too, and are returned under Tasks.
func DeletePhases(b *PhaseBatch, withTasks bool) (plan.PhaseList, error) {
	var out plan.PhaseList
	for i := range b.in.Items {
		p, tasks, err := b.Remove(i, withTasks)
		if err != nil {
			return plan.PhaseList{}, b.in.ItemErr(i, err)
		}
		out.Phases = append(out.Phases, p)
		out.Tasks = append(out.Tasks, tasks...)
	}
	return out, b.Finish()
}

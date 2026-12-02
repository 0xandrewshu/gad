package cli

import (
	"bytes"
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

// The phases commands mirror the notes commands (notes.go): the same input forms, errors and
// output shapes. A phase is one `|| **Phase <slug>: <title>** ||||` row of the Task List.
//
// Two rules of their own:
// changing a phase's slug renumbers its tasks (2.1 becomes 3.1 under phase 3), and deleting a
// phase that has tasks is refused unless --force, which deletes the tasks too.

// phaseFields are the keys a phase item may have: a stored phase's fields, as `phases get` prints them.
var phaseFields = []string{"id", "plan_id", "slug", "title", "created_at", "updated_at"}

// runListPhases prints a plan's phases in Task List order (by label: 2B before 10).
func runListPhases(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases list")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "phases list: want exactly one <plan-id>")
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var list plan.PhaseList
	err := st.View(ctx, func(tx *store.Tx) error {
		b := newPhaseBatch(ctx, tx, env, bulkInput{})
		doc, err := b.plan(pos[0])
		if err != nil {
			return err
		}
		for _, p := range doc.Phases {
			list.Phases = append(list.Phases, b.storedPhase(p))
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodePhaseList(w, list) })
}

// runGetPhase prints one phase, or several as a phase list, in argument order.
func runGetPhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "phases get: want one or more <phase-id>")
	}
	in, err := idsInputFor(pos, "phases", "phase")
	if err != nil {
		return fail(env, "%v", err)
	}
	st, code := openFor(env, *dbPath, "phase", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var phases []plan.StoredPhase
	err = st.View(ctx, func(tx *store.Tx) error {
		b := newPhaseBatch(ctx, tx, env, in)
		for _, id := range pos {
			doc, i, err := b.phase(id)
			if err != nil {
				return err
			}
			phases = append(phases, b.storedPhase(doc.Phases[i]))
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, encodePhases(in, phases))
}

// runCreatePhase adds one phase, or every phase in a {"phases": […]} body, and prints them.
func runCreatePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "phases create: want at most one JSON object")
	}
	in, err := readItems(env, argAt(pos, 0), "phases", "phase")
	if err != nil {
		return fail(env, "%v", err)
	}
	id := ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("plan_id")
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "plan", id, in, seePhases, func(b *phaseBatch) (plan.PhaseList, error) {
		ids := make([]string, len(in.items))
		for i := range in.items {
			id, err := b.create(i)
			if err != nil {
				return plan.PhaseList{}, in.itemErr(i, err)
			}
			ids[i] = id
		}
		if err := b.finish(); err != nil {
			return plan.PhaseList{}, err
		}
		return b.result(ids)
	})
}

// runUpdatePhase changes the fields given for one phase (`phases update <phase-id> [json]`), or
// for every phase in a body (`phases update [body]`), and prints them.
func runUpdatePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 2 {
		return usageError(env, "phases update: want <phase-id> [json], or a body with several phases")
	}
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && plan.ValidID(pos[0]):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	in, err := readItems(env, arg, "phases", "phase")
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "phases update: want <phase-id> [json], or a body with several phases on stdin")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	switch {
	case in.wrapped && id != "":
		return usageError(env, "phases update: a body with several phases takes no <phase-id>; each item has its id")
	case !in.wrapped && id == "":
		return usageError(env, "phases update: want <phase-id> [json], or a body with several phases")
	case !in.wrapped:
		in.ids[0] = id
	}
	first := id
	if first == "" && len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "phase", first, in, seePhases, func(b *phaseBatch) (plan.PhaseList, error) {
		for i := range in.items {
			if err := b.update(i); err != nil {
				return plan.PhaseList{}, in.itemErr(i, err)
			}
		}
		if err := b.finish(); err != nil {
			return plan.PhaseList{}, err
		}
		return b.result(in.ids)
	})
}

// runDeletePhase deletes the phases given as IDs, or in a body on stdin (`phases list` output
// works), and prints them as they were, so `phases create` can restore them. A phase with tasks
// is refused unless --force; then its tasks are deleted too and printed under "tasks".
func runDeletePhase(env Env, args []string) int {
	fs := newFlagSet(env, "gad phases delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	force := fs.Bool("force", false, "delete a phase's tasks with it, instead of refusing a phase that has tasks")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	var in bulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", "phases", "phase"); errors.Is(err, errNoInput) || (err == nil && !in.wrapped) {
			return usageError(env, "phases delete: want <phase-id>…, or a body with a phases list on stdin")
		}
	} else {
		in, err = idsInputFor(pos, "phases", "phase")
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	in.list = in.list || *force // --force output may carry tasks, which only the list form has
	first := ""
	if len(in.ids) > 0 {
		first = in.ids[0]
	}
	return runPhaseBatch(env, *dbPath, *dryRun, "phase", first, in, func(plan.PhaseList) string { return lostDeletes },
		func(b *phaseBatch) (plan.PhaseList, error) {
			var out plan.PhaseList
			for i := range in.items {
				p, tasks, err := b.remove(i, *force)
				if err != nil {
					return plan.PhaseList{}, in.itemErr(i, err)
				}
				out.Phases = append(out.Phases, p)
				out.Tasks = append(out.Tasks, tasks...)
			}
			return out, b.finish()
		})
}

// runPhaseBatch is runBatch for phases: fn runs on a phaseBatch in one store.Update (store.DryRun
// with --dry-run), and the phases it returns are printed after the commit.
func runPhaseBatch(env Env, dbPath string, dryRun bool, what, id string, in bulkInput,
	hint func(plan.PhaseList) string, fn func(*phaseBatch) (plan.PhaseList, error),
) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var list plan.PhaseList
	var out *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) (err error) {
		b := newPhaseBatch(ctx, tx, env, in)
		if list, err = fn(b); err != nil {
			return err
		}
		b.warnRenumbered()
		if len(list.Tasks) > 0 {
			out, err = encoded(func(w io.Writer) error { return plan.EncodePhaseList(w, list) })
		} else {
			out, err = encoded(encodePhases(in, list.Phases))
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !dryRun, hint(list)); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// seePhases is the hint after a saved create or update whose output couldn't be written.
func seePhases(l plan.PhaseList) string {
	if len(l.Phases) <= 5 {
		ids := make([]string, len(l.Phases))
		for i, p := range l.Phases {
			ids[i] = p.ID
		}
		return "to see the result: gad phases get " + strings.Join(ids, " ")
	}
	var plans []string
	for _, p := range l.Phases {
		if !slices.Contains(plans, p.PlanID) {
			plans = append(plans, p.PlanID)
		}
	}
	return "to see the result: gad phases list <plan-id>, for plan " + strings.Join(plans, ", ")
}

// encodePhases encodes one phase as phase.v1.json, or a list as phases.v1.json when in.list is set.
func encodePhases(in bulkInput, phases []plan.StoredPhase) func(io.Writer) error {
	if !in.list && len(phases) == 1 {
		return func(w io.Writer) error { return plan.EncodePhase(w, plan.PhaseDocument{Phase: phases[0]}) }
	}
	return func(w io.Writer) error { return plan.EncodePhaseList(w, plan.PhaseList{Phases: phases}) }
}

// phaseBatch applies phase items to the plans they touch, inside one store transaction, like
// noteBatch does for notes: each plan is loaded once, edited by every item, and saved once.
type phaseBatch struct {
	ctx    context.Context
	tx     *store.Tx
	in     bulkInput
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

func newPhaseBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput) *phaseBatch {
	return &phaseBatch{
		ctx: ctx, tx: tx, in: in, newID: env.newID, docs: map[string]*plan.Document{},
		stamps: map[string]map[string]store.Stamps{},
	}
}

// plan returns the batch's copy of a stored plan, loading it and its phases' timestamps once.
func (b *phaseBatch) plan(id string) (*plan.Document, error) {
	if d, ok := b.docs[id]; ok {
		return d, nil
	}
	d, err := txPlan(b.ctx, b.tx, id)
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

// phase returns the batch's copy of the plan holding a stored phase, and the phase's index in it.
func (b *phaseBatch) phase(id string) (*plan.Document, int, error) {
	if !b.in.args && !plan.ValidID(id) {
		return nil, -1, badID(id)
	}
	planID, err := b.tx.PhasePlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(planID); err == nil {
			if i := findPhase(*d, id); i >= 0 {
				return d, i, nil
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("phase not found: %s", id)
	}
	return nil, -1, err
}

func (b *phaseBatch) storedPhase(p plan.Phase) plan.StoredPhase {
	st := b.stamps[p.PlanID][p.ID]
	return plan.StoredPhase{Phase: p, CreatedAt: st.CreatedAt, UpdatedAt: st.UpdatedAt}
}

// create adds item i as a new phase and returns its ID. A created_at or updated_at in the item
// (as in `phases delete` output) is ignored: gad sets them.
func (b *phaseBatch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(phaseFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "title"} {
		if _, ok := obj[f]; !ok {
			return "", errors.New("plan_id and title are required")
		}
	}
	planID, _, err := obj.str("plan_id")
	if err != nil {
		return "", err
	}
	if !plan.ValidID(planID) {
		return "", fmt.Errorf("plan_id %q isn't a lowercase UUIDv7", planID)
	}
	doc, err := b.plan(planID)
	if err != nil {
		return "", err
	}
	p := plan.Phase{PlanID: planID}
	if id, ok, err := obj.str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", badID(id)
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
	if err := checkItemSchema(b.withID(i), "phases", opCreate); err != nil {
		return "", err
	}
	doc.Phases = append(doc.Phases, p)
	doc.Sort()
	return p.ID, nil
}

// update applies item i's fields to its stored phase. A new slug renumbers the phase's tasks.
func (b *phaseBatch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(phaseFields...); err != nil {
		return err
	}
	doc, k, err := b.phase(b.in.ids[i])
	if err != nil {
		return err
	}
	p := &doc.Phases[k]
	st := b.stamps[p.PlanID][p.ID]
	if err := checkStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &p.ID}, {"plan_id", &p.PlanID}, {"created_at", &st.CreatedAt}} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	from := p.Slug
	if err := applyPhaseFields(obj, p); err != nil {
		return err
	}
	if err := checkItemSchema(b.withID(i), "phases", opUpdate); err != nil {
		return err
	}
	if p.Slug != from {
		b.claims = append(b.claims, claim{i, p.PlanID, p.ID})
		b.renumber(doc, p.ID, from, p.Slug)
	}
	return nil
}

// renumber changes the slugs of the phase's tasks from <from>.<n> to <to>.<n>. A task whose slug
// doesn't start with the phase's old label (a hand-numbered one) keeps it. The title of each note
// about a renumbered task (its Task Breakdown or Work Log heading, "Task 2.1 — …") follows; note
// bodies and task fields are free text and stay as they are.
func (b *phaseBatch) renumber(doc *plan.Document, phaseID, from, to string) {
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

// remove deletes item i's stored phase and returns it as it was. A phase with tasks is refused
// unless force; then its tasks go too, and are returned as they were.
func (b *phaseBatch) remove(i int, force bool) (plan.StoredPhase, []plan.StoredTask, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(phaseFields...); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	doc, k, err := b.phase(b.in.ids[i])
	if err != nil {
		return plan.StoredPhase{}, nil, err
	}
	p := doc.Phases[k]
	st := b.stamps[p.PlanID][p.ID]
	if err := checkStale(obj, st); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	if got, ok, err := obj.str("plan_id"); err != nil {
		return plan.StoredPhase{}, nil, err
	} else if ok && got != p.PlanID {
		return plan.StoredPhase{}, nil, fmt.Errorf("plan_id %s doesn't match the stored phase's %s", got, p.PlanID)
	}
	if err := checkItemSchema(b.withID(i), "phases", opDelete); err != nil {
		return plan.StoredPhase{}, nil, err
	}
	var tasks []plan.StoredTask
	var slugs []string
	for _, t := range doc.Tasks {
		if string(t.PhaseID) == p.ID {
			tasks = append(tasks, stored(t, b.stamps[p.PlanID]))
			slugs = append(slugs, t.Slug)
		}
	}
	if len(tasks) > 0 && !force {
		return plan.StoredPhase{}, nil, fmt.Errorf("phase %s has tasks %s; move or delete them first, or pass --force to delete them with the phase",
			p.Slug, strings.Join(slugs, ", "))
	}
	doc.Tasks = slices.DeleteFunc(doc.Tasks, func(t plan.Task) bool { return string(t.PhaseID) == p.ID })
	doc.Phases = slices.Delete(doc.Phases, k, k+1)
	return b.storedPhase(p), tasks, nil
}

// withID is item i with its id filled in from the arguments, for the schema backstop.
func (b *phaseBatch) withID(i int) object {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return obj
}

// finish checks that slugs set by items are free, now that every item has run (so two items may
// swap labels), then saves each touched plan once, matching rows by ID only.
func (b *phaseBatch) finish() error {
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
				return b.in.itemErr(cl.item, fmt.Errorf("slug %s is taken by phase %s", slug, p.ID))
			}
		}
		seen := map[string]string{}
		for _, t := range doc.Tasks {
			if other, ok := seen[t.Slug]; ok && (string(t.PhaseID) == cl.taskID || other == cl.taskID) {
				return b.in.itemErr(cl.item, fmt.Errorf("renumbering phase %s's tasks would give two tasks the number %s", slug, t.Slug))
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
			b.stored[p.ID] = b.storedPhase(p)
		}
	}
	return nil
}

func (b *phaseBatch) result(ids []string) (plan.PhaseList, error) {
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

// warnRenumbered warns, for each phase whose tasks were renumbered, how many notes and Task
// Breakdown fields still name one of the old task numbers: gad doesn't rewrite free text.
func (b *phaseBatch) warnRenumbered() {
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
		texts := 0
		for _, n := range doc.Notes {
			if re.MatchString(n.Title) || re.MatchString(n.Body) {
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
func applyPhaseFields(obj object, p *plan.Phase) error {
	if v, ok, err := obj.str("slug"); err != nil {
		return err
	} else if ok {
		if !plan.ValidPhaseSlug(v) {
			return fmt.Errorf("slug %q isn't a phase label such as 3 or 2B", v)
		}
		p.Slug = v
	}
	if v, ok, err := obj.str("title"); err != nil {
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

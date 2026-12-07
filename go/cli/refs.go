package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The blockers and links commands
// mirror the notes commands: single and bulk create, update and delete, each applied in one
// store transaction, with the same input forms, errors and output shapes. A blocker or link
// belongs to one plan, so each batch edits the plans it touches and saves each once; the store's
// 🚫 sync runs on that save and reports what it moved on stderr.

// refPlans is the plans a blockers or links batch has loaded, each edited by every item and saved
// once.
type refPlans struct {
	ctx   context.Context
	tx    *store.Tx
	docs  map[string]*plan.Document
	order []string
}

func (s *refPlans) plan(id string) (*plan.Document, error) {
	if d, ok := s.docs[id]; ok {
		return d, nil
	}
	d, err := txPlan(s.ctx, s.tx, id)
	if err != nil {
		return nil, err
	}
	s.docs[id] = &d
	s.order = append(s.order, id)
	return &d, nil
}

// taskOf returns the plan holding a stored task, and the task.
func (s *refPlans) taskOf(field, id string) (*plan.Document, plan.Task, error) {
	if !plan.ValidID(id) {
		return nil, plan.Task{}, fmt.Errorf("%s %q isn't a lowercase UUIDv7", field, id)
	}
	pid, err := s.tx.TaskPlanID(s.ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, plan.Task{}, fmt.Errorf("%s %s is not a stored task", field, id)
	}
	if err != nil {
		return nil, plan.Task{}, err
	}
	d, err := s.plan(pid)
	if err != nil {
		return nil, plan.Task{}, err
	}
	for _, t := range d.Tasks {
		if t.ID == id {
			return d, t, nil
		}
	}
	return nil, plan.Task{}, fmt.Errorf("%s %s is not a stored task", field, id)
}

func taskSlugIn(d plan.Document, id string) string {
	for _, t := range d.Tasks {
		if t.ID == id {
			return t.Slug
		}
	}
	return ""
}

// refsCommand runs a blockers or links batch: fn runs in one store.Update (store.DryRun with
// --dry-run), and what it encodes is printed after the commit.
func refsCommand(env Env, dbPath string, dryRun bool, what, id, hint string, fn func(context.Context, *store.Tx) (func(io.Writer) error, error)) int {
	st, code := openFor(env, dbPath, what, id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out *bytes.Buffer
	err := transact(ctx, st, dryRun, func(tx *store.Tx) error {
		enc, err := fn(ctx, tx)
		if err != nil {
			return err
		}
		out, err = encoded(enc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !dryRun, hint); code != ExitOK {
		return code
	}
	return dryRunNote(env, dryRun)
}

// updateArgs reads `<noun> update <id> [json]` or `<noun> update [body]`.
func updateArgs(env Env, pos []string, noun, one string) (bulkInput, string, int) {
	usage := fmt.Sprintf("%s update: want <%s-id> [json], or a body with several %s", noun, one, noun)
	if len(pos) > 2 {
		return bulkInput{}, "", usageError(env, "%s", usage)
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
	if env.refs != nil {
		env.refs.item = id
	}
	in, err := readItems(env, arg, noun, one)
	if errors.Is(err, errNoInput) && id == "" {
		return in, "", usageError(env, "%s on stdin", usage)
	}
	if err != nil {
		return in, "", fail(env, "%v", err)
	}
	switch {
	case in.wrapped && id != "":
		return in, "", usageError(env, "%s update: a body with several %s takes no <%s-id>; each item has its id", noun, noun, one)
	case !in.wrapped && id == "":
		return in, "", usageError(env, "%s", usage)
	case !in.wrapped:
		in.ids[0] = id
	}
	if id == "" && len(in.ids) > 0 {
		id = in.ids[0]
	}
	return in, id, ExitOK
}

// deleteArgs reads `<noun> delete <id>…` or a body on stdin.
func deleteArgs(env Env, pos []string, noun, one string) (bulkInput, string, int) {
	var in bulkInput
	var err error
	if len(pos) == 0 {
		if in, err = readItems(env, "", noun, one); errors.Is(err, errNoInput) || (err == nil && !in.wrapped) {
			return in, "", usageError(env, "%s delete: want <%s-id>…, or a body with a %s list on stdin", noun, one, noun)
		}
	} else {
		in, err = idsInputFor(pos, noun, one)
	}
	if err != nil {
		return in, "", fail(env, "%v", err)
	}
	first := ""
	if len(in.ids) > 0 {
		first = in.ids[0]
	}
	return in, first, ExitOK
}

func badKind[K ~string](kinds []K, k string) error {
	names := make([]string, len(kinds))
	for i, x := range kinds {
		names[i] = string(x)
	}
	return fmt.Errorf("unknown kind %q (want %s)", k, strings.Join(names, ", "))
}

// ignoreSlug checks the slug of a new note, blocker or link, then drops it: gad derives those
// slugs at every save. It's accepted so that delete output, which carries the slug, restores the
// row.
func ignoreSlug(obj object) error {
	_, _, err := obj.str("slug")
	return err
}

// ---- blockers --------------------------------------------------------------------------------

// blockerFields are the keys a blocker item may have: a stored blocker's fields, as `blockers get`
// prints them. blocking_task_ref, blocking_task_status, open and task_ref are read-only and ignored.
var blockerFields = []string{
	"id", "plan_id", "task_id", "blocking_task_id", "slug", "title", "kind", "body", "relevant_files", "holds", "waits_on",
	"outcome", "resolved_at", "blocking_task_ref", "blocking_task_status", "created_at", "updated_at", "open", "task_ref",
}

// runListBlockers prints a plan's blockers, or every plan's with no plan ID, oldest first.
// --kind user --open is the "waiting on me" list: user means every kind that waits on the user.
func runListBlockers(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only blockers of this kind (task, user_question, user_action, external), or user for all that wait on the user")
	open := fs.Bool("open", false, "only open blockers (not resolved; a blocking task not yet ✅ or ⏩)")
	task := fs.String("task", "", "only the blockers of the task with this ID")
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "blockers list: want at most one <plan-id>")
	}
	if len(pos) == 1 && *allRepos {
		return usageError(env, "blockers list: --all-repos is for listing across plans; drop it, or the <plan-id>")
	}
	if *kind != "" && *kind != kindOnUser && !plan.BlockerKind(*kind).Valid() {
		return usageError(env, "blockers list: %v", badKind(plan.BlockerKinds, *kind))
	}
	var st *store.Store
	if len(pos) == 1 {
		if st, code = openFor(env, *dbPath, "plan", pos[0]); st == nil {
			return code
		}
	} else {
		// Every plan's: no database means no blockers, as `plans list` prints no plans.
		var err error
		switch st, err = openExisting(env, *dbPath); {
		case errors.Is(err, errNoDB):
			return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, nil, true) })
		case err != nil:
			return fail(env, "%v", err)
		}
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out []plan.StoredBlocker
	err := st.View(ctx, func(tx *store.Tx) error {
		ids := pos
		if len(ids) == 0 {
			var err error
			if ids, err = tx.PlanIDs(ctx, env.repoNames(*allRepos)...); err != nil {
				return err
			}
		}
		for _, pid := range ids {
			doc, err := txPlan(ctx, tx, pid)
			if err != nil {
				return err
			}
			bs, err := storedBlockers(ctx, tx, doc)
			if err != nil {
				return err
			}
			for _, b := range bs {
				if (*kind == "" || string(b.Kind) == *kind || *kind == kindOnUser && b.Kind.OnUser()) && (!*open || b.Open) &&
					(*task == "" || string(b.TaskID) == *task || slices.Contains(b.Holds, *task)) {
					out = append(out, b)
				}
			}
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	slices.SortStableFunc(out, func(a, b plan.StoredBlocker) int {
		return strings.Compare(a.CreatedAt+a.ID, b.CreatedAt+b.ID)
	})
	return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, out, true) })
}

// storedBlockers returns a loaded plan's blockers as stored, in plan order.
func storedBlockers(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredBlocker, error) {
	stamps, err := tx.BlockerStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	open, err := tx.OpenBlockerIDs(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredBlocker, len(doc.Blockers))
	for i, b := range doc.Blockers {
		out[i] = plan.StoredBlocker{
			Blocker: b, CreatedAt: stamps[b.ID].CreatedAt, UpdatedAt: stamps[b.ID].UpdatedAt,
			Open: open[b.ID], TaskRef: plan.TaskRef(doc.Plan.Slug, taskSlugIn(doc, string(b.TaskID))),
		}
		if !b.Kind.OnUser() {
			continue
		}
		out[i].TaskRef = plan.TaskRef(doc.Plan.Slug, b.Slug)
		held, err := tx.HeldTasks(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		out[i].Holds = doc.Holds(b)
		for _, id := range slices.Sorted(maps.Keys(held)) {
			if held[id] != doc.Plan.ID {
				out[i].Holds = append(out[i].Holds, id)
			}
		}
		for _, w := range doc.Waits {
			if string(w.BlockerID) == b.ID {
				out[i].WaitsOn = append(out[i].WaitsOn, w.On())
			}
		}
	}
	return out, nil
}

// runGetBlocker prints one blocker, or several as a list, in argument order.
func runGetBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "blockers get: want one or more <blocker-id>")
	}
	in, err := idsInputFor(pos, "blockers", "blocker")
	if err != nil {
		return fail(env, "%v", err)
	}
	st, code := openFor(env, *dbPath, "blocker", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out []plan.StoredBlocker
	err = st.View(ctx, func(tx *store.Tx) error {
		b := newBlockerBatch(ctx, tx, env, in)
		for _, id := range pos {
			sb, err := b.storedNow(id)
			if err != nil {
				return err
			}
			out = append(out, sb)
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeBlockers(w, out, in.list) })
}

// runCreateBlocker adds one blocker, or every blocker in a {"blockers": […]} body, and prints them.
func runCreateBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "blockers create: want at most one JSON object")
	}
	in, err := readItems(env, argAt(pos, 0), "blockers", "blocker")
	if err != nil {
		return fail(env, "%v", err)
	}
	if len(in.items) > 0 {
		if _, ok := in.items[0]["request_id"]; ok {
			return createRequestBlockers(env, *dbPath, *dryRun, in)
		}
	}
	id := ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("task_id")
		if held, _, _ := in.items[0].list("holds"); id == "" && len(held) > 0 {
			id = held[0]
		}
	}
	return refsCommand(env, *dbPath, *dryRun, "task", id, "to see the result: gad blockers list <plan-id>",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newBlockerBatch(ctx, tx, env, in)
			ids := make([]string, len(in.items))
			for i := range in.items {
				id, err := b.create(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				ids[i] = id
			}
			return b.finish(ids)
		})
}

// runUpdateBlocker changes the fields given. Sending an outcome clears the blocker (resolved_at:
// now) and adds a Work Log entry for its task; resolved_at: null opens it again.
func runUpdateBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, id, code := updateArgs(env, pos, "blockers", "blocker")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "blocker", id, "to see the result: gad blockers get "+id,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newBlockerBatch(ctx, tx, env, in)
			for i := range in.items {
				if err := b.update(i); err != nil {
					return nil, in.itemErr(i, err)
				}
			}
			return b.finish(in.ids)
		})
}

// runDeleteBlocker deletes blockers and prints them as they were, so `blockers create` can
// restore them.
func runDeleteBlocker(env Env, args []string) int {
	fs := newFlagSet(env, "gad blockers delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, first, code := deleteArgs(env, pos, "blockers", "blocker")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "blocker", first, lostDeletes,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newBlockerBatch(ctx, tx, env, in)
			deleted := make([]plan.StoredBlocker, len(in.items))
			for i := range in.items {
				sb, err := b.remove(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				deleted[i] = sb
			}
			if _, err := b.finish(nil); err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeBlockers(w, deleted, in.list) }, nil
		})
}

type blockerBatch struct {
	refPlans
	in       bulkInput
	newID    func() string
	claims   []claim
	resolved []string       // blockers this batch resolved: each gets a Work Log entry
	removed  []plan.Blocker // blockers this batch deleted
	person   bool           // run by the user, not an agent
}

func newBlockerBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput) *blockerBatch {
	return &blockerBatch{refPlans: refPlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{}}, in: in, newID: env.newID, person: env.change != nil && env.change.Session == humanSession}
}

// blocker returns the batch's copy of the plan holding a stored blocker, and its index there.
func (b *blockerBatch) blocker(id string) (*plan.Document, int, error) {
	pid, err := b.tx.BlockerPlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(pid); err == nil {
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

// storedNow returns a blocker as it's stored now (before this batch's edits are saved).
func (b *blockerBatch) storedNow(id string) (plan.StoredBlocker, error) {
	pid, err := b.tx.BlockerPlanID(b.ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredBlocker{}, fmt.Errorf("blocker not found: %s", id)
	}
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	doc, err := txPlan(b.ctx, b.tx, pid)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	bs, err := storedBlockers(b.ctx, b.tx, doc)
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

func (b *blockerBatch) lookupID(i int) (string, error) {
	id := b.in.ids[i]
	if !b.in.args && !plan.ValidID(id) {
		return "", badID(id)
	}
	return id, nil
}

func (b *blockerBatch) backstop(i int, op string) error {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return checkItemSchema(obj, "blockers", op)
}

// create adds item i as a new blocker on its task's plan, and returns its ID.
func (b *blockerBatch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(blockerFields...); err != nil {
		return "", err
	}
	kind, ok, err := obj.str("kind")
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
		held, _, err := obj.list("holds")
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
	} else if taskID, _, err = obj.str("task_id"); err != nil {
		return "", err
	}
	var doc *plan.Document
	pid, named, err := obj.str("plan_id")
	switch {
	case err != nil:
		return "", err
	case onUser && named: // it can hold up tasks of other plans too, or none
		doc, err = b.plan(pid)
	case onUser && taskID == "":
		return "", errors.New("give holds (the tasks that wait on it), or plan_id")
	default:
		doc, _, err = b.taskOf(field, taskID)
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
	if id, ok, err := obj.str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", badID(id)
		}
		if _, err := b.tx.BlockerPlanID(b.ctx, id); err == nil {
			return "", fmt.Errorf("blocker %s already exists; to change it: gad blockers update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		bl.ID = id
	} else {
		bl.ID = b.newID()
	}
	if _, err := b.apply(obj, doc, &bl); err != nil {
		return "", err
	}
	// A number is kept, so that delete output restores the blocker under the one it had.
	if slug, _, err := obj.str("slug"); err != nil {
		return "", err
	} else if onUser {
		bl.Slug = slug
	}
	if err := b.backstop(i, opCreate); err != nil {
		return "", err
	}
	doc.Blockers = append(doc.Blockers, bl)
	if err := b.setWaits(obj, doc, bl); err != nil {
		return "", err
	}
	return bl.ID, doc.Validate()
}

// update applies item i's fields to its stored blocker. id, plan_id, slug and created_at may only
// be sent equal to the stored value.
func (b *blockerBatch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(blockerFields...); err != nil {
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
	if err := checkStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &bl.ID}, {"plan_id", &bl.PlanID}, {"slug", &bl.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	_, read := obj["updated_at"]
	sentBack := bl.SentBack()
	resolved, err := b.apply(obj, doc, bl)
	if err != nil {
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
	if err := b.backstop(i, opUpdate); err != nil {
		return err
	}
	return doc.Validate()
}

// remove deletes item i's stored blocker and returns it as it was.
func (b *blockerBatch) remove(i int) (plan.StoredBlocker, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(blockerFields...); err != nil {
		return plan.StoredBlocker{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	was, err := b.storedNow(id)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	doc, k, err := b.blocker(id)
	if err != nil {
		return plan.StoredBlocker{}, err
	}
	if err := checkStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredBlocker{}, err
	}
	for _, f := range []struct{ key, stored string }{{"plan_id", was.PlanID}, {"task_id", string(was.TaskID)}} {
		if got, ok, err := obj.str(f.key); err != nil {
			return plan.StoredBlocker{}, err
		} else if ok && got != f.stored {
			return plan.StoredBlocker{}, fmt.Errorf("%s %s doesn't match the stored blocker's %s", f.key, got, f.stored)
		}
	}
	if err := b.backstop(i, opDelete); err != nil {
		return plan.StoredBlocker{}, err
	}
	b.removed = append(b.removed, doc.Blockers[k])
	doc.Blockers = slices.Delete(doc.Blockers, k, k+1)
	doc.Waits = slices.DeleteFunc(doc.Waits, func(w plan.Wait) bool { return w.Waiting() == id || w.On() == id })
	return was, nil
}

func (b *blockerBatch) stamps(planID, id string) (store.Stamps, error) {
	m, err := b.tx.BlockerStamps(b.ctx, planID)
	return m[id], err
}

// apply sets the fields obj gives on bl. Sending an outcome to a blocker that isn't resolved resolves
// it now; resolved_at: null opens it again (and drops the outcome). It reports whether bl went
// from open to resolved.
func (b *blockerBatch) apply(obj object, doc *plan.Document, bl *plan.Blocker) (bool, error) {
	wasResolved, storedOutcome := bl.ResolvedAt != nil, bl.Outcome
	if v, ok, err := obj.nullable("task_id"); err != nil {
		return false, err
	} else if ok && v != nil && *v != string(bl.TaskID) {
		if taskSlugIn(*doc, *v) == "" {
			return false, fmt.Errorf("task_id %s is not a task of plan %s (a blocker can move only within its plan)", *v, doc.Plan.ID)
		}
		bl.TaskID = plan.NullID(*v)
	}
	if v, ok, err := obj.nullable("blocking_task_id"); err != nil {
		return false, err
	} else if ok {
		bl.BlockingTaskID, bl.BlockingTaskRef = "", nil
		if v != nil {
			if _, _, err := b.taskOf("blocking_task_id", *v); err != nil {
				return false, err
			}
			bl.BlockingTaskID = plan.NullID(*v)
		}
	}
	if v, ok, err := obj.str("title"); err != nil {
		return false, err
	} else if ok {
		bl.Title = v
	}
	if v, ok, err := obj.str("kind"); err != nil {
		return false, err
	} else if ok {
		if !plan.BlockerKind(v).Valid() {
			return false, badKind(plan.BlockerKinds, v)
		}
		if k := plan.BlockerKind(v); k.OnUser() != bl.Kind.OnUser() && bl.Kind != "" {
			return false, fmt.Errorf("kind can't change from %s to %s: delete it and add it again", bl.Kind, v)
		}
		bl.Kind = plan.BlockerKind(v)
	}
	for _, f := range []struct {
		key string
		dst **string
	}{{"body", &bl.Body}, {"relevant_files", &bl.RelevantFiles}, {"outcome", &bl.Outcome}, {"resolved_at", &bl.ResolvedAt}} {
		if v, ok, err := obj.nullable(f.key); err != nil {
			return false, err
		} else if ok {
			*f.dst = v
		}
	}
	// An outcome that sends a question back leaves it open. Any other new outcome resolves it now, even beside the "resolved_at": null of list or get output;
	// resolved_at: null with the outcome unchanged opens it again.
	_, hasResolved := obj["resolved_at"]
	outcomeChanged := !eqStr(bl.Outcome, storedOutcome)
	switch {
	case bl.Kind == plan.BlockerQuestion && bl.Outcome != nil && plan.IsSendBack(*bl.Outcome):
		bl.ResolvedAt = nil
	case outcomeChanged && bl.Outcome != nil && bl.ResolvedAt == nil:
		now := b.tx.Now()
		bl.ResolvedAt = &now
	case hasResolved && bl.ResolvedAt == nil:
		bl.Outcome = nil
	}
	return !wasResolved && bl.ResolvedAt != nil, nil
}

// kindOnUser is --kind for every kind that waits on the user.
const kindOnUser = "user"

// setWaits makes the tasks that a user blocker holds up, and what it waits on, those of obj's holds and waits_on. One
// that isn't given stays as it is. A wait is in the plan of what waits, which can be another one.
func (b *blockerBatch) setWaits(obj object, doc *plan.Document, bl plan.Blocker) error {
	holds, hasHolds, err := obj.list("holds")
	if err != nil {
		return err
	}
	on, hasOn, err := obj.list("waits_on")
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
		held, err := b.tx.HeldTasks(b.ctx, bl.ID)
		if err != nil {
			return err
		}
		for _, pid := range held {
			if _, err := b.plan(pid); err != nil {
				return err
			}
		}
		want := map[string]*plan.Document{}
		for _, id := range holds {
			if want[id], _, err = b.taskOf("holds", id); err != nil {
				return err
			}
		}
		for _, d := range b.docs {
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
			if _, _, err := b.taskOf("waits_on", id); err == nil {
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

// finish checks slugs given on create, saves each touched plan once (the store's 🚫 sync runs
// there), then adds a Work Log entry for each blocker resolved, warns about tasks a delete leaves
// 🚫 with no open blocker, and returns the blockers with the given IDs as stored.
func (b *blockerBatch) finish(ids []string) (func(io.Writer) error, error) {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.docs[cl.planID]
		var slug string
		for _, x := range doc.Blockers {
			if x.ID == cl.taskID {
				slug = x.Slug
			}
		}
		for _, x := range doc.Blockers {
			if x.Slug == slug && x.ID != cl.taskID {
				return nil, b.in.itemErr(cl.item, fmt.Errorf("slug %s is taken by blocker %s", slug, x.ID))
			}
		}
	}
	// A task's wait on a task that's resolved by hand is deleted on save (a wait has no state of its own): print it
	// as it was given, resolved.
	ended := map[string]plan.StoredBlocker{}
	for _, id := range b.order {
		if len(b.resolved) == 0 {
			break
		}
		bs, err := storedBlockers(b.ctx, b.tx, *b.docs[id])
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
	for _, id := range b.order {
		saved, err := b.tx.SaveResolved(b.ctx, *b.docs[id], b.resolved, b.newID)
		if err != nil {
			return nil, err
		}
		*b.docs[id] = saved
	}
	for i, id := range ids {
		_, body := b.in.items[i]["body"]
		_, kind := b.in.items[i]["kind"]
		if !body && !kind {
			continue
		}
		for _, d := range b.docs {
			for _, x := range d.Blockers {
				if x.ID == id {
					warnQuestion(b.tx, *d, x)
				}
			}
		}
	}
	for _, x := range b.removed {
		bad, err := b.tx.InvalidBlocked(b.ctx, x.PlanID)
		if err != nil {
			return nil, err
		}
		if slices.Contains(bad, string(x.TaskID)) {
			doc := b.docs[x.PlanID]
			b.tx.Warn("%s %s: stays 🚫 with no open blocker; set its status with gad tasks update", doc.Plan.Slug, taskSlugIn(*doc, string(x.TaskID)))
		}
	}
	if ids == nil {
		return nil, nil
	}
	byID := map[string]plan.StoredBlocker{}
	for _, pid := range b.order {
		bs, err := storedBlockers(b.ctx, b.tx, *b.docs[pid])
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
	return func(w io.Writer) error { return plan.EncodeBlockers(w, out, b.in.list) }, nil
}

// ---- links -----------------------------------------------------------------------------------

// linkFields are the keys a link item may have: a stored link's fields, as `links get` prints
// them. from_ref is read-only and ignored, and so is to_ref for a stored target.
var linkFields = []string{
	"id", "plan_id", "from_task_id", "to_plan_id", "to_task_id", "slug", "title", "kind",
	"orphan", "to_ref", "created_at", "updated_at", "from_ref",
}

// runListLinks prints the links a plan starts, then the related links other plans start to it.
func runListLinks(env Env, args []string) int {
	fs := newFlagSet(env, "gad links list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only links of this kind (origin, related, replaced_by)")
	task := fs.String("task", "", "only links from or to the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "links list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.LinkKind(*kind).Valid() {
		return usageError(env, "links list: %v", badKind(plan.LinkKinds, *kind))
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out []plan.StoredLink
	err := st.View(ctx, func(tx *store.Tx) error {
		doc, err := txPlan(ctx, tx, pos[0])
		if err != nil {
			return err
		}
		own, err := storedLinks(ctx, tx, doc)
		if err != nil {
			return err
		}
		ids, planIDs, err := tx.LinksInto(ctx, doc.Plan.ID)
		if err != nil {
			return err
		}
		var into []plan.StoredLink
		loaded := map[string][]plan.StoredLink{}
		for i, id := range ids {
			ls, ok := loaded[planIDs[i]]
			if !ok {
				other, err := txPlan(ctx, tx, planIDs[i])
				if err != nil {
					return err
				}
				if ls, err = storedLinks(ctx, tx, other); err != nil {
					return err
				}
				loaded[planIDs[i]] = ls
			}
			for _, l := range ls {
				if l.ID == id && l.Kind == plan.LinkRelated {
					into = append(into, l)
				}
			}
		}
		for _, l := range append(own, into...) {
			if (*kind == "" || string(l.Kind) == *kind) && (*task == "" || string(l.FromTaskID) == *task || string(l.ToTaskID) == *task) {
				out = append(out, l)
			}
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeLinks(w, out, true) })
}

// storedLinks returns a loaded plan's links as stored, in plan order.
func storedLinks(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredLink, error) {
	stamps, err := tx.LinkStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredLink, len(doc.Links))
	for i, l := range doc.Links {
		from := doc.Plan.Slug
		if l.FromTaskID != "" {
			from = plan.TaskRef(from, taskSlugIn(doc, string(l.FromTaskID)))
		}
		out[i] = plan.StoredLink{Link: l, CreatedAt: stamps[l.ID].CreatedAt, UpdatedAt: stamps[l.ID].UpdatedAt, FromRef: from}
	}
	return out, nil
}

// runGetLink prints one link, or several as a list, in argument order.
func runGetLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "links get: want one or more <link-id>")
	}
	in, err := idsInputFor(pos, "links", "link")
	if err != nil {
		return fail(env, "%v", err)
	}
	st, code := openFor(env, *dbPath, "link", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var out []plan.StoredLink
	err = st.View(ctx, func(tx *store.Tx) error {
		b := newLinkBatch(ctx, tx, env, in)
		for _, id := range pos {
			sl, err := b.storedNow(id)
			if err != nil {
				return err
			}
			out = append(out, sl)
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeLinks(w, out, in.list) })
}

// runCreateLink adds one link, or every link in a {"links": […]} body, and prints them.
func runCreateLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "links create: want at most one JSON object")
	}
	in, err := readItems(env, argAt(pos, 0), "links", "link")
	if err != nil {
		return fail(env, "%v", err)
	}
	id := ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("plan_id")
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", id, "to see the result: gad links list <plan-id>",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newLinkBatch(ctx, tx, env, in)
			ids := make([]string, len(in.items))
			for i := range in.items {
				id, err := b.create(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				ids[i] = id
			}
			return b.finish(ids)
		})
}

// runUpdateLink changes the fields given for one link or a body of them.
func runUpdateLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, id, code := updateArgs(env, pos, "links", "link")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "link", id, "to see the result: gad links get "+id,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newLinkBatch(ctx, tx, env, in)
			for i := range in.items {
				if err := b.update(i); err != nil {
					return nil, in.itemErr(i, err)
				}
			}
			return b.finish(in.ids)
		})
}

// runDeleteLink deletes links and prints them as they were.
func runDeleteLink(env Env, args []string) int {
	fs := newFlagSet(env, "gad links delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, first, code := deleteArgs(env, pos, "links", "link")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "link", first, lostDeletes,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newLinkBatch(ctx, tx, env, in)
			deleted := make([]plan.StoredLink, len(in.items))
			for i := range in.items {
				sl, err := b.remove(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				deleted[i] = sl
			}
			if _, err := b.finish(nil); err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeLinks(w, deleted, in.list) }, nil
		})
}

type linkBatch struct {
	refPlans
	in     bulkInput
	newID  func() string
	claims []claim
}

func newLinkBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput) *linkBatch {
	return &linkBatch{refPlans: refPlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{}}, in: in, newID: env.newID}
}

func (b *linkBatch) link(id string) (*plan.Document, int, error) {
	pid, err := b.tx.LinkPlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(pid); err == nil {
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

func (b *linkBatch) storedNow(id string) (plan.StoredLink, error) {
	pid, err := b.tx.LinkPlanID(b.ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredLink{}, fmt.Errorf("link not found: %s", id)
	}
	if err != nil {
		return plan.StoredLink{}, err
	}
	doc, err := txPlan(b.ctx, b.tx, pid)
	if err != nil {
		return plan.StoredLink{}, err
	}
	ls, err := storedLinks(b.ctx, b.tx, doc)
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

func (b *linkBatch) lookupID(i int) (string, error) {
	id := b.in.ids[i]
	if !b.in.args && !plan.ValidID(id) {
		return "", badID(id)
	}
	return id, nil
}

func (b *linkBatch) backstop(i int, op string) error {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return checkItemSchema(obj, "links", op)
}

func (b *linkBatch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(linkFields...); err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "kind"} {
		if _, ok := obj[f]; !ok {
			return "", fmt.Errorf("%s is required", f)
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
	l := plan.Link{PlanID: planID}
	if id, ok, err := obj.str("id"); err != nil {
		return "", err
	} else if ok {
		if !plan.ValidID(id) {
			return "", badID(id)
		}
		if _, err := b.tx.LinkPlanID(b.ctx, id); err == nil {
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
	if err := ignoreSlug(obj); err != nil {
		return "", err
	}
	if err := b.backstop(i, opCreate); err != nil {
		return "", err
	}
	doc.Links = append(doc.Links, l)
	return l.ID, doc.Validate()
}

func (b *linkBatch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(linkFields...); err != nil {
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
	m, err := b.tx.LinkStamps(b.ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	st := m[id]
	if err := checkStale(obj, st); err != nil {
		return err
	}
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &l.ID}, {"plan_id", &l.PlanID}, {"slug", &l.Slug}, {"created_at", &st.CreatedAt}} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			return err
		}
	}
	if err := b.apply(obj, doc, l); err != nil {
		return err
	}
	if err := b.backstop(i, opUpdate); err != nil {
		return err
	}
	return doc.Validate()
}

func (b *linkBatch) remove(i int) (plan.StoredLink, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(linkFields...); err != nil {
		return plan.StoredLink{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredLink{}, err
	}
	was, err := b.storedNow(id)
	if err != nil {
		return plan.StoredLink{}, err
	}
	doc, k, err := b.link(id)
	if err != nil {
		return plan.StoredLink{}, err
	}
	if err := checkStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredLink{}, err
	}
	if got, ok, err := obj.str("plan_id"); err != nil {
		return plan.StoredLink{}, err
	} else if ok && got != was.PlanID {
		return plan.StoredLink{}, fmt.Errorf("plan_id %s doesn't match the stored link's %s", got, was.PlanID)
	}
	if err := b.backstop(i, opDelete); err != nil {
		return plan.StoredLink{}, err
	}
	doc.Links = slices.Delete(doc.Links, k, k+1)
	return was, nil
}

// apply sets the fields obj gives on l. The target is to_task_id (in any plan; to_plan_id follows
// from it), to_plan_id alone, or, with neither, to_ref: text the store links when it names a
// stored plan or task ("plan-b", "plan-b:2.1"), and keeps as an orphan otherwise.
func (b *linkBatch) apply(obj object, doc *plan.Document, l *plan.Link) error {
	if v, ok, err := obj.nullable("from_task_id"); err != nil {
		return err
	} else if ok {
		l.FromTaskID = ""
		if v != nil {
			if taskSlugIn(*doc, *v) == "" {
				return fmt.Errorf("from_task_id %s is not a task of plan %s", *v, doc.Plan.ID)
			}
			l.FromTaskID = plan.NullID(*v)
		}
	}
	if v, ok, err := obj.str("title"); err != nil {
		return err
	} else if ok {
		l.Title = v
	}
	if v, ok, err := obj.str("kind"); err != nil {
		return err
	} else if ok {
		if !plan.LinkKind(v).Valid() {
			return badKind(plan.LinkKinds, v)
		}
		l.Kind = plan.LinkKind(v)
	}
	toTask, hasTask, err := obj.nullable("to_task_id")
	if err != nil {
		return err
	}
	toPlan, hasPlan, err := obj.nullable("to_plan_id")
	if err != nil {
		return err
	}
	ref, hasRef, err := obj.nullable("to_ref")
	if err != nil {
		return err
	}
	if hasTask {
		l.ToTaskID = ""
		if toTask != nil {
			d, _, err := b.taskOf("to_task_id", *toTask)
			if err != nil {
				return err
			}
			if hasPlan && (toPlan == nil || *toPlan != d.Plan.ID) {
				return fmt.Errorf("to_plan_id %s is not the plan of to_task_id %s (%s)", plain(toPlan), *toTask, d.Plan.ID)
			}
			l.ToTaskID, l.ToPlanID = plan.NullID(*toTask), plan.NullID(d.Plan.ID)
		}
	}
	if hasPlan && (!hasTask || toTask == nil) {
		l.ToPlanID = ""
		if toPlan != nil {
			if _, err := b.plan(*toPlan); err != nil {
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

func (b *linkBatch) finish(ids []string) (func(io.Writer) error, error) {
	for c := len(b.claims) - 1; c >= 0; c-- {
		cl := b.claims[c]
		doc := b.docs[cl.planID]
		var slug string
		for _, x := range doc.Links {
			if x.ID == cl.taskID {
				slug = x.Slug
			}
		}
		for _, x := range doc.Links {
			if x.Slug == slug && x.ID != cl.taskID {
				return nil, b.in.itemErr(cl.item, fmt.Errorf("slug %s is taken by link %s", slug, x.ID))
			}
		}
	}
	for _, id := range b.order {
		res, err := b.tx.SaveByID(b.ctx, *b.docs[id])
		if err != nil {
			return nil, err
		}
		*b.docs[id] = res.Doc
	}
	if ids == nil {
		return nil, nil
	}
	byID := map[string]plan.StoredLink{}
	for _, pid := range b.order {
		ls, err := storedLinks(b.ctx, b.tx, *b.docs[pid])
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
	return func(w io.Writer) error { return plan.EncodeLinks(w, out, b.in.list) }, nil
}

// createRequestBlockers files questions or actions on a request: every item names it, with request_id ("16", "r16" or
// its ID). It prints the request, with its blockers.
func createRequestBlockers(env Env, dbPath string, dryRun bool, in bulkInput) int {
	first, _, _ := in.items[0].str("request_id")
	return refsCommand(env, dbPath, dryRun, "request", first, "to see it: gad requests get "+first,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var r store.Request
			for i, obj := range in.items {
				if err := obj.checkKeys("request_id", "kind", "title", "body"); err != nil {
					return nil, in.itemErr(i, err)
				}
				ref, ok, err := obj.str("request_id")
				if err != nil || !ok || ref == "" {
					return nil, in.itemErr(i, errors.Join(err, errors.New("request_id is required in each, or in none")))
				}
				var b store.NewRequestBlocker
				kind, _, err := obj.str("kind")
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				b.Kind = plan.BlockerKind(kind)
				if b.Title, _, err = obj.str("title"); err != nil {
					return nil, in.itemErr(i, err)
				}
				if b.Body, _, err = obj.nullable("body"); err != nil {
					return nil, in.itemErr(i, err)
				}
				made, err := tx.AddRequestBlocker(ctx, ref, b)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				if r.ID != "" && made.RequestID != r.ID { // the output is the one request
					return nil, in.itemErr(i, fmt.Errorf("request %s isn't request %s, which the first item names: one request at a time", ref, r.Slug))
				}
				if r, err = tx.Request(ctx, made.RequestID); err != nil {
					return nil, err
				}
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

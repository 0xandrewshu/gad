package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The artifacts commands list, add, change and remove a
// plan's files and web pages. They mirror the links commands, and are the only way to add one: gad
// stores where a file is, never what it says, and gives it its label.

// artifactFields are the keys an artifact item may have: a stored artifact's fields, as
// `artifacts get` prints them. label is read-only and ignored.
var artifactFields = []string{
	"id", "plan_id", "slug", "title", "kind", "target", "task_ids", "created_at", "updated_at", "label",
}

// runListArtifacts prints a plan's artifacts, in label order.
func runListArtifacts(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only artifacts of this kind")
	task := fs.String("task", "", "only artifacts of the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "artifacts list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.ArtifactKind(*kind).Valid() {
		return usageError(env, "artifacts list: %v", badKind(plan.ArtifactKinds, *kind))
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out []plan.StoredArtifact
	err := st.View(ctx, func(tx *store.Tx) error {
		doc, err := txPlan(ctx, tx, pos[0])
		if err != nil {
			return err
		}
		all, err := storedArtifacts(ctx, tx, doc)
		for _, a := range all {
			if (*kind == "" || string(a.Kind) == *kind) && (*task == "" || slices.Contains(a.TaskIDs, *task)) {
				out = append(out, a)
			}
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeArtifacts(w, out, true) })
}

// storedArtifacts returns a loaded plan's artifacts as stored, in label order.
func storedArtifacts(ctx context.Context, tx *store.Tx, doc plan.Document) ([]plan.StoredArtifact, error) {
	stamps, err := tx.ArtifactStamps(ctx, doc.Plan.ID)
	if err != nil {
		return nil, err
	}
	out := make([]plan.StoredArtifact, len(doc.Artifacts))
	for i, a := range doc.Artifacts {
		out[i] = plan.StoredArtifact{Artifact: a, CreatedAt: stamps[a.ID].CreatedAt, UpdatedAt: stamps[a.ID].UpdatedAt, LabelText: a.Label()}
	}
	return out, nil
}

// runGetArtifact prints one artifact, or several as a list, in argument order.
func runGetArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts get")
	dbPath := dbFlag(env, fs)
	withText := fs.Bool("text", false, "with the file's text and file_version, from the database, else from --dir")
	dir := fs.String("dir", "plans", "the plans directory")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "artifacts get: want one or more <artifact-id>")
	}
	if _, _, ok := requestArtifactRef(pos[0]); ok {
		return getRequestArtifact(env, *dbPath, pos, *withText)
	}
	in, err := idsInputFor(pos, "artifacts", "artifact")
	if err != nil {
		return fail(env, "%v", err)
	}
	st, code := openFor(env, *dbPath, "artifact", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out []plan.StoredArtifact
	var texts []artifactText
	files := env.noteFiles(*dir)
	// One transaction, so the text is the one of the target printed with it.
	err = st.View(ctx, func(tx *store.Tx) error {
		b := newArtifactBatch(ctx, tx, env, in, "")
		for _, id := range pos {
			a, err := b.storedNow(id)
			if err != nil {
				return err
			}
			out = append(out, a)
			if *withText {
				t, err := files.withText(ctx, tx, a)
				if err != nil {
					return fmt.Errorf("%s: %w", a.Target, err)
				}
				texts = append(texts, t)
			}
		}
		return nil
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if !*withText {
		return output(env, func(w io.Writer) error { return plan.EncodeArtifacts(w, out, in.list) })
	}
	if !in.list && len(texts) == 1 {
		return output(env, encodeIndented(map[string]artifactText{"artifact": texts[0]}))
	}
	return output(env, encodeIndented(map[string][]artifactText{"artifacts": texts}))
}

const artifactDirUsage = "the plans directory, to check that a new target's file is there"

// runCreateArtifact adds one artifact, or every one in an {"artifacts": […]} body, and prints them.
func runCreateArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	dir := fs.String("dir", "plans", artifactDirUsage)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "artifacts create: want at most one JSON object")
	}
	in, err := readItems(env, argAt(pos, 0), "artifacts", "artifact")
	if err != nil {
		return fail(env, "%v", err)
	}
	if len(in.items) > 0 {
		if _, ok := in.items[0]["request_id"]; ok {
			return createRequestArtifacts(env, *dbPath, *dryRun, in)
		}
	}
	id := ""
	if len(in.items) > 0 {
		id, _, _ = in.items[0].str("plan_id")
	}
	return refsCommand(env, *dbPath, *dryRun, "plan", id, "to see the result: gad artifacts list <plan-id>",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newArtifactBatch(ctx, tx, env, in, *dir)
			ids := make([]string, len(in.items))
			for i := range in.items {
				id, err := b.create(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				ids[i] = id
			}
			enc, err := b.finish(ids)
			if err == nil && !*dryRun {
				err = env.noteFiles(*dir).write(ctx, tx, b.writes)
			}
			return enc, err
		})
}

// runUpdateArtifact changes the fields given for one artifact or a body of them.
func runUpdateArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	dir := fs.String("dir", "plans", artifactDirUsage)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, id, code := updateArgs(env, pos, "artifacts", "artifact")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "artifact", id, "to see the result: gad artifacts get "+id,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newArtifactBatch(ctx, tx, env, in, *dir)
			for i := range in.items {
				if err := b.update(i); err != nil {
					return nil, in.itemErr(i, err)
				}
			}
			enc, err := b.finish(in.ids)
			if err == nil && !*dryRun {
				err = env.noteFiles(*dir).write(ctx, tx, b.writes)
			}
			return enc, err
		})
}

// runDeleteArtifact deletes artifacts and prints them as they were. The files themselves stay.
func runDeleteArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, first, code := deleteArgs(env, pos, "artifacts", "artifact")
	if code != ExitOK {
		return code
	}
	return refsCommand(env, *dbPath, *dryRun, "artifact", first, lostDeletes,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			b := newArtifactBatch(ctx, tx, env, in, "")
			deleted := make([]plan.StoredArtifact, len(in.items))
			for i := range in.items {
				a, err := b.remove(i)
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				deleted[i] = a
			}
			if _, err := b.finish(nil); err != nil {
				return nil, err
			}
			return func(w io.Writer) error { return plan.EncodeArtifacts(w, deleted, in.list) }, nil
		})
}

// artifactBatch applies artifact items to the plans they touch, in one transaction.
type artifactBatch struct {
	refPlans
	env   Env
	in    bulkInput
	dir   string         // the plans directory new targets are looked for in
	items map[string]int // artifact ID -> the item that set its target or slug, to blame for a clash
	// writes are the texts that items give their files, written once every item has passed its checks.
	writes []fileWrite
}

func newArtifactBatch(ctx context.Context, tx *store.Tx, env Env, in bulkInput, dir string) *artifactBatch {
	return &artifactBatch{
		refPlans: refPlans{ctx: ctx, tx: tx, docs: map[string]*plan.Document{}},
		env:      env, in: in, dir: dir, items: map[string]int{},
	}
}

func (b *artifactBatch) artifact(id string) (*plan.Document, int, error) {
	pid, err := b.tx.ArtifactPlanID(b.ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.plan(pid); err == nil {
			if i := slices.IndexFunc(d.Artifacts, func(a plan.Artifact) bool { return a.ID == id }); i >= 0 {
				return d, i, nil
			}
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, -1, fmt.Errorf("artifact not found: %s", id)
	}
	return nil, -1, err
}

// storedNow reads an artifact as it's stored, whatever the batch has changed since.
func (b *artifactBatch) storedNow(id string) (plan.StoredArtifact, error) {
	pid, err := b.tx.ArtifactPlanID(b.ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredArtifact{}, fmt.Errorf("artifact not found: %s", id)
	}
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	doc, err := txPlan(b.ctx, b.tx, pid)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	as, err := storedArtifacts(b.ctx, b.tx, doc)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	for _, a := range as {
		if a.ID == id {
			return a, nil
		}
	}
	return plan.StoredArtifact{}, fmt.Errorf("artifact not found: %s", id)
}

func (b *artifactBatch) lookupID(i int) (string, error) {
	id := b.in.ids[i]
	if !b.in.args && !plan.ValidID(id) {
		return "", badID(id)
	}
	return id, nil
}

func (b *artifactBatch) backstop(i int, op string) error {
	obj := b.in.items[i]
	if _, ok := obj["id"]; !ok && b.in.ids[i] != "" {
		obj = cloneWith(obj, "id", strconv.Quote(b.in.ids[i]))
	}
	return checkItemSchema(obj, "artifacts", op)
}

func (b *artifactBatch) create(i int) (string, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(append(artifactFields, "text", "file_version")...); err != nil {
		return "", err
	}
	text, base, hasText, err := takeText(obj, false)
	if err != nil {
		return "", err
	}
	for _, f := range []string{"plan_id", "title", "target"} {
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
	a := plan.Artifact{PlanID: planID}
	id, hasID, err := obj.str("id")
	switch {
	case err != nil:
		return "", err
	case !hasID:
		a.ID = b.env.newID()
	case !plan.ValidID(id):
		return "", badID(id)
	default:
		if _, err := b.tx.ArtifactPlanID(b.ctx, id); err == nil {
			return "", fmt.Errorf("artifact %s already exists; to change it: gad artifacts update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		a.ID = id
	}
	if a.Slug, _, err = obj.str("slug"); err != nil {
		return "", err
	}
	if a.Slug != "" && !hasID {
		return "", errors.New("leave slug out: gad gives a new artifact its number (a slug is taken only with the id of a deleted one, to restore it)")
	}
	if err := b.apply(obj, doc, &a); err != nil {
		return "", err
	}
	if hasText {
		if err := b.addWrite(a.ID, a.Target, text, base); err != nil {
			return "", err
		}
	} else if err := b.checkFile(a.Target); err != nil {
		return "", err
	}
	if err := kindFor(obj, &a); err != nil {
		return "", err
	}
	if _, ok := plan.ArtifactNumber(a.Slug, a.Kind); a.Slug != "" && !ok {
		return "", fmt.Errorf("slug %q isn't %s-<number>", a.Slug, a.Kind)
	}
	if err := b.backstop(i, opCreate); err != nil {
		return "", err
	}
	doc.Artifacts = append(doc.Artifacts, a)
	b.items[a.ID] = i
	return a.ID, nil
}

// addWrite has the file written with the text once the batch has passed its checks.
func (b *artifactBatch) addWrite(id, target string, text []byte, base string) error {
	if plan.IsURL(target) {
		return errors.New("text is for a file, and the target is a web page")
	}
	if slices.ContainsFunc(b.writes, func(w fileWrite) bool { return w.target == target }) {
		return fmt.Errorf("%s gets text from two items", target)
	}
	if len(text) > store.MaxArtifactText {
		return fmt.Errorf("text is %d KB, over the limit of %d KB", len(text)>>10, store.MaxArtifactText>>10)
	}
	b.writes = append(b.writes, fileWrite{id, target, text, base})
	return nil
}

// kindFor sets a new artifact's kind: the one given, or the one its target says.
func kindFor(obj object, a *plan.Artifact) error {
	k, ok, err := obj.str("kind")
	switch {
	case err != nil:
		return err
	case !ok:
		if a.Kind = plan.KindOfTarget(a.Target); a.Kind == "" {
			return fmt.Errorf("target %s isn't in a folder that says its kind (logs, mocks, notes, research, tasks, todos): give kind", a.Target)
		}
	case !plan.ArtifactKind(k).Valid():
		return badKind(plan.ArtifactKinds, k)
	default:
		a.Kind = plan.ArtifactKind(k)
	}
	return nil
}

// checkFile looks for a file target in the plans directory. A missing one is a warning, since it may
// be on another branch, unless the path works from here instead, which is a mistake gad can name.
func (b *artifactBatch) checkFile(target string) error {
	if plan.IsURL(target) {
		return nil
	}
	if _, err := os.Stat(b.dir); err != nil {
		return nil //nolint:nilerr // no plans directory here: nothing to check against
	}
	p := filepath.FromSlash(target)
	if _, err := os.Stat(filepath.Join(b.dir, p)); err == nil || !os.IsNotExist(err) {
		return nil //nolint:nilerr // there, or not ours to judge
	}
	if _, err := os.Stat(p); err == nil {
		if rel, err := filepath.Rel(b.dir, p); err == nil {
			return fmt.Errorf("target %s: write it relative to the plan's file: %s", target, filepath.ToSlash(rel))
		}
	}
	warnf(b.env, "%s isn't there (saved anyway; it may be on another branch)", filepath.ToSlash(filepath.Join(b.dir, p)))
	return nil
}

func (b *artifactBatch) update(i int) error {
	obj := b.in.items[i]
	if err := obj.checkKeys(append(artifactFields, "text", "file_version")...); err != nil {
		return err
	}
	text, base, hasText, err := takeText(obj, true)
	if err != nil {
		return err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return err
	}
	doc, k, err := b.artifact(id)
	if err != nil {
		return err
	}
	a := &doc.Artifacts[k]
	m, err := b.tx.ArtifactStamps(b.ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	st := m[id]
	if err := checkStale(obj, st); err != nil {
		return err
	}
	kind := string(a.Kind)
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &a.ID}, {"plan_id", &a.PlanID}, {"slug", &a.Slug}, {"kind", &kind}, {"created_at", &st.CreatedAt}} {
		if err := obj.unchanged(f.key, f.stored); err != nil {
			if f.key == "kind" || f.key == "slug" {
				return fmt.Errorf("%w; people know it as %s: to give it another kind, delete it and add it again", err, a.Label())
			}
			return err
		}
	}
	was := a.Target
	if err := b.apply(obj, doc, a); err != nil {
		return err
	}
	if hasText {
		if err := b.addWrite(a.ID, a.Target, text, base); err != nil {
			return err
		}
	} else if a.Target != was {
		if err := b.checkFile(a.Target); err != nil {
			return err
		}
	}
	if a.Target != was {
		b.items[id] = i
	}
	return b.backstop(i, opUpdate)
}

func (b *artifactBatch) remove(i int) (plan.StoredArtifact, error) {
	obj := b.in.items[i]
	if err := obj.checkKeys(artifactFields...); err != nil {
		return plan.StoredArtifact{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	was, err := b.storedNow(id)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	doc, k, err := b.artifact(id)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	if err := checkStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredArtifact{}, err
	}
	if got, ok, err := obj.str("plan_id"); err != nil {
		return plan.StoredArtifact{}, err
	} else if ok && got != was.PlanID {
		return plan.StoredArtifact{}, fmt.Errorf("plan_id %s doesn't match the stored artifact's %s", got, was.PlanID)
	}
	if err := b.backstop(i, opDelete); err != nil {
		return plan.StoredArtifact{}, err
	}
	doc.Artifacts = slices.Delete(doc.Artifacts, k, k+1)
	return was, nil
}

// apply sets the title, target and tasks obj gives on a, and checks them. Tasks may be given by
// number, since the plan is known; obj then gets their IDs, which is what the schema wants.
func (b *artifactBatch) apply(obj object, doc *plan.Document, a *plan.Artifact) error {
	if v, ok, err := obj.str("title"); err != nil {
		return err
	} else if ok {
		a.Title = v
	}
	if v, ok, err := obj.str("target"); err != nil {
		return err
	} else if ok {
		a.Target = v
	}
	if raw, ok := obj["task_ids"]; ok {
		var refs []string
		if err := json.Unmarshal(raw, &refs); err != nil || refs == nil {
			return errors.New("task_ids: want a list of tasks ([] for the plan as a whole)")
		}
		ids := make([]string, len(refs))
		for i, ref := range refs {
			slug := strings.TrimPrefix(ref, doc.Plan.Slug+":")
			k := slices.IndexFunc(doc.Tasks, func(t plan.Task) bool { return t.ID == ref || t.Slug == slug })
			if k < 0 {
				return fmt.Errorf("task_ids: no task %s in plan %s", ref, doc.Plan.Slug)
			}
			ids[i] = doc.Tasks[k].ID
		}
		a.TaskIDs = ids
		fixed, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		obj["task_ids"] = fixed
	}
	if msg := doc.CheckArtifact(*a); msg != "" {
		return errors.New(msg)
	}
	return nil
}

// finish checks that no two artifacts of a plan share a target or a slug, now that every item has
// run (so two may trade files), saves each plan once, and returns how to print the ones in ids.
func (b *artifactBatch) finish(ids []string) (func(io.Writer) error, error) {
	for _, pid := range b.order {
		as := b.docs[pid].Artifacts
		for i, a := range as {
			item, ok := b.items[a.ID]
			if !ok {
				continue
			}
			for j, o := range as {
				// Of two items that clash, blame the second.
				if other, both := b.items[o.ID]; i == j || both && other > item {
					continue
				}
				if o.Target == a.Target {
					name := o.Label()
					if name == "" {
						name = "another new artifact"
					}
					return nil, b.in.itemErr(item, fmt.Errorf("target %s is already %s (%s); to tie it to more tasks, update its task_ids", a.Target, name, o.ID))
				}
				if o.Slug != "" && o.Slug == a.Slug {
					return nil, b.in.itemErr(item, fmt.Errorf("slug %s is taken by artifact %s", a.Slug, o.ID))
				}
			}
		}
	}
	byID := map[string]plan.StoredArtifact{}
	for _, pid := range b.order {
		res, err := b.tx.SaveByID(b.ctx, *b.docs[pid])
		if err != nil {
			return nil, err
		}
		as, err := storedArtifacts(b.ctx, b.tx, res.Doc)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			byID[a.ID] = a
		}
	}
	out := make([]plan.StoredArtifact, len(ids))
	for i, id := range ids {
		a, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("artifact %s missing after save", id)
		}
		out[i] = a
	}
	return func(w io.Writer) error { return plan.EncodeArtifacts(w, out, b.in.list) }, nil
}

// requestArtifactRef splits a request's artifact as people name it, "r16:note-1", into the request and the artifact.
func requestArtifactRef(ref string) (request, artifact string, ok bool) {
	request, artifact, ok = strings.Cut(ref, ":")
	if !ok || len(request) < 2 || request[0] != 'r' || strings.Trim(request[1:], "0123456789") != "" || artifact == "" {
		return "", "", false
	}
	return request, artifact, true
}

// getRequestArtifact prints one artifact of a request (r16:note-1), with its text when withText.
func getRequestArtifact(env Env, dbPath string, pos []string, withText bool) int {
	if len(pos) > 1 {
		return usageError(env, "artifacts get: one request's artifact at a time")
	}
	request, artifact, _ := requestArtifactRef(pos[0])
	st, code := openFor(env, dbPath, "request", request)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out struct {
		store.RequestArtifact
		Text *string `json:"text,omitempty"`
	}
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		if out.RequestArtifact, err = tx.RequestArtifact(ctx, request, artifact); err != nil {
			return err
		}
		if withText {
			out.Text, err = tx.ArtifactText(ctx, out.ID)
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, encodeIndented(map[string]any{"artifact": out}))
}

// createRequestArtifacts adds notes or links to a request: every item names it, with request_id ("16", "r16" or its
// ID). It prints the request, with its artifacts.
func createRequestArtifacts(env Env, dbPath string, dryRun bool, in bulkInput) int {
	first, _, _ := in.items[0].str("request_id")
	return refsCommand(env, dbPath, dryRun, "request", first, "to see it: gad requests get "+first,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var r store.Request
			for i, obj := range in.items {
				if err := obj.checkKeys("request_id", "kind", "title", "target", "text"); err != nil {
					return nil, in.itemErr(i, err)
				}
				ref, ok, err := obj.str("request_id")
				if err != nil || !ok || ref == "" {
					return nil, in.itemErr(i, errors.Join(err, errors.New("request_id is required in each, or in none")))
				}
				var a store.NewRequestArtifact
				kind, _, err := obj.str("kind")
				if err != nil {
					return nil, in.itemErr(i, err)
				}
				a.Kind = plan.ArtifactKind(kind)
				if a.Title, _, err = obj.str("title"); err != nil {
					return nil, in.itemErr(i, err)
				}
				if a.Target, _, err = obj.str("target"); err != nil {
					return nil, in.itemErr(i, err)
				}
				if a.Text, _, err = obj.nullable("text"); err != nil {
					return nil, in.itemErr(i, err)
				}
				made, err := tx.AddRequestArtifact(ctx, ref, a)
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

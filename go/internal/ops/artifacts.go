package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// The artifacts commands' work on the database.

// ArtifactFields are the keys an artifact item may have: a stored artifact's fields, as
// `artifacts get` prints them. label is read-only: sent back as printed, it's ignored, and changed, refused.
var ArtifactFields = []string{
	"id", "plan_id", "slug", "title", "kind", "target", "task_ids", "created_at", "updated_at", "label",
}

// ArtifactBatch applies artifact items to the plans they touch, in one transaction.
type ArtifactBatch struct {
	RefPlans
	in     BulkInput
	newID  func() string
	warn   func(format string, args ...any)
	dir    string         // the plans directory new targets are looked for in; "" for none (a server reads no paths)
	itemOf map[string]int // artifact ID -> the item that set its target or slug, to blame for a clash
	// writes are the texts that items give their files, written once every item has passed its checks.
	Writes []FileWrite
}

// NewArtifactBatch starts a batch of artifact items in tx. newID makes the IDs of what it adds, warn prints a warning,
// and dir is the plans directory new targets are looked for in ("" to look nowhere).
func NewArtifactBatch(ctx context.Context, tx *store.Tx, in BulkInput, newID func() string, warn func(string, ...any), dir string) *ArtifactBatch {
	return &ArtifactBatch{
		RefPlans: RefPlans{Ctx: ctx, Tx: tx, Docs: map[string]*plan.Document{}},
		in:       in, newID: newID, warn: warn, dir: dir, itemOf: map[string]int{},
	}
}

func (b *ArtifactBatch) Artifact(id string) (*plan.Document, int, error) {
	pid, err := b.Tx.ArtifactPlanID(b.Ctx, id)
	if err == nil {
		var d *plan.Document
		if d, err = b.Plan(pid); err == nil {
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

// readOnly refuses a label sent with another value than the stored artifact's: gad numbers it.
func (b *ArtifactBatch) readOnly(obj Object, id string) error {
	if _, ok := obj["label"]; !ok {
		return nil
	}
	printed, err := b.StoredNow(id)
	if err != nil {
		return err
	}
	return obj.ReadOnly(printed, "label")
}

// StoredNow reads an artifact as it's stored, whatever the batch has changed since.
func (b *ArtifactBatch) StoredNow(id string) (plan.StoredArtifact, error) {
	pid, err := b.Tx.ArtifactPlanID(b.Ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return plan.StoredArtifact{}, fmt.Errorf("artifact not found: %s", id)
	}
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	doc, err := LoadPlan(b.Ctx, b.Tx, pid)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	as, err := StoredArtifacts(b.Ctx, b.Tx, doc)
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

func (b *ArtifactBatch) lookupID(i int) (string, error) {
	id := b.in.IDs[i]
	if !b.in.Args && !plan.ValidID(id) {
		return "", BadID(id)
	}
	return id, nil
}

func (b *ArtifactBatch) backstop(i int, op string) error {
	obj := b.in.Items[i]
	if _, ok := obj["id"]; !ok && b.in.IDs[i] != "" {
		obj = CloneWith(obj, "id", strconv.Quote(b.in.IDs[i]))
	}
	return CheckItemSchema(obj, "artifacts", op)
}

func (b *ArtifactBatch) Create(i int) (string, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(append(ArtifactFields, "text", "file_version")...); err != nil {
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
	a := plan.Artifact{PlanID: planID}
	id, hasID, err := obj.Str("id")
	switch {
	case err != nil:
		return "", err
	case !hasID:
		a.ID = b.newID()
	case !plan.ValidID(id):
		return "", BadID(id)
	default:
		if _, err := b.Tx.ArtifactPlanID(b.Ctx, id); err == nil {
			return "", fmt.Errorf("artifact %s already exists; to change it: gad artifacts update %s", id, id)
		} else if !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		a.ID = id
	}
	if a.Slug, _, err = obj.Str("slug"); err != nil {
		return "", err
	}
	if a.Slug != "" && !hasID {
		return "", errors.New("leave slug out: gad gives a new artifact its number (a slug is taken only with the id of a deleted one, to restore it)")
	}
	if err := b.apply(obj, doc, &a); err != nil {
		return "", err
	}
	if hasText {
		if err := b.addWrite(a.ID, a.PlanID, a.Target, text, base); err != nil {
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
	if err := b.backstop(i, OpCreate); err != nil {
		return "", err
	}
	doc.Artifacts = append(doc.Artifacts, a)
	b.itemOf[a.ID] = i
	return a.ID, nil
}

// addWrite has the file written with the text once the batch has passed its checks.
func (b *ArtifactBatch) addWrite(id, planID, target string, text []byte, base string) error {
	if plan.IsURL(target) {
		return errors.New("text is for a file, and the target is a web page")
	}
	// Two items writing one target of one plan clash. Two plans' notes/status.md are two texts, stored apart, unless
	// they're files in one plans directory on this machine.
	if slices.ContainsFunc(b.Writes, func(w FileWrite) bool { return w.target == target && (w.planID == planID || b.dir != "") }) {
		return fmt.Errorf("%s gets text from two items", target)
	}
	if len(text) > store.MaxArtifactText {
		return fmt.Errorf("text is %d KB, over the limit of %d KB", len(text)>>10, store.MaxArtifactText>>10)
	}
	b.Writes = append(b.Writes, FileWrite{id, planID, target, text, base})
	return nil
}

// kindFor sets a new artifact's kind: the one given, or the one its target says.
func kindFor(obj Object, a *plan.Artifact) error {
	k, ok, err := obj.Str("kind")
	switch {
	case err != nil:
		return err
	case !ok:
		if a.Kind = plan.KindOfTarget(a.Target); a.Kind == "" {
			return fmt.Errorf("target %s isn't in a folder that says its kind (logs, mocks, notes, research, tasks, todos): give kind", a.Target)
		}
	case !plan.ArtifactKind(k).Valid():
		return BadKind(plan.ArtifactKinds, k)
	default:
		a.Kind = plan.ArtifactKind(k)
	}
	return nil
}

// checkFile looks for a file target in the plans directory. A missing one is a warning, since it may
// be on another branch, unless the path works from here instead, which is a mistake gad can name.
func (b *ArtifactBatch) checkFile(target string) error {
	return CheckTargetFile(b.dir, target, b.warn)
}

// CheckTargetFile looks for a file target in the plans directory dir ("" for none). A missing one is a warning, since
// it may be on another branch, unless the path works from here instead, which is a mistake gad can name.
func CheckTargetFile(dir, target string, warn func(string, ...any)) error {
	if plan.IsURL(target) || dir == "" {
		return nil
	}
	if _, err := os.Stat(dir); err != nil {
		return nil //nolint:nilerr // no plans directory here: nothing to check against
	}
	p := filepath.FromSlash(target)
	if _, err := os.Stat(filepath.Join(dir, p)); err == nil || !os.IsNotExist(err) {
		return nil //nolint:nilerr // there, or not ours to judge
	}
	if _, err := os.Stat(p); err == nil {
		if rel, err := filepath.Rel(dir, p); err == nil {
			return fmt.Errorf("target %s: write it relative to the plan's file: %s", target, filepath.ToSlash(rel))
		}
	}
	warn("%s isn't there (saved anyway; it may be on another branch)", filepath.ToSlash(filepath.Join(dir, p)))
	return nil
}

func (b *ArtifactBatch) Update(i int) error {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(append(ArtifactFields, "text", "file_version")...); err != nil {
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
	doc, k, err := b.Artifact(id)
	if err != nil {
		return err
	}
	if err := b.readOnly(obj, id); err != nil {
		return err
	}
	a := &doc.Artifacts[k]
	m, err := b.Tx.ArtifactStamps(b.Ctx, doc.Plan.ID)
	if err != nil {
		return err
	}
	st := m[id]
	if err := CheckStale(obj, st); err != nil {
		return err
	}
	kind := string(a.Kind)
	for _, f := range []struct {
		key    string
		stored *string
	}{{"id", &a.ID}, {"plan_id", &a.PlanID}, {"slug", &a.Slug}, {"kind", &kind}, {"created_at", &st.CreatedAt}} {
		if err := obj.Unchanged(f.key, f.stored); err != nil {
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
		if err := b.addWrite(a.ID, a.PlanID, a.Target, text, base); err != nil {
			return err
		}
	} else if a.Target != was {
		if err := b.checkFile(a.Target); err != nil {
			return err
		}
	}
	if a.Target != was {
		b.itemOf[id] = i
	}
	return b.backstop(i, OpUpdate)
}

func (b *ArtifactBatch) Remove(i int) (plan.StoredArtifact, error) {
	obj := b.in.Items[i]
	if err := obj.CheckKeys(ArtifactFields...); err != nil {
		return plan.StoredArtifact{}, err
	}
	id, err := b.lookupID(i)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	was, err := b.StoredNow(id)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	doc, k, err := b.Artifact(id)
	if err != nil {
		return plan.StoredArtifact{}, err
	}
	if err := CheckStale(obj, store.Stamps{CreatedAt: was.CreatedAt, UpdatedAt: was.UpdatedAt}); err != nil {
		return plan.StoredArtifact{}, err
	}
	if got, ok, err := obj.Str("plan_id"); err != nil {
		return plan.StoredArtifact{}, err
	} else if ok && got != was.PlanID {
		return plan.StoredArtifact{}, fmt.Errorf("plan_id %s doesn't match the stored artifact's %s", got, was.PlanID)
	}
	if err := b.backstop(i, OpDelete); err != nil {
		return plan.StoredArtifact{}, err
	}
	doc.Artifacts = slices.Delete(doc.Artifacts, k, k+1)
	return was, nil
}

// apply sets the title, target and tasks obj gives on a, and checks them. Tasks may be given by
// number, since the plan is known; obj then gets their IDs, which is what the schema wants.
func (b *ArtifactBatch) apply(obj Object, doc *plan.Document, a *plan.Artifact) error {
	if v, ok, err := obj.Str("title"); err != nil {
		return err
	} else if ok {
		a.Title = v
	}
	if v, ok, err := obj.Str("target"); err != nil {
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

// Finish checks that no two artifacts of a plan share a target or a slug, now that every item has
// run (so two may trade files), saves each plan once, and returns how to print the ones in ids.
func (b *ArtifactBatch) Finish(ids []string) ([]plan.StoredArtifact, error) {
	for _, pid := range b.Order {
		as := b.Docs[pid].Artifacts
		for i, a := range as {
			item, ok := b.itemOf[a.ID]
			if !ok {
				continue
			}
			for j, o := range as {
				// Of two items that clash, blame the second.
				if other, both := b.itemOf[o.ID]; i == j || both && other > item {
					continue
				}
				if o.Target == a.Target {
					name := o.Label()
					if name == "" {
						name = "another new artifact"
					}
					return nil, b.in.ItemErr(item, fmt.Errorf("target %s is already %s (%s); to tie it to more tasks, update its task_ids", a.Target, name, o.ID))
				}
				if o.Slug != "" && o.Slug == a.Slug {
					return nil, b.in.ItemErr(item, fmt.Errorf("slug %s is taken by artifact %s", a.Slug, o.ID))
				}
			}
		}
	}
	byID := map[string]plan.StoredArtifact{}
	for _, pid := range b.Order {
		res, err := b.Tx.SaveByID(b.Ctx, *b.Docs[pid])
		if err != nil {
			return nil, err
		}
		as, err := StoredArtifacts(b.Ctx, b.Tx, res.Doc)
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
	return out, nil
}

// A plan's files can be written and read with gad: their text is in the database,
// on the artifact. A file gad has no text of is read from the checkout's plans directory, for a repo that still has its
// plan files there.

// NoteFiles is where a plan's files are read from.
type NoteFiles struct {
	Dir   string // the checkout's plans directory; "" to read the database only (a server reads no paths)
	check bool   // Write checks each file_version and saves nothing: a dry run
}

// FileWrite is the text an item gives an artifact's file.
type FileWrite struct {
	id     string // the artifact
	planID string // its plan
	target string
	text   []byte
	base   string // the version it changes, "" for a new file
}

// TextVersion checks an item's text and file_version as the save does, and returns the file_version, without taking
// them off: for a client that checks a file of its own before it sends the item.
func TextVersion(obj Object, update bool) (base string, err error) {
	_, base, _, err = takeText(maps.Clone(obj), update)
	return base, err
}

// takeText takes text and file_version off an item. base is required with text on an update: there's a file to change.
func takeText(obj Object, update bool) (text []byte, base string, ok bool, err error) {
	t, hasText, err := obj.Str("text")
	if err != nil {
		return nil, "", false, err
	}
	base, hasBase, err := obj.Str("file_version")
	if err != nil {
		return nil, "", false, err
	}
	delete(obj, "text")
	delete(obj, "file_version")
	switch {
	case hasBase && !hasText:
		return nil, "", false, errors.New("file_version goes with text")
	case hasText && update && !hasBase:
		return nil, "", false, errors.New(`text needs file_version: the version it changes, from gad artifacts get <artifact> --text ("" when there's no file yet)`)
	}
	return []byte(t), base, hasText, nil
}

// Read reads an artifact's file: its text in the database, else the file in the checkout. where is the checkout's path
// when it's read there, else ""; text is nil when it's in neither.
func (f *NoteFiles) Read(ctx context.Context, tx *store.Tx, id, target string) (text []byte, where string, err error) {
	t, err := tx.ArtifactText(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, "", err
	}
	if t != nil {
		return []byte(*t), "", nil
	}
	if f.Dir == "" {
		return nil, "", nil
	}
	return ReadDirFile(f.Dir, target)
}

// ReadDirFile reads a file target from the plans directory dir. where is its path; text is nil when it isn't there.
func ReadDirFile(dir, target string) (text []byte, where string, err error) {
	where = filepath.Join(dir, filepath.FromSlash(target))
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, where, nil
	}
	if err != nil {
		return nil, where, err
	}
	defer root.Close() //nolint:errcheck // opened for reading
	text, err = root.ReadFile(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, where, nil
	}
	if text == nil && err == nil {
		text = []byte{}
	}
	return text, where, err
}

// CheckFileVersion checks that text was written for the version of the file's text now, base: it's stale unless it
// was, or it's the same text.
func CheckFileVersion(target string, now, text []byte, base string) error {
	if v := plan.FileVersion(now); v != base && !bytes.Equal(now, text) {
		return stale(target, fmt.Errorf("%w: it's at version %s, and the text was written for %s", plan.ErrStale, v, orNew(base)))
	}
	return nil
}

// Write gives the artifacts their files' texts, in the database. Each was written for a version: the one it has now.
func (f *NoteFiles) Write(ctx context.Context, tx *store.Tx, ws []FileWrite) error {
	for _, w := range ws {
		now, _, err := f.Read(ctx, tx, w.id, w.target)
		if err != nil {
			return stale(w.target, err)
		}
		if err := CheckFileVersion(w.target, now, w.text, w.base); err != nil {
			return err
		}
		if f.check {
			continue
		}
		if err := tx.SetArtifactText(ctx, w.id, string(w.text)); err != nil {
			return stale(w.target, err)
		}
	}
	return nil
}

func orNew(v string) string {
	if v == "" {
		return "a new file"
	}
	return v
}

func stale(target string, err error) error {
	if errors.Is(err, plan.ErrStale) {
		return fmt.Errorf("%s: %w. Nothing is saved. Read it again (gad artifacts get <artifact> --text), and make your change in that", target, err)
	}
	return fmt.Errorf("%s: %w", target, err)
}

// ArtifactText is an artifact with its file's text, as `artifacts get --text` prints it.
type ArtifactText struct {
	plan.StoredArtifact
	Text        *string `json:"text"`         // null when the file isn't there, or for a web page
	FileVersion string  `json:"file_version"` // to give with a new text; "" when the file isn't there
	File        string  `json:"file"`         // the checkout's file it was read from; "" when it's from the database
}

// WithText is a with its file's text.
func (f *NoteFiles) WithText(ctx context.Context, tx *store.Tx, a plan.StoredArtifact) (ArtifactText, error) {
	out := ArtifactText{StoredArtifact: a}
	if plan.IsURL(a.Target) {
		return out, nil
	}
	text, where, err := f.Read(ctx, tx, a.ID, a.Target)
	if err != nil {
		return out, err
	}
	out.File, out.FileVersion = where, plan.FileVersion(text)
	if text != nil {
		s := string(text)
		out.Text = &s
	}
	return out, nil
}

// ArtifactsListInput picks the artifacts `gad artifacts list` prints.
type ArtifactsListInput struct {
	PlanID string
	Kind   string // only this kind
	Task   string // only artifacts of the task with this ID
}

// ListArtifacts returns a plan's artifacts, in label order.
func ListArtifacts(ctx context.Context, tx *store.Tx, _ Deps, in ArtifactsListInput) ([]plan.StoredArtifact, error) {
	doc, err := LoadPlan(ctx, tx, in.PlanID)
	if err != nil {
		return nil, err
	}
	all, err := StoredArtifacts(ctx, tx, doc)
	var out []plan.StoredArtifact
	for _, a := range all {
		if (in.Kind == "" || string(a.Kind) == in.Kind) && (in.Task == "" || slices.Contains(a.TaskIDs, in.Task)) {
			out = append(out, a)
		}
	}
	return out, err
}

// ArtifactsGetInput names the artifacts a get prints, and with Text, their files' texts, from the database, else from
// Dir ("" for the database only).
type ArtifactsGetInput struct {
	IDs  []string
	Text bool
	Dir  string
}

// GetArtifacts returns the artifacts, each with its text when in.Text, in one transaction, so a text is the one of
// the target returned with it.
func GetArtifacts(ctx context.Context, tx *store.Tx, _ Deps, in ArtifactsGetInput) ([]ArtifactText, error) {
	b := NewArtifactBatch(ctx, tx, BulkInput{}, nil, nil, "")
	files := &NoteFiles{Dir: in.Dir}
	out := make([]ArtifactText, 0, len(in.IDs))
	for _, id := range in.IDs {
		a, err := b.StoredNow(id)
		if err != nil {
			return nil, err
		}
		t := ArtifactText{StoredArtifact: a}
		if in.Text {
			if t, err = files.WithText(ctx, tx, a); err != nil {
				return nil, fmt.Errorf("%s: %w", a.Target, err)
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// EncodeArtifactTexts writes artifacts as a get prints them: with their texts when text, else as stored.
func EncodeArtifactTexts(w io.Writer, as []ArtifactText, list, text bool) error {
	if !text {
		stored := make([]plan.StoredArtifact, len(as))
		for i, a := range as {
			stored[i] = a.StoredArtifact
		}
		return plan.EncodeArtifacts(w, stored, list)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if !list && len(as) == 1 {
		return enc.Encode(map[string]ArtifactText{"artifact": as[0]})
	}
	return enc.Encode(map[string][]ArtifactText{"artifacts": as})
}

// CreateArtifacts adds every item of b's input as a new artifact, saves, and gives the files their texts unless dryRun.
func CreateArtifacts(b *ArtifactBatch, dryRun bool) ([]plan.StoredArtifact, error) {
	ids := make([]string, len(b.in.Items))
	for i := range b.in.Items {
		id, err := b.Create(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		ids[i] = id
	}
	return b.save(ids, dryRun)
}

// UpdateArtifacts applies every item of b's input to its stored artifact, saves, and gives the files their texts
// unless dryRun.
func UpdateArtifacts(b *ArtifactBatch, dryRun bool) ([]plan.StoredArtifact, error) {
	for i := range b.in.Items {
		if err := b.Update(i); err != nil {
			return nil, b.in.ItemErr(i, err)
		}
	}
	return b.save(b.in.IDs, dryRun)
}

func (b *ArtifactBatch) save(ids []string, dryRun bool) ([]plan.StoredArtifact, error) {
	out, err := b.Finish(ids)
	if err == nil {
		// A dry run checks each text's file_version too, so it fails where the real one would.
		err = (&NoteFiles{Dir: b.dir, check: dryRun}).Write(b.Ctx, b.Tx, b.Writes)
	}
	return out, err
}

// DeleteArtifacts deletes every item's artifact, saves, and returns them as they were. The files themselves stay.
func DeleteArtifacts(b *ArtifactBatch) ([]plan.StoredArtifact, error) {
	deleted := make([]plan.StoredArtifact, len(b.in.Items))
	for i := range b.in.Items {
		a, err := b.Remove(i)
		if err != nil {
			return nil, b.in.ItemErr(i, err)
		}
		deleted[i] = a
	}
	if _, err := b.Finish(nil); err != nil {
		return nil, err
	}
	return deleted, nil
}

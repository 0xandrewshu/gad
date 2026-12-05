package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"gad/internal/cache"
	"gad/internal/config"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// runCreatePlan stores a new plan document, or starts one from the template when given a header
// object ({"title": …}). A plan whose ID or slug is already stored is an error that points to
// `plans update`.
func runCreatePlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans create")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	slug := fs.String("slug", "", "with markdown on stdin, the plan's slug (default YYYY-MM-DD-<title>)")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "plans create: want at most one JSON document, or {\"title\": …}")
	}
	md, err := markdownInput(&env, argAt(pos, 0))
	if err != nil {
		return fail(env, "read stdin: %v", err)
	}
	if md == nil && *slug != "" {
		return usageError(env, "plans create: --slug is for markdown on stdin; JSON has its own slug")
	}
	var data []byte
	var name string
	var doc plan.Document
	if md != nil {
		name = "<stdin>"
		if doc, code = planFromMarkdown(env, md, *slug); code != ExitOK {
			return code
		}
	} else if data, name, err = readInput(env, argAt(pos, 0)); err != nil {
		return fail(env, "%v", err)
	}
	fromTitle := false
	if md == nil && jsonKind(data) == "an object" {
		obj, err := decodeObject(data)
		if err != nil {
			return fail(env, "%s: %v", name, err)
		}
		if _, whole := obj["plan"]; !whole {
			// A header object: start the plan from the template.
			if doc, err = planFromTitle(env, obj, name); err != nil {
				return fail(env, "%v", err)
			}
			fromTitle = true
		}
	}
	if !fromTitle && md == nil {
		if doc, err = fillDocument(env, data, name); err != nil {
			return fail(env, "%v", err)
		}
	}

	ctx := context.Background()
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	// The checks and the save share one transaction, so a plan created meanwhile with the same
	// slug can't be silently re-imported over.
	var res store.SaveResult
	var out *bytes.Buffer
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		hint := func(id string, bySlug bool) string {
			if fromTitle {
				return "pass another \"slug\", or change the plan: gad plans update " + id
			}
			if md != nil {
				return "pass another --slug, or change that plan: gad tasks update, gad notes update or gad plans replace (gad help markdown)"
			}
			if bySlug {
				return "to re-import it:\n  gad plans update " + id + " < plan.json"
			}
			return "to change it:\n  gad plans update " + id
		}
		if res, err = createPlan(ctx, tx, doc, name, hint); err != nil {
			return err
		}
		if err := storedNew(ctx, tx, env, res.Doc.Plan.ID, "."); err != nil {
			return err
		}
		if md != nil {
			warnNewQuestions(tx, nil, res.Doc)
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	summary := saveSummary(res)
	if md != nil {
		summary += waitsSummary(res.Doc)
	}
	if fromTitle && !*dryRun {
		// `plans create` only stores: say how to get the file.
		summary += "; to write the file: gad sync pull " + res.Doc.Plan.ID
	}
	fmt.Fprintln(env.Stderr, summary) //nolint:errcheck // stderr: nowhere left to report a failed write
	if *dryRun {
		if code := output(env, func(w io.Writer) error { _, err := out.WriteTo(w); return err }); code != ExitOK {
			return code
		}
		return dryRunNote(env, true)
	}
	return writeSaved(env, out, true, seePlan(res.Doc))
}

// planFromMarkdown reads a whole new plan sent as markdown, with the sections that a plan file has. On failure it has
// printed the error, and returns the exit code.
func planFromMarkdown(env Env, md []byte, slug string) (plan.Document, int) {
	if slug != "" && strings.ContainsAny(slug, "/\\: \t\n\r") {
		return plan.Document{}, fail(env, "slug %q: want no spaces, slashes or colons (2026-12-01-my-plan)", slug)
	}
	read := func(slug string) (plan.Document, int) {
		return readMarkdown(env, "<stdin>", md, slug, "", mdplan.ParseNew)
	}
	if slug != "" {
		return read(slug)
	}
	doc, code := read("new")
	if code != ExitOK {
		return doc, code
	}
	kebab := kebabCase(doc.Plan.Title)
	if kebab == "" {
		return doc, fail(env, "title %q has no letters or digits to make a slug from; pass --slug", doc.Plan.Title)
	}
	if doc.Plan.CreatedAt == nil {
		today := time.Now().UTC().Format("2006-01-02")
		doc.Plan.CreatedAt = &today
	}
	doc.Plan.Slug = *doc.Plan.CreatedAt + "-" + kebab
	return doc, ExitOK
}

// waitsSummary says what each task of a new plan waits on, so that nobody has to read it again to check.
func waitsSummary(doc plan.Document) string {
	n := 0
	var b strings.Builder
	for _, t := range doc.Tasks {
		var items []string
		for _, w := range mdplan.TaskWaits(t, doc) {
			items = append(items, w.Item)
		}
		if n += len(items); len(items) > 0 {
			fmt.Fprintf(&b, "\n  %s waits on %s", t.Slug, strings.Join(items, ", "))
		}
	}
	return ", " + countOf(n, "wait") + b.String()
}

// fillDocument decodes a whole plan document for `plans create`, first filling in what a new
// plan's document may leave out: the IDs of the plan and its items,
// plan_id, the plan's created_at (today, UTC) and any of the lists. An item may name another item
// in the document by its slug instead of its ID. Given IDs are kept. The filling is the merge
// `sync push` runs for a plan that isn't stored yet, which then validates the result against
// schema/plan.v1.json.
func fillDocument(env Env, data []byte, name string) (plan.Document, error) {
	if k := jsonKind(data); k != "an object" {
		return plan.Document{}, fmt.Errorf("%s: want a JSON object (a plan document, or {\"title\": …}), not %s", name, k)
	}
	if !json.Valid(data) {
		return plan.Document{}, fmt.Errorf("%s: not JSON. To store a markdown plan, or save its edits:\n  gad sync push plans/<slug>.md", name)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	var header map[string]json.RawMessage
	if err := json.Unmarshal(top["plan"], &header); err != nil || header == nil {
		return plan.Document{}, fmt.Errorf("%s: plan: want an object", name)
	}
	if _, ok := header["created_at"]; !ok {
		header["created_at"], _ = json.Marshal(time.Now().UTC().Format("2006-01-02"))
		top["plan"], _ = json.Marshal(header)
		data, _ = json.Marshal(top)
	}
	res, err := cache.Merge(data, nil, nil, env.newID)
	var pe *cache.ProblemError
	if errors.As(err, &pe) {
		return plan.Document{}, fmt.Errorf("%s:\n  %w", name, err)
	}
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	return res.Doc, nil
}

// planFromTitle builds a new plan from a header object, {"title", "objective"?, "slug"?}: the
// embedded /plan-create template with the title, objective and today's date (UTC) filled in,
// parsed like a plan file. The slug defaults to YYYY-MM-DD-<title in kebab case>.
func planFromTitle(env Env, obj object, name string) (plan.Document, error) {
	if err := obj.checkKeys("title", "objective", "slug"); err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w. A header object starts a plan from the template; add phases and tasks afterward with gad phases create and gad tasks create, or send a whole plan document (with a \"plan\" key)", name, err)
	}
	title, ok, err := obj.str("title")
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	title = strings.TrimSpace(title)
	if !ok || title == "" {
		return plan.Document{}, fmt.Errorf("%s: title is required: {\"title\": \"My plan\"}", name)
	}
	if strings.ContainsAny(title, "\n\r") {
		return plan.Document{}, fmt.Errorf("%s: title: want one line", name)
	}
	objective, _, err := obj.str("objective")
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	objective = strings.TrimSpace(objective)
	date := time.Now().UTC().Format("2006-01-02")
	slug, given, err := obj.str("slug")
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	if !given {
		kebab := kebabCase(title)
		if kebab == "" {
			return plan.Document{}, fmt.Errorf("%s: title %q has no letters or digits to make a slug from; pass \"slug\"", name, title)
		}
		slug = date + "-" + kebab
	} else if slug == "" || strings.ContainsAny(slug, "/\\: \t\n\r") {
		return plan.Document{}, fmt.Errorf("%s: slug %q: want a filename without .md, with no spaces, slashes or colons (2026-12-01-my-plan)", name, slug)
	}
	src := mdplan.Template(title, objective, date)
	doc, warnings, err := mdplan.Parse([]byte(src), slug, env.newID)
	if err == nil && len(warnings) > 0 {
		err = fmt.Errorf("line %d: %s", warnings[0].Line, warnings[0].Message)
	}
	if err == nil {
		err = doc.Validate()
	}
	if err != nil {
		// The template parsed cleanly when gad was built (TestTemplateParses); the title or
		// objective broke it.
		return plan.Document{}, fmt.Errorf("%s: the plan template didn't parse with this title or objective: %w", name, err)
	}
	return doc, nil
}

// kebabCase is plan.KebabCase.
func kebabCase(s string) string { return plan.KebabCase(s) }

// createPlan stores doc as a new plan in tx: the core of `plans create`, which `sync push` shares
// for a markdown plan that isn't stored yet. A plan whose ID or slug is already stored is an error,
// ending with hint(the stored plan's ID, whether it matched by slug).
func createPlan(ctx context.Context, tx *store.Tx, doc plan.Document, name string, hint func(id string, bySlug bool) string) (store.SaveResult, error) {
	if _, err := tx.LoadByID(ctx, doc.Plan.ID); err == nil {
		return store.SaveResult{}, fmt.Errorf("%s: plan %s already exists; %s", name, doc.Plan.ID, hint(doc.Plan.ID, false))
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.SaveResult{}, err
	}
	if id, err := tx.PlanIDBySlug(ctx, doc.Plan.Slug); err == nil {
		return store.SaveResult{}, fmt.Errorf("%s: a plan with slug %s already exists (%s); %s", name, doc.Plan.Slug, id, hint(id, true))
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.SaveResult{}, err
	}
	return saveDocument(ctx, tx, doc, name)
}

// encodePlan encodes a plan document, inside the transaction that saved it.
func encodePlan(doc plan.Document) (*bytes.Buffer, error) {
	return encoded(func(w io.Writer) error { return plan.Encode(w, doc) })
}

// seePlan is the hint after a saved plan whose output couldn't be written.
func seePlan(doc plan.Document) string { return "to see the result: gad plans get " + doc.Plan.ID }

// readDocument reads and decodes the plan document named by pos[i] (or stdin). On failure it
// has printed the error and returns nil data with the exit code.
func readDocument(env Env, pos []string, i int) (data []byte, name string, doc plan.Document, code int) {
	data, name, err := readInput(env, argAt(pos, i))
	if err != nil {
		return nil, name, doc, fail(env, "%v", err)
	}
	if doc, code = decodeDocument(env, data, name); code != ExitOK {
		return nil, name, doc, code
	}
	return data, name, doc, ExitOK
}

// decodeDocument decodes and validates a plan document read from name.
func decodeDocument(env Env, data []byte, name string) (doc plan.Document, code int) {
	var err error
	if k := jsonKind(data); k != "an object" && k != "nothing" {
		return doc, fail(env, "%s: want a JSON object (a plan document), not %s", name, k)
	}
	doc, err = plan.Decode(bytes.NewReader(data))
	if errors.Is(err, plan.ErrNotJSON) {
		return doc, fail(env, "%s: not JSON. To store a markdown plan, or save its edits:\n  gad sync push plans/<slug>.md", name)
	}
	if err != nil {
		return doc, fail(env, "%s: %v", name, err)
	}
	return doc, ExitOK
}

// saveDocument saves a whole plan document in tx, naming the input in an error.
func saveDocument(ctx context.Context, tx *store.Tx, doc plan.Document, name string) (store.SaveResult, error) {
	res, err := tx.Save(ctx, doc)
	if err != nil {
		return res, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

// saveSummary is the stderr line saying what a whole-document save changed.
func saveSummary(res store.SaveResult) string {
	msg := fmt.Sprintf("saved %s (%s): %d phases, %d tasks", res.Doc.Plan.Slug, res.Doc.Plan.ID, len(res.Doc.Phases), len(res.Doc.Tasks))
	if res.KeptIDs > 0 {
		msg += fmt.Sprintf(" (%d existing IDs kept)", res.KeptIDs)
	}
	if !res.Changed {
		msg += " (no changes)"
	}
	return msg
}

// runGetPlan prints a stored plan as JSON.
func runGetPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans get")
	dbPath := dbFlag(env, fs)
	asOf := fs.String("as-of", "", "print the plan as it was right after this change (an id from gad changes list)")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "plans get: want exactly one <plan-id>")
	}
	if *asOf != "" {
		return getPlanAsOf(env, *dbPath, pos[0], *asOf)
	}
	st, doc, code := loadPlan(env, *dbPath, pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	// A read warns about data that doesn't make sense, and fixes nothing.
	ctx := context.Background()
	var bad []string
	if err := st.View(ctx, func(tx *store.Tx) (err error) { bad, err = tx.InvalidBlocked(ctx, doc.Plan.ID); return err }); err != nil {
		return fail(env, "%v", err)
	}
	for i, t := range doc.Tasks {
		if slices.Contains(bad, t.ID) {
			fmt.Fprintf(env.Stderr, "gad: warning: tasks[%d] (%s): %s: %s\n", i, t.ID, t.Slug, store.InvalidBlockedMsg) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
	return output(env, func(w io.Writer) error { return plan.Encode(w, doc) })
}

// runUpdatePlan updates a stored plan from a full plan document (anything with a "plan" key) or
// from a partial object of header fields.
func runUpdatePlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans update")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, "plans update: want <plan-id> [json]")
	}
	arg := ""
	if len(pos) == 2 {
		arg = pos[1]
	}
	if md, err := markdownInput(&env, arg); err != nil {
		return fail(env, "read stdin: %v", err)
	} else if md != nil {
		return fail(env, "plans update takes JSON. With markdown, change the part you mean: gad tasks update, gad notes update or gad plans replace (gad help markdown)")
	}
	data, name, err := readInput(env, arg)
	if err != nil {
		return fail(env, "%v", err)
	}
	obj, err := decodeObject(data)
	if err != nil {
		return fail(env, "%s: %v (a plan document, or plan header fields)", name, err)
	}
	if s, ok, err := obj.str("status"); err == nil && ok && !plan.PlanStatus(s).Valid() {
		return usageError(env, "plans update: status %q: want %s", s, joinStatuses())
	}

	id := pos[0]
	st, code := openFor(env, *dbPath, "plan", id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	_, whole := obj["plan"]
	var res store.SaveResult
	var out *bytes.Buffer
	err = st.Update(ctx, func(tx *store.Tx) error {
		stored, err := txPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if whole {
			res, err = updateWholePlan(ctx, tx, stored, data, name)
		} else {
			res, err = updatePlanHeader(ctx, tx, stored, obj, name)
		}
		if err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if whole {
		fmt.Fprintln(env.Stderr, saveSummary(res)) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return writeSaved(env, out, true, seePlan(res.Doc))
}

// updatePlanHeader changes the header fields given in obj on the stored plan, and saves it in tx.
func updatePlanHeader(ctx context.Context, tx *store.Tx, stored plan.Document, obj object, name string) (store.SaveResult, error) {
	// updated_at, counts and stale are `plans list`'s read-only fields: accepted, so a list item
	// goes back in, and ignored.
	if err := obj.checkKeys("id", "slug", "title", "objective", "created_at", "status", "updated_at", "counts", "open_blockers", "stale", "repo", "branch", "worktree", "copy_of"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	p := &stored.Plan
	if err := obj.unchanged("id", &p.ID); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if err := obj.unchanged("created_at", p.CreatedAt); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	slug, ok, err := obj.str("slug")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if ok {
		if err := checkSlugFree(ctx, tx, p.ID, slug); err != nil {
			return store.SaveResult{}, err
		}
		p.Slug = slug
	}
	if title, ok, err := obj.str("title"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Title = title
	}
	if objective, ok, err := obj.nullable("objective"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Objective = objective
	}
	status, setStatus, err := obj.str("status")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	res, err := tx.Save(ctx, stored)
	if err != nil || !setStatus {
		return res, err
	}
	return withStatus(ctx, tx, res, plan.PlanStatus(status))
}

// withStatus sets the saved plan's status, the one thing a save leaves alone, and returns the
// result with it.
func withStatus(ctx context.Context, tx *store.Tx, res store.SaveResult, status plan.PlanStatus) (store.SaveResult, error) {
	if _, err := tx.SetPlanStatus(ctx, res.Doc.Plan.ID, status); err != nil {
		return res, err
	}
	if status == plan.PlanArchived {
		if err := warnPointing(ctx, tx, res.Doc.Plan); err != nil {
			return res, err
		}
	}
	res.Doc.Plan.Status = status
	return res, nil
}

// updateWholePlan replaces a stored plan's contents with a full document, as a re-import does:
// rows are matched by ID, then slug, and keep their stored IDs. The document's plan ID may differ
// from the stored one (convert makes new IDs), unless it belongs to another stored plan.
func updateWholePlan(ctx context.Context, tx *store.Tx, stored plan.Document, data []byte, name string) (store.SaveResult, error) {
	doc, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	id := stored.Plan.ID
	if doc.Plan.ID != id {
		if _, err := tx.LoadByID(ctx, doc.Plan.ID); err == nil {
			return store.SaveResult{}, fmt.Errorf("%s: id can't be updated: plan id %s is another stored plan", name, doc.Plan.ID)
		} else if !errors.Is(err, store.ErrNotFound) {
			return store.SaveResult{}, err
		}
		given := doc.Plan.ID
		doc.Plan.ID = id
		for i := range doc.Phases {
			doc.Phases[i].PlanID = id
		}
		for i := range doc.Tasks {
			doc.Tasks[i].PlanID = id
		}
		for i := range doc.Notes {
			doc.Notes[i].PlanID = id
		}
		for i := range doc.Blockers {
			doc.Blockers[i].PlanID = id
		}
		for i := range doc.Artifacts {
			doc.Artifacts[i].PlanID = id
		}
		for i := range doc.Links {
			doc.Links[i].PlanID = id
			if string(doc.Links[i].ToPlanID) == given { // a link to one of the plan's own tasks
				doc.Links[i].ToPlanID = plan.NullID(id)
			}
		}
	}
	if !eqStr(doc.Plan.CreatedAt, stored.Plan.CreatedAt) {
		return store.SaveResult{}, fmt.Errorf("%s: created_at can't be updated (stored %s, got %s)", name, show(stored.Plan.CreatedAt), show(doc.Plan.CreatedAt))
	}
	if err := checkSlugFree(ctx, tx, id, doc.Plan.Slug); err != nil {
		return store.SaveResult{}, err
	}
	res, err := saveDocument(ctx, tx, doc, name)
	if err != nil || doc.Plan.Status == "" {
		return res, err
	}
	return withStatus(ctx, tx, res, doc.Plan.Status) // a document that names a status sets it
}

// runDeletePlan deletes plans with their phases and tasks, all or none, and prints each as it
// was, so the output can be given to `plans create` to restore it. Several IDs print one document
// after another (a JSON stream), in argument order; restore those one at a time.
func runDeletePlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) == 0 {
		return usageError(env, "plans delete: want one or more <plan-id>")
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var docs []plan.Document
	var out *bytes.Buffer
	err := transact(ctx, st, *dryRun, func(tx *store.Tx) (err error) {
		if docs, err = tx.DeletePlans(ctx, pos); err != nil {
			return err
		}
		out, err = encoded(func(w io.Writer) error {
			for _, doc := range docs {
				if err := plan.Encode(w, doc); err != nil {
					return err
				}
			}
			return nil
		})
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	verb := "deleted"
	if *dryRun {
		verb = "would delete"
	}
	for _, doc := range docs {
		fmt.Fprintf(env.Stderr, "%s %s (%s): %d phases, %d tasks\n", verb, doc.Plan.Slug, doc.Plan.ID, len(doc.Phases), len(doc.Tasks)) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if code := writeSaved(env, out, !*dryRun, lostDeletes); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}

// checkSlugFree fails unless no plan other than id has slug.
func checkSlugFree(ctx context.Context, tx *store.Tx, id, slug string) error {
	other, err := tx.PlanIDBySlug(ctx, slug)
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && other == id):
		return nil
	case err != nil:
		return err
	}
	return fmt.Errorf("plans update: a plan with slug %s already exists (%s)", slug, other)
}

// runListPlans prints every stored plan's header as JSON, oldest created_at first.
func runListPlans(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans list")
	dbPath := dbFlag(env, fs)
	status := fs.String("status", "", "only plans with this status: "+joinStatuses())
	staleOnly := fs.Bool("stale", false, "only stale plans: updated_at at least the stale threshold old")
	staleDays := fs.Int("stale-days", -1, "the stale threshold in days for this run (default: plans.stale_after_days, else 14)")
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "plans list: takes no arguments")
	}
	if *status != "" && !plan.PlanStatus(*status).Valid() {
		return usageError(env, "plans list: --status %q: want %s", *status, joinStatuses())
	}
	days := config.DefaultStaleDays
	if env.Config != nil {
		days = env.Config.StaleDays
	}
	if flagSet(fs, "stale-days") {
		if *staleDays < 0 {
			return usageError(env, "plans list: --stale-days %d: want 0 or more", *staleDays)
		}
		days = *staleDays
	}
	list := plan.List{}
	// No database yet means no plans; don't create an empty one just to say so.
	st, err := openExisting(env, *dbPath)
	switch {
	case err == nil:
		defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
		if list.Plans, err = st.List(context.Background()); err != nil {
			return fail(env, "%v", err)
		}
		total := len(list.Plans)
		repos := env.repoNames(*allRepos)
		list.Plans = slices.DeleteFunc(list.Plans, func(p plan.StoredPlan) bool { return !store.InRepo(p.Repo, repos) })
		if total > 0 && len(list.Plans) == 0 {
			fmt.Fprintf(env.Stderr, "gad: no plans of %s; %d of other repos: gad plans list --all-repos\n", repos[0], total) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
		if *status != "" {
			list.Plans = slices.DeleteFunc(list.Plans, func(p plan.StoredPlan) bool { return string(p.Status) != *status })
		}
		now := time.Now
		if env.Now != nil {
			now = env.Now
		}
		if err := plan.MarkStale(list.Plans, now(), days); err != nil {
			return fail(env, "%v", err)
		}
		if *staleOnly {
			list.Plans = slices.DeleteFunc(list.Plans, func(p plan.StoredPlan) bool { return !p.Stale })
		}
	case !errors.Is(err, errNoDB):
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeList(w, list) })
}

// flagSet reports whether the command line set the named flag.
func flagSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	return set
}

// joinStatuses lists the plan statuses for a message: "active, completed or archived".
func joinStatuses() string {
	s := make([]string, len(plan.PlanStatuses))
	for i, v := range plan.PlanStatuses {
		s[i] = string(v)
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}

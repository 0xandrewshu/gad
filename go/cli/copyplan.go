package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// `gad plans copy`: a copy is for trying something without changing the live plan, and only the
// user asks for one. It's an ordinary plan, with new IDs, whose Origin is the plan it came from. Nothing flows between the
// two afterwards.

// copyTitle is the title of a copy's origin link, which marks it as a copy in lists.
const copyTitle = "copy"

// runCopyPlan saves a whole plan under a new slug, and prints the copy as plans get does.
func runCopyPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans copy")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	title := fs.String("title", "", `the copy's title (default: the plan's, with " (copy)")`)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		return usageError(env, "plans copy: want <plan> <new-slug>, such as 2026-12-01-demo 2026-12-01-demo-elasticsearch")
	}
	slug := pos[1]
	if slug == "" || strings.ContainsAny(slug, "/\\: \t\n\r") {
		return usageError(env, "plans copy: slug %q: want no spaces, slashes or colons (2026-12-01-my-plan)", slug)
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res store.SaveResult
	var out *bytes.Buffer
	var from string // the original's slug
	err := transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		orig, err := txPlan(ctx, tx, pos[0])
		if err != nil {
			return err
		}
		from = orig.Plan.Slug
		doc, err := copyDocument(orig, slug, *title, time.Now().UTC().Format("2006-01-02"))
		if err != nil {
			return err
		}
		hint := func(string, bool) string { return "pick another slug" }
		if res, err = createPlan(ctx, tx, doc, "plans copy", hint); err != nil {
			return err
		}
		if err := storedNew(ctx, tx, env, res.Doc.Plan.ID, "."); err != nil {
			return err
		}
		if err := tx.CopyArtifactTexts(ctx, orig.Plan.ID, res.Doc.Plan.ID); err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintf(env.Stderr, "%s; a copy of %s, which doesn't change. Nothing flows between the two: "+ //nolint:errcheck // stderr
		"when the user keeps one, archive the other (gad plans update <plan> '{\"status\": \"archived\"}')\n", saveSummary(res), from)
	if *dryRun {
		if code := output(env, func(w io.Writer) error { _, err := out.WriteTo(w); return err }); code != ExitOK {
			return code
		}
		return dryRunNote(env, true)
	}
	return writeSaved(env, out, true, seePlan(res.Doc))
}

// copyDocument returns a copy of a plan with a new ID for each of its rows, everywhere it's named, and the new slug. It's
// active, created today, and its Origin is the plan: that replaces the plan's own. What it names in other plans stays.
func copyDocument(orig plan.Document, slug, title, today string) (plan.Document, error) {
	var ids []string
	add := func(id string) {
		if id != "" {
			ids = append(ids, id)
		}
	}
	add(orig.Plan.ID)
	for _, x := range orig.Phases {
		add(x.ID)
	}
	for _, x := range orig.Tasks {
		add(x.ID)
	}
	for _, x := range orig.Notes {
		add(x.ID)
	}
	for _, x := range orig.Blockers {
		add(x.ID)
	}
	for _, x := range orig.Waits {
		add(x.ID)
	}
	for _, x := range orig.Links {
		add(x.ID)
	}
	for _, x := range orig.Artifacts {
		add(x.ID)
	}
	data, err := json.Marshal(orig)
	if err != nil {
		return plan.Document{}, err
	}
	// IDs are UUIDs, so replacing the text replaces each one wherever a field names it, and nothing else.
	pairs := make([]string, 0, 2*len(ids))
	for _, id := range ids {
		pairs = append(pairs, `"`+id+`"`, `"`+plan.NewID()+`"`)
	}
	data = []byte(strings.NewReplacer(pairs...).Replace(string(data)))
	var doc plan.Document
	if err := json.Unmarshal(data, &doc); err != nil {
		return plan.Document{}, err
	}
	doc.Plan.Slug = slug
	doc.Plan.Title = cmp.Or(title, orig.Plan.Title+" (copy)")
	doc.Plan.Status = plan.PlanActive
	doc.Plan.CreatedAt = &today
	doc.Links = slices.DeleteFunc(doc.Links, func(l plan.Link) bool { return l.Kind == plan.LinkOrigin && l.FromTaskID == "" })
	doc.Links = append(doc.Links, plan.Link{
		ID: plan.NewID(), PlanID: doc.Plan.ID, Kind: plan.LinkOrigin, ToPlanID: plan.NullID(orig.Plan.ID), Title: copyTitle,
	})
	return doc, nil
}

// warnPointing warns, as a plan is archived, of what other plans still point at it: when a copy goes on in its place, an
// agent moves those to the copy.
func warnPointing(ctx context.Context, tx *store.Tx, p plan.Plan) error {
	ptrs, err := tx.PointingAt(ctx, p.ID)
	if err != nil || len(ptrs) == 0 {
		return err
	}
	var names []string
	for _, x := range ptrs {
		names = append(names, fmt.Sprintf("%s:%s (%s)", x.PlanSlug, x.Slug, x.What))
	}
	tx.Warn("%s is archived, and other plans still point at it: %s. If a copy goes on in its place, point them at the copy",
		p.Slug, strings.Join(names, ", "))
	return nil
}

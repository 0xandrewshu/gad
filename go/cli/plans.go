package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gad/internal/cache"
	"gad/internal/config"
	"gad/internal/mdplan"
	"gad/internal/ops"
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
		return failInput(env, err, `{"title": …} or a plan document, inline or on stdin, or a markdown plan on stdin`)
	}
	fromTitle := false
	if md == nil && ops.JSONKind(data) == "an object" {
		obj, err := ops.DecodeObject(data)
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

	from := "document"
	switch {
	case md != nil:
		from = "markdown"
	case fromTitle:
		from = "title"
	}
	if env.remoteFor(*dbPath) {
		var body bytes.Buffer
		if err := plan.Encode(&body, doc); err != nil {
			return fail(env, "%v", err)
		}
		q := url.Values{"from": {from}}
		if name == "<argument>" {
			q.Set("input", "argument")
		}
		return env.callServer(call{method: http.MethodPost, path: "/api/v1/plans", query: q, body: body.Bytes(), dryRun: *dryRun, hint: seePlan(doc)})
	}

	ctx := context.Background()
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	// The checks and the save share one transaction, so a plan created meanwhile with the same
	// slug can't be silently re-imported over.
	var res ops.NewPlanOut
	var out *bytes.Buffer
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		in := ops.NewPlanInput{Doc: doc, Name: name, From: from, Origin: env.origin("."), DryRun: *dryRun}
		if res, err = ops.CreateNewPlan(ctx, tx, env.deps(), in); err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintln(env.Stderr, res.Summary) //nolint:errcheck // stderr: nowhere left to report a failed write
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

// fillDocument decodes a whole plan document for `plans create`, first filling in what a new
// plan's document may leave out: the IDs of the plan and its items,
// plan_id, the plan's created_at (today, UTC) and any of the lists. An item may name another item
// in the document by its slug instead of its ID. Given IDs are kept. The filling is the merge
// `sync push` runs for a plan that isn't stored yet, which then validates the result against
// schema/plan.v1.json.
func fillDocument(env Env, data []byte, name string) (plan.Document, error) {
	if k := ops.JSONKind(data); k != "an object" {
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

// planFromTitle builds a new plan from a header object, {"title", "objective"?, "slug"?, "tags"?, "priority"?}: the
// embedded /plan-create template with the title, objective and today's date (UTC) filled in,
// parsed like a plan file. The slug defaults to YYYY-MM-DD-<title in kebab case>.
func planFromTitle(env Env, obj ops.Object, name string) (plan.Document, error) {
	if err := obj.CheckKeys("title", "objective", "slug", "tags", "priority"); err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w. A header object starts a plan from the template; add phases and tasks afterward with gad phases create and gad tasks create, or send a whole plan document (with a \"plan\" key)", name, err)
	}
	title, ok, err := obj.Str("title")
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
	objective, _, err := obj.Str("objective")
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	objective = strings.TrimSpace(objective)
	date := time.Now().UTC().Format("2006-01-02")
	slug, given, err := obj.Str("slug")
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
	tags, _, err := obj.List("tags")
	if err != nil {
		return plan.Document{}, ops.Usage(fmt.Sprintf("%s: %v", name, err))
	}
	if err := ops.CheckTags(tags, name); err != nil {
		return plan.Document{}, err
	}
	priority, setPriority, err := obj.Str("priority")
	if err != nil {
		return plan.Document{}, fmt.Errorf("%s: %w", name, err)
	}
	if setPriority {
		if err := ops.CheckPriority(priority, name); err != nil {
			return plan.Document{}, err
		}
	}
	src := mdplan.Template(title, objective, date)
	doc, warnings, err := mdplan.Parse([]byte(src), slug, env.newID)
	doc.Plan.Tags, doc.Plan.Priority = plan.SortTags(tags), plan.Priority(priority)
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

// encodePlan encodes a plan document, inside the transaction that saved it.
func encodePlan(doc plan.Document) (*bytes.Buffer, error) {
	return encoded(func(w io.Writer) error { return plan.Encode(w, doc) })
}

// seePlan is the hint after a saved plan whose output couldn't be written.
func seePlan(doc plan.Document) string { return ops.SeePlanOf(doc.Plan.Slug, doc.Plan.ID) }

// readDocument reads and decodes the plan document named by pos[i] (or stdin). On failure it
// has printed the error and returns nil data with the exit code.
func readDocument(env Env, pos []string, i int) (data []byte, name string, doc plan.Document, code int) {
	data, name, err := readInput(env, argAt(pos, i))
	if err != nil {
		return nil, name, doc, failInput(env, err, "a <plan-id>, or a plan document inline or on stdin")
	}
	if doc, code = decodeDocument(env, data, name); code != ExitOK {
		return nil, name, doc, code
	}
	return data, name, doc, ExitOK
}

// decodeDocument decodes and validates a plan document read from name.
func decodeDocument(env Env, data []byte, name string) (doc plan.Document, code int) {
	var err error
	if k := ops.JSONKind(data); k != "an object" && k != "nothing" {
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

// runGetPlan prints a stored plan as JSON.
func runGetPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans get")
	dbPath := dbFlag(env, fs)
	asOf := fs.String("as-of", "", "print the plan as it was right after this change (an id from gad changes list)")
	asJSON := fs.Bool("json", false, "print the plan as JSON: required, since to read a plan, gad plans render is the command")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "plans get: want exactly one <plan-id>")
	}
	if !*asJSON {
		// Agents read a plan with one command, and markdown costs fewer tokens: JSON is for scripts. The plan is named
		// as <plan>: by now a slug given has become the plan's ID, which costs an agent more to copy than it helps.
		return usageError(env, "plans get prints the plan as JSON, for scripts and jq. To read a plan, use gad plans render <plan> "+
			"(markdown, fewer tokens). Add --json to get the JSON")
	}
	if env.remoteFor(*dbPath) {
		q := url.Values{}
		if *asOf != "" {
			q.Set("as_of", *asOf)
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]), query: q})
	}
	doc, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.GetPlan, ops.PlanGetInput{ID: pos[0], AsOf: *asOf})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.Encode(w, doc) })
}

// runTagPlan adds tags to a plan, keeping its others, or with --remove takes them off. It
// sends the plan's new list as plans update does, so through a server it needs no call of its own.
func runTagPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans tag")
	dbPath := dbFlag(env, fs)
	remove := fs.Bool("remove", false, "take the tags off instead")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 2 {
		return usageError(env, "plans tag: want <plan> <tag>…")
	}
	id, given := pos[0], pos[1:]
	if err := ops.CheckTags(given, "plans tag"); err != nil {
		return usageError(env, "%v", err)
	}
	// The update merges them with the plan's tags in its own transaction, here or in the server, so a concurrent
	// gad plans tag on the same plan doesn't undo this one.
	key := "add_tags"
	if *remove {
		key = "remove_tags"
	}
	data, _ := json.Marshal(map[string][]string{key: given}) //nolint:errcheck // strings always marshal
	if env.remoteFor(*dbPath) {
		doc, code, ok := fetchServer[plan.Document](env, call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(id)})
		if !ok {
			return code
		}
		return env.callServer(call{method: http.MethodPatch, path: "/api/v1/plans/" + url.PathEscape(doc.Plan.ID), body: data, hint: ops.SeePlan(id)})
	}
	st, code := openFor(env, *dbPath, "plan", id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res ops.NewPlanOut
	var out *bytes.Buffer
	err := st.Update(ctx, func(tx *store.Tx) error {
		stored, err := ops.LoadPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if res, err = ops.UpdatePlan(ctx, tx, env.deps(), ops.UpdatePlanInput{ID: stored.Plan.ID, Data: data, Name: "plans tag"}); err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return writeSaved(env, out, true, seePlan(res.Doc))
}

// runReviewPlan records a review of a plan: the user's, now, or with --clear none; or with --ai an AI's, with its model.
// It sends the review as plans update does, so through a server it needs no call of its own.
func runReviewPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans review")
	dbPath := dbFlag(env, fs)
	clearIt := fs.Bool("clear", false, "take the review away: the plan shows as not reviewed")
	ai := fs.Bool("ai", false, "an AI's review, with --model, in place of the user's")
	model := fs.String("model", "", "with --ai: the model that reviewed it, as gad names it (opus_5.5)")
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "plans review: want exactly one <plan>")
	}
	var body map[string]any
	switch {
	case *model != "" && !*ai:
		return usageError(env, "plans review: --model is for an AI's review: add --ai")
	case *ai && *clearIt && *model != "":
		return usageError(env, "plans review: --clear takes no --model")
	case *ai && *clearIt:
		body = map[string]any{"ai_review_model": nil}
	case *ai && *model == "":
		return usageError(env, "plans review: --ai needs --model, the model that reviewed the plan (opus_5.5)")
	case *ai:
		if err := ops.CheckReviewModel(*model, "plans review: --model"); err != nil {
			return usageError(env, "%v", err)
		}
		body = map[string]any{"ai_review_model": *model}
	default:
		body = map[string]any{"reviewed": !*clearIt}
	}
	data, _ := json.Marshal(body) //nolint:errcheck // a map of strings, bools and nil always marshals
	id := pos[0]
	if env.remoteFor(*dbPath) {
		doc, code, ok := fetchServer[plan.Document](env, call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(id)})
		if !ok {
			return code
		}
		return env.callServer(call{method: http.MethodPatch, path: "/api/v1/plans/" + url.PathEscape(doc.Plan.ID), body: data, dryRun: *dryRun, hint: ops.SeePlan(id)})
	}
	st, code := openFor(env, *dbPath, "plan", id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res ops.NewPlanOut
	var out *bytes.Buffer
	err := transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		stored, err := ops.LoadPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		if res, err = ops.UpdatePlan(ctx, tx, env.deps(), ops.UpdatePlanInput{ID: stored.Plan.ID, Data: data, Name: "plans review"}); err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !*dryRun, seePlan(res.Doc)); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}

// runPlanTags prints every tag the plans carry, with how many carry it, the most used first, so an agent reuses a tag
// rather than coin a near-twin. Plans of every status count; --all-repos counts every repo's, as plans list does.
func runPlanTags(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans tags")
	dbPath := dbFlag(env, fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "plans tags: takes no arguments")
	}
	encode := func(plans []plan.StoredPlan) ([]byte, error) {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetIndent("", "  ")
		err := enc.Encode(map[string][]ops.TagCount{"tags": ops.TagCounts(plans)})
		return b.Bytes(), err
	}
	in := ops.PlansListInput{Repos: env.repoNames(*allRepos), StaleDays: config.DefaultStaleDays}
	if env.remoteFor(*dbPath) {
		q := url.Values{"stale_days": {strconv.Itoa(in.StaleDays)}, "repo": in.Repos}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans", query: q, reshape: func(body []byte) ([]byte, error) {
			var list plan.List
			if err := json.Unmarshal(body, &list); err != nil {
				return nil, fmt.Errorf("the server's plans: %w", err)
			}
			return encode(list.Plans)
		}})
	}
	var plans []plan.StoredPlan
	st, err := openExisting(env, *dbPath) // no database yet means no tags; don't create one to say so
	switch {
	case err == nil:
		st.Close() //nolint:errcheck // only read from: nothing to lose
		out, code, ok := viewOp(env, *dbPath, "plan", "", ops.ListPlans, in)
		if !ok {
			return code
		}
		plans = out.List.Plans
	case !errors.Is(err, errNoDB):
		return fail(env, "%v", err)
	}
	b, err := encode(plans)
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { _, err := w.Write(b); return err })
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
		return fail(env, "plans update takes JSON. With markdown, change the part you mean: gad tasks update, gad plans update with background or instructions (JSON), or gad plans replace (gad help markdown)")
	}
	data, name, err := readInput(env, arg)
	if err != nil {
		return failInput(env, err, wantFields)
	}
	obj, err := ops.DecodeObject(data)
	if err != nil {
		return fail(env, "%s: %v (a plan document, or plan header fields)", name, err)
	}
	if s, ok, err := obj.Str("status"); err == nil && ok && !plan.PlanStatus(s).Valid() {
		return usageError(env, "plans update: status %q: want %s", s, joinStatuses())
	}
	if p, ok, err := obj.Str("priority"); err == nil && ok {
		if err := ops.CheckPriority(p, "plans update"); err != nil {
			return usageError(env, "%v", err)
		}
	}
	for _, key := range []string{"tags", "add_tags", "remove_tags"} {
		if tags, _, err := obj.List(key); err != nil {
			return usageError(env, "plans update: %v", err)
		} else if err := ops.CheckTags(tags, "plans update"); err != nil {
			return usageError(env, "%v", err)
		}
	}

	id := pos[0]
	if env.remoteFor(*dbPath) {
		q := url.Values{}
		if name == "<argument>" {
			q.Set("input", "argument")
		}
		return env.callServer(call{method: http.MethodPatch, path: "/api/v1/plans/" + url.PathEscape(id), query: q, body: data, hint: ops.SeePlan(id)})
	}
	st, code := openFor(env, *dbPath, "plan", id)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	var res ops.NewPlanOut
	var out *bytes.Buffer
	err = st.Update(ctx, func(tx *store.Tx) error {
		if res, err = ops.UpdatePlan(ctx, tx, env.deps(), ops.UpdatePlanInput{ID: id, Data: data, Name: name}); err != nil {
			return err
		}
		out, err = encodePlan(res.Doc)
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if res.Summary != "" {
		fmt.Fprintln(env.Stderr, res.Summary) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return writeSaved(env, out, true, seePlan(res.Doc))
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

// runListPlans prints every stored plan's header as JSON, oldest created_at first.
func runListPlans(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans list")
	dbPath := dbFlag(env, fs)
	status := fs.String("status", "", "only plans with this status: "+joinStatuses())
	staleOnly := fs.Bool("stale", false, "only stale plans: updated_at at least the stale threshold old")
	staleDays := fs.Int("stale-days", -1, "the stale threshold in days for this run (default: plans.stale_after_days, else 14)")
	allRepos := allReposFlag(fs)
	var tags, notTags, priorities listValue
	fs.Var(&priorities, "priority", "only plans with any of these priorities: "+plan.PriorityNames+" (repeat it, or a comma list)")
	fs.Var(&tags, "tag", "only plans with any of these tags (repeat it, or a comma list)")
	fs.Var(&notTags, "not-tag", "without plans with any of these tags (repeat it, or a comma list)")
	review := fs.String("review", "", "only plans you never reviewed (none), changed since your review (changed), or not (current)")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "plans list: takes no arguments")
	}
	for flag, list := range map[string]listValue{"--tag": tags, "--not-tag": notTags} {
		if err := ops.CheckTags(list, "plans list: "+flag); err != nil {
			return usageError(env, "%v", err)
		}
	}
	for _, p := range priorities {
		if err := ops.CheckPriority(p, "plans list: --priority"); err != nil {
			return usageError(env, "%v", err)
		}
	}
	if *status != "" && !plan.PlanStatus(*status).Valid() {
		return usageError(env, "plans list: --status %q: want %s", *status, joinStatuses())
	}
	if err := ops.CheckReviewFilter(*review, "plans list: --review"); err != nil {
		return usageError(env, "%v", err)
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
	in := ops.PlansListInput{Repos: env.repoNames(*allRepos), Status: *status, StaleDays: days, StaleOnly: *staleOnly, Tags: tags, NotTags: notTags, Priorities: priorities, Review: *review}
	if env.remoteFor(*dbPath) {
		q := url.Values{"status": {*status}, "stale_days": {strconv.Itoa(days)}, "stale": {boolQuery(*staleOnly)}, "repo": in.Repos, "tag": tags, "not_tag": notTags, "priority": priorities, "review": {*review}}
		c := call{method: http.MethodGet, path: "/api/v1/plans", query: q}
		if len(tags)+len(notTags)+len(priorities) > 0 || *review != "" {
			// A server older than tags or priorities ignores them and lists every plan; its plans have no tags and
			// are all medium, so filtering here again gives the right answer from either.
			c.reshape = func(body []byte) ([]byte, error) {
				var list plan.List
				if err := json.Unmarshal(body, &list); err != nil {
					return nil, fmt.Errorf("the server's plans: %w", err)
				}
				list.Plans = ops.KeepReviewed(ops.KeepPriorities(ops.KeepTagged(list.Plans, tags, notTags), priorities), *review)
				var b bytes.Buffer
				err := plan.EncodeList(&b, list)
				return b.Bytes(), err
			}
		}
		return env.callServer(c)
	}
	list := plan.List{}
	// No database yet means no plans; don't create an empty one just to say so.
	st, err := openExisting(env, *dbPath)
	switch {
	case err == nil:
		st.Close() //nolint:errcheck // only read from: nothing to lose
		out, code, ok := viewOp(env, *dbPath, "plan", "", ops.ListPlans, in)
		if !ok {
			return code
		}
		if out.Note != "" {
			fmt.Fprintln(env.Stderr, out.Note) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
		list = out.List
	case !errors.Is(err, errNoDB):
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.EncodeList(w, list) })
}

// listValue is a flag that can be given more than once, each a value or a comma list of them.
type listValue []string

func (v *listValue) String() string { return strings.Join(*v, ",") }

func (v *listValue) Set(s string) error {
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*v = append(*v, part)
		}
	}
	return nil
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

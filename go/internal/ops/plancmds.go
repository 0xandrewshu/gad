package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// plans create's and plans update's work on the database.

// WaitsSummary says what each task of a new plan waits on, so that nobody has to read it again to check.
func WaitsSummary(doc plan.Document) string {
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
	return ", " + CountOf(n, "wait") + b.String()
}

// CreatePlan stores doc as a new plan in tx: the core of `plans create`, which `sync push` shares
// for a markdown plan that isn't stored yet. A plan whose ID or slug is already stored is an error,
// ending with hint(the stored plan's ID, whether it matched by slug).
func CreatePlan(ctx context.Context, tx *store.Tx, doc plan.Document, name string, hint func(id string, bySlug bool) string) (store.SaveResult, error) {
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
	res, err := SaveDocument(ctx, tx, doc, name)
	if err == nil && len(doc.Plan.Tags) > 0 { // a save leaves tags alone, so a new plan's are set after it, as by plans copy
		res, err = WithTags(ctx, tx, res, doc.Plan.Tags)
	}
	if err == nil && doc.Plan.Priority != "" { // nor does it store a priority: a new plan is medium
		res, err = WithPriority(ctx, tx, res, doc.Plan.Priority)
	}
	return res, err
}

// SaveDocument saves a whole plan document in tx, naming the input in an error.
func SaveDocument(ctx context.Context, tx *store.Tx, doc plan.Document, name string) (store.SaveResult, error) {
	res, err := tx.Save(ctx, doc)
	if err != nil {
		return res, fmt.Errorf("%s: %w", name, err)
	}
	return res, nil
}

// SaveSummary is the stderr line saying what a whole-document save changed.
func SaveSummary(res store.SaveResult) string {
	msg := fmt.Sprintf("saved %s (%s): %d phases, %d tasks", res.Doc.Plan.Slug, res.Doc.Plan.ID, len(res.Doc.Phases), len(res.Doc.Tasks))
	if res.KeptIDs > 0 {
		msg += fmt.Sprintf(" (%d existing IDs kept)", res.KeptIDs)
	}
	if !res.Changed {
		msg += " (no changes)"
	}
	return msg
}

// UpdatePlanHeader changes the header fields given in obj on the stored plan, and saves it in tx.
func UpdatePlanHeader(ctx context.Context, tx *store.Tx, stored plan.Document, obj Object, name string) (store.SaveResult, error) {
	// updated_at, counts, open_blockers, stale and review are `plans list`'s snapshots: accepted, so a list item goes back
	// in, and ignored, since they change as agents work and days pass. copy_of is refused when changed. reviewed and
	// ai_review_model record a review (gad plans review).
	if err := checkSectionKeys(obj); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if err := obj.CheckKeys("id", "slug", "title", "objective", "created_at", "status", "tags", "add_tags", "remove_tags", "priority", "updated_at", "counts", "open_blockers", "stale", "repo", "branch", "worktree", "copy_of", "review", "reviewed", "ai_review_model", "background", "instructions"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	p := &stored.Plan
	if err := obj.Unchanged("id", &p.ID); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if _, ok := obj["copy_of"]; ok {
		copyOf, err := copyOf(ctx, tx, stored)
		if err != nil {
			return store.SaveResult{}, err
		}
		if err := obj.ReadOnly(map[string]*string{"copy_of": copyOf}, "copy_of"); err != nil {
			return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	// created_at is the plan's Created date, written in its text: a plan imported late, or copied, may carry the wrong one.
	// null is accepted when the plan has no date either, so its printed header goes back in.
	if created, ok, err := obj.Nullable("created_at"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok && (created != nil || p.CreatedAt != nil) {
		if created == nil {
			return store.SaveResult{}, Usage(fmt.Sprintf("%s: created_at can't be cleared: want a date, YYYY-MM-DD", name))
		}
		if _, err := time.Parse(time.DateOnly, *created); err != nil {
			return store.SaveResult{}, Usage(fmt.Sprintf("%s: created_at %q: want a date, YYYY-MM-DD", name, *created))
		}
		mdplan.SetCreated(&stored, *created)
	}
	slug, ok, err := obj.Str("slug")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if ok {
		if err := CheckSlugFree(ctx, tx, p.ID, slug); err != nil {
			return store.SaveResult{}, err
		}
		p.Slug = slug
	}
	if title, ok, err := obj.Str("title"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Title = title
	}
	if objective, ok, err := obj.Nullable("objective"); err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	} else if ok {
		p.Objective = objective
	}
	status, setStatus, err := obj.Str("status")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if setStatus && !plan.PlanStatus(status).Valid() { // before the save, which would be kept with a status refused after it
		return store.SaveResult{}, Usage(fmt.Sprintf("%s: status %q: want one of %s", name, status, joinStatuses(plan.PlanStatuses)))
	}
	origin, setOrigin, err := planOrigin(ctx, tx, p.ID, obj, name)
	if err != nil {
		return store.SaveResult{}, err
	}
	tags, setTags, err := headerTags(stored.Plan.Tags, obj, name)
	if err != nil {
		return store.SaveResult{}, err
	}
	priority, setPriority, err := obj.Str("priority")
	if err != nil {
		return store.SaveResult{}, fmt.Errorf("%s: %w", name, err)
	}
	if setPriority {
		if err := CheckPriority(priority, name); err != nil { // before the save, as for a status
			return store.SaveResult{}, err
		}
	}
	for _, kind := range []plan.NoteKind{plan.NoteBackground, plan.NoteInstructions} {
		text, ok, err := obj.Nullable(string(kind))
		if err != nil {
			return store.SaveResult{}, fmt.Errorf("%s: %w (the section's markdown, or null to clear it)", name, err)
		}
		if ok {
			setSection(&stored, kind, text)
		}
	}
	reviewed, setReviewed, err := obj.Bool("reviewed")
	if err != nil {
		return store.SaveResult{}, Usage(fmt.Sprintf("%s: %v", name, err))
	}
	aiModel, setAI, err := obj.Nullable("ai_review_model")
	if err != nil {
		return store.SaveResult{}, Usage(fmt.Sprintf("%s: %v", name, err))
	}
	if aiModel != nil {
		if err := CheckReviewModel(*aiModel, name+": ai_review_model"); err != nil {
			return store.SaveResult{}, err
		}
	}
	res, err := tx.Save(ctx, stored)
	if err != nil {
		return res, err
	}
	if setReviewed {
		changed, err := tx.SetHumanReview(ctx, p.ID, reviewed)
		if err != nil {
			return res, err
		}
		res.Changed = res.Changed || changed
	}
	if setAI {
		changed, err := tx.SetAIReview(ctx, p.ID, deref(aiModel))
		if err != nil {
			return res, err
		}
		res.Changed = res.Changed || changed
	}
	if setOrigin {
		changed, err := tx.UpdatePlanOrigin(ctx, p.ID, origin.Repo, origin.Branch, origin.Worktree)
		if err != nil {
			return res, err
		}
		res.Changed = res.Changed || changed
	}
	if setStatus {
		if res, err = WithStatus(ctx, tx, res, plan.PlanStatus(status)); err != nil {
			return res, err
		}
	}
	if setTags {
		if res, err = WithTags(ctx, tx, res, tags); err != nil {
			return res, err
		}
	}
	if setPriority {
		return WithPriority(ctx, tx, res, plan.Priority(priority))
	}
	return res, nil
}

// sectionKeys are the sections a plans update sets by name, with their headings.
var sectionKeys = map[string]string{string(plan.NoteBackground): "Project Background", string(plan.NoteInstructions): "Agent Instructions"}

// checkSectionKeys refuses a key that names another section, or one by its heading, saying which sections a plans
// update sets and where the rest goes.
func checkSectionKeys(obj Object) error {
	for _, k := range slices.Sorted(maps.Keys(obj)) {
		norm := strings.ToLower(strings.Join(strings.Fields(strings.TrimLeft(k, "# ")), " "))
		heading := strings.Contains(k, " ") || strings.HasPrefix(k, "#") || mdplan.IsStandardSection(norm)
		if _, ok := sectionKeys[k]; ok || !heading && !slices.Contains([]string{"log", "work_log", "worklog", "notes", "sections"}, norm) {
			continue
		}
		return fmt.Errorf("%q isn't a section a plan keeps by name: the sections are background (Project Background) and "+
			"instructions (Agent Instructions), each its markdown or null; a Work Log entry goes to gad log create <plan>, "+
			"a task's text to its fields (gad tasks update), and other text to a note artifact (gad artifacts create)", k)
	}
	return nil
}

// setSection makes text (nil, or only blank, clears it) the plan's section of the given kind: one note, as the store
// keeps it.
func setSection(d *plan.Document, kind plan.NoteKind, text *string) {
	d.Notes = slices.DeleteFunc(d.Notes, func(n plan.Note) bool { return n.Kind == kind })
	if text != nil && strings.TrimSpace(*text) != "" {
		d.Notes = append(d.Notes, plan.Note{ID: plan.SectionNoteID(d.Plan.ID, kind), PlanID: d.Plan.ID, Kind: kind, Body: strings.Trim(*text, "\n")})
		d.SortNotes()
	}
}

// reviewModelRe is what an AI review's model may be called: a short name, as "opus_5.5".
var reviewModelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// CheckReviewModel refuses a model name for an AI's review that isn't a short name, as a usage error.
func CheckReviewModel(model, name string) error {
	if !reviewModelRe.MatchString(model) {
		return Usage(fmt.Sprintf("%s %q: want a model's short name, such as opus_5.5", name, model))
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// headerTags reads a header update's tags: "tags" is the whole new list, and "add_tags" and "remove_tags" change the
// stored one (or "tags", when it's given too) here, in the update's transaction, so two agents tagging the same plan
// through a server at once both keep their tags (gad plans tag sends them). set is false when none of the three is
// given.
func headerTags(stored []string, obj Object, name string) (tags []string, set bool, err error) {
	var lists [3][]string
	var given [3]bool
	for i, key := range []string{"tags", "add_tags", "remove_tags"} {
		if lists[i], given[i], err = obj.List(key); err != nil {
			return nil, false, Usage(fmt.Sprintf("%s: %v", name, err))
		}
		if err := CheckTags(lists[i], name); err != nil {
			return nil, false, err
		}
	}
	if !given[0] && !given[1] && !given[2] {
		return nil, false, nil
	}
	tags = stored
	if given[0] {
		tags = lists[0]
	}
	if tags = plan.EditTags(tags, lists[1], lists[2]); tags == nil {
		tags = []string{}
	}
	return tags, true, nil
}

// CheckTags refuses a tag that breaks the rule (plan.TagRule), as a usage error naming it.
func CheckTags(tags []string, name string) error {
	for _, tag := range tags {
		if msg := plan.TagProblem(tag); msg != "" {
			return Usage(fmt.Sprintf("%s: %s", name, msg))
		}
	}
	return nil
}

// WithTags sets the saved plan's tags, which a save leaves alone as it does the status, and returns the result with
// them. None clears them.
func WithTags(ctx context.Context, tx *store.Tx, res store.SaveResult, tags []string) (store.SaveResult, error) {
	changed, err := tx.SetPlanTags(ctx, res.Doc.Plan.ID, tags)
	if err != nil {
		return res, err
	}
	res.Changed = res.Changed || changed
	res.Doc.Plan.Tags = plan.SortTags(tags)
	return res, nil
}

// CheckPriority refuses a priority that isn't one of plan.Priorities, as a usage error.
func CheckPriority(priority, name string) error {
	if plan.Priority(priority).Valid() {
		return nil
	}
	return Usage(fmt.Sprintf("%s: priority %q: want %s", name, priority, plan.PriorityNames))
}

// WithPriority sets the saved plan's priority, which a save leaves alone as it does the status, and returns the result
// with it. The caller checks it's one of plan.Priorities.
func WithPriority(ctx context.Context, tx *store.Tx, res store.SaveResult, priority plan.Priority) (store.SaveResult, error) {
	changed, err := tx.SetPlanPriority(ctx, res.Doc.Plan.ID, priority)
	if err != nil {
		return res, err
	}
	res.Changed = res.Changed || changed
	res.Doc.Plan.Priority = priority
	return res, nil
}

// copyOf is the slug of the plan doc is a copy of, as plans list prints it: its plan-level origin link titled "copy".
func copyOf(ctx context.Context, tx *store.Tx, doc plan.Document) (*string, error) {
	for _, l := range doc.Links {
		if l.Kind == plan.LinkOrigin && l.Title == "copy" && l.FromTaskID == "" && l.ToPlanID != "" {
			p, err := tx.PlanOrigin(ctx, string(l.ToPlanID))
			if err != nil {
				return nil, err
			}
			return &p.Slug, nil
		}
	}
	return nil, nil
}

// planOrigin is the plan's repo, branch and worktree with those obj gives (null clears one), and whether it gives any.
// Set once by the first store from a checkout, they say where the plan belongs, which a plan imported from another
// checkout gets wrong.
func planOrigin(ctx context.Context, tx *store.Tx, planID string, obj Object, name string) (plan.StoredPlan, bool, error) {
	origin, err := tx.PlanOrigin(ctx, planID)
	if err != nil {
		return origin, false, err
	}
	set := false
	for _, f := range []struct {
		key string
		to  **string
	}{{"repo", &origin.Repo}, {"branch", &origin.Branch}, {"worktree", &origin.Worktree}} {
		v, ok, err := obj.Nullable(f.key)
		if err != nil {
			return origin, false, fmt.Errorf("%s: %w", name, err)
		}
		if !ok {
			continue
		}
		if v != nil && eqStr(v, *f.to) { // unchanged, as printed: whatever form it was stored in
			continue
		}
		if v != nil {
			s := strings.TrimSpace(*v)
			switch {
			case s == "":
				v = nil
			case f.key == "repo":
				if s, err = RepoName(s); err != nil {
					return origin, false, Usage(fmt.Sprintf("%s: repo %q: %v", name, *v, err))
				}
				v = &s
			case f.key == "worktree":
				s = strings.TrimRight(s, "/")
				v = &s
			default:
				v = &s
			}
		}
		*f.to, set = v, true
	}
	return origin, set, nil
}

// repoRe is a repo as plans.repo names it: host/owner/name, maybe with more path.
var repoRe = regexp.MustCompile(`^[A-Za-z0-9.-]+\.[A-Za-z]+(/[^\s/]+){2,}$`)

// folderRe is a repo with no remote, named by its main checkout's folder (gitrepo.Find).
var folderRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// RepoName is a repo as plans.repo names it ("github.com/acme/shop", or a folder name for one with no remote), from
// that form or a remote's URL.
func RepoName(s string) (string, error) {
	if r := gitrepo.RemoteName(s); r != "" {
		return r, nil
	}
	if folderRe.MatchString(s) {
		return s, nil
	}
	if !repoRe.MatchString(s) {
		return "", errors.New("want host/owner/name, such as github.com/acme/shop, a remote's URL, or the folder name of a repo with no remote")
	}
	host, rest, _ := strings.Cut(s, "/")
	return strings.ToLower(host) + "/" + strings.TrimSuffix(rest, ".git"), nil
}

// WithStatus sets the saved plan's status, the one thing a save leaves alone, and returns the
// result with it.
func WithStatus(ctx context.Context, tx *store.Tx, res store.SaveResult, status plan.PlanStatus) (store.SaveResult, error) {
	if was := res.Doc.Plan.Status; status == plan.PlanPaused && was.Closed() {
		// Pausing it would reopen it unnoticed, and a closed plan is reopened on purpose.
		return res, fmt.Errorf(`plan %s is %s: only an open plan is paused. Reopen it first: gad plans update %s '{"status": "active"}'`, res.Doc.Plan.Slug, was, res.Doc.Plan.Slug)
	}
	if _, err := tx.SetPlanStatus(ctx, res.Doc.Plan.ID, status); err != nil {
		return res, err
	}
	if status == plan.PlanPaused && res.Doc.Plan.Status != plan.PlanPaused {
		warnInProgress(tx, res.Doc)
	}
	if status == plan.PlanArchived {
		if err := WarnPointing(ctx, tx, res.Doc.Plan); err != nil {
			return res, err
		}
	}
	res.Doc.Plan.Status = status
	return res, nil
}

// warnInProgress warns that a plan just paused has tasks in progress, whose agents pausing doesn't stop.
func warnInProgress(tx *store.Tx, doc plan.Document) {
	var slugs []string
	for _, t := range doc.Tasks {
		if t.Status == plan.StatusInProgress {
			slugs = append(slugs, t.Slug)
		}
	}
	if len(slugs) == 0 {
		return
	}
	tx.Warn("%s is paused with tasks in progress: %s. Pausing doesn't stop the agents working them. To resume it: gad plans update %s '{\"status\": \"active\"}'",
		doc.Plan.Slug, strings.Join(slugs, ", "), doc.Plan.Slug)
}

// UpdateWholePlan replaces a stored plan's contents with a full document, as a re-import does:
// rows are matched by ID, then slug, and keep their stored IDs. The document's plan ID may differ
// from the stored one (convert makes new IDs), unless it belongs to another stored plan.
func UpdateWholePlan(ctx context.Context, tx *store.Tx, stored plan.Document, data []byte, name string) (store.SaveResult, error) {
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
	if doc.Plan.CreatedAt == nil { // a document without its Created line keeps the stored date
		doc.Plan.CreatedAt = stored.Plan.CreatedAt
	} else if !eqStr(doc.Plan.CreatedAt, stored.Plan.CreatedAt) {
		mdplan.SetCreated(&doc, *doc.Plan.CreatedAt) // its Created line follows
	}
	if err := CheckSlugFree(ctx, tx, id, doc.Plan.Slug); err != nil {
		return store.SaveResult{}, err
	}
	res, err := SaveDocument(ctx, tx, doc, name)
	if err == nil && doc.Plan.Status != "" {
		res, err = WithStatus(ctx, tx, res, doc.Plan.Status) // a document that names a status sets it
	}
	if err == nil && doc.Plan.Tags != nil {
		res, err = WithTags(ctx, tx, res, doc.Plan.Tags) // and its tags, [] clearing them
	}
	if err == nil && doc.Plan.Priority != "" {
		res, err = WithPriority(ctx, tx, res, doc.Plan.Priority)
	}
	return res, err
}

// agent moves those to the copy.
func WarnPointing(ctx context.Context, tx *store.Tx, p plan.Plan) error {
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

// Origin is where a plan is from: the repo, branch and checkout (with ~ for the home directory) it was created in.
type Origin struct {
	Repo, Branch, Directory string
}

// NewPlanInput is a whole new plan for plans create, and the form it was given in: "markdown", "title" (a header
// object, started from the template) or "document".
type NewPlanInput struct {
	Doc    plan.Document
	Name   string // how errors name the input
	From   string
	Origin Origin
	DryRun bool
}

// NewPlanOut is the stored plan, and the line for stderr.
type NewPlanOut struct {
	Doc     plan.Document
	Summary string
}

// CreateNewPlan stores in.Doc as a new plan, from where it was created. A plan whose ID or slug is already stored is
// an error, with a hint for the form it was given in.
func CreateNewPlan(ctx context.Context, tx *store.Tx, _ Deps, in NewPlanInput) (NewPlanOut, error) {
	hint := func(id string, bySlug bool) string {
		switch {
		case in.From == "title":
			return "pass another \"slug\", or change the plan: gad plans update " + id
		case in.From == "markdown":
			return "pass another --slug, or change that plan: gad tasks update, gad plans update with background or instructions, or gad plans replace (gad help markdown)"
		case bySlug:
			return "to re-import it:\n  gad plans update " + id + " < plan.json"
		}
		return "to change it:\n  gad plans update " + id
	}
	res, err := CreatePlan(ctx, tx, in.Doc, in.Name, hint)
	if err != nil {
		return NewPlanOut{}, err
	}
	if in.Origin.Repo != "" {
		if err := tx.SetPlanOrigin(ctx, res.Doc.Plan.ID, in.Origin.Repo, in.Origin.Branch, in.Origin.Directory); err != nil {
			return NewPlanOut{}, err
		}
	}
	if err := CheckNewQuestions(ctx, tx, nil, res.Doc); err != nil {
		return NewPlanOut{}, fmt.Errorf("%s: %w", in.Name, err)
	}
	summary := SaveSummary(res)
	if in.From == "markdown" {
		summary += WaitsSummary(res.Doc)
	}
	if in.From == "title" && !in.DryRun {
		// plans create only stores: say how to get the file.
		summary += "; to write the file: gad sync pull " + res.Doc.Plan.ID
	}
	return NewPlanOut{Doc: res.Doc, Summary: summary}, nil
}

// UpdatePlanInput is a plans update: a whole plan document (with a "plan" key), or header fields, for plan ID. Name
// is how errors name the input.
type UpdatePlanInput struct {
	ID   string
	Data []byte
	Name string
}

// UpdatePlan saves a plans update, and returns the plan, and for a whole document the line for stderr.
func UpdatePlan(ctx context.Context, tx *store.Tx, _ Deps, in UpdatePlanInput) (NewPlanOut, error) {
	obj, err := DecodeObject(in.Data)
	if err != nil {
		return NewPlanOut{}, fmt.Errorf("%s: %w (a plan document, or plan header fields)", in.Name, err)
	}
	stored, err := LoadPlan(ctx, tx, in.ID)
	if err != nil {
		return NewPlanOut{}, err
	}
	var res store.SaveResult
	_, whole := obj["plan"]
	if whole {
		if res, err = UpdateWholePlan(ctx, tx, stored, in.Data, in.Name); err == nil {
			if err = CheckNewQuestions(ctx, tx, &stored, res.Doc); err != nil {
				err = fmt.Errorf("%s: %w", in.Name, err)
			}
		}
	} else {
		res, err = UpdatePlanHeader(ctx, tx, stored, obj, in.Name)
	}
	if err != nil {
		return NewPlanOut{}, err
	}
	out := NewPlanOut{Doc: res.Doc}
	if whole {
		out.Summary = SaveSummary(res)
	}
	return out, nil
}

// joinStatuses lists statuses for a message: "active, completed or archived".
func joinStatuses(ss []plan.PlanStatus) string {
	var b strings.Builder
	for i, s := range ss {
		switch {
		case i == 0:
		case i == len(ss)-1:
			b.WriteString(" or ")
		default:
			b.WriteString(", ")
		}
		b.WriteString(string(s))
	}
	return b.String()
}

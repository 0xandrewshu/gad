package ops

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// The reads of plans list and plans render, changes list and workspaces list and get.

// PlansListInput picks the plans `gad plans list` prints.
type PlansListInput struct {
	Repos     []string // only plans of these repos; none for every repo
	Status    string   // only plans with this status
	StaleDays int      // the stale threshold
	StaleOnly bool
	Tags      []string // only plans with any of these tags; none for every plan
	NotTags   []string // without plans with any of these tags
	// Priorities keeps only plans with any of these priorities; none for every plan.
	Priorities []string
	// Review keeps only plans the user never reviewed ("none"), changed since their review ("changed"), or not
	// ("current"); "" for every plan.
	Review string
}

// PlansListOut is the plans, and the line for stderr when the repo has none but others do.
type PlansListOut struct {
	List plan.List
	Note string
}

// ListPlans returns every stored plan's header in in, oldest created_at first, with Stale set.
func ListPlans(ctx context.Context, tx *store.Tx, d Deps, in PlansListInput) (PlansListOut, error) {
	out := PlansListOut{List: plan.List{}}
	all, err := tx.List(ctx)
	if err != nil {
		return out, err
	}
	out.List.Plans = slices.DeleteFunc(all, func(p plan.StoredPlan) bool { return !store.InRepo(p.Repo, in.Repos) })
	if total := len(all); total > 0 && len(out.List.Plans) == 0 && len(in.Repos) > 0 {
		out.Note = fmt.Sprintf("gad: no plans of %s; %d of other repos: gad plans list --all-repos", in.Repos[0], total)
	}
	if in.Status != "" {
		out.List.Plans = slices.DeleteFunc(out.List.Plans, func(p plan.StoredPlan) bool { return string(p.Status) != in.Status })
	}
	out.List.Plans = KeepPriorities(KeepTagged(out.List.Plans, in.Tags, in.NotTags), in.Priorities)
	out.List.Plans = KeepReviewed(out.List.Plans, in.Review)
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	if err := plan.MarkStale(out.List.Plans, now(), in.StaleDays); err != nil {
		return out, err
	}
	if in.StaleOnly {
		out.List.Plans = slices.DeleteFunc(out.List.Plans, func(p plan.StoredPlan) bool { return !p.Stale })
	}
	return out, nil
}

// KeepReviewed leaves out of plans those that don't pass plans list's --review filter f (plan.ReviewFilters).
func KeepReviewed(plans []plan.StoredPlan, f string) []plan.StoredPlan {
	if f == "" {
		return plans
	}
	return slices.DeleteFunc(plans, func(p plan.StoredPlan) bool { return !p.Review.Matches(f) })
}

// CheckReviewFilter refuses a --review value that isn't one of plan.ReviewFilters.
func CheckReviewFilter(f, name string) error {
	if f != "" && !slices.Contains(plan.ReviewFilters, f) {
		return Usage(fmt.Sprintf("%s: %q: want %s", name, f, strings.Join(plan.ReviewFilters, ", ")))
	}
	return nil
}

// KeepTagged leaves out of plans those without any of tags, when there are some, and those with any of notTags.
func KeepTagged(plans []plan.StoredPlan, tags, notTags []string) []plan.StoredPlan {
	if len(tags) == 0 && len(notTags) == 0 {
		return plans
	}
	hasAny := func(p plan.StoredPlan, of []string) bool {
		return slices.ContainsFunc(p.Tags, func(t string) bool { return slices.Contains(of, t) })
	}
	return slices.DeleteFunc(plans, func(p plan.StoredPlan) bool {
		return (len(tags) > 0 && !hasAny(p, tags)) || hasAny(p, notTags)
	})
}

// KeepPriorities leaves out of plans those without any of priorities, when there are some. A plan without a priority, from
// a server older than them, is medium.
func KeepPriorities(plans []plan.StoredPlan, priorities []string) []plan.StoredPlan {
	if len(priorities) == 0 {
		return plans
	}
	return slices.DeleteFunc(plans, func(p plan.StoredPlan) bool {
		return !slices.Contains(priorities, string(cmp.Or(p.Priority, plan.PriorityMedium)))
	})
}

// TagCount is a tag and how many plans carry it, for gad plans tags.
type TagCount struct {
	Tag   string `json:"tag"`
	Plans int    `json:"plans"`
}

// TagCounts lists every tag the plans carry, the most used first, then by name.
func TagCounts(plans []plan.StoredPlan) []TagCount {
	n := map[string]int{}
	for _, p := range plans {
		for _, t := range p.Tags {
			n[t]++
		}
	}
	out := make([]TagCount, 0, len(n))
	for t, c := range n {
		out = append(out, TagCount{Tag: t, Plans: c})
	}
	slices.SortFunc(out, func(a, b TagCount) int { return cmp.Or(b.Plans-a.Plans, strings.Compare(a.Tag, b.Tag)) })
	return out
}

// RenderInput names the stored plan `gad plans render` prints, and with Section, only that section.
type RenderInput struct {
	ID      string
	Section string
	AsOf    string // a change's ID: the plan as it was right after it; "" for now
}

// RenderPlan returns a stored plan as markdown, the file a pull writes. As of a change, it's the plan then, with no
// version: it's for reading, and a push of it isn't checked against the plan as it is now.
func RenderPlan(ctx context.Context, tx *store.Tx, deps Deps, in RenderInput) ([]byte, error) {
	var doc plan.Document
	version := ""
	if in.AsOf != "" {
		var err error
		if doc, err = GetPlan(ctx, tx, deps, PlanGetInput{ID: in.ID, AsOf: in.AsOf}); err != nil {
			return nil, err
		}
	} else {
		var err error
		if doc, err = LoadPlan(ctx, tx, in.ID); err != nil {
			return nil, err
		}
		if doc, err = tx.LoadByID(ctx, doc.Plan.ID); err != nil {
			return nil, err
		}
		if version, err = tx.PlanVersion(ctx, doc.Plan.ID); err != nil {
			return nil, err
		}
	}
	if in.Section != "" {
		text, titles := mdplan.RenderSection(doc, in.Section, version)
		if text == nil {
			return nil, fmt.Errorf("plan %s has no section %q; it has %s", doc.Plan.Slug, in.Section, strings.Join(titles, ", "))
		}
		return text, nil
	}
	return mdplan.RenderAt(doc, version), nil
}

// ChangeList is the output of `gad changes list` (schema/changes.v1.json): the changes that touched a plan, and their
// items for it, both oldest first. Flat, like a plan document: each item names its change.
type ChangeList struct {
	Changes     []store.ChangeRow  `json:"changes"`
	ChangeItems []store.ChangeItem `json:"change_items"`
}

// ChangesInput picks the changes `gad changes list` prints: a plan's, or with no PlanID one session's, workspace's or
// machine's in every plan. The rest keep only the changes that match.
type ChangesInput struct {
	PlanID    string
	Session   string
	BySession bool   // Session was given ("" is a session too)
	Workspace string // an ID or slug
	Machine   string // an ID or slug
	Branch    string
	Commit    string // the start of a hash
	Agent     string
	Host      string
	User      string
}

// ListChanges returns the changes in picks. It works for a deleted plan too.
func ListChanges(ctx context.Context, tx *store.Tx, _ Deps, in ChangesInput) (ChangeList, error) {
	var list ChangeList
	keep := map[string]bool{} // the IDs of the workspaces that Workspace and Branch keep
	byWorkspace := in.Workspace != "" || in.Branch != ""
	var machineID string
	if in.Machine != "" {
		all, err := tx.Machines(ctx)
		if err != nil {
			return list, err
		}
		i := slices.IndexFunc(all, func(m store.MachineRow) bool { return m.ID == in.Machine || m.Slug == in.Machine })
		if i < 0 {
			return list, errorOf(ErrNotFound, "machine not found: %s (gad machines list shows them)", in.Machine)
		}
		machineID = all[i].ID
	}
	if byWorkspace {
		all, err := tx.Workspaces(ctx)
		if err != nil {
			return list, err
		}
		if in.Workspace != "" {
			w, err := FindWorkspace(all, in.Workspace)
			if err != nil {
				return list, err
			}
			all = []store.Workspace{w}
		}
		for _, w := range all {
			keep[w.ID] = in.Branch == "" || is(w.Branch, in.Branch)
		}
	}
	var err error
	switch {
	case in.PlanID != "":
		list.Changes, list.ChangeItems, err = tx.Changes(ctx, in.PlanID)
	case in.BySession:
		list.Changes, list.ChangeItems, err = tx.SessionChanges(ctx, in.Session)
	case machineID != "": // the filter below keeps those of the workspaces that Workspace and Branch pick
		list.Changes, list.ChangeItems, err = tx.MachineChanges(ctx, machineID)
	default: // every workspace that Workspace and Branch pick: one, or with Branch alone, as many as have it
		list.Changes, list.ChangeItems = []store.ChangeRow{}, []store.ChangeItem{}
		ids := slices.Sorted(maps.Keys(keep))
		for _, id := range ids {
			if !keep[id] {
				continue
			}
			cs, items, werr := tx.WorkspaceChanges(ctx, id)
			if werr != nil {
				return list, werr
			}
			list.Changes, list.ChangeItems = append(list.Changes, cs...), append(list.ChangeItems, items...)
		}
		// Oldest first, as one workspace's are; a change is in one workspace, so its items stay together.
		slices.SortStableFunc(list.Changes, func(a, b store.ChangeRow) int { return strings.Compare(a.ID, b.ID) })
		slices.SortStableFunc(list.ChangeItems, func(a, b store.ChangeItem) int { return strings.Compare(a.ChangeID, b.ChangeID) })
	}
	if err != nil {
		return list, err
	}
	if in.PlanID != "" && len(list.Changes) == 0 {
		return list, errorOf(ErrNotFound, "plan not found: %s (no changes recorded for it)", in.PlanID)
	}
	if in.BySession || byWorkspace || machineID != "" || in.Commit != "" || in.Agent != "" || in.Host != "" || in.User != "" {
		list = list.filter(func(c store.ChangeRow) bool {
			return (!in.BySession || is(c.Session, in.Session)) && (in.Agent == "" || is(c.Agent, in.Agent)) &&
				(in.Host == "" || is(c.Host, in.Host)) && (in.User == "" || is(c.User, in.User)) &&
				(!byWorkspace || c.WorkspaceID != nil && keep[*c.WorkspaceID]) && (machineID == "" || is(c.MachineID, machineID)) &&
				(in.Commit == "" || c.CommitHash != nil && strings.HasPrefix(*c.CommitHash, strings.ToLower(in.Commit)))
		})
	}
	return list, nil
}

// filter keeps the changes keep accepts, and their items.
func (l ChangeList) filter(keep func(store.ChangeRow) bool) ChangeList {
	out := ChangeList{Changes: []store.ChangeRow{}, ChangeItems: []store.ChangeItem{}}
	ids := map[string]bool{}
	for _, c := range l.Changes {
		if keep(c) {
			out.Changes = append(out.Changes, c)
			ids[c.ID] = true
		}
	}
	for _, i := range l.ChangeItems {
		if ids[i.ChangeID] {
			out.ChangeItems = append(out.ChangeItems, i)
		}
	}
	return out
}

// is reports whether a nullable field holds v.
func is(field *string, v string) bool { return field != nil && *field == v }

// FindWorkspace finds a workspace by its ID or slug.
func FindWorkspace(all []store.Workspace, ref string) (store.Workspace, error) {
	for _, w := range all {
		if w.ID == ref || w.Slug == ref {
			return w, nil
		}
	}
	return store.Workspace{}, errorOf(ErrNotFound, "workspace not found: %s (gad workspaces list --all-repos shows them)", ref)
}

// WorkspacesInput picks workspaces: those named by Refs, in that order, or with none every one of Repos (none for
// every repo).
type WorkspacesInput struct {
	Refs  []string
	Repos []string
}

// Workspaces returns the workspaces in picks, as stored: without exists, which only their machine can look at. A list
// is last used first.
func Workspaces(ctx context.Context, tx *store.Tx, _ Deps, in WorkspacesInput) ([]store.Workspace, error) {
	all, err := tx.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	if len(in.Refs) == 0 {
		all = slices.DeleteFunc(all, func(w store.Workspace) bool { return !store.InRepo(&w.Repo, in.Repos) })
		slices.SortStableFunc(all, func(a, b store.Workspace) int { return strings.Compare(LastUsed(b), LastUsed(a)) })
		return all, nil
	}
	var out []store.Workspace
	for _, ref := range in.Refs {
		w, err := FindWorkspace(all, ref)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(o store.Workspace) bool { return o.ID == w.ID }) {
			return nil, fmt.Errorf("workspace %s is given more than once", ref)
		}
		out = append(out, w)
	}
	return out, nil
}

// LastUsed is when a change was last made in the workspace, else when it was added.
func LastUsed(w store.Workspace) string {
	if w.LastUsedAt == nil {
		return w.CreatedAt
	}
	return *w.LastUsedAt
}

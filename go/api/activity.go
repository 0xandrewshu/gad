package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"gad/internal/activity"
	"gad/internal/plan"
	"gad/internal/store"
)

// Activity is GET /api/activity: a page of what was done to the plans, newest first.
type Activity struct {
	Entries []ActivityEntry `json:"entries"`
	Total   int             `json:"total"` // how many there are on every page together
}

// ActivityEntry is what one session did to one plan within a short time.
type ActivityEntry struct {
	ID       string            `json:"id"`
	Kind     activity.Kind     `json:"kind"`
	Sentence []activity.Part   `json:"sentence"`
	Details  []activity.Detail `json:"details"`
	More     int               `json:"more,omitempty"` // details left out
	// Subjects is what it changed and how, most telling first, for the page's Subject and Change columns.
	Subjects []activity.Subject `json:"subjects"`
	Plan     ActivityPlan       `json:"plan"`
	Start    string             `json:"start"`
	End      string             `json:"end"`
	Changes  []ActivityChange   `json:"changes"` // newest first
	Undone   string             `json:"undone,omitempty"`
	Request  string             `json:"request,omitempty"`    // the number of the request its last change was made for, such as an undo
	UndoAsk  string             `json:"undo_asked,omitempty"` // an open request that asks an agent to undo it

	// Who made it, and where its last change was made. Each is left out when it isn't known.
	ByUser    bool   `json:"by_user"`
	Actor     string `json:"actor"`
	Agent     string `json:"agent,omitempty"`
	Session   string `json:"session,omitempty"`
	Host      string `json:"host,omitempty"`
	Directory string `json:"directory,omitempty"`
	Repo      string `json:"repo,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
	// Machine is the machine its last change was made on, by its name now; left out when not known.
	Machine *plan.Machine `json:"machine,omitempty"`
}

// ActivityPlan is the plan an entry is about.
type ActivityPlan struct {
	Slug    string `json:"slug"`
	Title   string `json:"title"`
	Repo    string `json:"repo,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

// ActivityChange is one gad command of an entry.
type ActivityChange struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	At      string `json:"at"`
}

// getActivity is GET /api/activity?plan=&repo=&tag=&not_tag=&who=user|agent&kind=&machine=<id>&since=human|ai&page=1&size=25.
// tag and not_tag repeat, as on GET /api/v1/plans: the plans with any of the tags, and none of the not_tags. since, which
// needs plan, keeps the entries with a change the plan's review counts since the user's (human) or an AI's (ai) last
// review of it: what the review pills' "N changes since" counts. A plan never reviewed counts every change to its text.
func (c Config) getActivity(w http.ResponseWriter, r *http.Request) {
	p, ok := pagingOf(w, r)
	if !ok {
		return
	}
	f := store.ActivityFilter{Plan: r.FormValue("plan"), Repo: r.FormValue("repo")}
	f.Tags, f.NotTags = r.Form["tag"], r.Form["not_tag"] // FormValue parsed the form
	switch who := r.FormValue("who"); who {
	case "":
	case "user", "agent":
		user := who == "user"
		f.User = &user
	default:
		writeError(w, http.StatusBadRequest, "who: want user or agent")
		return
	}
	kind := activity.Kind(r.FormValue("kind"))
	if kind != "" && !kind.Valid() {
		writeError(w, http.StatusBadRequest, "kind: want plan, answer, task or file")
		return
	}
	machine := r.FormValue("machine")
	since := r.FormValue("since")
	switch {
	case since == "":
	case since != "human" && since != "ai":
		writeError(w, http.StatusBadRequest, "since: want human or ai")
		return
	case f.Plan == "":
		writeError(w, http.StatusBadRequest, "since: needs plan")
		return
	}
	page := Activity{Entries: []ActivityEntry{}}
	err := c.Store.View(r.Context(), func(tx *store.Tx) error {
		machines, err := machineNames(r.Context(), tx)
		if err != nil {
			return err
		}
		a, err := tx.Activity(r.Context())
		if err != nil {
			return err
		}
		groups, err := a.Groups(r.Context(), f)
		if err != nil {
			return err
		}
		places, err := tx.WorkspacePlaces(r.Context())
		if err != nil {
			return err
		}
		requests, err := tx.Requests(r.Context())
		if err != nil {
			return err
		}
		numbers := map[string]string{}
		for _, q := range requests {
			numbers[q.ID] = q.Slug
		}
		asked, err := tx.UndoAsked(r.Context())
		if err != nil {
			return err
		}
		if machine != "" {
			groups = slices.DeleteFunc(groups, func(g store.ActivityGroup) bool {
				m := g.Changes[0].MachineID
				return m == nil || *m != machine
			})
		}
		if since != "" {
			if groups, err = sinceReview(r.Context(), tx, f.Plan, since, groups); err != nil {
				return err
			}
		}
		if rows := kind.Rows(); rows != nil {
			if groups, err = a.Wrote(r.Context(), groups, rows...); err != nil {
				return err
			}
		}
		if kind != "" {
			var of []store.ActivityGroup
			for _, g := range groups {
				k, err := c.kindOf(r.Context(), a, g)
				if err != nil {
					return err
				}
				if k == kind {
					of = append(of, g)
				}
			}
			groups = of
		}
		page.Total = len(groups)
		for _, g := range on(p, groups) {
			d, err := describe(r.Context(), a, g)
			if err != nil {
				return err
			}
			e, err := entry(r.Context(), a, g, d, places)
			if m := g.Changes[0].MachineID; m != nil {
				if n, ok := machines[*m]; ok {
					e.Machine = &n
				}
			}
			if id := g.Changes[0].RequestID; id != nil {
				e.Request = numbers[*id]
			}
			for _, c := range g.Changes {
				if n := asked[c.ID]; n != "" {
					e.UndoAsk = n
				}
			}
			if err != nil {
				return err
			}
			page.Entries = append(page.Entries, e)
		}
		return nil
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, page)
}

// sinceReview keeps the groups with a change made since the plan's last review by the user (since "human") or an AI that
// counts as one: a change to its text, as the review pills count them (Tx.ChangesSince).
func sinceReview(ctx context.Context, tx *store.Tx, slug, since string, groups []store.ActivityGroup) ([]store.ActivityGroup, error) {
	id, err := tx.PlanIDBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil // no such plan has no changes
	} else if err != nil {
		return nil, err
	}
	review, err := tx.Review(ctx, id)
	if err != nil {
		return nil, err
	}
	at := review.HumanAt
	if since == "ai" {
		at = review.AIAt
	}
	ids, err := tx.ChangesSince(ctx, id, deref(at))
	if err != nil {
		return nil, err
	}
	changed := make(map[string]bool, len(ids))
	for _, id := range ids {
		changed[id] = true
	}
	return slices.DeleteFunc(groups, func(g store.ActivityGroup) bool {
		return !slices.ContainsFunc(g.Changes, func(c store.ChangeRow) bool { return changed[c.ID] })
	}), nil
}

// entryID is an entry's newest change and its plan, since one change can touch several plans.
func entryID(g store.ActivityGroup) string { return g.Changes[0].ID + "." + g.PlanID }

// kindOf is what an entry is mostly about. That takes reading its rows, which is slow for every entry there is, so it's
// kept: history is only added to, and an entry that grew is another one here.
func (c Config) kindOf(ctx context.Context, a *store.Activity, g store.ActivityGroup) (activity.Kind, error) {
	key := fmt.Sprint(entryID(g), g.Changes[len(g.Changes)-1].ID, len(g.Changes))
	if k, ok := c.kinds.Load(key); ok {
		return k.(activity.Kind), nil
	}
	d, err := describe(ctx, a, g)
	if err != nil {
		return "", err
	}
	c.kinds.Store(key, d.Kind)
	return d.Kind, nil
}

func describe(ctx context.Context, a *store.Activity, g store.ActivityGroup) (activity.Description, error) {
	rows, err := a.Rows(ctx, g)
	if err != nil {
		return activity.Description{}, err
	}
	names := a.Names(ctx, g.PlanID)
	d, err := activity.Describe(rows, names)
	if err != nil {
		return d, err
	}
	switch g.Changes[0].Command {
	case store.CommandBaseline:
		p, err := a.Plan(ctx, g.PlanID)
		return d.Baseline(p.Title), err
	case store.CommandUndo:
		undid := a.Undid(g.PlanID, g.Changes[0].ID)
		was, err := a.Rows(ctx, undid)
		if err != nil || len(was) == 0 {
			return d, err
		}
		of, err := activity.Describe(was, names)
		return d.Undid(of, undid.Changes[0].Command == store.CommandUndo), err
	}
	return d, nil
}

func entry(ctx context.Context, a *store.Activity, g store.ActivityGroup, d activity.Description, places map[string]store.Place) (ActivityEntry, error) {
	p, err := a.Plan(ctx, g.PlanID)
	if err != nil {
		return ActivityEntry{}, err
	}
	last := g.Changes[0]
	e := ActivityEntry{
		ID: entryID(g), Kind: d.Kind, Sentence: d.Sentence, Details: d.Details, More: d.More,
		Plan:  ActivityPlan{Slug: p.Slug, Title: p.Title, Repo: p.Repo, Deleted: p.Deleted},
		Start: g.Changes[len(g.Changes)-1].CreatedAt, End: last.CreatedAt,
		ByUser: last.ByUser(), Actor: last.Actor,
		Agent: deref(last.Agent), Session: deref(last.Session), Host: deref(last.Host), Directory: deref(last.Cwd), Commit: deref(last.CommitHash),
	}
	if e.Details == nil {
		e.Details = []activity.Detail{}
	}
	if e.Subjects = d.Subjects; e.Subjects == nil {
		e.Subjects = []activity.Subject{}
	}
	if pl, ok := places[deref(last.WorkspaceID)]; ok {
		e.Repo, e.Branch, e.Directory = pl.Repo, pl.Branch, pl.Directory
	}
	for _, ch := range g.Changes {
		e.Changes = append(e.Changes, ActivityChange{ID: ch.ID, Command: ch.Command, At: ch.CreatedAt})
	}
	switch g.Undone {
	case 0:
	case len(g.Changes):
		e.Undone = "all"
	default:
		e.Undone = "some"
	}
	return e, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

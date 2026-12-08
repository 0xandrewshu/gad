package ops

import (
	"context"
	"fmt"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// plans search's work on the database.

// Found is what `plans search` prints (schema/search.v1.json).
type Found struct {
	Matches []FoundLine `json:"matches"`
	Total   int         `json:"total"` // how many lines have the text, also those past --limit
}

// FoundLine is one line of a plan that has the text that was searched for.
type FoundLine struct {
	Entity string `json:"entity"` // plan, phase, task, note, blocker, link or artifact: the noun that gets and changes it
	ID     string `json:"id"`
	Ref    string `json:"ref"` // <plan-slug>:<slug>, or a plan's slug
	Title  string `json:"title"`
	Field  string `json:"field"` // the JSON field that the line is in
	Line   string `json:"line"`  // the line, or the part of a long one around the text
}

// SearchInput is what `gad plans search` looks for, and where.
type SearchInput struct {
	IDs        []string // the plan, or none for every plan of PlanStatus in Repos
	Text       string
	PlanStatus string
	Repos      []string
	Limit      int // the most lines to return; 0 for all
}

// SearchPlans finds Text in the plans in, without regard to case. Total counts every line, also those past Limit.
func SearchPlans(ctx context.Context, tx *store.Tx, _ Deps, in SearchInput) (Found, error) {
	found := Found{Matches: []FoundLine{}}
	if strings.TrimSpace(in.Text) == "" { // it would match every line
		return found, Usage("want a text to search for")
	}
	docs, err := Plans(ctx, tx, in.IDs, in.PlanStatus, in.Repos)
	if err != nil {
		if len(in.IDs) == 1 && !plan.ValidID(in.IDs[0]) {
			return found, errorOf(ErrNotFound, "%v (put quotes around a text of several words)", err)
		}
		return found, err
	}
	for _, d := range docs {
		found.Matches = append(found.Matches, searchPlan(d, in.Text)...)
	}
	found.Total = len(found.Matches)
	if in.Limit > 0 && found.Total > in.Limit {
		found.Matches = found.Matches[:in.Limit]
	}
	return found, nil
}

// LimitNote is the stderr line for a search that found more than limit lines, or "".
func (f Found) LimitNote(limit int) string {
	if limit > 0 && f.Total > limit {
		return fmt.Sprintf("gad: showing %d of %d lines; search for more of the text, or use --limit 0", limit, f.Total)
	}
	return ""
}

// searchPlan is every line of a plan that has text, in the order of the plan's file.
func searchPlan(d plan.Document, text string) []FoundLine {
	var out []FoundLine
	want := []rune(strings.ToLower(text))
	in := func(entity, id, slug, title string, fields ...any) {
		ref := d.Plan.Slug
		if entity != "plan" {
			ref += ":" + slug
		}
		for i := 0; i < len(fields); i += 2 {
			var v string
			switch f := fields[i+1].(type) {
			case string:
				v = f
			case *string:
				if f != nil {
					v = *f
				}
			}
			for _, l := range strings.Split(v, "\n") {
				if line, ok := Around(l, want); ok {
					out = append(out, FoundLine{entity, id, ref, title, fields[i].(string), line})
				}
			}
		}
	}
	in("plan", d.Plan.ID, "", d.Plan.Title, "title", d.Plan.Title, "objective", d.Plan.Objective)
	for _, p := range d.Phases {
		in("phase", p.ID, p.Slug, p.Title, "title", p.Title)
	}
	title := map[string]string{}
	for _, t := range d.Tasks {
		title[t.ID] = t.Title
		in("task", t.ID, t.Slug, t.Title, "title", t.Title, "comments", t.Comments,
			"design", t.Design, "relevant_files", t.RelevantFiles, "unknowns", t.Unknowns, "verification", t.Verification)
	}
	for _, n := range d.Notes {
		name := n.Title
		if name == "" {
			name = string(n.Kind)
		}
		in("note", n.ID, n.Slug, name, "title", n.Title, "body", n.Body)
	}
	for _, b := range d.Blockers {
		name := b.Title
		if name == "" {
			name = title[string(b.BlockingTaskID)]
		}
		in("blocker", b.ID, b.Slug, name, "title", b.Title, "blocking_task_ref", b.BlockingTaskRef, "body", b.Body, "relevant_files", b.RelevantFiles, "outcome", b.Outcome)
	}
	for _, l := range d.Links {
		in("link", l.ID, l.Slug, l.Title, "title", l.Title, "to_ref", l.ToRef)
	}
	for _, a := range d.Artifacts {
		in("artifact", a.ID, a.Slug, a.Title, "title", a.Title, "target", a.Target)
	}
	return out
}

// Around is line, or the part of a long one around want, if it's there, without regard to case.
func Around(line string, want []rune) (string, bool) {
	const before, most = 60, 200
	r := []rune(strings.TrimSpace(line))
	at := foldIndex(r, want)
	if at < 0 {
		return "", false
	}
	if len(r) <= most {
		return string(r), true
	}
	start := at - before
	start = max(0, min(start, len(r)-most))
	out := string(r[start : start+most])
	if start > 0 {
		out = "…" + out
	}
	if start+most < len(r) {
		out += "…"
	}
	return out, true
}

// foldIndex is where want starts in r, by runes, matched with Unicode case folding (σ, ς and Σ are one letter); -1 if
// it isn't there. Lowercasing both and comparing bytes misses those, and can change how many runes a line has.
func foldIndex(r, want []rune) int {
	w := string(want)
	for i := 0; i+len(want) <= len(r); i++ {
		if strings.EqualFold(string(r[i:i+len(want)]), w) {
			return i
		}
	}
	return -1
}

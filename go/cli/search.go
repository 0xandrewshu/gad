package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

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

// runSearchPlans finds text in a plan, or in every active plan of the repo, without regard to case.
func runSearchPlans(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans search")
	dbPath := dbFlag(env, fs)
	limit := fs.Int("limit", 50, "print at most this many lines; 0 for all")
	planStatus := planStatusFlag(fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `plans search: want [<plan>] "<text>"`)
	}
	ids, text := pos[:len(pos)-1], pos[len(pos)-1]
	switch {
	case strings.TrimSpace(text) == "":
		return usageError(env, "plans search: the text is empty")
	case len(ids) == 1 && (flagSet(fs, "plan-status") || *allRepos):
		return usageError(env, "plans search: --plan-status and --all-repos are for searching across plans; drop them, or the <plan>")
	case !validPlanStatus(*planStatus):
		return usageError(env, "plans search: --plan-status %q: want %s or all", *planStatus, joinStatuses())
	case *limit < 0:
		return usageError(env, "plans search: --limit is 0 or more")
	}
	found := Found{Matches: []FoundLine{}}
	st, err := openExisting(env, *dbPath)
	switch {
	case errors.Is(err, errNoDB) && len(ids) == 0: // no database yet means no plans
	case errors.Is(err, errNoDB):
		return fail(env, "plan not found: %s (no database at %s)", ids[0], *dbPath)
	case err != nil:
		return fail(env, "%v", err)
	default:
		defer st.Close() //nolint:errcheck // only read from: nothing to lose
		ctx := context.Background()
		var docs []plan.Document
		if err := st.View(ctx, func(tx *store.Tx) (err error) {
			docs, err = txPlans(ctx, tx, ids, *planStatus, env.repoNames(*allRepos || len(ids) == 1))
			return err
		}); err != nil {
			if len(ids) == 1 && !plan.ValidID(ids[0]) {
				return fail(env, "%v (put quotes around a text of several words)", err)
			}
			return fail(env, "%v", err)
		}
		for _, d := range docs {
			found.Matches = append(found.Matches, searchPlan(d, text)...)
		}
	}
	found.Total = len(found.Matches)
	if *limit > 0 && found.Total > *limit {
		found.Matches = found.Matches[:*limit]
		fmt.Fprintf(env.Stderr, "gad: showing %d of %d lines; search for more of the text, or use --limit 0\n", *limit, found.Total) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return output(env, encodeIndented(found))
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
				if line, ok := around(l, want); ok {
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

// around is line, or the part of a long one around want (in lower case), if it's there.
func around(line string, want []rune) (string, bool) {
	const before, most = 60, 200
	r := []rune(strings.TrimSpace(line))
	low := []rune(strings.ToLower(string(r)))
	at := strings.Index(string(low), string(want))
	if at < 0 {
		return "", false
	}
	if len(r) <= most {
		return string(r), true
	}
	start := min(len([]rune(string(low)[:at])), len(r)) - before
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

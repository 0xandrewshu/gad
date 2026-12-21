package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/store"
)

// plans replace's work on the database.

// Replaced is what `plans replace` prints (schema/plan-replace.v1.json).
type Replaced struct {
	PlanID   string `json:"plan_id"`
	Slug     string `json:"slug"`
	Replaced int    `json:"replaced"` // how many times the text was there
	Created  int    `json:"created"`  // phases, tasks, notes, blockers, links and artifacts
	Updated  int    `json:"updated"`
	Deleted  int    `json:"deleted"`
	DryRun   bool   `json:"dry_run"`
}

// ReplaceInput is a plans replace: Old for New in the plan's markdown, once, or with All everywhere.
type ReplaceInput struct {
	PlanID   string
	Old, New string
	All      bool
	DryRun   bool
}

// ParseReplace reads {"old": …, "new": …}; name is how errors name the input. What's wrong with it is an ErrUsage.
func ParseReplace(data []byte, name string) (old, text string, err error) {
	if old, text, err = parseReplace(data, name); err != nil {
		return "", "", errorOf(ErrUsage, "%v", err)
	}
	return old, text, nil
}

func parseReplace(data []byte, name string) (old, text string, err error) {
	obj, err := DecodeObject(data)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	if err := obj.CheckKeys("old", "new"); err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	old, _, err = obj.Str("old")
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	text, given, err := obj.Str("new")
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", name, err)
	}
	switch {
	case strings.TrimSpace(old) == "" || !given:
		return "", "", fmt.Errorf(`%s: want {"old": <the text there is>, "new": <the text to put there, may be empty>}`, name)
	case old == text:
		return "", "", fmt.Errorf("%s: old and new are the same", name)
	case strings.Contains(old, "<!-- gad:") || strings.Contains(text, "<!-- gad:"):
		return "", "", fmt.Errorf("%s: an ID comment can't be replaced", name)
	}
	return old, text, nil
}

// ReplaceOut is what a replace prints, and the line for stderr.
type ReplaceOut struct {
	Replaced Replaced
	Summary  string
}

// ReplaceText changes a few words of a plan, wherever they are in its markdown, without sending the part they're in.
func ReplaceText(ctx context.Context, tx *store.Tx, d Deps, in ReplaceInput) (ReplaceOut, error) {
	before, err := LoadPlan(ctx, tx, in.PlanID)
	if err != nil {
		return ReplaceOut{}, err
	}
	src := mdplan.RenderOwn(before) // the workflow section is the same in every plan, and can't be changed
	edited, lines := mdplan.Replace(src, in.Old, in.New)
	switch {
	case len(lines) == 0:
		return ReplaceOut{}, fmt.Errorf("plan %s doesn't have the text %q", before.Plan.Slug, in.Old)
	case len(lines) > 1 && !in.All:
		return ReplaceOut{}, fmt.Errorf("plan %s has that text %d times: give more of the text around the one you mean, or --all to replace each:\n%s",
			before.Plan.Slug, len(lines), places(src, lines))
	}
	m, err := MergeSpliced(ctx, tx, d, edited, 1, before, before)
	if err != nil {
		return ReplaceOut{}, errors.New(strings.ReplaceAll(err.Error(), "<stdin>:", before.Plan.Slug+".md:"))
	}
	saved := m.Saved
	res := Replaced{PlanID: saved.Plan.ID, Slug: saved.Plan.Slug, Replaced: len(lines), DryRun: in.DryRun}
	res.Created, res.Updated, res.Deleted = CountChanges(&before, saved)
	return ReplaceOut{Replaced: res, Summary: fmt.Sprintf("%s: replaced %d; %s", saved.Plan.Slug, res.Replaced, ChangeSummary(before, saved))}, nil
}

// SeePlan is the hint after a saved plan whose output couldn't be written: render it, by its slug (or its ID), as an
// agent reads a plan.
func SeePlan(ref string) string { return "to see the result: gad plans render " + ref }

// SeePlanOf is SeePlan for a plan named by its slug, or by its ID when it has none or its slug starts with "{", which
// the command would read as JSON.
func SeePlanOf(slug, id string) string {
	if slug == "" || strings.HasPrefix(slug, "{") {
		return SeePlan(id)
	}
	return SeePlan(slug)
}

// places shows the first few of the given lines of src, each with the heading it's under.
func places(src []byte, at []int) string {
	lines := strings.Split(string(src), "\n")
	var out []string
	for i, n := range at {
		if i == 8 {
			out = append(out, fmt.Sprintf("  … and %d more", len(at)-i))
			break
		}
		under := ""
		for k := n - 1; k >= 0 && under == ""; k-- {
			if strings.HasPrefix(lines[k], "#") {
				under, _, _ = strings.Cut(strings.TrimLeft(lines[k], "# "), " <!-- gad:")
			}
		}
		line, _, _ := strings.Cut(lines[n-1], " <!-- gad:")
		if r := []rune(line); len(r) > 80 {
			line = string(r[:80]) + "…"
		}
		out = append(out, fmt.Sprintf("  %s: %s", under, line))
	}
	return strings.Join(out, "\n")
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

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

// runReplaceText changes a few words of a plan, wherever they are in its markdown, without sending the part that they're in.
func runReplaceText(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans replace")
	dbPath := dbFlag(env, fs)
	forceFlag(env, fs)
	dryRun := dryRunFlag(fs)
	all := fs.Bool("all", false, "replace it everywhere in the plan, also in the Work Log")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `plans replace: want <plan> '{"old": …, "new": …}', or the JSON on stdin`)
	}
	data, name, err := readInput(env, argAt(pos, 1))
	if err != nil {
		return fail(env, "%v", err)
	}
	obj, err := decodeObject(data)
	if err != nil {
		return fail(env, "%s: %v", name, err)
	}
	if err := obj.checkKeys("old", "new"); err != nil {
		return fail(env, "%s: %v", name, err)
	}
	old, _, err := obj.str("old")
	if err != nil {
		return fail(env, "%s: %v", name, err)
	}
	text, given, err := obj.str("new")
	if err != nil {
		return fail(env, "%s: %v", name, err)
	}
	switch {
	case strings.TrimSpace(old) == "" || !given:
		return fail(env, `%s: want {"old": <the text there is>, "new": <the text to put there, may be empty>}`, name)
	case old == text:
		return fail(env, "%s: old and new are the same", name)
	case strings.Contains(old+text, "<!-- gad:"):
		return fail(env, "%s: an ID comment can't be replaced", name)
	}
	st, code := openFor(env, *dbPath, "plan", pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	res := Replaced{DryRun: *dryRun}
	var before, saved plan.Document
	var out *bytes.Buffer
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		if before, err = txPlan(ctx, tx, pos[0]); err != nil {
			return err
		}
		src := mdplan.Render(before)
		edited, lines := mdplan.Replace(src, old, text)
		switch {
		case len(lines) == 0:
			return fmt.Errorf("plan %s doesn't have the text %q", before.Plan.Slug, old)
		case len(lines) > 1 && !*all:
			return fmt.Errorf("plan %s has that text %d times: give more of the text around the one you mean, or --all to replace each:\n%s",
				before.Plan.Slug, len(lines), places(src, lines))
		}
		m, err := mergeSpliced(ctx, tx, env, edited, 1, before, before)
		if err != nil {
			return errors.New(strings.ReplaceAll(err.Error(), "<stdin>:", before.Plan.Slug+".md:"))
		}
		saved = m.saved
		res.PlanID, res.Slug, res.Replaced = saved.Plan.ID, saved.Plan.Slug, len(lines)
		res.Created, res.Updated, res.Deleted = countChanges(&before, saved)
		out, err = encoded(encodeIndented(res))
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	fmt.Fprintf(env.Stderr, "%s: replaced %d; %s\n", saved.Plan.Slug, res.Replaced, changeSummary(before, saved)) //nolint:errcheck // stderr: nowhere left to report a failed write
	if code := writeSaved(env, out, !*dryRun, seePlan(saved)); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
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

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Telling an agent that its task was changed. With a session's write to a plan, gad says what other sessions changed in the tasks it has in progress
// there, since its write before that. So it hears of each change once, and nothing has to be saved for it.

// taskLabels names the columns of a task that such a notice is about, in the order it lists them.
var taskLabels = [][2]string{
	{"slug", "number"},
	{"title", "title"},
	{"status", "status"},
	{"priority", "priority"},
	{"comments", "brief comments"},
	{"design", "design"},
	{"relevant_files", "relevant files"},
	{"unknowns", "risks"},
	{"verification", "verification"},
}

// othersChanged returns the notices for a session's tasks in progress, by plan ID. It runs before the write,
// which may finish the task.
func (t *Tx) othersChanged(ctx context.Context, session string) (map[string][]string, error) {
	if session == "" || session == "human" {
		return nil, nil // not known, or a person, who may have several tasks in progress anywhere
	}
	tasks, err := t.q.ListInProgress(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(tasks, func(a, b db.ListInProgressRow) int { return plan.CompareSlugs(a.Slug, b.Slug) })
	out := map[string][]string{}
	last := map[string]string{} // the session's last change to each plan
	for _, tk := range tasks {
		since, ok := last[tk.PlanID]
		if !ok {
			if since, err = t.q.LastSessionChange(ctx, db.LastSessionChangeParams{Session: nullStr(&session), PlanID: tk.PlanID}); err != nil {
				return nil, err
			}
			last[tk.PlanID] = since
		}
		if since == "" {
			continue
		}
		versions, err := t.q.ListTaskVersions(ctx, db.ListTaskVersionsParams{PlanID: tk.PlanID, RowID: tk.ID})
		if err != nil {
			return nil, err
		}
		var seen, now map[string]any // the task at the session's last change, and as it is
		started, before := "", ""
		for _, v := range versions {
			now = nil
			if err := json.Unmarshal([]byte(v.Row), &now); err != nil {
				return nil, fmt.Errorf("change %s: %w", v.ChangeID, err)
			}
			status, _ := now["status"].(string)
			if status == string(plan.StatusInProgress) && before != status {
				started = v.Session
			}
			before = status
			if v.ChangeID <= since {
				seen = now
			}
		}
		if started != session || seen == nil {
			continue
		}
		var fields []string
		for _, f := range taskLabels {
			if seen[f[0]] != now[f[0]] {
				fields = append(fields, f[1])
			}
		}
		if len(fields) == 0 {
			continue
		}
		ref := tk.PlanSlug + ":" + tk.Slug
		out[tk.PlanID] = append(out[tk.PlanID], fmt.Sprintf(
			"%s, which you have in progress, was changed by someone else since your last change to this plan: %s. Read it again before you go on: gad tasks get %s",
			ref, strings.Join(fields, ", "), ref))
	}
	return out, nil
}

// tellOthersChanged warns with the notices of the plans that this transaction wrote to.
func (t *Tx) tellOthersChanged(ctx context.Context, notices map[string][]string) error {
	if len(notices) == 0 {
		return nil
	}
	staged, err := t.q.ListPending(ctx)
	if err != nil {
		return err
	}
	told := map[string]bool{}
	for _, p := range staged {
		if !told[p.PlanID] {
			told[p.PlanID] = true
			for _, n := range notices[p.PlanID] {
				t.warnf("%s", n)
			}
		}
	}
	return nil
}

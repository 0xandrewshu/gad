package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
)

// `gad tasks check`: whether a finished task's code reached main. It only reports: a task that's
// finished stays finished on every branch.

// checkedTask is what `tasks check` prints (schema/tasks-check.v1.json).
type checkedTask struct {
	Task     string         `json:"task"` // <plan>:<task>
	WorkedIn *plan.WorkedIn `json:"worked_in"`
	Reached  string         `json:"reached"`  // main, this_branch, other_branch or unknown
	Main     *string        `json:"main"`     // the ref of main looked at; null when the checkout has none
	Branches []string       `json:"branches"` // the branches that have the commit
	PR       *gitrepo.PR    `json:"pr"`       // the PR that merged it, when GitHub said so
	Looked   []string       `json:"looked_at"`
}

// runCheckTask says where a finished task's commit is, as the checkout gad runs in sees it.
func runCheckTask(env Env, args []string) int {
	fs := newFlagSet(env, "gad tasks check")
	dbPath := dbFlag(env, fs)
	noGitHub := fs.Bool("no-github", false, "ask only git, not GitHub")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "tasks check: want one <task>, such as 2026-12-01-demo:1.2")
	}
	if code := notQuestion(env, pos[0]); code != ExitOK {
		return code
	}
	st, err := openExisting(env, *dbPath)
	if errors.Is(err, errNoDB) {
		return fail(env, "task not found: %s (no database at %s)", pos[0], *dbPath)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out checkedTask
	err = st.View(ctx, func(tx *store.Tx) error {
		doc, i, err := txTask(ctx, tx, pos[0])
		if err != nil {
			return err
		}
		t := doc.Tasks[i]
		out.Task = doc.Plan.Slug + ":" + t.Slug
		if t.Status != plan.StatusCompleted {
			return fmt.Errorf("%s is %s, not completed: only a finished task's code can reach main", out.Task, t.Status)
		}
		stamps, err := tx.TaskStamps(ctx, doc.Plan.ID)
		out.WorkedIn = stamps[t.ID].WorkedIn
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	r := env.repoAt(".")
	if r.Worktree == "" {
		return fail(env, "tasks check: this isn't a git repo. Run it in a checkout of the task's repo")
	}
	var commit, branch, since string
	if w := out.WorkedIn; w != nil {
		since = w.At
		if w.Commit != nil {
			commit = *w.Commit
		}
		if w.Branch != nil {
			branch = *w.Branch
		}
	}
	var prs func(context.Context, string) ([]gitrepo.PR, error)
	if !*noGitHub {
		prs = env.MergedPRs
		if prs == nil {
			prs = func(ctx context.Context, branch string) ([]gitrepo.PR, error) {
				return ghMergedPRs(ctx, r.Worktree, branch)
			}
		}
	}
	reach := gitrepo.Reached(ctx, r.Worktree, commit, branch, since, prs)
	out.Reached, out.Branches, out.PR, out.Looked = reach.Where, reach.Branches, reach.PR, reach.Looked
	if out.Branches == nil {
		out.Branches = []string{}
	}
	if reach.Main != "" {
		out.Main = &reach.Main
	}
	return output(env, encodeIndented(out))
}

// ghMergedPRs lists a branch's merged PRs, with gh, in the repo of dir.
func ghMergedPRs(ctx context.Context, dir, branch string) ([]gitrepo.PR, error) {
	bin, err := exec.LookPath("gh")
	if err != nil {
		return nil, errors.New("gh, GitHub's CLI, isn't installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "pr", "list", "--head", branch, "--state", "merged", "--limit", "50", //nolint:gosec // gh, with gad's own arguments
		"--json", "number,url,mergedAt,headRefOid")
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if said := bytes.TrimSpace(stderr.Bytes()); len(said) > 0 {
			return nil, fmt.Errorf("gh: %s", said)
		}
		return nil, fmt.Errorf("gh: %w", err)
	}
	var list []struct {
		Number     int    `json:"number"`
		URL        string `json:"url"`
		MergedAt   string `json:"mergedAt"`
		HeadRefOid string `json:"headRefOid"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &list); err != nil {
		return nil, fmt.Errorf("gh: %w", err)
	}
	out := make([]gitrepo.PR, 0, len(list))
	for _, p := range list {
		out = append(out, gitrepo.PR{Number: p.Number, URL: p.URL, MergedAt: p.MergedAt, Head: p.HeadRefOid})
	}
	return out, nil
}

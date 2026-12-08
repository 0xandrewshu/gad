package cli

import (
	"context"
	"flag"

	"gad/internal/ops"

	"gad/internal/gitrepo"
	"gad/internal/store"
)

// One database can hold every repo's plans. gad records
// the repo a plan was first stored from, and a command that covers every plan covers the repo it's run
// in, unless --all-repos. Outside a repo it covers them all, and so it does for a plan with no repo
// recorded.

// repoAt is the git repo dir is in; the zero Repo when it isn't in one.
func (env Env) repoAt(dir string) gitrepo.Repo {
	if env.Repo == nil {
		return gitrepo.Repo{}
	}
	return env.Repo(dir)
}

// setOrigin records that the plan was first stored from dir, unless it's already known.
func setOrigin(ctx context.Context, tx *store.Tx, env Env, planID, dir string) error {
	r := env.repoAt(dir)
	if r.Name == "" {
		return nil
	}
	return tx.SetPlanOrigin(ctx, planID, r.Name, r.Branch, tildeHome(r.Worktree, env.Getenv("HOME")))
}

// origin is where a plan created in dir is from, for ops.CreateNewPlan; none outside a repo.
func (env Env) origin(dir string) ops.Origin {
	r := env.repoAt(dir)
	if r.Name == "" {
		return ops.Origin{}
	}
	return ops.Origin{Repo: r.Name, Branch: r.Branch, Directory: tildeHome(r.Worktree, env.Getenv("HOME"))}
}

// allReposFlag registers --all-repos, for a command that can cover every plan.
func allReposFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("all-repos", false, "cover every repo's plans, not only those of the repo you're in")
}

// repoNames is what the repo gad is run in may be called, for store.InRepo: none with --all-repos or
// outside a repo. Plans stored before the repo had a remote are under its folder's name.
func (env Env) repoNames(all bool) []string {
	if all {
		return nil
	}
	r := env.repoAt(".")
	if r.Name == "" {
		return nil
	}
	return []string{r.Name, r.Folder}
}

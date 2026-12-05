package gitrepo

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// reachRepo is a scratch repo with a main branch, and no origin: main is "main".
type reachRepo struct {
	t   *testing.T
	dir string
}

func newReachRepo(t *testing.T) reachRepo {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	base := t.TempDir()
	conf := filepath.Join(base, "gitconfig")
	if err := os.WriteFile(conf, []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	r := reachRepo{t, filepath.Join(base, "repo")}
	r.git("init", "-q", r.dir)
	r.commit("readme.md", "Hello.\n")
	return r
}

func (r reachRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", filepath.Dir(r.dir)}, args...)...) //nolint:gosec // test
	if args[0] != "init" {
		cmd = exec.Command("git", append([]string{"-C", r.dir}, args...)...) //nolint:gosec // test
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// commit writes a file and commits it, and returns the commit.
func (r reachRepo) commit(name, text string) string {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", name)
	r.git("commit", "-qm", "change "+name)
	return Commit(r.dir, "HEAD")
}

// squash merges a branch into main as one commit, as GitHub's squash merge does, and checks out main.
func (r reachRepo) squash(branch string) {
	r.git("checkout", "-q", "main")
	r.git("merge", "-q", "--squash", branch)
	r.git("commit", "-qm", "squash "+branch)
}

func (r reachRepo) reached(commit, branch string, prs func(context.Context, string) ([]PR, error)) Reach {
	r.t.Helper()
	return Reached(context.Background(), r.dir, commit, branch, "2026-12-04T10:00:00Z", prs)
}

func TestReachedSquashed(t *testing.T) {
	r := newReachRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	task := r.commit("a.go", "package a\n")
	r.commit("b.go", "package b\n") // the branch went on after the task
	r.squash("feat")
	r.commit("c.go", "package c\n") // and so did main
	if got := r.reached(task, "feat", nil); got.Where != OnMain || got.Main != "main" {
		t.Errorf("squashed: %+v", got)
	}
	// Then the branch is deleted.
	r.git("branch", "-q", "-D", "feat")
	if got := r.reached(task, "feat", nil); got.Where != OnMain {
		t.Errorf("squashed, then the branch deleted: %+v", got)
	}
}

func TestReachedOpen(t *testing.T) {
	r := newReachRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	task := r.commit("a.go", "package a\n")
	if got := r.reached(task, "feat", nil); got.Where != OnThisBranch || !slices.Equal(got.Branches, []string{"feat"}) {
		t.Errorf("on this branch: %+v", got)
	}
	r.git("checkout", "-q", "main")
	if got := r.reached(task, "feat", nil); got.Where != OnOtherBranch || !slices.Equal(got.Branches, []string{"feat"}) {
		t.Errorf("on another branch: %+v", got)
	}
	// Deleted without a merge: no branch has it.
	r.git("branch", "-q", "-D", "feat")
	if got := r.reached(task, "feat", nil); got.Where != Unknown {
		t.Errorf("deleted: %+v", got)
	}
	// A merge commit, or a fast-forward, puts the commit itself on main.
	r.git("merge", "-q", "--ff-only", task)
	if got := r.reached(task, "feat", nil); got.Where != OnMain {
		t.Errorf("fast-forwarded: %+v", got)
	}
}

func TestReachedStacked(t *testing.T) {
	r := newReachRepo(t)
	r.git("checkout", "-q", "-b", "feat-a")
	a := r.commit("a.go", "package a\n")
	r.git("checkout", "-q", "-b", "feat-b")
	b := r.commit("b.go", "package b\n")
	r.squash("feat-a")
	if got := r.reached(a, "feat-a", nil); got.Where != OnMain {
		t.Errorf("the lower branch: %+v", got)
	}
	if got := r.reached(b, "feat-b", nil); got.Where != OnOtherBranch || !slices.Equal(got.Branches, []string{"feat-b"}) {
		t.Errorf("the branch on top: %+v", got)
	}
}

func TestReachedRebased(t *testing.T) {
	r := newReachRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	task := r.commit("a.go", "package a\n")
	r.git("checkout", "-q", "main")
	r.commit("c.go", "package c\n")
	r.git("checkout", "-q", "feat")
	r.git("rebase", "-q", "main")
	r.squash("feat")
	if got := r.reached(task, "feat", nil); got.Where != OnMain {
		t.Errorf("rebased, then squashed: %+v", got)
	}
}

// TestReachedByPR: what git can't tell, a merged PR can, but only one that merged after the task was finished, of the
// branch that has its commit. A branch name that was used before has older PRs.
func TestReachedByPR(t *testing.T) {
	r := newReachRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	task := r.commit("a.go", "package a\n")
	later := r.commit("b.go", "package b\n")
	r.git("checkout", "-q", "main")
	other := r.commit("z.go", "package z\n") // has nothing of the branch
	r.git("checkout", "-q", "feat")
	r.git("reset", "-q", "--hard", task)
	prs := func(list ...PR) func(context.Context, string) ([]PR, error) {
		return func(_ context.Context, branch string) ([]PR, error) {
			if branch != "feat" {
				return nil, nil
			}
			return list, nil
		}
	}
	older := PR{Number: 3, MergedAt: "2026-12-01T10:00:00Z"}
	if got := r.reached(task, "feat", prs(older)); got.Where != OnThisBranch || got.PR != nil {
		t.Errorf("only an older PR: %+v", got)
	}
	if got := r.reached(task, "feat", prs(older, PR{Number: 8, MergedAt: "2026-12-05T10:00:00Z", Head: other})); got.Where != OnThisBranch {
		t.Errorf("a PR whose last commit doesn't have the task's: %+v", got)
	}
	r.git("reset", "-q", "--hard", later)
	got := r.reached(task, "feat", prs(older, PR{Number: 9, MergedAt: "2026-12-05T10:00:00Z", Head: later}))
	if got.Where != OnMain || got.PR == nil || got.PR.Number != 9 {
		t.Errorf("a later PR: %+v", got)
	}
	// A commit that isn't in this repo: only GitHub can tell.
	if got := r.reached("0123456789abcdef0123456789abcdef01234567", "feat", prs(PR{Number: 10, MergedAt: "2026-12-05T10:00:00Z", Head: "fedcba"})); got.Where != OnMain {
		t.Errorf("not here, merged: %+v", got)
	}
	failing := func(context.Context, string) ([]PR, error) { return nil, errors.New("gh isn't installed") }
	if got := r.reached("0123456789abcdef0123456789abcdef01234567", "feat", failing); got.Where != Unknown || len(got.Looked) != 2 {
		t.Errorf("not here, and no GitHub: %+v", got)
	}
	if got := r.reached("", "", nil); got.Where != Unknown || got.Looked[0] != "the task has no commit" {
		t.Errorf("no commit: %+v", got)
	}
}

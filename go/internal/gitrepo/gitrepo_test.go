package gitrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRemoteName(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:acme/shop.git":                  "github.com/acme/shop",
		"https://github.com/acme/shop":                  "github.com/acme/shop",
		"https://github.com/acme/shop.git/":             "github.com/acme/shop",
		"https://user:secret@GitHub.com/acme/shop.git":  "github.com/acme/shop",
		"https://token@github.com/acme/shop.git":        "github.com/acme/shop",
		"ssh://git@git.acme.dev:2222/team/sub/shop.git": "git.acme.dev/team/sub/shop",
		"github.com:acme/shop":                          "github.com/acme/shop",
		"/srv/git/shop.git":                             "",
		"../shop":                                       "",
		"file:///srv/git/shop.git":                      "",
		"C:/git/shop":                                   "",
		"":                                              "",
	} {
		if got := remoteName(remote); got != want {
			t.Errorf("remoteName(%q) = %q, want %q", remote, got, want)
		}
	}
}

func TestFind(t *testing.T) {
	// In a git hook these point at the hook's repo, and the commands below would change that one.
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		t.Setenv(k, "") // puts the old value back after the test
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	main, wt := filepath.Join(base, "shop"), filepath.Join(base, "shop-search")
	if err := os.MkdirAll(filepath.Join(main, "plans"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Find(base); got != (Repo{}) {
		t.Errorf("outside a repo: %+v", got)
	}
	run(main, "init", "-q", "-b", "main")
	if got, want := Find(main), (Repo{Name: "shop", Folder: "shop", Branch: "main", Worktree: main}); got != want {
		t.Errorf("before the first commit: %+v, want %+v", got, want)
	}
	run(main, "commit", "-q", "--allow-empty", "-m", "one")
	one := git(main, "rev-parse", "HEAD")
	if len(one) != 40 {
		t.Fatalf("commit %q", one)
	}
	run(main, "worktree", "add", "-q", wt, "-b", "search")

	// No remote: both checkouts are named after the main one's folder.
	if got, want := Find(filepath.Join(main, "plans")), (Repo{Name: "shop", Folder: "shop", Branch: "main", Worktree: main, Commit: one}); got != want {
		t.Errorf("main checkout: %+v, want %+v", got, want)
	}
	if got, want := Find(wt), (Repo{Name: "shop", Folder: "shop", Branch: "search", Worktree: wt, Commit: one}); got != want {
		t.Errorf("worktree: %+v, want %+v", got, want)
	}

	run(main, "remote", "add", "origin", "git@github.com:acme/shop.git")
	run(wt, "checkout", "-q", "--detach")
	t.Setenv("GIT_DIR", filepath.Join(main, ".git")) // as in a hook of the other checkout
	if got, want := Find(wt), (Repo{Name: "github.com/acme/shop", Folder: "shop", Worktree: wt, Commit: one}); got != want {
		t.Errorf("with a remote, on a detached HEAD: %+v, want %+v", got, want)
	}
	if !HasBranch(wt, "search") || HasBranch(wt, "gone") || HasBranch(base, "search") {
		t.Error("HasBranch: want search in the repo, and no others")
	}

	if err := os.Unsetenv("GIT_DIR"); err != nil {
		t.Fatal(err)
	}
	// A rebase that stops at a conflict detaches HEAD: the branch is still the one being rebased, in a worktree
	// and in the main checkout, and with either way that git rebases.
	commit := func(dir, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		run(dir, "add", "f")
		run(dir, "commit", "-q", "-m", text)
	}
	run(wt, "checkout", "-q", "search")
	commit(wt, "search")
	commit(main, "main")
	run(main, "checkout", "-q", "-b", "other", "HEAD~1")
	commit(main, "other")
	for dir, branch := range map[string]string{wt: "search", main: "other"} {
		for _, how := range []string{"--merge", "--apply"} {
			cmd := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "core.hooksPath=/dev/null", "rebase", how, "main")
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + base}
			if out, err := cmd.CombinedOutput(); err == nil {
				t.Fatalf("rebase %s: want a conflict\n%s", how, out)
			}
			if git(dir, "symbolic-ref", "-q", "HEAD") != "" {
				t.Fatalf("rebase %s: HEAD isn't detached", how)
			}
			if got := Find(dir); got.Branch != branch || got.Commit != git(dir, "rev-parse", "main") {
				t.Errorf("during rebase %s: %+v, want branch %s at main's commit", how, got, branch)
			}
			run(dir, "rebase", "--abort")
		}
	}
}

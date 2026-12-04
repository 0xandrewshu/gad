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
	run(main, "commit", "-q", "--allow-empty", "-m", "one")
	run(main, "worktree", "add", "-q", wt, "-b", "search")

	// No remote: both checkouts are named after the main one's folder.
	if got, want := Find(filepath.Join(main, "plans")), (Repo{Name: "shop", Folder: "shop", Branch: "main", Worktree: main}); got != want {
		t.Errorf("main checkout: %+v, want %+v", got, want)
	}
	if got, want := Find(wt), (Repo{Name: "shop", Folder: "shop", Branch: "search", Worktree: wt}); got != want {
		t.Errorf("worktree: %+v, want %+v", got, want)
	}

	run(main, "remote", "add", "origin", "git@github.com:acme/shop.git")
	run(wt, "checkout", "-q", "--detach")
	t.Setenv("GIT_DIR", filepath.Join(main, ".git")) // as in a hook of the other checkout
	if got, want := Find(wt), (Repo{Name: "github.com/acme/shop", Folder: "shop", Worktree: wt}); got != want {
		t.Errorf("with a remote, on a detached HEAD: %+v, want %+v", got, want)
	}
}

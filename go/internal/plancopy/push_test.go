package plancopy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// pushTest is a plans repo whose origin is a bare repo on this disk, which the test takes for github.com/acme/plans.
type pushTest struct {
	t                *testing.T
	dir, bare        string
	p                *Pusher
	visibility       string
	visibilityFailed error
}

func newPushTest(t *testing.T) *pushTest {
	t.Helper()
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(base, "gitconfig")
	if err := os.WriteFile(conf, []byte("[user]\n\tname = T\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", conf)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	x := &pushTest{t: t, dir: filepath.Join(base, "plans"), bare: filepath.Join(base, "plans.git"), visibility: "PRIVATE"}
	x.git(base, "init", "-q", "--bare", x.bare)
	x.git(base, "init", "-q", x.dir)
	x.git(x.dir, "remote", "add", "origin", x.bare)
	x.commit("demo.md", "# Demo\n")
	x.git(x.dir, "push", "-q", "origin", "main")
	x.p = &Pusher{
		Dir: x.dir,
		Visibility: func(_ context.Context, repo string) (string, error) {
			if repo != "github.com/acme/plans" {
				t.Errorf("asked about %s", repo)
			}
			return x.visibility, x.visibilityFailed
		},
		nameOf: func(url string) string {
			if url == x.bare {
				return "github.com/acme/plans"
			}
			return ""
		},
	}
	return x
}

func (x *pushTest) git(dir string, args ...string) string {
	x.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput() //nolint:gosec // test
	if err != nil {
		x.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (x *pushTest) commit(name, text string) {
	x.t.Helper()
	if err := os.WriteFile(filepath.Join(x.dir, name), []byte(text), 0o600); err != nil {
		x.t.Fatal(err)
	}
	x.git(x.dir, "add", name)
	x.git(x.dir, "commit", "-qm", "update "+name)
}

func (x *pushTest) remoteHas() string { return x.git(x.bare, "rev-parse", "main") }
func (x *pushTest) head() string      { return x.git(x.dir, "rev-parse", "HEAD") }

// push pushes, and checks the problem it gives.
func (x *pushTest) push(want string) Pushed {
	x.t.Helper()
	p, err := x.p.Push(context.Background())
	if err != nil {
		x.t.Fatal(err)
	}
	if want == "" && p.Problem != "" || !strings.Contains(p.Problem, want) {
		x.t.Errorf("problem %q, want %q", p.Problem, want)
	}
	if got := x.p.PushProblem(context.Background()); got != p.Problem {
		x.t.Errorf("PushProblem %q, want %q", got, p.Problem)
	}
	return p
}

func TestPush(t *testing.T) {
	needGitleaks(t)
	x := newPushTest(t)
	if p := x.push(""); p.Commit != "" {
		t.Errorf("nothing to push: %+v", p)
	}
	x.commit("demo.md", "# Demo\n\nMore.\n")
	if p := x.push(""); p.Commit != x.head() || x.remoteHas() != x.head() {
		t.Errorf("pushed %+v; the remote has %s, HEAD is %s", p, x.remoteHas(), x.head())
	}
}

func TestPushRefused(t *testing.T) {
	needGitleaks(t)
	x := newPushTest(t)
	was := x.remoteHas()
	x.commit("demo.md", "# Demo\n\nMore.\n")
	x.visibility = "PUBLIC"
	x.push("github.com/acme/plans is public on GitHub")
	x.visibility, x.visibilityFailed = "", errors.New("no network")
	x.push("can't check that github.com/acme/plans is private: no network")
	x.visibility, x.visibilityFailed = "", nil
	x.push("can't check that github.com/acme/plans is private: GitHub didn't say")
	x.visibility = "PRIVATE"
	x.git(x.dir, "remote", "set-url", "origin", "git@gitlab.com:acme/plans.git")
	x.push("isn't a repo on github.com")
	x.git(x.dir, "remote", "set-url", "origin", x.bare)
	x.git(x.dir, "remote", "set-url", "--add", "--push", "origin", x.bare)
	x.git(x.dir, "remote", "set-url", "--add", "--push", "origin", x.bare+"-2")
	x.push("several push URLs")
	x.git(x.dir, "config", "--unset-all", "remote.origin.pushurl")
	x.git(x.dir, "remote", "set-url", "--push", "origin", x.bare+"-2")
	x.push("fetches from")
	x.git(x.dir, "config", "--unset-all", "remote.origin.pushurl")
	x.git(x.dir, "remote", "set-url", "origin", "http://github.com/acme/plans.git")
	x.push("isn't encrypted")
	x.git(x.dir, "remote", "set-url", "origin", x.bare)
	x.git(x.dir, "checkout", "-q", "--detach")
	x.push("isn't on a branch")
	x.git(x.dir, "checkout", "-q", "main")
	if x.remoteHas() != was {
		t.Errorf("pushed")
	}
	// The remote is gone, as with no network: the commits wait, and the next save tries again.
	if err := os.Rename(x.bare, x.bare+"-away"); err != nil {
		t.Fatal(err)
	}
	x.p.nameOf = func(string) string { return "github.com/acme/plans" }
	x.push("git push")
	if err := os.Rename(x.bare+"-away", x.bare); err != nil {
		t.Fatal(err)
	}
	x.push("")
	if x.remoteHas() != x.head() {
		t.Errorf("not pushed after all")
	}
	// No remote: a plans repo of this machine alone, and nothing is wrong.
	x.git(x.dir, "remote", "remove", "origin")
	x.commit("demo.md", "# Demo\n\nAlone.\n")
	x.push("")
}

func TestPushSecret(t *testing.T) {
	needGitleaks(t)
	x := newPushTest(t)
	was := x.remoteHas()
	// Made here, so that no file has it.
	token := "ghp_" + "0123456789" + "0123456789" + "0123456789" + "123456"
	x.commit("notes.md", "Notes\n\ntoken: "+token+"\n")
	x.commit("demo.md", "# Demo\n\nLater.\n")
	x.push("gitleaks found what looks like a secret (github-pat) in notes.md, line 3")
	if x.remoteHas() != was {
		t.Errorf("pushed a secret")
	}
	// Taken out of the commits, as the problem says.
	x.git(x.dir, "reset", "-q", "--hard", was)
	x.commit("notes.md", "Notes\n")
	x.push("")
	if x.remoteHas() != x.head() {
		t.Errorf("not pushed after all")
	}
}

// TestPushLater: the saves made while one gad waits are pushed by it, in one push.
func TestPushLater(t *testing.T) {
	needGitleaks(t)
	x := newPushTest(t)
	x.git(x.bare, "config", "receive.denyNonFastForwards", "true")
	hook := filepath.Join(x.bare, "hooks", "post-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho x >> \"$GIT_DIR/pushes\"\n"), 0o700); err != nil { //nolint:gosec // a git hook is run
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 3 {
		x.commit("demo.md", strings.Repeat("more\n", i+1))
		wg.Go(func() {
			if _, err := x.p.Later(context.Background(), 300*time.Millisecond); err != nil {
				t.Error(err)
			}
		})
		time.Sleep(50 * time.Millisecond)
	}
	wg.Wait()
	if x.remoteHas() != x.head() {
		t.Errorf("the remote has %s, HEAD is %s", x.remoteHas(), x.head())
	}
	if b, err := os.ReadFile(filepath.Join(x.bare, "pushes")); err != nil || string(b) != "x\n" { //nolint:gosec // test
		t.Errorf("pushes: %q, %v", b, err)
	}
}

// needGitleaks skips a test that pushes, when gitleaks isn't installed (make tools): gad pushes nothing it hasn't
// scanned, so without it every push is refused.
func needGitleaks(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("gitleaks isn't installed: make tools")
	}
}

package release_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestChangedMigrations: changed-migrations.sh names the migrations a build edited or deleted (a rename is both) since
// each earlier prerelease, and not the ones it added.
func TestChangedMigrations(t *testing.T) {
	script, err := filepath.Abs("../../../utils/release/internal/changed-migrations.sh")
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	run := func(name string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Dir = repo
		cmd.Env = append(gitEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Pat", "GIT_AUTHOR_EMAIL=pat@acme.example", "GIT_COMMITTER_NAME=Pat", "GIT_COMMITTER_EMAIL=pat@acme.example")
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := run("git", args...)
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return out
	}
	dir := filepath.Join(repo, "go", "internal", "store", "migrations")
	write := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(msg string) string {
		t.Helper()
		git("add", "-A")
		git("commit", "-q", "-m", msg)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q")
	write("00001_init.sql", "create table a (x);\n")
	write("00002_more.sql", "create table b (x);\n")
	write("00003_old_name.sql", "create table c (x);\n")
	rc1 := commit("rc.1")
	write("00004_new.sql", "create table d (x);\n") // added: fine
	dev1 := commit("dev.1")
	write("00002_more.sql", "create table b (x, y);\n")
	if err := os.Rename(filepath.Join(dir, "00003_old_name.sql"), filepath.Join(dir, "00003_new_name.sql")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README"), []byte("not a migration\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	head := commit("reworked")

	out, err := run(script, head, "v1.0.0-rc.1="+rc1, "v1.0.0-dev.1="+dev1)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := strings.Join([]string{
		"v1.0.0-rc.1 M go/internal/store/migrations/00002_more.sql",
		"v1.0.0-rc.1 D go/internal/store/migrations/00003_old_name.sql",
		"v1.0.0-dev.1 M go/internal/store/migrations/00002_more.sql",
		"v1.0.0-dev.1 D go/internal/store/migrations/00003_old_name.sql",
	}, "\n")
	if out != want {
		t.Errorf("got:\n%s\nwant:\n%s", out, want)
	}
	if out, err := run(script, dev1, "v1.0.0-rc.1="+rc1); err != nil || out != "" {
		t.Errorf("only added since: %q, %v", out, err)
	}
	if out, err := run(script, head); err != nil || out != "" {
		t.Errorf("no earlier prerelease: %q, %v", out, err)
	}
	if out, err := run(script, head, "v1.0.0-rc.1"); err == nil || !strings.Contains(out, "want <tag>=<commit>") {
		t.Errorf("a bad pair: %q, %v", out, err)
	}
	// A comparison that can't be made fails, and doesn't pass for one that found nothing.
	tree := git("rev-parse", rc1+":go/internal/store/migrations")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", tree[:2], tree[2:])); err != nil {
		t.Fatal(err)
	}
	if out, err := run(script, head, "v1.0.0-rc.1="+rc1); err == nil || !strings.Contains(out, "can't compare the migrations of v1.0.0-rc.1") {
		t.Errorf("a missing tree: %q, %v", out, err)
	}
}

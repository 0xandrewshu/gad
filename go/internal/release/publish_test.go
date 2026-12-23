package release_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// publish_release.sh copies a release from a private repo to a public one. These tests run it against bare repos
// on disk, with a fake gh, and `true`-like checks in place of make check.

const noreply = "123+pat@users.noreply.github.com"

// The private markers, split so that this file has none: the copy would refuse it.
const (
	openMarker  = "<!-- " + "private -->\n"
	closeMarker = "<!-- " + "/private -->\n"
)

type publishWorld struct {
	t             *testing.T
	root, work    string // work is the private checkout the script runs in
	priv, pub     string // the bare repos
	names, ghArgs string
	sub           string // a folder of work to run the script in, "" for its top
}

// git runs git in dir, with no user or system config, and returns its trimmed output.
func (w *publishWorld) git(dir string, args ...string) string {
	w.t.Helper()
	out, err := w.gitErr(dir, args...)
	if err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

func (w *publishWorld) gitErr(dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(w.t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(gitEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Pat Private", "GIT_AUTHOR_EMAIL=pat@acme.example",
		"GIT_COMMITTER_NAME=Pat Private", "GIT_COMMITTER_EMAIL=pat@acme.example")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// gitEnv is this process's environment without the variables that point git at a repo. In a git hook they name the
// hook's repo, and the commands here would change that one.
func gitEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		switch k, _, _ := strings.Cut(kv, "="); k {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY":
		default:
			env = append(env, kv)
		}
	}
	return env
}

func (w *publishWorld) write(dir, name, text string) {
	w.t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// commit commits every change in the private checkout, pushes main, and tags it with tag if one is given.
func (w *publishWorld) commit(msg, tag string) string {
	w.t.Helper()
	w.git(w.work, "add", "-A")
	w.git(w.work, "commit", "-q", "-m", msg)
	w.git(w.work, "push", "-q", "origin", "main")
	if tag != "" {
		w.git(w.work, "push", "-q", "origin", "HEAD:refs/tags/"+tag)
	}
	return w.git(w.work, "rev-parse", "HEAD")
}

func newPublishWorld(t *testing.T) *publishWorld {
	t.Helper()
	if _, err := exec.LookPath("gitleaks"); err != nil {
		t.Skip("needs gitleaks")
	}
	root := t.TempDir()
	w := &publishWorld{
		t: t, root: root, work: filepath.Join(root, "work"), priv: filepath.Join(root, "priv.git"),
		pub: filepath.Join(root, "pub.git"), names: filepath.Join(root, "names.txt"), ghArgs: filepath.Join(root, "gh.args"),
	}
	w.git(root, "init", "-q", "--bare", "-b", "main", w.priv)
	w.git(root, "init", "-q", "--bare", "-b", "main", w.pub)
	w.write(root, "names.txt", "# private names\nAcme Secret\n")
	w.write(root, "gh", "#!/bin/sh\nprintf '%s\\n' \"$@\" > "+w.ghArgs+"\n")
	if err := os.Chmod(filepath.Join(root, "gh"), 0o700); err != nil {
		t.Fatal(err)
	}

	// The public repo: one history commit by a noreply address.
	pubWork := filepath.Join(root, "pubwork")
	w.git(root, "init", "-q", "-b", "main", pubWork)
	w.write(pubWork, "README.md", "# Gad\n")
	w.write(pubWork, ".github/dependabot.yml", "version: 2\n") // as the history commits have it
	w.git(pubWork, "add", "-A")
	w.git(pubWork, "-c", "user.name=Pat", "-c", "user.email="+noreply, "commit", "-q", "-m", "gad v0.1.0: first")
	cmd := exec.CommandContext(t.Context(), "git", "-C", pubWork, "commit", "-q", "--amend", "--no-edit", "--reset-author")
	cmd.Env = append(gitEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Pat", "GIT_AUTHOR_EMAIL="+noreply,
		"GIT_COMMITTER_NAME=Pat", "GIT_COMMITTER_EMAIL="+noreply)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	w.git(pubWork, "push", "-q", w.pub, "main")

	// The private repo: its own files, a private one, and AGENTS.md with a private block.
	w.git(root, "clone", "-q", w.priv, w.work)
	strip, err := os.ReadFile("../../../utils/release/internal/strip-private.sh")
	if err != nil {
		t.Fatal(err)
	}
	w.write(w.work, "utils/release/internal/strip-private.sh", string(strip))
	w.write(w.work, "utils/release/internal/public-paths.txt",
		"# public\n.github/\n!.github/dependabot.yml\nAGENTS.md\nREADME.md\ngo/\nutils/\n!"+messagesFile+"\n")
	w.write(w.work, messagesFile, testMessages)
	w.write(w.work, "AGENTS.md", "# Agents\n- public\n"+openMarker+"- release by hand\n"+closeMarker)
	w.write(w.work, "README.md", "# Gad\n")
	w.write(w.work, ".github/dependabot.yml", "version: 2\n")
	w.write(w.work, ".github/workflows/check.yml", "name: Check\n")
	w.write(w.work, "go/x.go", "package x\n")
	w.write(w.work, "notes/plan.md", "a private plan\n")
	w.commit("feat: start (#1)", "v0.2.0-rc.1")
	return w
}

// run runs publish_release.sh in the private checkout. check is run in place of make check.
func (w *publishWorld) run(check string, args ...string) (string, bool) {
	w.t.Helper()
	script, err := filepath.Abs("../../../bin/publish_release.sh")
	if err != nil {
		w.t.Fatal(err)
	}
	cmd := exec.CommandContext(w.t.Context(), "bash", append([]string{script}, args...)...)
	cmd.Dir = filepath.Join(w.work, w.sub)
	cmd.Env = append(gitEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GAD_PUBLISH_CHECK="+check, "GAD_PUBLISH_GH="+filepath.Join(w.root, "gh"))
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

const messagesFile = "utils/release/internal/release_messages.txt"

// The release notes of the private repo, as utils/release/internal/release_messages.txt holds them.
const testMessages = "# release notes\n=== v0.2.0\nv0.2.0: a release\n\nNew:\n- something new\n\n" +
	"=== v0.3.0\nv0.3.0: another\n\nFixed:\n- a bug\n"

func (w *publishWorld) prepare(version, check string, yes bool, extra ...string) (string, bool) {
	args := append([]string{
		"prepare", "--version", version, "--private", "origin", "--public", w.pub,
		"--names", w.names,
	}, extra...)
	if yes {
		args = append(args, "--yes")
	}
	return w.run(check, args...)
}

func (w *publishWorld) publish(version, commit string, yes bool, extra ...string) (string, bool) {
	args := append([]string{"publish", "--version", version, "--private", "origin", "--public", w.pub, "--names", w.names, "--commit", commit}, extra...)
	if yes {
		args = append(args, "--yes")
	}
	return w.run("true", args...)
}

// ref is a branch's commit in a bare repo, or "" if it has none.
func (w *publishWorld) ref(repo, branch string) string {
	out, err := w.gitErr(repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	if err != nil {
		return ""
	}
	return out
}

var asLine = regexp.MustCompile(`(?m)^  as:    ([0-9a-f]{40}),`)

// release prepares and publishes version, and returns its commit.
func (w *publishWorld) release(version string) string {
	w.t.Helper()
	// The check sees the copy: the private block, the unlisted file and the excluded one are gone.
	const check = `! grep -q 'release by hand' AGENTS.md && test -f go/x.go && ! test -e notes &&
		test -f .github/workflows/check.yml && ! test -e .github/dependabot.yml`
	preview, ok := w.prepare(version, check, false)
	if !ok || !strings.Contains(preview, "Preview only") || !strings.Contains(preview, "left out: .github/ (1) notes/ (") {
		w.t.Fatalf("preview: ok %v\n%s", ok, preview)
	}
	if w.ref(w.priv, "release/"+version) != "" {
		w.t.Fatal("a preview pushed")
	}
	out, ok := w.prepare(version, check, true)
	if !ok {
		w.t.Fatalf("prepare: %s", out)
	}
	rel := w.ref(w.priv, "release/"+version)
	if m := asLine.FindStringSubmatch(preview); m == nil || m[1] != rel {
		w.t.Fatalf("the preview's commit %v isn't the one pushed, %s", m, rel)
	}
	pubtip := w.ref(w.pub, "main")
	if got := w.ref(w.priv, "public-main"); got != pubtip {
		w.t.Fatalf("public-main is %s, want the public main %s", got, pubtip)
	}
	if args, err := os.ReadFile(w.ghArgs); err != nil || !strings.Contains(string(args), "pr\ncreate\n") ||
		!strings.Contains(string(args), "--base\npublic-main\n--head\nrelease/"+version+"\n") {
		w.t.Fatalf("gh was run with %q, %v", args, err)
	}

	if out, ok := w.publish(version, pubtip, true); ok || !strings.Contains(out, "not the "+pubtip+" you approved") {
		w.t.Fatalf("publish of another commit: ok %v\n%s", ok, out)
	}
	if out, ok := w.publish(version, rel, false); !ok || w.ref(w.pub, "main") != pubtip {
		w.t.Fatalf("publish preview: ok %v\n%s", ok, out)
	}
	if out, ok := w.publish(version, rel, true); !ok {
		w.t.Fatalf("publish: %s", out)
	}
	if w.ref(w.pub, "main") != rel || w.ref(w.priv, "public-main") != rel || w.ref(w.priv, "release/"+version) != "" {
		w.t.Fatal("after publish, the public main and public-main aren't the release, or its branch is left")
	}
	// The commit's message is the version's block of the notes file, which the preview showed.
	_, block, _ := strings.Cut(testMessages, "=== "+version+"\n")
	block, _, _ = strings.Cut(block, "\n=== ")
	block = strings.TrimSpace(block)
	if got := w.git(w.pub, "log", "-1", "--format=%B", rel); got != block || !strings.Contains(preview, "    "+strings.SplitN(block, "\n", 2)[0]) {
		w.t.Fatalf("the release's message:\n%s\nwant:\n%s", got, block)
	}
	return rel
}

func TestPublishRelease(t *testing.T) {
	w := newPublishWorld(t)
	first := w.release("v0.2.0")
	w.write(w.work, "go/y.go", "package x\n")
	w.commit("feat: more (#2)", "v0.3.0-rc.1")
	w.sub = "go" // from a subfolder, both steps still copy and check the whole tree
	second := w.release("v0.3.0")
	w.sub = ""

	// Two commits on top of the history, each with one parent, by the noreply address.
	if got := w.git(w.pub, "rev-list", "--count", "main"); got != "3" {
		t.Fatalf("the public main has %s commits, want 3", got)
	}
	if got := w.git(w.pub, "rev-list", "--parents", "-n", "1", second); got != second+" "+first {
		t.Fatalf("%s's parents: %s", second, got)
	}
	if got := w.git(w.pub, "log", "--format=%ae %ce", "main"); strings.Count(got, noreply) != 6 {
		t.Fatalf("authors and committers:\n%s", got)
	}
	// What the public repo has: the listed files but the excluded one, which the first release deletes from the
	// history's tree, and AGENTS.md without its private block.
	if got := w.git(w.pub, "ls-tree", "-r", "--name-only", "main"); got !=
		".github/workflows/check.yml\nAGENTS.md\nREADME.md\ngo/x.go\ngo/y.go\nutils/release/internal/public-paths.txt\nutils/release/internal/strip-private.sh" {
		t.Fatalf("the public tree:\n%s", got)
	}
	if got := w.git(w.pub, "show", "main:AGENTS.md"); got != "# Agents\n- public" {
		t.Fatalf("the public AGENTS.md: %q", got)
	}
	// No commit of the private main is reachable from the public repo.
	for _, c := range strings.Fields(w.git(w.priv, "rev-list", "main")) {
		if _, err := w.gitErr(w.pub, "cat-file", "-e", c); err == nil {
			t.Fatalf("the public repo has the private commit %s", c)
		}
	}
}

// Each of these stops the copy before anything is pushed.
func TestPublishReleaseRefuses(t *testing.T) {
	w := newPublishWorld(t)
	refused := func(name, want string, out string, ok bool) {
		t.Helper()
		if ok || !strings.Contains(out, want) {
			t.Errorf("%s: ok %v, want it to fail with %q:\n%s", name, ok, want, out)
		}
		if w.ref(w.priv, "public-main") != "" || w.git(w.priv, "for-each-ref", "refs/heads/release/") != "" {
			t.Fatalf("%s pushed", name)
		}
	}
	// plant commits a file under a new prerelease tag, and returns a function that takes it out again.
	plant := func(name, text, tag string) func() {
		w.write(w.work, name, text)
		w.commit("chore: plant "+name, tag)
		return func() {
			if err := os.Remove(filepath.Join(w.work, name)); err != nil {
				t.Fatal(err)
			}
			w.commit("chore: take out "+name, "")
		}
	}

	out, ok := w.prepare("v0.2.0", "false", true)
	refused("a failing make check", "false failed on the copy", out, ok)

	undo := plant("go/z.go", "// see the ACME SECRET\n", "v0.2.0-rc.2")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a private name", "private names in the copy:\ngo/z.go:1:", out, ok)
	undo()

	undo = plant("go/doc.md", openMarker+"secret\n"+closeMarker, "v0.2.0-rc.3")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a marker outside AGENTS.md", "a private marker is outside AGENTS.md, in: go/doc.md", out, ok)
	undo()

	undo = plant("go/acme secret/x.go", "package x\n", "v0.2.0-rc.5")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a private name in a path", "private names in the copy's paths:\ngo/acme secret", out, ok)
	undo()

	// An exclusion that names nothing: a typo would let through the file it was meant to keep out.
	pathsFile := filepath.Join(w.work, "utils/release/internal/public-paths.txt")
	paths, err := os.ReadFile(pathsFile)
	if err != nil {
		t.Fatal(err)
	}
	w.write(w.work, "utils/release/internal/public-paths.txt", string(paths)+"!.github/dependabot.yaml\n")
	w.commit("chore: exclude a missing file", "v0.2.0-rc.6")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("an exclusion of a missing path", "excludes !.github/dependabot.yaml, which", out, ok)
	w.write(w.work, "utils/release/internal/public-paths.txt", string(paths))
	w.commit("chore: fix the exclusion", "")

	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a commit with no prerelease tag", "has no v0.2.0-* prerelease tag", out, ok)
	w.git(w.work, "push", "-q", "origin", "HEAD:refs/tags/v0.2.0-rc.4")

	out, ok = w.prepare("v0.1.0", "true", true)
	refused("a version that isn't higher", "v0.1.0 isn't higher than the public main's v0.1.0", out, ok)

	// The notes, read from the commit: each of these needs a new prerelease tag on it.
	for i, c := range []struct{ name, messages, want string }{
		{"a pull request number", "=== v0.2.0\nv0.2.0: a release\n\n- fixes the bug in #12\n", "name a pull request by number"},
		{"no notes for the version", "=== v0.3.0\nv0.3.0: later\n", "has no notes for v0.2.0 in its " + messagesFile},
		{"the old subject", "=== v0.2.0\ngad v0.2.0: a release\n", `must start with "v0.2.0: <summary>"`},
		{"no blank line after the subject", "=== v0.2.0\nv0.2.0: a release\nNew:\n", "need a blank line after their subject"},
	} {
		w.write(w.work, messagesFile, c.messages)
		w.commit("chore: notes", fmt.Sprintf("v0.2.0-rc.%d", 10+i))
		out, ok = w.prepare("v0.2.0", "true", true)
		refused(c.name, c.want, out, ok)
	}
	w.write(w.work, messagesFile, testMessages)
	w.commit("chore: fix the notes", "v0.2.0-rc.20")
	out, ok = w.prepare("v0.2.0", "true", true, "--notes", "notes.md")
	refused("--notes", "--notes is gone", out, ok)

	w.write(w.work, "names.txt", "Acme Secret\n")
	out, ok = w.run("true", "prepare", "--version", "v0.2.0", "--private", "origin", "--public", w.pub,
		"--names", filepath.Join(w.work, "names.txt"), "--yes")
	refused("a names file in the repo", "--names is inside this repo", out, ok)
	if err := os.Remove(filepath.Join(w.work, "names.txt")); err != nil {
		t.Fatal(err)
	}

	w.git(w.work, "push", "-q", w.pub, "main:refs/heads/leak")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a private commit in the public repo", "the public repo's refs/heads/leak (", out, ok)
	w.git(w.work, "push", "-q", w.pub, ":refs/heads/leak")

	// A branch built on the private main, from another clone: this checkout doesn't have its tip.
	other := filepath.Join(w.root, "other")
	w.git(w.root, "clone", "-q", w.priv, other)
	w.write(other, "go/more.go", "package x\n")
	w.git(other, "add", "-A")
	w.git(other, "commit", "-q", "-m", "wip")
	w.git(other, "push", "-q", w.pub, "HEAD:refs/heads/feature")
	out, ok = w.prepare("v0.2.0", "true", true)
	refused("a branch built on the private main", "the public repo's refs/heads/feature (", out, ok)
	w.git(w.work, "push", "-q", w.pub, ":refs/heads/feature")

	// With all of that fixed, the same release goes through.
	if out, ok := w.prepare("v0.2.0", "true", true); !ok {
		t.Fatalf("prepare after the fixes: %s", out)
	}
}

// A name of 4 characters or fewer stops the copy only as a whole word: inside a hash, it's chance.
func TestPublishShortName(t *testing.T) {
	w := newPublishWorld(t)
	w.write(w.root, "names.txt", "Acme Secret\nQx7\n")

	w.write(w.work, "go/lock.json", "\"integrity\": \"sha512-abQX7cd9==\"\n")
	w.commit("chore: a lockfile", "v0.2.0-rc.2")
	out, ok := w.prepare("v0.2.0", "true", false)
	if !ok || !strings.Contains(out, "checked: no private names") {
		t.Fatalf("a short name inside a hash: ok %v, want it to pass:\n%s", ok, out)
	}

	w.write(w.work, "go/z.go", "// asked qx7 about it\n")
	w.commit("chore: a note", "v0.2.0-rc.3")
	out, ok = w.prepare("v0.2.0", "true", false)
	if ok || !strings.Contains(out, "private names in the copy:\ngo/z.go:1:") {
		t.Fatalf("a short name as a word: ok %v, want it refused:\n%s", ok, out)
	}

	w.write(w.work, "go/z.go", "package z\n")
	w.write(w.work, "go/qx7/x.go", "package x\n")
	w.commit("chore: a folder", "v0.2.0-rc.4")
	out, ok = w.prepare("v0.2.0", "true", false)
	if ok || !strings.Contains(out, "private names in the copy's paths:\ngo/qx7") {
		t.Fatalf("a short name as a folder: ok %v, want it refused:\n%s", ok, out)
	}
}

// TestPublishChangedMigration: prepare warns when the commit changed a migration that a prerelease of the version
// shipped, and with --yes stops unless --allow-migration-change is given. Added migrations don't count.
func TestPublishChangedMigration(t *testing.T) {
	w := newPublishWorld(t)
	const migration = "go/internal/store/migrations/00001_init.sql"
	w.write(w.work, migration, "create table a (x);\n")
	w.commit("feat: a migration", "v0.2.0-rc.2")
	w.write(w.work, "go/internal/store/migrations/00002_more.sql", "create table b (x);\n")
	w.commit("feat: another", "v0.2.0-rc.3")

	out, ok := w.prepare("v0.2.0", "true", false)
	if !ok || strings.Contains(out, "Warning") {
		t.Fatalf("only an added migration: ok %v\n%s", ok, out)
	}

	w.write(w.work, migration, "create table a (x, y);\n")
	w.commit("fix: rework it", "v0.2.0-rc.4")
	out, ok = w.prepare("v0.2.0", "true", false)
	if !ok || !strings.Contains(out, "Warning: ") || !strings.Contains(out, "  v0.2.0-rc.2 M "+migration) ||
		!strings.Contains(out, "  v0.2.0-rc.3 M "+migration) || !strings.Contains(out, "Preview only") {
		t.Errorf("preview: ok %v\n%s", ok, out)
	}
	out, ok = w.prepare("v0.2.0", "true", true)
	if ok || !strings.Contains(out, "add --allow-migration-change") || w.ref(w.priv, "public-main") != "" {
		t.Errorf("--yes: ok %v\n%s", ok, out)
	}
	out, ok = w.prepare("v0.2.0", "true", true, "--allow-migration-change")
	if !ok || w.ref(w.priv, "release/v0.2.0") == "" {
		t.Errorf("--yes --allow-migration-change: ok %v\n%s", ok, out)
	}
}

// TestPublishLaterPrerelease: publish checks the migrations again, against a prerelease cut while the release was in
// review that shipped a migration the release then changes.
func TestPublishLaterPrerelease(t *testing.T) {
	w := newPublishWorld(t)
	const migration = "go/internal/store/migrations/00001_init.sql"
	w.write(w.work, migration, "create table a (x);\n")
	w.commit("feat: a migration", "v0.2.0-rc.2")
	out, ok := w.prepare("v0.2.0", "true", true)
	m := asLine.FindStringSubmatch(out)
	if !ok || m == nil {
		t.Fatalf("prepare: ok %v\n%s", ok, out)
	}
	w.write(w.work, migration, "create table a (x, y);\n")
	w.commit("fix: rework it", "v0.2.0-rc.3")

	out, ok = w.publish("v0.2.0", m[1], true)
	if ok || !strings.Contains(out, "  v0.2.0-rc.3 M "+migration) || !strings.Contains(out, "add --allow-migration-change") ||
		w.ref(w.pub, "main") == m[1] {
		t.Errorf("--yes: ok %v\n%s", ok, out)
	}
	if out, ok = w.publish("v0.2.0", m[1], true, "--allow-migration-change"); !ok || w.ref(w.pub, "main") != m[1] {
		t.Errorf("--yes --allow-migration-change: ok %v\n%s", ok, out)
	}
}

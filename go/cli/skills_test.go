package cli

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gad/internal/skills"
)

// installSkills runs gad skills install with args and HOME set to home, from cwd, and returns its outcomes by skill.
func installSkills(t *testing.T, home, cwd string, args ...string) (map[string]string, string, int) {
	t.Helper()
	env, out, errb := configEnv(t, filepath.Join(home, "g"), cwd, map[string]string{"HOME": home})
	code := Run(env, append([]string{"skills", "install", "--json"}, args...))
	if code != ExitOK {
		return nil, errb.String(), code
	}
	var r skillsInstall
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := map[string]string{}
	for _, s := range r.Skills {
		got[s.Name] = s.Outcome
	}
	return got, errb.String(), code
}

// allOutcomes is every skill with one outcome.
func allOutcomes(t *testing.T, outcome string) map[string]string {
	t.Helper()
	names, err := skillNames(skills.FS())
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, n := range names {
		m[n] = outcome
	}
	return m
}

func sameMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestSkillsInstall(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, ".claude", "skills")
	writeCfg(t, filepath.Join(dir, "mine", "SKILL.md"), "my own skill\n")

	got, errb, code := installSkills(t, home, home)
	if code != ExitOK || !sameMap(got, allOutcomes(t, "installed")) {
		t.Fatalf("first install: exit %d, %v, %s", code, got, errb)
	}
	// Every file is gad's, and the script is executable.
	err := fs.WalkDir(skills.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, _ := fs.ReadFile(skills.FS(), p) //nolint:errcheck // WalkDir found it
		have, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil || string(have) != string(want) {
			t.Errorf("%s isn't gad's: %v", p, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "audit-friction", "collect.py")); err != nil || fi.Mode()&0o100 == 0 {
		t.Errorf("collect.py isn't executable: %v", err)
	}

	if got, errb, _ := installSkills(t, home, home); !sameMap(got, allOutcomes(t, "unchanged")) {
		t.Fatalf("second install: %v, %s", got, errb)
	}

	// A skill the user changed is skipped, then replaced only when asked.
	changed := filepath.Join(dir, "plan-create", "SKILL.md")
	writeCfg(t, changed, "my edits\n")
	want := allOutcomes(t, "unchanged")
	want["plan-create"] = "skipped"
	if got, errb, _ := installSkills(t, home, home); !sameMap(got, want) {
		t.Fatalf("after a change: %v, %s", got, errb)
	}
	want["plan-create"] = "replaced"
	if got, errb, _ := installSkills(t, home, home, "--replace", "--dry-run"); !sameMap(got, want) || !strings.Contains(errb, "dry run") {
		t.Fatalf("dry run: %v, %s", got, errb)
	}
	if b, _ := os.ReadFile(changed); string(b) != "my edits\n" { //nolint:errcheck // an empty b fails too
		t.Fatalf("a dry run or a plain install changed the skill: %q", b)
	}
	if got, errb, _ := installSkills(t, home, home, "--replace"); !sameMap(got, want) {
		t.Fatalf("replace: %v, %s", got, errb)
	}
	if b, _ := os.ReadFile(changed); !strings.HasPrefix(string(b), "---") { //nolint:errcheck // an empty b fails too
		t.Fatalf("--replace left %q", b)
	}

	// A script that lost its executable bit differs, and --replace repairs it.
	script := filepath.Join(dir, "audit-friction", "collect.py")
	if err := os.Chmod(script, 0o600); err != nil {
		t.Fatal(err)
	}
	want = allOutcomes(t, "unchanged")
	want["audit-friction"] = "skipped"
	if got, errb, _ := installSkills(t, home, home); !sameMap(got, want) {
		t.Fatalf("after a chmod: %v, %s", got, errb)
	}
	want["audit-friction"] = "replaced"
	if got, errb, _ := installSkills(t, home, home, "--replace"); !sameMap(got, want) {
		t.Fatalf("replace after a chmod: %v, %s", got, errb)
	}
	if fi, err := os.Stat(script); err != nil || fi.Mode()&0o100 == 0 {
		t.Errorf("--replace left collect.py not executable: %v", err)
	}

	// The user's own skill is untouched, and no temporary folder is left.
	if b, _ := os.ReadFile(filepath.Join(dir, "mine", "SKILL.md")); string(b) != "my own skill\n" { //nolint:errcheck // an empty b fails too
		t.Errorf("the user's own skill changed: %q", b)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	wantNames := []string{"mine"}
	for n := range allOutcomes(t, "") {
		wantNames = append(wantNames, n)
	}
	sort.Strings(wantNames)
	if strings.Join(names, " ") != strings.Join(wantNames, " ") {
		t.Errorf("the skills folder has %v, want %v", names, wantNames)
	}
}

func TestSkillsInstallText(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writeCfg(t, filepath.Join(home, ".claude", "skills", "move-on", "SKILL.md"), "mine\n")
	env, out, errb := configEnv(t, filepath.Join(home, "g"), home, map[string]string{"HOME": home})
	if code := Run(env, []string{"skills", "install"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	for _, want := range []string{
		"Skills in " + filepath.Join(home, ".claude", "skills") + ":", "  skipped    move-on",
		"  installed  plan-create", "1 skipped: ", "gad skills install --replace", "After gad update",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the text has no %q:\n%s", want, out)
		}
	}
}

func TestSkillsInstallProject(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if got, errb, code := installSkills(t, home, sub, "--project"); code != ExitOK || !sameMap(got, allOutcomes(t, "installed")) {
		t.Fatalf("exit %d, %v, %s", code, got, errb)
	}
	if _, err := os.Stat(filepath.Join(repo, ".claude", "skills", "plan-create", "SKILL.md")); err != nil {
		t.Fatalf("not in the repo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		t.Error("--project wrote to the home folder too")
	}
	// The commands it suggests keep --project.
	writeCfg(t, filepath.Join(repo, ".claude", "skills", "move-on", "SKILL.md"), "mine\n")
	env, out, errb := configEnv(t, filepath.Join(home, "g"), sub, map[string]string{"HOME": home})
	if code := Run(env, []string{"skills", "install", "--project"}); code != ExitOK ||
		!strings.Contains(out.String(), "gad skills install --project --replace") {
		t.Errorf("exit %d, the text doesn't suggest --project --replace:\n%s%s", code, out, errb)
	}
	if _, errb, code := installSkills(t, home, t.TempDir(), "--project"); code != ExitError || !strings.Contains(errb, "needs a git repo") {
		t.Errorf("outside a repo: exit %d, %s", code, errb)
	}
	if _, errb, code := installSkills(t, home, sub, "extra"); code != ExitUsage || !strings.Contains(errb, "takes no arguments") {
		t.Errorf("an argument: exit %d, %s", code, errb)
	}
}

// TestWriteSkillKeepsAFolder: a skill folder that appears after the check is kept, unless the write replaces.
func TestWriteSkillKeepsAFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeCfg(t, filepath.Join(dir, "move-on", "SKILL.md"), "mine\n")
	if err := writeSkill(skills.FS(), "move-on", dir, false); !errors.Is(err, errSkillThere) {
		t.Fatalf("writeSkill = %v, want errSkillThere", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "move-on", "SKILL.md")); string(b) != "mine\n" { //nolint:errcheck // an empty b fails too
		t.Fatalf("the folder changed: %q", b)
	}
	if err := writeSkill(skills.FS(), "move-on", dir, true); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 { //nolint:errcheck // an empty list fails too
		t.Errorf("left behind: %v", entries)
	}
}

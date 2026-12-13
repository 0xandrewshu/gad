package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
)

func TestPlanFiles(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, "plans")
	write := func(rel, s string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	// The plan links one file from the repo root and one relative to itself, names one that
	// isn't there, and mentions logs/gad.log, which isn't a link into the plans directory.
	write("pa.md", string(src)+"\nSee `plans/research/pa-research-x.md`, [the note](notes/pa-notes-y.md),\n"+
		"and `plans/tasks/pa-task-1.1-gone.md`. The rest are plans/research/pa-research-*. Logs in logs/gad.log; https://example.com/plans/mocks/pa-mock-z.html.\n")
	write("research/pa-research-x.md", "linked")
	write("notes/pa-notes-y.md", "linked, relative")
	write("tasks/pa-task-2.1-orphan.md", "not linked")
	write("tasks/.gitkeep", "")
	write("tasks/pa-2-task-1.1.md", "plan pa-2's, not pa's")
	write("pa-2.md", "# another plan, in the directory only")
	if err := os.Symlink(filepath.Join(dir, "research", "pa-research-x.md"), filepath.Join(dir, "research", "pa-research-link.md")); err != nil {
		t.Fatal(err)
	}

	db := filepath.Join(t.TempDir(), "gad.db")
	_, conv, _ := runWithIDs("", plan.NewID, "plans", "convert", filepath.Join(dir, "pa.md"))
	mustRunIn(t, conv, "plans", "create", "--db", db)
	// Linked means it's an artifact, not that the plan's text mentions it.
	mustRunIn(t, `{"artifacts":[{"plan_id":"pa","title":"X","target":"research/pa-research-x.md"},{"plan_id":"pa","title":"Y","target":"notes/pa-notes-y.md"}]}`,
		"artifacts", "create", "--dir", dir, "--db", db)

	code, out, stderr := runWithIDs("", plan.NewID, "plans", "files", "pa", "--dir", dir, "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "links to plans/tasks/pa-task-1.1-gone.md, which isn't there") ||
		strings.Contains(stderr, "pa-research-") {
		t.Errorf("exit %d, stderr: %s", code, stderr)
	}
	checkSchema(t, "plans-files.v1.json", out)
	var got PlanFiles
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Slug != "pa" || got.Dir != "plans" || got.PlanFile == nil || *got.PlanFile != "plans/pa.md" {
		t.Errorf("header: %s", out)
	}
	var files []string
	for _, f := range got.Files {
		files = append(files, f.Path+" "+f.Folder+" "+map[bool]string{true: "linked", false: "unlinked"}[f.Linked])
	}
	want := []string{
		"plans/notes/pa-notes-y.md notes linked",
		"plans/research/pa-research-x.md research linked",
		"plans/tasks/pa-task-2.1-orphan.md tasks unlinked",
	}
	if strings.Join(files, "\n") != strings.Join(want, "\n") {
		t.Errorf("files:\n%s\nwant:\n%s", strings.Join(files, "\n"), strings.Join(want, "\n"))
	}
	if len(got.Missing) != 1 || got.Missing[0].Path != "plans/tasks/pa-task-1.1-gone.md" || !strings.HasPrefix(got.Missing[0].From, "plans/pa.md:") {
		t.Errorf("missing: %+v", got.Missing)
	}

	// No plan file: the files are still listed, and the stored artifacts still count, with a warning.
	if err := os.Remove(filepath.Join(dir, "pa.md")); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = runWithIDs("", plan.NewID, "plans", "files", "pa", "--dir", dir, "--db", db)
	if code != ExitOK || !strings.Contains(stderr, "plans/pa.md isn't there: links not checked") ||
		!strings.Contains(out, `"plan_file": null`) || strings.Count(out, `"linked": true`) != 2 {
		t.Errorf("exit %d: %s\n%s", code, out, stderr)
	}

	// Usage and missing things.
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"plans", "files", "pa", "pb", "--dir", dir, "--db", db}, ExitUsage, "want at most one <plan-id>"},
		{[]string{"plans", "files", "nope", "--dir", dir, "--db", db}, ExitError, "plan not found: nope"},
		{[]string{"plans", "files", "pa", "--dir", filepath.Join(repo, "absent"), "--db", db}, ExitError, "--dir"},
	} {
		code, _, stderr := runWithIDs("", plan.NewID, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: exit %d: %s", tc.args, code, stderr)
		}
	}
}

func TestArtifactLinks(t *testing.T) {
	t.Parallel()
	folders := []string{"research", "notes"}
	src := "`plans/research/a-research-x.md`.\n[n](./notes/a-notes-y.md) research/a-bare.md\n" +
		"/abs/plans/research/a-abs.md plans/research/sub/deep.md plans/other/a.md"
	got := artifactLinks(src, "plans", "", folders)
	if len(got) != 2 || got[0] != (artifactLink{path: "research/a-research-x.md", line: 1}) || got[1] != (artifactLink{path: "notes/a-notes-y.md", line: 2}) {
		t.Errorf("links: %+v", got)
	}
	// Whole file names, and paths from the repo root that start with ./.
	for _, tc := range []struct{ src, want string }{
		{"see plans/research/a-v1.0+appendix.md.", "research/a-v1.0+appendix.md"},
		{"[a](research/a-v1.0+appendix.md)", "research/a-v1.0+appendix.md"},
		{"[a](research/a-x@2,final.md#top)", "research/a-x@2,final.md"},
		{"plans/research/a-résumé.md", "research/a-résumé.md"},
		{"see ./plans/research/a-x.md", "research/a-x.md"},
		{"[a](./plans/research/a-x.md)", "research/a-x.md"},
		{"+plans/research/a-x.md", "research/a-x.md"},
	} {
		if got := artifactLinks(tc.src, "plans", "", folders); len(got) != 1 || got[0].path != tc.want {
			t.Errorf("artifactLinks(%q) = %+v, want %s", tc.src, got, tc.want)
		}
	}
	// Targets in an artifact are relative to it; one with no extension is a link, and in prose a
	// loose one.
	for _, tc := range []struct{ from, src, want string }{
		{"research", "[s](a-x.py)", "research/a-x.py"},
		{"research", "[s](../notes/a-y.md)", "notes/a-y.md"},
		{"research", "[s](plans/notes/a-y.md)", "notes/a-y.md"},
		{"", "[s](notes/a-TODO)", "notes/a-TODO"},
		{"", "plans/notes/a-TODO", "notes/a-TODO loose"},
		{"", "[s](/research/a.md) [u](https://example.com/research/a.md) [t](#top)", ""},
		{"", "[s](research/<file>.md) [s](plans/research/<file>.md)", ""},
	} {
		got := ""
		for _, l := range artifactLinks(tc.src, "plans", tc.from, folders) {
			got += l.path + map[bool]string{true: " loose"}[l.loose]
		}
		if got != tc.want {
			t.Errorf("artifactLinks(%q) from %q = %q, want %q", tc.src, tc.from, got, tc.want)
		}
	}
	// With the plans directory at the repo root, only markdown link targets count.
	if got := artifactLinks("research/a.md [x](research/b.md)", ".", "", folders); len(got) != 1 || got[0].path != "research/b.md" {
		t.Errorf("links at the root: %+v", got)
	}
}

func TestPlanFilesAll(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo, "plans")
	write := func(rel, s string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pa.md", "# pa\n\nSee `plans/research/pa-research-x.md` and `plans/tasks/pa-task-1.1-gone.md`.\nOpen: plans/notes/pa-notes-TODO\n")
	write("research/pa-research-x.md", "The script: [x](pa-research-x.py).\n")
	write("notes/pa-notes-TODO", "linked, no extension")
	write("research/pa-research-x.py", "print(1)\n") // mentioned by the note, but not an artifact
	write("notes/free.md", "# Free\n\n<!-- gad:no-plan -->\n")
	write("notes/README.md", "the folder's own")
	write("tasks/pa-task-2.1-orphan.md", "not linked")  // unlinked
	write("notes/zz-notes-y.md", "named after no plan") // no_plan
	write("research/gone-research-a.md", "left behind") // plan_not_in_dir: gone is stored, its file moved
	write("mocks/.gitkeep", "")

	db := filepath.Join(t.TempDir(), "gad.db")
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	_, conv, _ := runWithIDs(string(src), plan.NewID, "plans", "convert", "--slug", "gone")
	mustRunIn(t, conv, "plans", "create", "--db", db)

	code, out, stderr := runWithIDs("", plan.NewID, "plans", "files", "--dir", dir, "--db", db)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	checkSchema(t, "plans-files-all.v1.json", out)
	var got AllPlanFiles
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Dir != "plans" || len(got.Plans) != 1 || got.Plans[0].Slug != "pa" || got.Plans[0].PlanID != "" || len(got.Plans[0].Files) != 4 {
		t.Errorf("plans: %s", out)
	}
	var orphans []string
	for _, o := range got.Orphans {
		orphans = append(orphans, o.Path+" "+o.Reason+" "+o.Plan)
	}
	want := []string{
		"plans/notes/pa-notes-TODO unlinked pa",
		"plans/notes/zz-notes-y.md no_plan ",
		"plans/research/gone-research-a.md plan_not_in_dir gone",
		"plans/research/pa-research-x.md unlinked pa",
		"plans/research/pa-research-x.py unlinked pa",
		"plans/tasks/pa-task-2.1-orphan.md unlinked pa",
	}
	if strings.Join(orphans, "\n") != strings.Join(want, "\n") {
		t.Errorf("orphans:\n%s\nwant:\n%s", strings.Join(orphans, "\n"), strings.Join(want, "\n"))
	}
	for _, w := range []string{
		"gad: warning: plans/pa.md:3: links to plans/tasks/pa-task-1.1-gone.md, which isn't there",
		"gad: warning: plans/notes/zz-notes-y.md: not linked to a plan, and no plan's slug starts its name",
		"gad: warning: plans/research/gone-research-a.md: not linked to a plan, and its plan gone has no plans/gone.md (closed? move the file with it)",
		"gad: warning: plans/tasks/pa-task-2.1-orphan.md: not linked to a plan; it's named after pa",
	} {
		if !strings.Contains(stderr, w) {
			t.Errorf("stderr lacks %q:\n%s", w, stderr)
		}
	}

	// No database: the plans in the directory only; gone's file has no plan then.
	code, out, _ = runWithIDs("", plan.NewID, "plans", "files", "--dir", dir, "--db", filepath.Join(t.TempDir(), "none.db"))
	if code != ExitOK || !strings.Contains(out, `"path": "plans/research/gone-research-a.md",
      "folder": "research",
      "plan": "",
      "reason": "no_plan"`) {
		t.Errorf("no database: exit %d: %s", code, out)
	}
}

// TestPushWarnsOfOrphans: a push counts the files no plan links, by folder, and changes neither what it
// prints nor its exit code.
func TestPushWarnsOfOrphans(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	dir := filepath.Join(repo, "plans")
	write := func(rel, s string) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	write("pa.md", string(src))
	db := filepath.Join(t.TempDir(), "gad.db")
	push := func() (out, stderr string) {
		t.Helper()
		code, out, stderr := runWithIDs("", plan.NewID, "sync", "push", filepath.Join(dir, "pa.md"), "--db", db)
		if code != ExitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return out, stderr
	}
	if _, stderr := push(); strings.Contains(stderr, "linked to a plan") {
		t.Errorf("no files: %s", stderr)
	}
	clean, _ := push()

	write("notes/one.md", "x")
	write("notes/free.md", "# Free\n<!-- gad:no-plan -->\n")
	write("notes/late.md", "1\n2\n3\n4\n5\ngad:no-plan\n") // after the fifth line: counted
	write("mocks/m.html", "<!-- gad:no-plan -->")          // only notes and research may have no plan
	write("research/r.md", "x")
	// Another branch's plan, not in this database: its file says which files it has.
	write("pb.md", "# B\n\n## Artifacts\n\n| Artifact | Title | Tasks |\n|---|---|---|\n| [Research 1](research/r.md) | R <!-- gad:artifact:"+plan.NewID()+" --> | |\n")
	out, stderr := push()
	if out != clean {
		t.Errorf("stdout changed:\n%s\nwas:\n%s", out, clean)
	}
	if !strings.Contains(stderr, "3 files under plans/ aren't linked to a plan: mocks 1, notes 2\n") ||
		!strings.Contains(stderr, `"task_ids": ["1.1"]`) {
		t.Errorf("stderr: %s", stderr)
	}

	mustRunIn(t, `{"artifacts":[{"plan_id":"pa","title":"1","target":"notes/one.md"},{"plan_id":"pa","title":"2","target":"notes/late.md"}]}`,
		"artifacts", "create", "--dir", dir, "--db", db)
	if _, stderr := push(); !strings.Contains(stderr, "1 file under plans/ isn't linked to a plan: mocks 1\n") {
		t.Errorf("after linking two: %s", stderr)
	}
}

// TestPushWarnsOfPages: a push names the Claude Artifacts that are only in the plan's text, until a plan
// links them. Other web pages, and the short IDs of examples, don't count.
func TestPushWarnsOfPages(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "plans")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	const one, two = "https://claude.ai/artifact/Examp1eAAAAAAAAAAAAAAA", "https://claude.ai/code/artifact/11111111-2222-4333-8444-555555555555"
	text := "\nMockups: " + one + ", again " + one + ". Also [this](" + two + "?v=2), https://claude.ai/artifact/abc and https://example.com/artifact/7tprPdL7bwJ6v62rmDrrvX.\n\n## Task List"
	file := filepath.Join(dir, "pa.md")
	if err := os.WriteFile(file, []byte(strings.Replace(string(src), "\n## Task List", text, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "gad.db")
	push := func(args ...string) string {
		t.Helper()
		code, _, stderr := runWithIDs("", plan.NewID, append([]string{"sync", "push", file, "--db", db}, args...)...)
		if code != ExitOK {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		return stderr
	}
	link := func(url string) {
		t.Helper()
		mustRunIn(t, `{"plan_id":"pa","title":"M","target":"`+url+`","kind":"mock","task_ids":["1.1"]}`, "artifacts", "create", "--dir", dir, "--db", db)
	}

	stderr := push()
	for _, want := range []string{"pa.md: 2 Claude Artifacts are only in the text", ": " + one + "\n", ": " + two + "\n", `"plan_id": "pa", "target": "` + one + `", "kind": "mock"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no %q in: %s", want, stderr)
		}
	}
	if stderr := push("--keep-version"); strings.Contains(stderr, "Claude Artifact") {
		t.Errorf("--keep-version: %s", stderr)
	}
	link(one)
	if stderr := push(); !strings.Contains(stderr, "1 Claude Artifact is only in the text") || strings.Contains(stderr, one) {
		t.Errorf("after linking one: %s", stderr)
	}
	link(two)
	if stderr := push(); strings.Contains(stderr, "Claude Artifact") {
		t.Errorf("after linking both: %s", stderr)
	}
}

package cli

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gad/internal/plan"
)

// tagsOf is the tags of the plan a command printed.
func tagsOf(t *testing.T, out string) []string {
	t.Helper()
	var d plan.Document
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	return d.Plan.Tags
}

// TestPlanTagsUpdate: plans update sets and clears a plan's tags, refuses a bad
// one, and a whole document keeps them unless it names them; a sync push of the file keeps them; plans create from a
// title takes them, and plans copy copies them.
func TestPlanTagsUpdate(t *testing.T) {
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	out := mustRun(t, "plans", "update", f.PlanID, `{"tags": ["ui", "batch-2", "ui"]}`, "--db", db)
	checkSchema(t, "plan.v1.json", out)
	if got := tagsOf(t, out); !slices.Equal(got, []string{"batch-2", "ui"}) {
		t.Errorf("update: tags %q, want sorted and each once", got)
	}
	if code, _, stderr := runWith("", "plans", "update", f.PlanID, `{"tags": ["UI"]}`, "--db", db); code != ExitUsage || !strings.Contains(stderr, `tag "UI" isn't`) {
		t.Errorf("a bad tag: exit %d, %s", code, stderr)
	}
	if code, _, stderr := runWith("", "plans", "update", f.PlanID, `{"tags": "ui"}`, "--db", db); code != ExitUsage || !strings.Contains(stderr, "want a list of strings") {
		t.Errorf("tags not a list: exit %d, %s", code, stderr)
	}

	// A whole document without tags keeps them; one that names them sets them.
	doc := mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)
	without := strings.Replace(doc, `"tags": [`, `"x": [`, 1)
	var d map[string]any
	if err := json.Unmarshal([]byte(without), &d); err != nil {
		t.Fatal(err)
	}
	header := d["plan"].(map[string]any)
	delete(header, "x")
	b, _ := json.Marshal(d)
	if got := tagsOf(t, mustRunIn(t, string(b), "plans", "update", f.PlanID, "--db", db)); !slices.Equal(got, []string{"batch-2", "ui"}) {
		t.Errorf("a whole document without tags: %q", got)
	}
	header["tags"] = []string{"infra"}
	b, _ = json.Marshal(d)
	if got := tagsOf(t, mustRunIn(t, string(b), "plans", "update", f.PlanID, "--db", db)); !slices.Equal(got, []string{"infra"}) {
		t.Errorf("a whole document with tags: %q", got)
	}

	// A push of the file, which has no Tags line (the document set them after the pull), keeps them.
	editFile(t, md, "| 1.1 | First |", "| 1.1 | First, edited |")
	pushOK(t, md, db)
	if got := tagsOf(t, mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)); !slices.Equal(got, []string{"infra"}) {
		t.Errorf("after a push: %q", got)
	}

	// [] clears them, and the plan then prints none.
	if out := mustRun(t, "plans", "update", f.PlanID, `{"tags": []}`, "--db", db); strings.Contains(out, `"tags"`) {
		t.Errorf("cleared tags still print:\n%s", out)
	}

	out = mustRun(t, "plans", "create", `{"title": "Tagged plan", "slug": "tagged-plan", "tags": ["cli", "ui"]}`, "--db", db)
	if got := tagsOf(t, out); !slices.Equal(got, []string{"cli", "ui"}) {
		t.Errorf("create: tags %q", got)
	}
	if got := tagsOf(t, mustRun(t, "plans", "copy", "tagged-plan", "tagged-copy", "--db", db)); !slices.Equal(got, []string{"cli", "ui"}) {
		t.Errorf("copy: tags %q", got)
	}
	if code, _, _ := runWith("", "plans", "create", `{"title": "Bad", "tags": ["a b"]}`, "--db", db); code != ExitError {
		t.Errorf("create with a bad tag: exit %d", code)
	}
}

// TestPlanTagsList: plans list --tag keeps plans with any of its tags, --not-tag
// drops plans with any of its, each repeats or takes a comma list, and a bad tag is a usage error. Through a server it
// gives the same answer.
func TestPlanTagsList(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.same("", "plans", "update", "basic", `{"tags": ["ui", "batch-2"]}`)
	tw.same("", "plans", "update", "other", `{"tags": ["cli"]}`)
	slugs := func(out string) string {
		t.Helper()
		var list plan.List
		if err := json.Unmarshal([]byte(out), &list); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		var s []string
		for _, p := range list.Plans {
			s = append(s, p.Slug)
		}
		return strings.Join(s, " ")
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "basic other"},
		{[]string{"--tag", "ui"}, "basic"},
		{[]string{"--tag", "ui,cli"}, "basic other"},
		{[]string{"--tag", "ui", "--tag", "cli"}, "basic other"},
		{[]string{"--not-tag", "batch-2"}, "other"},
		{[]string{"--tag", "cli", "--not-tag", "batch-2"}, "other"},
		{[]string{"--tag", "infra"}, ""},
	} {
		code, out, stderr := tw.same("", append([]string{"plans", "list", "--all-repos"}, c.args...)...)
		if code != ExitOK {
			t.Fatalf("%v: exit %d, %s", c.args, code, stderr)
		}
		if got := slugs(out); got != c.want {
			t.Errorf("%v: %q, want %q", c.args, got, c.want)
		}
	}
	if code, _, stderr := tw.same("", "plans", "list", "--tag", "Bad Tag"); code != ExitUsage || !strings.Contains(stderr, "--tag") {
		t.Errorf("a bad tag: exit %d, %s", code, stderr)
	}
}

// TestPlansTag: plans tag adds tags and keeps the plan's others, --remove takes
// them off, a tag it has or lacks changes nothing, and a bad tag is a usage error; through a server it gives the same.
func TestPlansTag(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	steps := []struct {
		args []string
		want []string
	}{
		{[]string{"ui", "batch-2"}, []string{"batch-2", "ui"}},
		{[]string{"cli", "ui"}, []string{"batch-2", "cli", "ui"}},
		{[]string{"ui", "infra", "--remove"}, []string{"batch-2", "cli"}},
		{[]string{"batch-2", "cli", "--remove"}, nil},
		{[]string{"ui", "--remove"}, nil},
	}
	for _, s := range steps {
		code, out, stderr := tw.same("", append([]string{"plans", "tag", "basic"}, s.args...)...)
		if code != ExitOK {
			t.Fatalf("%v: exit %d, %s", s.args, code, stderr)
		}
		checkSchema(t, "plan.v1.json", out)
		if got := tagsOf(t, out); !slices.Equal(got, s.want) {
			t.Errorf("%v: tags %q, want %q", s.args, got, s.want)
		}
	}
	for _, args := range [][]string{{"plans", "tag", "basic"}, {"plans", "tag", "basic", "Bad"}} {
		if code, _, _ := tw.same("", args...); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
	}
	if code, _, _ := tw.same("", "plans", "tag", "no-such-plan", "ui"); code == ExitOK {
		t.Error("tagging a plan that doesn't exist succeeded")
	}
}

// TestPlanTagsMarkdown: a plan with tags renders a **Tags** line in its header,
// after Related Plans; editing it and pushing changes them; a file without the line keeps them; a bad tag there is
// refused; plans create from markdown takes them; and the rendered plan round-trips.
func TestPlanTagsMarkdown(t *testing.T) {
	md, db := syncDir(t)
	f, _ := pushOK(t, md, db)
	mustRun(t, "plans", "tag", f.PlanID, "ui", "batch-2", "--db", db)
	mustRun(t, "sync", "pull", f.PlanID, "--dir", filepath.Dir(md), "--db", db)
	file := readFile(t, md)
	related := regexp.MustCompile(`(?m)^- \*\*Related Plans\*\*:.*\n- \*\*Tags\*\*: batch-2, ui$`)
	if !related.MatchString(file) {
		t.Fatalf("no Tags line after Related Plans:\n%s", file[:min(len(file), 600)])
	}
	if out := mustRun(t, "plans", "render", f.PlanID, "--db", db); !strings.Contains(out, "- **Tags**: batch-2, ui") {
		t.Errorf("render has no Tags line:\n%s", out[:min(len(out), 600)])
	}
	mustRun(t, "plans", "validate", md)

	editFile(t, md, "- **Tags**: batch-2, ui", "- **Tags**: ui, cli")
	pushOK(t, md, db)
	if got := tagsOf(t, mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)); !slices.Equal(got, []string{"cli", "ui"}) {
		t.Errorf("after editing the line: %q", got)
	}
	mustRun(t, "sync", "pull", f.PlanID, "--dir", filepath.Dir(md), "--db", db)
	editFile(t, md, "- **Tags**: cli, ui\n", "")
	pushOK(t, md, db)
	if got := tagsOf(t, mustRun(t, "plans", "get", "--json", f.PlanID, "--db", db)); !slices.Equal(got, []string{"cli", "ui"}) {
		t.Errorf("a file without the line: %q, want them kept", got)
	}
	mustRun(t, "sync", "pull", f.PlanID, "--dir", filepath.Dir(md), "--db", db)
	editFile(t, md, "- **Tags**: cli, ui", "- **Tags**: Not A Tag")
	if code, _, stderr := runWith("", "sync", "push", md, "--db", db); code == ExitOK || !strings.Contains(stderr, "Not A Tag") {
		t.Errorf("a bad tag in the file: exit %d, %s", code, stderr)
	}

	src := strings.Replace(syncMD, "- **Created**: 2026-12-01", "- **Created**: 2026-12-01\n- **Tags**: infra, ci", 1)
	if src == syncMD {
		t.Fatal("syncMD has no Created line to put the tags after")
	}
	out := mustRunIn(t, src, "plans", "create", "--slug", "from-markdown", "--db", db)
	if got := tagsOf(t, out); !slices.Equal(got, []string{"ci", "infra"}) {
		t.Errorf("create from markdown: tags %q", got)
	}
}

// TestPlanTagsCount: plans tags lists every tag with how many plans carry it, the
// most used first, then by name; with none, an empty list. Through a server it gives the same.
func TestPlanTagsCount(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	if _, out, _ := tw.same("", "plans", "tags", "--all-repos"); !strings.Contains(out, `"tags": []`) {
		t.Errorf("no tags yet:\n%s", out)
	}
	tw.same("", "plans", "tag", "basic", "ui", "batch-2")
	tw.same("", "plans", "tag", "other", "ui", "cli")
	code, out, stderr := tw.same("", "plans", "tags", "--all-repos")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	var got struct {
		Tags []struct {
			Tag   string `json:"tag"`
			Plans int    `json:"plans"`
		} `json:"tags"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	var s []string
	for _, c := range got.Tags {
		s = append(s, c.Tag+"="+strconv.Itoa(c.Plans))
	}
	if strings.Join(s, " ") != "ui=2 batch-2=1 cli=1" {
		t.Errorf("tags %v", s)
	}
}

// TestPlanTagsAddRemove: add_tags and remove_tags change the stored tags inside the update, so a
// gad plans tag through a server never sends a list it read earlier; with tags too, they change that list.
func TestPlanTagsAddRemove(t *testing.T) {
	tw := newTwin(t, twoPlanSeed)
	tw.same("", "plans", "update", "basic", `{"tags": ["a", "b"]}`)
	_, out, _ := tw.same("", "plans", "update", "basic", `{"add_tags": ["c", "a"], "remove_tags": ["b"]}`)
	if got := tagsOf(t, out); !slices.Equal(got, []string{"a", "c"}) {
		t.Errorf("add c, remove b from [a b]: %q", got)
	}
	_, out, _ = tw.same("", "plans", "update", "basic", `{"tags": ["x"], "add_tags": ["y"]}`)
	if got := tagsOf(t, out); !slices.Equal(got, []string{"x", "y"}) {
		t.Errorf("tags [x] plus y: %q", got)
	}
	_, out, _ = tw.same("", "plans", "update", "basic", `{"remove_tags": ["x", "y"]}`)
	if got := tagsOf(t, out); len(got) != 0 {
		t.Errorf("all removed: %q", got)
	}
	if code, _, stderr := tw.same("", "plans", "update", "basic", `{"add_tags": ["Bad"]}`); code != ExitUsage || !strings.Contains(stderr, "Bad") {
		t.Errorf("a bad tag to add: exit %d, %s", code, stderr)
	}
}

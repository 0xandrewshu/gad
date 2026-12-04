package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

func artifactsOf(t *testing.T, out string) []plan.StoredArtifact {
	t.Helper()
	var d struct {
		Artifact  *plan.StoredArtifact  `json:"artifact"`
		Artifacts []plan.StoredArtifact `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if d.Artifact != nil {
		return []plan.StoredArtifact{*d.Artifact}
	}
	return d.Artifacts
}

// inPlanRepo moves to a folder with plans/notes/a.md and plans/tasks/b.md.
func inPlanRepo(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"plans/notes/a.md", "plans/tasks/b.md", "docs/c.md"} {
		p := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
}

func TestArtifactsCommands(t *testing.T) {
	db, _ := twoPlans(t)
	inPlanRepo(t)

	// create: tasks by number, the kind from the folder, and the next label.
	out, stderr := runOK(t, "", "artifacts", "create", `{"plan_id": "basic", "title": "A note", "target": "notes/a.md", "task_ids": ["1.2", "basic:1.1"]}`, "--db", db)
	checkSchema(t, "artifact.v1.json", out)
	note := artifactsOf(t, out)[0]
	if note.Slug != "note-1" || note.LabelText != "Note 1" || note.Kind != plan.ArtifactNote || len(note.TaskIDs) != 2 || stderr != "" {
		t.Errorf("note: %+v, stderr %q", note, stderr)
	}
	out = mustRun(t, "artifacts", "create", `{"artifacts": [
		{"plan_id": "basic", "title": "Sketch", "target": "tasks/b.md"},
		{"plan_id": "basic", "title": "Page", "target": "https://claude.ai/artifact/x", "kind": "mock", "task_ids": ["1.2"]},
		{"plan_id": "basic", "title": "Docs", "target": "https://example.com/"},
		{"plan_id": "basic", "title": "Guide", "target": "../docs/c.md", "kind": "note"}]}`, "--db", db)
	checkSchema(t, "artifacts.v1.json", out)
	var slugs []string
	for _, a := range artifactsOf(t, out) {
		slugs = append(slugs, a.Slug)
	}
	if want := []string{"task_doc-1", "mock-1", "link-1", "note-2"}; !slices.Equal(slugs, want) {
		t.Errorf("bulk create: got %v, want %v", slugs, want)
	}

	// list, its filters, and get by reference.
	out = mustRun(t, "artifacts", "list", "basic", "--db", db)
	checkSchema(t, "artifacts.v1.json", out)
	if got := artifactsOf(t, out); len(got) != 5 {
		t.Errorf("list: %+v", got)
	}
	if got := artifactsOf(t, mustRun(t, "artifacts", "list", "basic", "--task", "1.2", "--db", db)); len(got) != 2 {
		t.Errorf("--task: %+v", got)
	}
	if got := artifactsOf(t, mustRun(t, "artifacts", "list", "basic", "--kind", "link", "--db", db)); len(got) != 1 || got[0].Title != "Docs" {
		t.Errorf("--kind: %+v", got)
	}
	got := mustRun(t, "artifacts", "get", "basic:note-1", "--db", db)
	if artifactsOf(t, got)[0].ID != note.ID {
		t.Errorf("get by reference: %s", got)
	}

	// update: get output goes back unchanged; fields change; two trade files in one body.
	if up := mustRun(t, "artifacts", "update", "basic:note-1", strings.TrimSpace(got), "--db", db); up != got {
		t.Errorf("update with get output:\n got %s\nwant %s", up, got)
	}
	up := artifactsOf(t, mustRun(t, "artifacts", "update", "basic:note-1", `{"title": "Renamed", "task_ids": []}`, "--db", db))[0]
	if up.Title != "Renamed" || len(up.TaskIDs) != 0 || up.Slug != "note-1" {
		t.Errorf("update: %+v", up)
	}
	traded := artifactsOf(t, mustRun(t, "artifacts", "update", `{"artifacts": [
		{"id": "basic:note-1", "target": "../docs/c.md"}, {"id": "basic:note-2", "target": "notes/a.md"}]}`, "--db", db))
	if traded[0].Target != "../docs/c.md" || traded[1].Target != "notes/a.md" {
		t.Errorf("traded: %+v", traded)
	}

	// delete and restore, label and all; the next new one still gets a new number.
	deleted := mustRun(t, "artifacts", "delete", "basic:note-2", "basic:mock-1", "--db", db)
	checkSchema(t, "artifacts.v1.json", deleted)
	next := artifactsOf(t, mustRun(t, "artifacts", "create", `{"plan_id": "basic", "title": "N", "target": "notes/n.md"}`, "--db", db))[0]
	if next.Slug != "note-3" {
		t.Errorf("after deleting note-2, a new note is %s, want note-3", next.Slug)
	}
	restored := artifactsOf(t, mustRun(t, "artifacts", "create", deleted, "--db", db))
	if len(restored) != 2 || restored[0].ID != traded[1].ID || restored[0].Slug != "note-2" || restored[1].Slug != "mock-1" || len(restored[1].TaskIDs) != 1 {
		t.Errorf("restored %+v", restored)
	}
}

func TestArtifactsErrors(t *testing.T) {
	db, other := twoPlans(t)
	inPlanRepo(t)
	mustRun(t, "artifacts", "create", `{"plan_id": "basic", "title": "A note", "target": "notes/a.md"}`, "--db", db)
	before := mustRun(t, "artifacts", "list", "basic", "--db", db)
	create := func(fields string) []string {
		return []string{"artifacts", "create", `{"plan_id": "basic", ` + fields + `}`}
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no title":          {create(`"target": "notes/x.md"`), "title is required"},
		"empty title":       {create(`"title": " ", "target": "notes/x.md"`), "title is empty"},
		"no kind":           {create(`"title": "T", "target": "../docs/c.md"`), "give kind"},
		"bad kind":          {create(`"title": "T", "target": "notes/x.md", "kind": "picture"`), `unknown kind "picture"`},
		"script":            {create(`"title": "T", "target": "javascript:alert"`), "must be a file's path or an http(s) URL"},
		"from the root":     {create(`"title": "T", "target": "plans/tasks/b.md"`), "write it relative to the plan's file: tasks/b.md"},
		"same target":       {create(`"title": "T", "target": "notes/a.md"`), "target notes/a.md is already Note 1"},
		"unknown field":     {create(`"title": "T", "target": "notes/x.md", "url": "x"`), "url"},
		"slug of a new one": {create(`"title": "T", "target": "notes/x.md", "slug": "note-9"`), "leave slug out"},
		"no such task":      {create(`"title": "T", "target": "notes/x.md", "task_ids": ["9.9"]`), "no task 9.9 in plan basic"},
		"other plan's task": {create(`"title": "T", "target": "notes/x.md", "task_ids": ["` + taskID(other, "1.1") + `"]`), "in plan basic"},
		"tasks as text":     {create(`"title": "T", "target": "notes/x.md", "task_ids": "1.1"`), "want a list of tasks"},
		"new kind":          {[]string{"artifacts", "update", "basic:note-1", `{"kind": "mock"}`}, "people know it as Note 1"},
		"stale":             {[]string{"artifacts", "update", "basic:note-1", `{"title": "T", "updated_at": "2020-01-01T00:00:00.000000Z"}`}, "changed since you read it"},
		"not found":         {[]string{"artifacts", "get", "basic:note-9"}, "artifact not found: basic:note-9"},
		"two new, one file": {[]string{"artifacts", "create", `{"artifacts": [{"plan_id": "basic", "title": "T", "target": "notes/x.md"}, {"plan_id": "basic", "title": "U", "target": "notes/x.md"}]}`}, "artifacts[1] (null): target notes/x.md is already another new artifact"},
	} {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runWithIDs("", plan.NewID, append(c.args, "--db", db)...)
			if code != ExitError || !strings.Contains(stderr, c.want) {
				t.Errorf("exit %d: %s; want %q", code, stderr, c.want)
			}
		})
	}
	if after := mustRun(t, "artifacts", "list", "basic", "--db", db); after != before {
		t.Errorf("a refused command changed something:\n%s", after)
	}

	// A file that isn't there is saved with a warning; --dry-run saves nothing.
	_, stderr := runOK(t, "", "artifacts", "create", `{"plan_id": "basic", "title": "T", "target": "notes/gone.md"}`, "--dry-run", "--db", db)
	if !strings.Contains(stderr, "gad: warning: plans/notes/gone.md isn't there") {
		t.Errorf("missing file: stderr %q", stderr)
	}
	if after := mustRun(t, "artifacts", "list", "basic", "--db", db); after != before {
		t.Error("--dry-run saved something")
	}
}

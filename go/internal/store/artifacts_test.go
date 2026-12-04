package store

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

func newArtifact(d plan.Document, kind plan.ArtifactKind, target string, tasks ...string) plan.Artifact {
	return plan.Artifact{ID: plan.NewID(), PlanID: d.Plan.ID, Title: target, Kind: kind, Target: target, TaskIDs: append([]string{}, tasks...)}
}

func artifactSlugs(d plan.Document) []string {
	var out []string
	for _, a := range d.Artifacts {
		out = append(out, a.Slug)
	}
	return out
}

func without(d plan.Document, slug string) plan.Document {
	d.Artifacts = slices.DeleteFunc(slices.Clone(d.Artifacts), func(a plan.Artifact) bool { return a.Slug == slug })
	return d
}

// TestArtifactNumbers gives new artifacts their kind's next number, and never one a deleted artifact had.
func TestArtifactNumbers(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	d := basic(t)
	d.Artifacts = []plan.Artifact{
		newArtifact(d, plan.ArtifactNote, "notes/a.md"), newArtifact(d, plan.ArtifactNote, "notes/b.md"),
		newArtifact(d, plan.ArtifactMock, "https://x.com/m"),
	}
	d = save(t, s, d).Doc
	if got, want := artifactSlugs(d), []string{"mock-1", "note-1", "note-2"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	d = save(t, s, without(d, "note-2")).Doc
	d.Artifacts = append(d.Artifacts, newArtifact(d, plan.ArtifactNote, "notes/c.md"))
	d = save(t, s, d).Doc
	if got, want := artifactSlugs(d), []string{"mock-1", "note-1", "note-3"}; !slices.Equal(got, want) {
		t.Fatalf("after deleting note-2: got %v, want %v", got, want)
	}

	// Deleted and added in one command: the old label still isn't given to another file.
	d = without(d, "note-3")
	d.Artifacts = append(d.Artifacts, newArtifact(d, plan.ArtifactNote, "notes/d.md"))
	d = save(t, s, d).Doc
	if got, want := artifactSlugs(d), []string{"mock-1", "note-1", "note-4"}; !slices.Equal(got, want) {
		t.Fatalf("swapped in one save: got %v, want %v", got, want)
	}
}

// TestArtifactRenumber: the kind is fixed, and two artifacts may trade numbers.
func TestArtifactRenumber(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	d := basic(t)
	d.Artifacts = []plan.Artifact{newArtifact(d, plan.ArtifactNote, "notes/a.md"), newArtifact(d, plan.ArtifactNote, "notes/b.md")}
	d = save(t, s, d).Doc
	c := clone(d)
	c.Artifacts = slices.Clone(d.Artifacts)
	c.Artifacts[0].Slug, c.Artifacts[0].Kind = "mock-1", plan.ArtifactMock
	if _, err := s.Save(context.Background(), c); err == nil || !strings.Contains(err.Error(), "artifact note-1: its kind can't change") {
		t.Errorf("new kind: got %v", err)
	}
	c.Artifacts = slices.Clone(d.Artifacts)
	c.Artifacts[0].Slug, c.Artifacts[1].Slug = "note-2", "note-1"
	got := save(t, s, c).Doc
	if got.Artifacts[0].ID != d.Artifacts[1].ID || got.Artifacts[0].Target != "notes/b.md" {
		t.Errorf("numbers not traded: %+v", got.Artifacts)
	}
}

// TestArtifactUpdates trades two artifacts' files, and changes which tasks one is tied to.
func TestArtifactUpdates(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := basic(t)
	t1, t2 := task(d, "1.1").ID, task(d, "1.2").ID
	d.Artifacts = []plan.Artifact{newArtifact(d, plan.ArtifactNote, "notes/a.md", t1), newArtifact(d, plan.ArtifactNote, "notes/b.md")}
	d = save(t, s, d).Doc
	a, b := d.Artifacts[0].ID, d.Artifacts[1].ID
	if save(t, s, d).Changed {
		t.Error("saving it again changed something")
	}

	tick()
	d.Artifacts[0].Target, d.Artifacts[1].Target = "notes/b.md", "notes/a.md"
	d = save(t, s, d).Doc
	if d.Artifacts[0].Target != "notes/b.md" || d.Artifacts[1].Target != "notes/a.md" {
		t.Fatalf("targets not traded: %+v", d.Artifacts)
	}

	was := updatedAt(t, s, "artifacts", a)
	wasB := updatedAt(t, s, "artifacts", b)
	tick()
	d.Artifacts[0].TaskIDs = []string{t2, t1}
	d = save(t, s, d).Doc
	if got := d.Artifacts[0].TaskIDs; !slices.Equal(got, []string{t1, t2}) {
		t.Errorf("tasks: got %v, want plan order %v", got, []string{t1, t2})
	}
	if updatedAt(t, s, "artifacts", a) == was || updatedAt(t, s, "artifacts", b) != wasB {
		t.Error("adding a task should move that artifact's updated_at, and no other's")
	}

	// Dropping a task unties it, and keeps the artifact.
	d.Tasks = slicesDelete(d.Tasks, "1.1")
	d = save(t, s, d).Doc
	if got := d.Artifacts[0].TaskIDs; !slices.Equal(got, []string{t2}) {
		t.Errorf("after dropping 1.1: tasks %v, want %v", got, []string{t2})
	}
	if n := count(t, s, "artifact_tasks"); n != 1 {
		t.Errorf("%d ties stored, want 1", n)
	}
}

// TestArtifactsReimport saves the same markdown converted twice, with new IDs: the stored ones are kept.
func TestArtifactsReimport(t *testing.T) {
	s, _ := openTemp(t)
	fakeClock(s)
	d := basic(t)
	d.Artifacts = []plan.Artifact{newArtifact(d, plan.ArtifactNote, "notes/a.md", task(d, "1.1").ID)}
	d.Artifacts[0].Slug = "note-7" // a label read from markdown is kept
	stored := save(t, s, d).Doc
	again := clone(stored)
	again.Artifacts = slices.Clone(again.Artifacts)
	again.Artifacts[0].ID = plan.NewID()
	r := save(t, s, again)
	if r.Changed || !reflect.DeepEqual(r.Doc, stored) {
		t.Errorf("re-import changed the plan:\n got %+v\nwant %+v", r.Doc.Artifacts, stored.Artifacts)
	}
}

// TestArtifactHistory rebuilds a plan's artifacts as of each change, and deletes them with the plan.
func TestArtifactHistory(t *testing.T) {
	s, _ := openTemp(t)
	tick := fakeClock(s)
	d := basic(t)
	first := save(t, s, d).Doc
	tick()
	d = clone(first)
	d.Artifacts = []plan.Artifact{newArtifact(d, plan.ArtifactNote, "notes/a.md", task(d, "1.1").ID)}
	second := save(t, s, d).Doc
	tick()
	third := save(t, s, without(second, "note-1")).Doc

	changes, _ := changeList(t, s, first.Plan.ID)
	if len(changes) < 3 {
		t.Fatalf("%d changes, want at least 3", len(changes))
	}
	for i, want := range []plan.Document{first, second, third} {
		c := changes[len(changes)-3+i]
		if got := asOf(t, s, first.Plan.ID, c.ID); !reflect.DeepEqual(got, want) {
			t.Errorf("as of change %d:\n got %+v\nwant %+v", i, got.Artifacts, want.Artifacts)
		}
	}

	save(t, s, second)
	if _, err := s.Delete(context.Background(), first.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if a, n := count(t, s, "artifacts"), count(t, s, "artifact_tasks"); a != 0 || n != 0 {
		t.Errorf("%d artifacts and %d ties left after deleting the plan", a, n)
	}
}

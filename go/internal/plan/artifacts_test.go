package plan

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckTarget(t *testing.T) {
	for _, ok := range []string{
		"notes/x.md", "../docs/design.md", "x.md", "https://claude.ai/artifact/XNG", "http://localhost:8010/x?a=b#c",
		"https://en.wikipedia.org/wiki/Foo_%28bar%29", "notes/naïve-café.md", "notes/..x.md",
	} {
		if msg := CheckTarget(ok); msg != "" {
			t.Errorf("%q: %s", ok, msg)
		}
	}
	for bad, want := range map[string]string{
		"":                              "is empty",
		"/etc/passwd":                   "absolute",
		"~/notes/x.md":                  "absolute",
		"javascript:alert%281%29":       "must be a file's path or an http(s) URL",
		"JavaScript:alert%281%29":       "must be a file's path or an http(s) URL",
		"file:///etc/passwd":            "must be a file's path or an http(s) URL",
		"C:/x.md":                       "must be a file's path or an http(s) URL",
		"https://":                      "isn't a valid URL",
		"https://me:secret@example.com": "user name or password",
		"notes/my note.md":              "break a markdown link; rename",
		"notes/x(1).md":                 "break a markdown link; rename",
		"https://x.com/a(b)":            "percent-encode",
		"notes/x\n.md":                  "break a markdown link",
		"notes\\x.md":                   "break a markdown link",
		"notes/x.md#part":               "# or ?",
		"notes/../x.md":                 "write it as x.md",
		"./notes/x.md":                  "write it as notes/x.md",
		"notes/":                        "write it as notes",
		"..":                            "clean path",
		"../..":                         "clean path",
	} {
		if msg := CheckTarget(bad); !strings.Contains(msg, want) {
			t.Errorf("%q: got %q, want %q", bad, msg, want)
		}
	}
}

func TestArtifactLabels(t *testing.T) {
	for slug, label := range map[string]string{"note-1": "Note 1", "task_doc-12": "Task doc 12", "link-3": "Link 3"} {
		if got := (Artifact{Slug: slug}).Label(); got != label {
			t.Errorf("label of %s: got %q, want %q", slug, got, label)
		}
		if got, _, ok := ArtifactSlug(label); !ok || got != slug {
			t.Errorf("slug of %q: got %q, %v; want %s", label, got, ok, slug)
		}
	}
	for _, bad := range []string{"", "Note", "note 1", "Note 0", "Note 01", "Task 1", "Note 1 ", "See Note 1"} {
		if got, _, ok := ArtifactSlug(bad); ok {
			t.Errorf("%q read as label %s", bad, got)
		}
	}
	for target, kind := range map[string]ArtifactKind{
		"notes/x.md": ArtifactNote, "tasks/x.md": ArtifactTaskDoc, "https://x.com/notes/": ArtifactLink, "../docs/x.md": "", "x.md": "",
	} {
		if got := KindOfTarget(target); got != kind {
			t.Errorf("kind of %s: got %q, want %q", target, got, kind)
		}
	}
}

func TestValidateArtifacts(t *testing.T) {
	cases := map[string]struct {
		edit func(*Document)
		want string
	}{
		"plan_id":             {func(d *Document) { d.Artifacts[0].PlanID = d.Tasks[0].ID }, "is not the plan's id"},
		"dup id across lists": {func(d *Document) { d.Artifacts[0].ID = d.Links[0].ID }, "already used"},
		"kind":                {func(d *Document) { d.Artifacts[0].Kind = "picture" }, `unknown kind "picture"`},
		"slug of other kind":  {func(d *Document) { d.Artifacts[0].Slug = "note-1" }, "slug isn't mock-<number>"},
		"duplicate slug":      {func(d *Document) { d.Artifacts = append(d.Artifacts, d.Artifacts[0]) }, `duplicate artifact slug "mock-1"`},
		"no title":            {func(d *Document) { d.Artifacts[0].Title = " " }, "title is empty"},
		"title line break":    {func(d *Document) { d.Artifacts[0].Title = "a\nb" }, "title has a line break"},
		"bad target":          {func(d *Document) { d.Artifacts[0].Target = "/x" }, `target "/x" is an absolute path`},
		"same target twice":   {func(d *Document) { d.Artifacts[0].Target = d.Artifacts[1].Target }, "is already artifact 0"},
		"task elsewhere":      {func(d *Document) { d.Artifacts[0].TaskIDs = []string{d.Plan.ID} }, "is not a task in this document"},
		"task twice":          {func(d *Document) { d.Artifacts[0].TaskIDs = []string{d.Tasks[0].ID, d.Tasks[0].ID} }, "appears twice"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := withRefs(t)
			if err := d.Validate(); err != nil {
				t.Fatal(err)
			}
			c.edit(&d)
			var ve *ValidationError
			if err := d.Validate(); !errors.As(err, &ve) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
	// Several new artifacts may have no slug yet.
	d := withRefs(t)
	d.Artifacts[0].Slug, d.Artifacts[1].Slug = "", ""
	if err := d.Validate(); err != nil {
		t.Error(err)
	}
}

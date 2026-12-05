package plan

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
)

// withRefs returns a valid document with blockers and links: testdata/plans/blockers-links.json.
func withRefs(t *testing.T) Document {
	t.Helper()
	b, err := os.ReadFile("../../testdata/plans/blockers-links.json")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestValidateBlockersAndLinks(t *testing.T) {
	const elsewhere = "00000000-0000-7000-8000-0000000000f9" // an ID in some other plan
	cases := map[string]struct {
		edit func(*Document)
		want string
	}{
		"blocker task not in document": {func(d *Document) { d.Blockers[0].TaskID = elsewhere }, "task_id \"" + elsewhere + "\" is not a task in this document"},
		"blocker plan_id":              {func(d *Document) { d.Blockers[0].PlanID = elsewhere }, "is not the plan's id"},
		"dup id across lists":          {func(d *Document) { d.Links[0].ID = d.Blockers[0].ID }, "already used"},
		"blocker kind":                 {func(d *Document) { d.Blockers[1].Kind = "waiting" }, "unknown kind \"waiting\""},
		"task blocker without target":  {func(d *Document) { d.Blockers[0].BlockingTaskID = "" }, "needs blocking_task_id"},
		"blocking id not uuidv7":       {func(d *Document) { d.Blockers[0].BlockingTaskID = "2.1" }, "blocking_task_id \"2.1\" is not a lowercase UUIDv7"},
		"waits on itself":              {func(d *Document) { d.Blockers[0].BlockingTaskID = d.Blockers[0].TaskID }, "can't wait on itself"},
		"user blocker without title":   {func(d *Document) { d.Blockers[1].Title = " " }, "a user_action blocker needs a title"},
		"external without title":       {func(d *Document) { d.Blockers[4].Title = "" }, "an external blocker needs a title"},
		"action with a blocking task":  {func(d *Document) { d.Blockers[1].BlockingTaskID = NullID(d.Tasks[0].ID) }, "only a task blocker has blocking_task_id"},
		"ref on a user blocker":        {func(d *Document) { d.Blockers[1].BlockingTaskRef = str("plan-b:1.1") }, "only a task blocker has blocking_task_ref"},
		"date without day":             {func(d *Document) { d.Blockers[3].NotBefore = nil }, "needs not_before"},
		"date not a day":               {func(d *Document) { d.Blockers[3].NotBefore = str("2026-02-30") }, "is not a day written YYYY-MM-DD"},
		"not_before on a user blocker": {func(d *Document) { d.Blockers[1].NotBefore = str("2026-12-01") }, "only a date blocker has not_before"},
		"outcome without resolved_at":  {func(d *Document) { d.Blockers[4].ResolvedAt = nil }, "outcome is set but resolved_at isn't"},
		"resolved_at not a timestamp":  {func(d *Document) { d.Blockers[4].ResolvedAt = str("2026-11-30") }, "not an RFC 3339 UTC timestamp"},
		"resolved_at no such day":      {func(d *Document) { d.Blockers[4].ResolvedAt = str("2026-02-30T18:00:00Z") }, "not an RFC 3339 UTC timestamp"},
		"title line break":             {func(d *Document) { d.Blockers[1].Title = "a\nb" }, "title has a line break"},
		"outcome line break":           {func(d *Document) { d.Blockers[4].Outcome = str("a\nb") }, "outcome has a line break"},
		"loop": {func(d *Document) {
			b := d.Blockers[0]
			b.ID, b.Slug, b.TaskID, b.BlockingTaskID = NewID(), "blocker-9", NullID(d.Tasks[0].ID), NullID(d.Tasks[1].ID)
			d.Blockers = append(d.Blockers, b)
		}, "a blocker would close a loop: blockers-links:1.1 → blockers-links:1.2 → blockers-links:1.1"},
		"action on a task": {func(d *Document) { d.Blockers[1].TaskID = NullID(d.Tasks[0].ID) }, ""},
		"number taken twice": {func(d *Document) {
			b := d.Blockers[1]
			b.ID = NewID()
			d.Blockers = append(d.Blockers, b)
		}, "B1"},
		"not a number":                   {func(d *Document) { d.Blockers[1].Slug = "B01" }, "B01"},
		"steps with a heading":           {func(d *Document) { d.Blockers[1].Body = str("## Links") }, "heading"},
		"steps on a date":                {func(d *Document) { d.Blockers[3].Body = str("x") }, "only a blocker that waits on the user has body"},
		"wait on nothing":                {func(d *Document) { d.Waits[0].BlockingBlockerID = "" }, "wait 0"},
		"wait of nothing":                {func(d *Document) { d.Waits[0].TaskID = "" }, "wait 0"},
		"wait of both":                   {func(d *Document) { d.Waits[0].BlockerID = NullID(d.Blockers[1].ID) }, "wait 0"},
		"task waits on a task":           {func(d *Document) { d.Waits[0].BlockingBlockerID, d.Waits[0].BlockingTaskID = "", NullID(d.Tasks[0].ID) }, "wait 0"},
		"loop through an action":         {func(d *Document) { d.Waits[1].BlockingTaskID = d.Waits[0].TaskID }, "a blocker would close a loop: blockers-links:1.2 → blockers-links:B1 → blockers-links:1.2"},
		"link from task not in document": {func(d *Document) { d.Links[2].FromTaskID = elsewhere }, "from_task_id \"" + elsewhere + "\" is not a task in this document"},
		"link kind":                      {func(d *Document) { d.Links[0].Kind = "moved_to" }, "unknown kind \"moved_to\""},
		"orphan without text":            {func(d *Document) { d.Links[0].ToRef = str("") }, "an orphan link needs to_ref"},
		"orphan with a target":           {func(d *Document) { d.Links[0].ToPlanID = elsewhere }, "an orphan link has no to_plan_id"},
		"stored link without plan":       {func(d *Document) { d.Links[1].ToPlanID = "" }, "a link needs to_plan_id"},
		"to_plan_id not uuidv7":          {func(d *Document) { d.Links[1].ToPlanID = "plan-b" }, "to_plan_id \"plan-b\" is not a lowercase UUIDv7"},
		"own task, other plan":           {func(d *Document) { d.Links[2].ToPlanID = elsewhere }, "is a task in this plan, but to_plan_id"},
		"this plan, missing task":        {func(d *Document) { d.Links[2].ToTaskID = elsewhere }, "is not a task in this document, but to_plan_id is this plan"},
		"plan links to itself":           {func(d *Document) { d.Links[1].ToPlanID = NullID(d.Plan.ID) }, "a plan can't link to itself"},
		"task links to itself":           {func(d *Document) { d.Links[2].ToTaskID = d.Links[2].FromTaskID }, "a task can't link to itself"},
		"to_ref line break":              {func(d *Document) { d.Links[0].ToRef = str("a\nb") }, "to_ref has a line break"},
	}
	for name, tc := range cases {
		d := withRefs(t)
		tc.edit(&d)
		err := d.Validate()
		var ve *ValidationError
		if !errors.As(err, &ve) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error containing %q", name, err, tc.want)
		}
	}
}

func TestValidBlockersAndLinks(t *testing.T) {
	d := withRefs(t)
	// A resolved blocker doesn't wait, so it closes no loop.
	b := d.Blockers[0]
	b.ID, b.Slug, b.TaskID, b.BlockingTaskID = NewID(), "blocker-9", NullID(d.Tasks[0].ID), NullID(d.Tasks[1].ID)
	b.ResolvedAt = str("2026-11-30T18:00:00Z")
	d.Blockers = append(d.Blockers, b)
	// A target in another plan is only checked to be an ID; the store checks it exists.
	d.Links[1].ToTaskID = "00000000-0000-7000-8000-0000000000f3"
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeBlockersAndLinksOptional(t *testing.T) {
	in := `{"plan": {"id": "00000000-0000-7000-8000-000000000001", "slug": "a", "title": "A",
		"objective": null, "created_at": null}, "phases": [], "tasks": []}`
	d, err := Decode(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := Encode(&out, d); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"blockers": []`, `"links": []`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %s in:\n%s", want, out.String())
		}
	}
	// The display ref is optional on input and left out of the output when unset.
	if strings.Contains(out.String(), "blocking_task_ref") {
		t.Error("blocking_task_ref written when unset")
	}
}

func TestRenameOldFields(t *testing.T) {
	in := `{"cleared_at": null, "cleared_at":"x", "title": "the \"cleared_at\": field", "kind": "cleared_at"}`
	want := `{"resolved_at": null, "resolved_at":"x", "title": "the \"cleared_at\": field", "kind": "cleared_at"}`
	if got := string(RenameOldFields([]byte(in))); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// TestUnfit: a user blocker's text can't end its markdown entry early, or run on past it.
func TestUnfit(t *testing.T) {
	for text, want := range map[string]string{
		"Fine.\n\n#### Deep heading":         "",
		"```\ncode\n```":                     "",
		"### Heading":                        "has a heading",
		"###\tTabbed":                        "has a heading",
		"See:\n```go\nx := 1":                "isn't closed",
		"**Relevant files**: a.go":           "relevant_files",
		"~~~\n### not a heading\n~~~\nDone.": "",
		"````\n```\n````":                    "", // a longer fence holds a shorter one
		"````\n```\n### in the code":         "isn't closed",
		"```\ncode\n```go":                   "isn't closed", // a fence with an info string opens, it doesn't close
		"~~~~~\nx\n~~~~~~":                   "",
	} {
		if got := unfit(text); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("unfit(%q) = %q, want %q", text, got, want)
		}
	}
}

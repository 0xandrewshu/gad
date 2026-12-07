package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
)

// TestRequestsCommands: create, list, get and cancel, with refs by slug and number, and what's refused.
func TestRequestsCommands(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	u.run("setup", "plans", "create", `{"title":"Q","slug":"q"}`)
	one := func(args ...string) store.Request {
		t.Helper()
		return outputOf[struct{ Request store.Request }](t, "request.v1.json", u.run("user", args...)).Request
	}
	list := func(args ...string) []store.Request {
		t.Helper()
		return outputOf[struct{ Requests []store.Request }](t, "requests.v1.json", u.run("reader", append([]string{"requests", "list"}, args...)...)).Requests
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("before any: %+v", got)
	}
	r := one("requests", "create", `{"kind": "spin_off", "plans": ["p"], "tasks": ["1.3", "p:1.4"], "new_title": "Later", "body": "*Why*"}`)
	if r.Slug != "1" || r.Status != store.RequestQueued || r.Actor == "" || r.Session == nil || *r.Session != "user" ||
		r.Body == nil || !strings.Contains(*r.Body, store.SpinOffLabel+"1.3, 1.4") || r.Title != "Spin off: Later" {
		t.Errorf("created %+v", r)
	}
	for in, want := range map[string]string{
		`{"kind": "close", "plans": ["p"]}`:                      "open request already, number 1",
		`{"kind": "close", "plans": ["nope"]}`:                   "plan not found: nope",
		`{"kind": "close", "plans": []}`:                         "close needs a plan",
		`{"kind": "shelve", "plans": ["q"]}`:                     `kind "shelve"`,
		`{"kind": "close", "plans": ["q"], "x": 1}`:              "x",
		`{"kind": "spin_off", "plans": ["q"], "tasks": ["9.9"]}`: "task not found: q:9.9",
	} {
		if code, out, errOut := u.try("user", "requests", "create", in); code != ExitError || out != "" || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d, %s%s\nwant %q", in, code, out, errOut, want)
		}
	}
	two := one("requests", "create", `{"kind": "archive", "plans": ["q"], "check_only": true}`)
	if two.Slug != "2" || !two.CheckOnly {
		t.Errorf("second: %+v", two)
	}
	if got := list("p"); len(got) != 1 || got[0].Slug != "1" {
		t.Errorf("list p: %+v", got)
	}
	if got := one("requests", "get", "2"); got.ID != two.ID {
		t.Errorf("get 2: %+v", got)
	}
	if got := one("requests", "cancel", "1"); got.Status != store.RequestCancelled || got.FinishedAt == nil {
		t.Errorf("cancelled: %+v", got)
	}
	if code, _, errOut := u.try("user", "requests", "cancel", "1"); code != ExitError || !strings.Contains(errOut, "cancelled already") {
		t.Errorf("cancel twice: %d %s", code, errOut)
	}
	if got := list("--open"); len(got) != 1 || got[0].Slug != "2" {
		t.Errorf("open: %+v", got)
	}
	// A request outlives its plan.
	u.run("user", "plans", "delete", "q")
	if got := one("requests", "get", "2"); got.Plans[0].PlanSlug != "q" {
		t.Errorf("after q was deleted: %+v", got)
	}
}

// TestRequestInWords: gad requests create with only a body makes a general request about no plan; an action's first word
// gives the kind.
func TestRequestInWords(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	var r struct{ Request store.Request }
	out := mustRun(t, "requests", "create", `{"body": "Why does 1.2 wait on 1.1?"}`, "--db", db)
	checkSchema(t, "request.v1.json", out)
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Request.Kind != store.RequestGeneral || r.Request.Title != "Why does 1.2 wait on 1.1?" || len(r.Request.Plans) != 0 || r.Request.Action != nil {
		t.Errorf("only a body: %+v", r.Request)
	}
	out = mustRun(t, "requests", "create", `{"action": "Update the plan", "body": "Mark 1.1 done.", "plans": ["basic"]}`, "--db", db)
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Request.Kind != store.RequestUpdate || r.Request.Title != "Update the plan" || len(r.Request.Plans) != 1 {
		t.Errorf("an update: %+v", r.Request)
	}
	if got := runErr(t, "", "requests", "create", `{"action": "Archive"}`, "--db", db); !strings.Contains(got, "archive needs a plan") {
		t.Errorf("an archive of nothing: %s", got)
	}

	// Folders for its agent to read, stored as given when absolute; one that isn't there is refused.
	dir := t.TempDir()
	out = mustRun(t, "requests", "create", `{"body": "What repos are in it?", "folders": ["`+dir+`/"]}`, "--db", db)
	checkSchema(t, "request.v1.json", out)
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Request.Folders) != 1 || r.Request.Folders[0] != dir {
		t.Errorf("folders %q, want [%s]", r.Request.Folders, dir)
	}
	if got := runErr(t, "", "requests", "create", `{"body": "x", "folders": ["`+dir+`/gone"]}`, "--db", db); !strings.Contains(got, "no such folder on this machine") {
		t.Errorf("a folder that isn't there: %s", got)
	}
	if got := runErr(t, "", "requests", "create", `{"body": "x", "folders": ["co"]}`, "--db", db); !strings.Contains(got, "want an absolute path") {
		t.Errorf("a relative folder: %s", got)
	}
}

// TestRequestBlockerCommands: gad blockers create files a question on a request, numbered within it, and gad requests get
// shows it; a comment on it has no plan.
func TestRequestBlockerCommands(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	mustRun(t, "requests", "create", `{"body": "Why does 1.2 wait on 1.1?"}`, "--db", db)
	out := mustRun(t, "blockers", "create", `{"blockers": [
		{"request_id": "r1", "kind": "user_question", "title": "Which 1.2?", "body": "- A: This plan's\n- B: Another"},
		{"request_id": "1", "kind": "user_action", "title": "Push the branch"}]}`, "--db", db)
	checkSchema(t, "request.v1.json", out)
	var r struct{ Request store.Request }
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if bs := r.Request.Blockers; len(bs) != 2 || bs[0].Slug != "B1" || bs[1].Slug != "B2" || bs[1].Kind != "user_action" || bs[0].State != store.RequestBlockerOpen {
		t.Fatalf("blockers: %+v", bs)
	}
	said := mustRun(t, "comments", "create", `{"blocker_id": "`+r.Request.Blockers[0].ID+`", "body": "A, I think."}`, "--db", db)
	checkSchema(t, "comment.v1.json", said) // plan_id null, not ""
	c := commentsOf(t, said)[0]
	if c.PlanID != "" || string(c.BlockerID) != r.Request.Blockers[0].ID || !strings.Contains(said, `"plan_id": null`) {
		t.Errorf("comment: %s", said)
	}
	// What delete prints, with plan_id null, restores it.
	deleted := mustRun(t, "comments", "delete", c.ID, "--db", db)
	if back := commentsOf(t, mustRun(t, "comments", "create", deleted, "--db", db)); len(back) != 1 || back[0].ID != c.ID || back[0].PlanID != "" {
		t.Errorf("restored: %+v", back)
	}
	checkSchema(t, "request.v1.json", mustRun(t, "requests", "get", "1", "--db", db))
	mustRun(t, "requests", "create", `{"body": "Another."}`, "--db", db)
	for in, want := range map[string]string{
		`{"request_id": "9", "kind": "user_question", "title": "x"}`:                                            "request not found: 9",
		`{"request_id": "1", "kind": "external", "title": "x"}`:                                                 "a request's blocker is a user_question or a user_action",
		`{"request_id": "1", "kind": "user_question", "title": "x", "holds": ["basic:1.1"]}`:                    `unknown field "holds"`,
		`{"blockers": [{"request_id": "1", "kind": "user_question", "title": "x"}, {"kind": "user_question"}]}`: "request_id is required in each",
		// The output is one request, so a batch is too.
		`{"blockers": [{"request_id": "1", "kind": "user_action", "title": "x"}, {"request_id": "r2", "kind": "user_action", "title": "y"}]}`: "request r2 isn't request 1",
	} {
		if got := runErr(t, "", "blockers", "create", in, "--db", db); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %q", in, got, want)
		}
	}
}

// TestRequestArtifactCommands: a request's notes and links are numbered within it, and a note's text is read back by its
// short name, r1:note-1.
func TestRequestArtifactCommands(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	mustRun(t, "requests", "create", `{"body": "Explain the schema."}`, "--db", db)
	out := mustRun(t, "artifacts", "create", `{"artifacts": [
		{"request_id": "r1", "kind": "note", "title": "What changes, plan by plan", "text": "# basic\n\nNothing."},
		{"request_id": "1", "kind": "link", "title": "The design", "target": "https://claude.ai/design/x"},
		{"request_id": "1", "kind": "note", "title": "The schema", "text": "Tables."}]}`, "--db", db)
	checkSchema(t, "request.v1.json", out)
	var r struct{ Request store.Request }
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, a := range r.Request.Artifacts {
		labels = append(labels, a.Label)
	}
	if strings.Join(labels, ", ") != "Note 1, Link 1, Note 2" || !r.Request.Artifacts[0].HasText || r.Request.Artifacts[1].HasText {
		t.Errorf("artifacts: %+v", r.Request.Artifacts)
	}
	mustRun(t, "requests", "create", `{"body": "Another."}`, "--db", db)
	got := mustRun(t, "artifacts", "get", "r1:note-1", "--text", "--db", db)
	checkSchema(t, "request-artifact.v1.json", got)
	if !strings.Contains(got, `"text": "# basic\n\nNothing."`) || !strings.Contains(got, `"label": "Note 1"`) {
		t.Errorf("get --text:\n%s", got)
	}
	if got := mustRun(t, "artifacts", "get", "r1:Link 1", "--db", db); !strings.Contains(got, `"target": "https://claude.ai/design/x"`) || strings.Contains(got, `"text"`) {
		t.Errorf("get by label:\n%s", got)
	}
	for in, want := range map[string]string{
		`{"request_id": "1", "kind": "mock", "title": "x"}`:                                                                                               "a request's artifact is a note or a link",
		`{"request_id": "1", "kind": "link", "title": "x", "target": "notes/x.md"}`:                                                                       "http(s) URL",
		`{"request_id": "1", "kind": "note", "title": "x"}`:                                                                                               "a note needs its text",
		`{"request_id": "1", "kind": "note", "title": "", "text": "x"}`:                                                                                   "title is required",
		`{"request_id": "7", "kind": "note", "title": "x", "text": "x"}`:                                                                                  "request not found: 7",
		`{"artifacts": [{"request_id": "1", "kind": "note", "title": "x", "text": "x"}, {"request_id": "2", "kind": "note", "title": "y", "text": "y"}]}`: "request 2 isn't request 1",
	} {
		if got := runErr(t, "", "artifacts", "create", in, "--db", db); !strings.Contains(got, want) {
			t.Errorf("%s: %s, want %q", in, got, want)
		}
	}
	if got := runErr(t, "", "artifacts", "get", "r1:note-9", "--db", db); !strings.Contains(got, "request 1 has no artifact note-9") {
		t.Errorf("no such artifact: %s", got)
	} // A plan called r1 with a note-1 of its own doesn't take the reference over.
	mustRun(t, "plans", "create", "--db", db, `{"title": "R1", "slug": "r1"}`)
	mustRun(t, "artifacts", "create", `{"plan_id": "r1", "title": "The plan's", "target": "notes/x.md"}`, "--db", db)
	if got := mustRun(t, "artifacts", "get", "r1:note-1", "--db", db); !strings.Contains(got, `"title": "What changes, plan by plan"`) {
		t.Errorf("with a plan r1:\n%s", got)
	}
}

// TestReadableByFolderName: an update of a plan first stored before its repo had a remote, so under
// the folder name, isn't refused in that repo's checkout.
func TestReadableByFolderName(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	d := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: "p", Title: "P", Status: plan.PlanActive}}
	if _, err := st.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, func(tx *store.Tx) error { return tx.SetPlanOrigin(ctx, d.Plan.ID, "shop", "", "") }); err != nil {
		t.Fatal(err)
	}
	env := Env{
		Getwd: func() (string, error) { return "/code/shop", nil },
		Repo:  func(string) gitrepo.Repo { return gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop"} },
	}
	if err := st.View(ctx, func(tx *store.Tx) error { return env.readable(ctx, tx, store.RequestUpdate, d.Plan.ID) }); err != nil {
		t.Errorf("refused: %v", err)
	}
}

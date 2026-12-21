package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/plan"
	"gad/schema"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// TestChangesList writes a plan through each write path (create, tasks update, sync push, delete),
// then checks gad changes list records one change per command with its actor, matches
// schema/changes.v1.json, and plans get --as-of rebuilds each version.
func TestChangesList(t *testing.T) {
	t.Parallel()
	db, md := synced(t) // plans create, then sync pull (which writes nothing to the database)
	mustRun(t, "tasks", "update", task11ID, `{"status": "in_progress"}`, "--db", db, "--actor", "alice")

	// $GAD_ACTOR is the default actor.
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, NewID: plan.NewID,
		Getenv: func(k string) string { return map[string]string{"GAD_ACTOR": "bob", "GAD_SESSION": "human"}[k] },
	}
	if code := Run(env, []string{"tasks", "update", task12ID, `{"priority": "low"}`, "--db", db}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	editFile(t, md, "| 2B.1 | Handle a \\| pipe |", "| 2B.1 | Pushed |")
	mustRun(t, "sync", "push", md, "--db", db, "--actor", "carol")
	beforeDelete := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	mustRun(t, "plans", "delete", basicID, "--db", db)

	listOut := mustRun(t, "changes", "list", basicID, "--db", db)
	sch, err := schema.Compile("changes.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	inst, _ := jsonschema.UnmarshalJSON(strings.NewReader(listOut))
	if err := sch.Validate(inst); err != nil {
		t.Fatalf("changes list doesn't match schema/changes.v1.json: %v\n%s", err, listOut)
	}
	var list ChangeList
	if err := json.Unmarshal([]byte(listOut), &list); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range list.Changes {
		got = append(got, c.Command+" by "+c.Actor)
	}
	want := []string{"plans create by unknown", "tasks update by alice", "tasks update by bob", "sync push by carol", "plans delete by unknown"}
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("changes:\n got %v\nwant %v", got, want)
	}

	// As of the push, the plan is as get printed it just before the delete.
	asOf := mustRun(t, "plans", "get", "--json", basicID, "--db", db, "--as-of", list.Changes[3].ID)
	if asOf != beforeDelete {
		t.Errorf("as of the push:\n%s\nwant\n%s", asOf, beforeDelete)
	}
	// As of the first update, 1.1 is in progress and 1.2 still medium.
	var v plan.Document
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", basicID, "--db", db, "--as-of", list.Changes[1].ID)), &v); err != nil {
		t.Fatal(err)
	}
	for _, tk := range v.Tasks {
		if tk.ID == task11ID && tk.Status != plan.StatusInProgress || tk.ID == task12ID && tk.Priority != plan.PriorityMedium {
			t.Errorf("as of alice's update: %+v", tk)
		}
	}
	// render --as-of prints that plan as markdown: what get --as-of piped to render prints.
	rendered := mustRun(t, "plans", "render", basicID, "--db", db, "--as-of", list.Changes[1].ID)
	want2 := mustRunIn(t, mustRun(t, "plans", "get", "--json", basicID, "--db", db, "--as-of", list.Changes[1].ID), "plans", "render")
	if rendered != want2 || !strings.Contains(rendered, "In Progress") {
		t.Errorf("render as of alice's update:\n%s\nwant\n%s", rendered, want2)
	}
	// As of the delete there's no plan; an unknown change is an error.
	for _, c := range []string{list.Changes[4].ID, plan.NewID()} {
		for _, verb := range [][]string{{"get", "--json"}, {"render"}} {
			args := append(append([]string{"plans"}, verb...), basicID, "--db", db, "--as-of", c)
			if code, _, stderr := runWith("", args...); code != ExitError || !strings.Contains(stderr, "not found") {
				t.Errorf("%v as of %s: exit %d %q", verb, c, code, stderr)
			}
		}
	}
	// A plan with no history.
	if code, _, stderr := runWith("", "changes", "list", plan.NewID(), "--db", filepath.Join(t.TempDir(), "none.db")); code != ExitError || !strings.Contains(stderr, "not found") {
		t.Errorf("no db: exit %d %q", code, stderr)
	}
}

// TestChangesListProvenance: changes list prints where each change
// was made, matches the schema, and filters by session, agent, host and user; --session with no
// plan lists that session's changes in every plan.
func TestChangesListProvenance(t *testing.T) {
	t.Parallel()
	db := filepath.Join(t.TempDir(), "gad.db")
	home := t.TempDir()
	write := func(session, agent string, args ...string) string {
		t.Helper()
		env, out, errb := provEnv(map[string]string{"GAD_SESSION": session, "AI_AGENT": agent, "USER": "me", "HOME": home}, home)
		if code := Run(env, append(args, "--db", db)); code != ExitOK {
			t.Fatalf("%v: exit %d: %s", args, code, errb)
		}
		return out.String()
	}
	var a, b plan.Document
	if err := json.Unmarshal([]byte(write("s-one", "bot", "plans", "create", `{"title": "One"}`)), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(write("s-two", "other", "plans", "create", `{"title": "Two"}`)), &b); err != nil {
		t.Fatal(err)
	}
	write("s-two", "other", "plans", "update", a.Plan.ID, `{"title": "One, edited"}`)

	list := func(args ...string) ChangeList {
		t.Helper()
		out := mustRun(t, append([]string{"changes", "list", "--db", db}, args...)...)
		checkSchema(t, "changes.v1.json", out)
		var l ChangeList
		if err := json.Unmarshal([]byte(out), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	all := list(a.Plan.ID)
	if len(all.Changes) != 2 {
		t.Fatalf("plan One: %d changes, want 2", len(all.Changes))
	}
	c := all.Changes[0]
	if c.Session == nil || *c.Session != "s-one" || c.Agent == nil || *c.Agent != "bot" || c.Host == nil || *c.Host != "testhost" ||
		c.User == nil || *c.User != "me" || c.Cwd == nil || *c.Cwd != "~/code/gad" {
		t.Errorf("first change: %+v", c)
	}
	for _, tc := range []struct {
		args []string
		want int // changes
	}{
		{[]string{a.Plan.ID, "--session", "s-two"}, 1},
		{[]string{a.Plan.ID, "--agent", "bot"}, 1},
		{[]string{a.Plan.ID, "--host", "testhost", "--user", "me"}, 2},
		{[]string{a.Plan.ID, "--host", "elsewhere"}, 0},
		{[]string{"--session", "s-two"}, 2}, // the create of Two and the edit of One
	} {
		l := list(tc.args...)
		if len(l.Changes) != tc.want {
			t.Errorf("%v: %d changes, want %d", tc.args, len(l.Changes), tc.want)
		}
		ids := map[string]bool{}
		for _, c := range l.Changes {
			ids[c.ID] = true
		}
		for _, i := range l.ChangeItems {
			if !ids[i.ChangeID] {
				t.Errorf("%v: item %s belongs to a change not listed", tc.args, i.ID)
			}
		}
	}
	if code, _, _ := runWith("", "changes", "list", "--db", db); code != ExitUsage {
		t.Errorf("no plan and no --session: exit %d, want 2", code)
	}
}

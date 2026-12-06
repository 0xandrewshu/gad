package cli

import (
	"strings"
	"testing"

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
		len(r.Tasks) != 2 || r.Tasks[1].TaskSlug != "1.4" || r.Title != "Spin off: Later" {
		t.Errorf("created %+v", r)
	}
	for in, want := range map[string]string{
		`{"kind": "close", "plans": ["p"]}`:                      "open request already, number 1",
		`{"kind": "close", "plans": ["nope"]}`:                   "plan not found: nope",
		`{"kind": "close", "plans": []}`:                         "plans is required",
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

package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"gad/internal/plan"
)

// storedPlan is the plan's header as plans list prints it, found by ID or slug.
func storedPlan(t *testing.T, db, id string) plan.StoredPlan {
	t.Helper()
	var out struct {
		Plans []plan.StoredPlan `json:"plans"`
	}
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "list", "--db", db, "--all-repos")), &out); err != nil {
		t.Fatal(err)
	}
	for _, p := range out.Plans {
		if p.ID == id || p.Slug == id {
			return p
		}
	}
	t.Fatalf("plan %s isn't listed", id)
	return plan.StoredPlan{}
}

// TestPlansUpdateOrigin: plans update sets where a plan belongs, its repo (a remote's URL too), branch and worktree;
// null clears one, and the history records it.
func TestPlansUpdateOrigin(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	mustRun(t, "plans", "update", basicID, "--db", db,
		`{"repo": "git@github.com:Acme/Shop.git", "branch": "feat/x", "worktree": "~/code/shop-x/"}`)
	p := storedPlan(t, db, basicID)
	if p.Repo == nil || *p.Repo != "github.com/Acme/Shop" || p.Branch == nil || *p.Branch != "feat/x" ||
		p.Worktree == nil || *p.Worktree != "~/code/shop-x" {
		t.Errorf("after set: repo %v, branch %v, worktree %v", show(p.Repo), show(p.Branch), show(p.Worktree))
	}
	mustRun(t, "plans", "update", basicID, "--db", db, `{"repo": "GitHub.com/acme/shop", "branch": null}`)
	if p = storedPlan(t, db, basicID); p.Repo == nil || *p.Repo != "github.com/acme/shop" || p.Branch != nil || p.Worktree == nil {
		t.Errorf("after the second: repo %v, branch %v, worktree %v", show(p.Repo), show(p.Branch), show(p.Worktree))
	}
	if changes := mustRun(t, "changes", "list", basicID, "--db", db); strings.Count(changes, `"plans update"`) != 2 {
		t.Errorf("want two plans update changes: %s", changes)
	}
	code, _, stderr := runWith("", "plans", "update", basicID, "--db", db, `{"repo": "not a repo"}`)
	if code != ExitError || !strings.Contains(stderr, `repo "not a repo": want host/owner/name`) {
		t.Errorf("a bad repo: exit %d, %s", code, stderr)
	}
	// A repo with no remote is named by its folder, and a header printed with one goes back in unchanged.
	mustRun(t, "plans", "update", basicID, "--db", db, `{"repo": "shop"}`)
	mustRun(t, "plans", "update", basicID, "--db", db, `{"repo": "shop", "worktree": "~/code/shop-x", "title": "Again"}`)
	if p = storedPlan(t, db, basicID); p.Repo == nil || *p.Repo != "shop" {
		t.Errorf("folder-name repo: %v", show(p.Repo))
	}
}

func show(s *string) string {
	if s == nil {
		return "null"
	}
	return *s
}

// TestPlansUpdateCreated: plans update changes the plan's Created date, which its markdown shows, and refuses one that
// isn't a date; a whole document with none (null, or markdown without the line) keeps it.
func TestPlansUpdateCreated(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	mustRun(t, "plans", "update", basicID, "--db", db, `{"created_at": "2026-10-15"}`)
	md := mustRun(t, "plans", "render", basicID, "--db", db)
	if !strings.Contains(md, "**Created**: 2026-10-15") {
		t.Errorf("the markdown doesn't show the new date:\n%s", md)
	}
	for _, in := range []string{`{"created_at": "2026-13-01"}`, `{"created_at": "15 Oct 2026"}`, `{"created_at": "2026-10-15T00:00:00Z"}`} {
		code, _, stderr := runWith("", "plans", "update", basicID, "--db", db, in)
		if code != ExitError || !strings.Contains(stderr, "want a date, YYYY-MM-DD") {
			t.Errorf("%s: exit %d, %s", in, code, stderr)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(mustRun(t, "plans", "get", "--json", basicID, "--db", db)), &doc); err != nil {
		t.Fatal(err)
	}
	doc["plan"].(map[string]any)["created_at"] = nil
	whole, _ := json.Marshal(doc)
	if out := mustRunIn(t, string(whole), "plans", "update", basicID, "--db", db); !strings.Contains(out, `"created_at": "2026-10-15"`) {
		t.Errorf("a document with created_at null: %s", out)
	}
	// A whole document with a new date moves the Created line too.
	doc["plan"].(map[string]any)["created_at"] = "2026-09-09"
	whole, _ = json.Marshal(doc)
	mustRunIn(t, string(whole), "plans", "update", basicID, "--db", db)
	if md := mustRun(t, "plans", "render", basicID, "--db", db); !strings.Contains(md, "**Created**: 2026-09-09") {
		t.Errorf("a whole document's date isn't on the Created line:\n%s", md)
	}

	// A plan with no date takes its printed header back, null included, but a dated one can't be cleared.
	src, _ := os.ReadFile("../testdata/plans/basic.md")
	undated := strings.Replace(string(src), "- **Created**: 2026-11-01", "", 1)
	_, conv, _ := runWithIDs(undated, plan.NewID, "plans", "convert", "--slug", "undated")
	mustRunIn(t, conv, "plans", "create", "--db", db)
	mustRun(t, "plans", "update", "undated", "--db", db, `{"created_at": null, "title": "Undated"}`)
}

// TestUpdateRefusesChangedReadOnly: a field gad sets, sent back as get prints it, is accepted; sent changed, it's
// refused with its name, where it used to be dropped without a word.
func TestUpdateRefusesChangedReadOnly(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	// first is the first item of out's list, or its one item, under key.
	first := func(out, key string) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal([]byte(out), &m); err != nil {
			t.Fatalf("%s: %v: %s", key, err, out)
		}
		switch v := m[key].(type) {
		case []any:
			if len(v) > 0 {
				return v[0].(map[string]any)
			}
		case map[string]any:
			return v
		}
		if v, ok := m[strings.TrimSuffix(key, "s")].(map[string]any); ok {
			return v
		}
		t.Fatalf("%s: no item: %s", key, out)
		return nil
	}
	link := first(mustRun(t, "links", "create", "--db", db,
		`{"plan_id": "basic", "kind": "related", "from_task_id": "1.1", "to_task_id": "2B.1"}`), "links")
	art := first(mustRun(t, "artifacts", "create", "--db", db,
		`{"plan_id": "basic", "kind": "link", "title": "Mock", "target": "https://claude.ai/design/x"}`), "artifacts")
	bl := first(mustRun(t, "blockers", "create", "--db", db,
		`{"kind": "user_action", "holds": ["basic:2B.1"], "title": "Release it", "body": "Run the release."}`), "blockers")
	mustRun(t, "plans", "copy", "basic", "basic-copy", "--db", db)

	// Sent back as printed: accepted.
	for _, c := range []struct{ noun, id string }{
		{"links", link["id"].(string)}, {"artifacts", art["id"].(string)}, {"blockers", bl["id"].(string)},
	} {
		var item map[string]any
		var m map[string]any
		_ = json.Unmarshal([]byte(mustRun(t, c.noun, "get", c.id, "--db", db)), &m)
		for _, v := range m {
			if x, ok := v.(map[string]any); ok && x["id"] == c.id {
				item = x
			}
		}
		if item == nil {
			t.Fatalf("%s get %s: no item", c.noun, c.id)
		}
		b, _ := json.Marshal(item)
		mustRun(t, c.noun, "update", c.id, "--db", db, string(b))
	}
	copied := storedPlan(t, db, "basic-copy")
	mustRun(t, "plans", "update", "basic-copy", "--db", db, `{"copy_of": "basic", "counts": {"todo": 99}, "stale": true}`)

	for _, tc := range []struct {
		noun, id, in, want string
	}{
		{"blockers", bl["id"].(string), `{"status": "done"}`, `status is set by gad, so an update can't change it`},
		{"blockers", bl["id"].(string), `{"open": false}`, `open is set by gad`},
		{"blockers", bl["id"].(string), `{"task_ref": "basic:1.1"}`, `task_ref is set by gad`},
		{"links", link["id"].(string), `{"from_ref": "basic:1.2"}`, `from_ref is set by gad`},
		{"links", link["id"].(string), `{"orphan": true}`, `orphan is set by gad`},
		{"links", link["id"].(string), `{"to_ref": "basic:1.2"}`, `to_ref is set by gad, so an update can't change it (it's null, got "basic:1.2"): leave it out; to point it elsewhere, give to_task_id or to_plan_id`},
		{"artifacts", art["id"].(string), `{"label": "Link 9"}`, `label is set by gad`},
		{"plans", copied.ID, `{"copy_of": "other"}`, `copy_of is set by gad, so an update can't change it (it's "basic", got "other")`},
		{"plans", basicID, `{"copy_of": "other"}`, `copy_of is set by gad, so an update can't change it (it's null, got "other")`},
	} {
		code, _, stderr := runWith("", tc.noun, "update", tc.id, "--db", db, tc.in)
		if code != ExitError || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s update %s: exit %d, %q, want %q", tc.noun, tc.in, code, stderr, tc.want)
		}
	}
	// Its stored target sent back as it is doesn't let a new to_ref through.
	if code, _, stderr := runWith("", "links", "update", link["id"].(string), "--db", db,
		`{"to_task_id": "`+link["to_task_id"].(string)+`", "to_ref": "basic:1.2"}`); code != ExitError || !strings.Contains(stderr, "to_ref is set by gad") {
		t.Errorf("to_ref with the same target: exit %d, %s", code, stderr)
	}
	// A new target with the to_ref it had is fine: to_ref follows the target.
	mustRun(t, "links", "update", link["id"].(string), "--db", db, `{"to_task_id": "1.2", "to_ref": null}`)
}

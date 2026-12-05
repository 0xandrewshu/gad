package store

import (
	"context"
	"testing"

	"gad/internal/plan"
)

// The slug has only a-z, 0-9, _ and -, whatever the host, directory and branch have.
func TestWorkspaceSlug(t *testing.T) {
	for _, c := range []struct{ host, dir, branch, want string }{
		{"Sams-MacBook-Pro.local", "~/code/shop-search", "feat/search", "sams-macbook-pro-local_code-shop-search_feat-search"},
		{"mac", "~/code/shop", "", "mac_code-shop_detached"},
		{"mac", "~/code/My Shop", "fix/a#1", "mac_code-my-shop_fix-a-1"},
		{"mac", "/srv/shop_v2", "my_branch", "mac_srv-shop_v2_my_branch"},
		{"mac", "~", "検索", "mac_x_x"},
		{"", "~/co", "main", "x_co_main"},
	} {
		if got := workspaceSlug(c.host, c.dir, c.branch); got != c.want {
			t.Errorf("workspaceSlug(%q, %q, %q) = %q, want %q", c.host, c.dir, c.branch, got, c.want)
		}
	}
}

// Each Update asks where it's made, since the branch changes while `gad serve` runs. A workspace is added
// once, by the first change made there, and slugs that come out the same get a number.
func TestUpdateRecordsWorkspace(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	defer s.Close() //nolint:errcheck // test cleanup
	var at Place
	s.SetChange(Change{Actor: "user", Command: "serve", Place: func() Place { return at }})
	doc := planB()
	save := func(p Place, title string) {
		t.Helper()
		at, doc.Plan.Title = p, title
		if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.SaveByID(ctx, doc); return err }); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Save(ctx, doc); return err }); err != nil { // outside a repo
		t.Fatal(err)
	}
	doc = load(t, s, doc.Plan.Slug) // with the notes gad added, so that saving it again changes nothing
	slash := Place{Host: "mac", Repo: "r", Directory: "~/a", Branch: "feat/x", Commit: "c1"}
	dash, again, detached, other := slash, slash, slash, slash
	dash.Branch, again.Commit, detached.Branch, other.Repo = "feat-x", "c2", "", "r2"
	save(slash, "1")
	save(dash, "2")
	save(again, "3")
	save(detached, "4")
	save(other, "5")
	save(Place{Host: "mac", Repo: "r", Directory: "~/unused"}, "5") // changes nothing, so it adds nothing

	var rows []ChangeRow
	var all []Workspace
	err := s.View(ctx, func(tx *Tx) (err error) {
		if rows, _, err = tx.Changes(ctx, doc.Plan.ID); err != nil {
			return err
		}
		all, err = tx.Workspaces(ctx)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	str := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	for _, r := range rows {
		got += str(r.WorkspaceRef) + "@" + str(r.CommitHash) + " "
	}
	if want := "-@- mac_a_feat-x@c1 mac_a_feat-x-2@c1 mac_a_feat-x@c2 mac_a_detached@c1 mac_a_feat-x-3@c1 "; got != want {
		t.Errorf("changes were made in\n%s\nwant\n%s", got, want)
	}
	if len(all) != 4 {
		t.Errorf("%d workspaces, want 4: %+v", len(all), all)
	}
	for _, w := range all {
		if w.Slug == "mac_a_feat-x" && (str(w.LastCommit) != "c2" || str(w.LastUsedAt) != rows[3].CreatedAt || str(w.Branch) != "feat/x") {
			t.Errorf("%+v, want last used by the fourth change, at c2", w)
		}
	}
}

// A task in progress is in the workspace it was last started in, not where its text was edited later.
func TestWorkspaceInProgress(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	defer s.Close() //nolint:errcheck // test cleanup
	dir := ""
	s.SetChange(Change{Place: func() Place { return Place{Host: "mac", Repo: "r", Directory: dir, Branch: "main"} }})
	doc := planB()
	tk := &doc.Tasks[0]
	step := func(in string, status plan.Status, title string) map[string]int {
		t.Helper()
		dir, tk.Status, tk.Title = in, status, title
		if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Save(ctx, doc); return err }); err != nil {
			t.Fatal(err)
		}
		got := map[string]int{}
		err := s.View(ctx, func(tx *Tx) error {
			all, err := tx.Workspaces(ctx)
			for _, w := range all {
				for _, ref := range w.InProgress {
					if ref == doc.Plan.Slug+":"+tk.Slug {
						got[w.Directory]++
					}
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for i, c := range []struct {
		in     string
		status plan.Status
		title  string
		want   string // where it's in progress; "" for nowhere
	}{
		{"~/a", plan.StatusTodo, "one", ""},
		{"~/a", plan.StatusInProgress, "one", "~/a"},
		{"~/b", plan.StatusInProgress, "reworded", "~/a"},
		{"~/b", plan.StatusCompleted, "reworded", ""},
		{"~/b", plan.StatusInProgress, "reworded", "~/b"},
	} {
		got := step(c.in, c.status, c.title)
		if (c.want == "") != (len(got) == 0) || c.want != "" && got[c.want] != 1 || len(got) > 1 {
			t.Errorf("step %d: in progress in %v, want %q", i, got, c.want)
		}
	}
}

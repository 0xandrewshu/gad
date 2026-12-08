package store

import (
	"context"
	"fmt"
	"strings"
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

// A workspace is of a machine, not a hostname: a new hostname on one machine
// is the same workspace, and one hostname on two machines is two. Its slug starts with the machine's slug, and the
// change, the workspace and a run all name the machine.
func TestWorkspaceByMachine(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	defer s.Close() //nolint:errcheck // test cleanup
	const a, b = "01a24ead-0000-7000-8000-00000000000a", "01a24ead-0000-7000-8000-00000000000b"
	ma, mb := &Machine{ID: a, Host: "box.local"}, &Machine{ID: b, Host: "box.local"}
	doc := planB()
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Save(ctx, doc); return err }); err != nil {
		t.Fatal(err)
	}
	doc = load(t, s, doc.Plan.Slug)
	save := func(m *Machine, host, title string) {
		t.Helper()
		m.Host = host
		s.SetChange(Change{Actor: "me", Command: "plans update", Session: "s", Machine: m, Place: func() Place {
			return Place{Host: host, Repo: "r", Directory: "~/a", Branch: "main", Commit: "c1"}
		}})
		doc.Plan.Title = title
		if err := s.Update(ctx, func(tx *Tx) error {
			if _, err := tx.SaveByID(ctx, doc); err != nil {
				return err
			}
			return tx.logRun(ctx, runStarted, "tasks", doc.Tasks[0].ID, doc.Plan.ID)
		}); err != nil {
			t.Fatal(err)
		}
	}
	save(ma, "box.local", "1")
	save(ma, "box-2.home", "2") // a; another network
	save(mb, "box.local", "3")  // b; the same hostname as a

	rows, err := s.DB().Query(`SELECT w.slug, w.host, w.machine_id,
		(SELECT count(*) FROM changes c WHERE c.workspace_id = w.id AND c.machine_id IS w.machine_id),
		(SELECT count(*) FROM runs r WHERE r.workspace_id = w.id AND r.machine_id IS w.machine_id)
		FROM workspaces w ORDER BY w.slug`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // test cleanup after reads
	var got []string
	for rows.Next() {
		var slug, host, machine string
		var changes, runs int
		if err := rows.Scan(&slug, &host, &machine, &changes, &runs); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s %s %s %d %d", slug, host, machine, changes, runs))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"box-2_a_main box.local " + b + " 1 1", // b's slug, since a took "box"
		"box_a_main box.local " + a + " 2 2",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("workspaces:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

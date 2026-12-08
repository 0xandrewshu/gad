package ops_test

import (
	"context"
	"strings"
	"testing"

	"gad/internal/ops"
	"gad/internal/store"
)

// TestChangesByBranch: --branch alone, or with --machine, lists the changes of every checkout on that branch, not the
// last one read.
func TestChangesByBranch(t *testing.T) {
	st := basic(t)
	ctx := context.Background()
	m := &store.Machine{ID: "01a24ead-0000-7000-8000-00000000000e", Host: "box"}
	for _, dir := range []string{"~/a", "~/b", "~/c"} {
		branch := "feat"
		if dir == "~/c" {
			branch = "main"
		}
		place := store.Place{Repo: "github.com/acme/shop", Directory: dir, Branch: branch, Host: "box"}
		st.SetChange(store.Change{Actor: "me", Command: "plans update", Machine: m, Place: func() store.Place { return place }})
		doc, err := st.Load(ctx, "basic")
		if err != nil {
			t.Fatal(err)
		}
		doc.Plan.Title = "In " + dir
		if _, err := st.Save(ctx, doc); err != nil {
			t.Fatal(err)
		}
	}
	for name, in := range map[string]ops.ChangesInput{
		"branch":             {Branch: "feat"},
		"branch and machine": {Branch: "feat", Machine: m.ID},
	} {
		list, err := view(t, st, ops.Deps{}, ops.ListChanges, in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(list.Changes) != 2 || list.Changes[0].ID >= list.Changes[1].ID {
			t.Errorf("%s: %d changes; want the 2 made on feat, oldest first", name, len(list.Changes))
		}
	}
}

func TestShellArg(t *testing.T) {
	for in, want := range map[string]string{
		"plans/a.md": "plans/a.md", "plans/team work/a.md": "'plans/team work/a.md'", "it's": `'it'\''s'`, "": "''",
	} {
		if got := ops.ShellArg(in); got != want {
			t.Errorf("ShellArg(%q) = %s, want %s", in, got, want)
		}
	}
}

// Search folds case as Unicode does: σ finds ς and Σ; and a long line is cut around the match, even after a letter
// whose lower case is longer.
func TestAroundFolds(t *testing.T) {
	if _, ok := ops.Around("ΟΔΟΣ and οδος", []rune("οδοσ")); !ok {
		t.Error("σ didn't find ς or Σ")
	}
	long := "İ" + strings.Repeat("x", 300) + " needle " + strings.Repeat("y", 300)
	if got, ok := ops.Around(long, []rune("needle")); !ok || !strings.Contains(got, "needle") {
		t.Errorf("cut %q, %v", got, ok)
	}
}

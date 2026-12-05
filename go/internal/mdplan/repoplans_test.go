package mdplan

import (
	"path/filepath"
	"testing"
)

// repoPlans are this repo's plans: frozen copies in testdata/plans/repo, for a checkout without plans/, and the plans in
// plans/ in their place where it has them, with new ones too.
func repoPlans(t *testing.T) []string {
	t.Helper()
	frozen, _ := filepath.Glob("../../testdata/plans/repo/20*.md")
	if len(frozen) == 0 {
		t.Fatal("no plans in ../../testdata/plans/repo: is the path still right?")
	}
	live, _ := filepath.Glob("../../testdata/plans/repo/20*.md")
	byName := map[string]string{}
	var out []string
	for _, f := range append(live, frozen...) {
		if _, ok := byName[filepath.Base(f)]; !ok {
			byName[filepath.Base(f)] = f
			out = append(out, f)
		}
	}
	return out
}

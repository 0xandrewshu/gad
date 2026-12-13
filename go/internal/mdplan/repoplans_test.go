package mdplan

import (
	"path/filepath"
	"testing"
)

// repoPlans are a corpus of plans (invented, in testdata/plans/repo), and the plans of this checkout in
// plans/ where it has them, to read as real documents.
func repoPlans(t *testing.T) []string {
	t.Helper()
	frozen, _ := filepath.Glob("../../testdata/plans/repo/20*.md")
	if len(frozen) == 0 {
		t.Fatal("no plans in ../../testdata/plans/repo: is the path still right?")
	}
	live, _ := filepath.Glob("../../../plans/20*.md")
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

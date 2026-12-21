package mdplan

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"gad/internal/plan"
)

// roundTrip checks the round-trip goals on one markdown plan: the first render keeps every
// non-blank line of text (whitespace aside), Parse of the render gives the same document with
// the same IDs, and rendering that again gives the same bytes.
func roundTrip(t *testing.T, name string, src []byte) {
	t.Helper()
	slug := strings.TrimSuffix(filepath.Base(name), ".md")
	// Plans written before the appendices lack them: add the drafted ones, as an agent would.
	orig := src
	src, err := WithDraft(src, slug)
	if err != nil {
		// A plan convert can't read at all isn't a round-trip failure; convert reports it.
		t.Logf("%s: skipped, doesn't convert: %v", name, err)
		return
	}
	if bytes.Contains(src, []byte("| "+plan.DecisionLabel)) {
		// From before questions were blockers: what's checked is what gad makes of it. TestOldDecisions has the rest.
		if d, _, err := Parse(src, slug, plan.NewID); err == nil {
			src = Render(d)
		}
	}
	d1, warns1, err := Parse(src, slug, plan.NewID)
	if err != nil {
		if !bytes.Equal(src, orig) {
			// The plan read before its appendices were drafted: the draft broke it.
			t.Errorf("%s: doesn't convert after WithDraft: %v\n%s", name, err, src)
			return
		}
		t.Logf("%s: skipped, doesn't convert: %v", name, err)
		return
	}
	r1 := RenderAt(d1, Version(src))
	d2, warns, err := Parse(r1, slug, func() string { t.Fatalf("%s: parsing the render made a new ID", name); return "" })
	if err != nil {
		t.Errorf("%s: parse of render: %v\n%s", name, err, r1)
		return
	}
	had := map[string]bool{}
	for _, w := range warns1 {
		had[w.Message] = true
	}
	for _, w := range warns {
		if !had[w.Message] {
			t.Errorf("%s: parse of render warned: %v", name, w)
		}
	}
	if !reflect.DeepEqual(d1, d2) {
		t.Errorf("%s: parse(render(d)) != d", name)
		diffDocs(t, d1, d2)
	}
	if r2 := RenderAt(d2, Version(r1)); !bytes.Equal(r1, r2) {
		t.Errorf("%s: render not stable", name)
	}
	lost(t, name, src, r1)
}

// satisfiedStateRe is a Blockers row's last cell when it's satisfied: the State, and nothing else.
var satisfiedStateRe = regexp.MustCompile(`(?m)\| satisfied( <!-- gad:blocker:[0-9a-f-]+ -->)? \|$`)

// lost reports words of the source the render doesn't have, by comparing word multisets of
// lines with markup the renderer rewrites (table rows) taken out.
func lost(t *testing.T, name string, src, out []byte) {
	t.Helper()
	count := func(b []byte) map[string]int {
		m := map[string]int{}
		// Render writes the Task Breakdown field's current name: the old
		// label is renamed, not lost.
		text := strings.ReplaceAll(string(b), "**Unknowns / blockers**:", "**Unknowns / risks**:")
		// What the user had to do was a row of the table, and is an entry under it.
		text = strings.ReplaceAll(text, "| user | user |", "| user_action |")
		// A State of open or satisfied is worked out, not read back, and a file alone can't tell
		// that a task in another plan is done: gad wrote satisfied, and the file renders open.
		text = satisfiedStateRe.ReplaceAllString(text, "| open$1 |")
		for _, w := range strings.Fields(idSuffixRe.ReplaceAllString(strings.ReplaceAll(text, "<!-- gad:", "\n<!-- gad:"), "")) {
			// Bold markers move (a phase note joins the bold title) and "Done" reads as
			// Completed: both are the Task List normalizing, not text lost.
			// So does what joins Brief comments to "Waits on 2.1" in front of them.
			w = strings.TrimRight(strings.Trim(w, "*"), ",;")
			if w == "" || strings.HasPrefix(w, "<!--") || strings.HasPrefix(w, "gad:") || w == "-->" ||
				strings.Trim(w, "|-") == "" || strings.EqualFold(w, "done") {
				continue
			}
			m[strings.ToLower(w)]++
		}
		return m
	}
	a, b := count(cutWorkflow(src)), count(cutWorkflow(out))
	for w, n := range a {
		if b[w] < n {
			t.Errorf("%s: lost %q (%d of %d)", name, w, n-b[w], n)
		}
	}
}

// cutWorkflow takes out the workflow section, which is gad's own text and not the plan's.
func cutWorkflow(src []byte) []byte {
	before, rest, ok := strings.Cut(string(src), "\n## Task Update Workflow")
	if !ok {
		return src
	}
	_, after, _ := strings.Cut(rest, "\n## ")
	return []byte(before + "\n## " + after)
}

func diffDocs(t *testing.T, a, b plan.Document) {
	t.Helper()
	if !reflect.DeepEqual(a.Plan, b.Plan) {
		t.Errorf("  plan: %+v\n  vs    %+v", a.Plan, b.Plan)
	}
	if len(a.Notes) != len(b.Notes) {
		t.Errorf("  notes: %d vs %d", len(a.Notes), len(b.Notes))
	}
	for i := 0; i < len(a.Notes) && i < len(b.Notes); i++ {
		if !reflect.DeepEqual(a.Notes[i], b.Notes[i]) {
			t.Errorf("  note %d:\n%#v\nvs\n%#v", i, a.Notes[i], b.Notes[i])
			return
		}
	}
	if len(a.Tasks) != len(b.Tasks) {
		t.Errorf("  tasks: %d vs %d", len(a.Tasks), len(b.Tasks))
	}
	for i := 0; i < len(a.Tasks) && i < len(b.Tasks); i++ {
		if !reflect.DeepEqual(a.Tasks[i], b.Tasks[i]) {
			t.Errorf("  task %d:\n%#v\nvs\n%#v", i, a.Tasks[i], b.Tasks[i])
			return
		}
	}
	for i := 0; i < max(len(a.Waits), len(b.Waits)); i++ {
		if i >= len(a.Waits) || i >= len(b.Waits) || !reflect.DeepEqual(a.Waits[i], b.Waits[i]) {
			t.Errorf("  waits:\n%+v\nvs\n%+v", a.Waits, b.Waits)
			break
		}
	}
	for i := 0; i < max(len(a.Artifacts), len(b.Artifacts)); i++ {
		if i >= len(a.Artifacts) || i >= len(b.Artifacts) || !reflect.DeepEqual(a.Artifacts[i], b.Artifacts[i]) {
			t.Errorf("  artifacts: first difference at %d:\n%+v\nvs\n%+v", i, a.Artifacts, b.Artifacts)
			break
		}
	}
	if !reflect.DeepEqual(a.Phases, b.Phases) {
		t.Errorf("  phases differ")
	}
	for i := 0; i < max(len(a.Blockers), len(b.Blockers)); i++ {
		if i >= len(a.Blockers) || i >= len(b.Blockers) || !reflect.DeepEqual(a.Blockers[i], b.Blockers[i]) {
			t.Errorf("  blockers: %d vs %d; first difference at %d", len(a.Blockers), len(b.Blockers), i)
			return
		}
	}
	for i := 0; i < max(len(a.Links), len(b.Links)); i++ {
		if i >= len(a.Links) || i >= len(b.Links) || !reflect.DeepEqual(a.Links[i], b.Links[i]) {
			var x, y any
			if i < len(a.Links) {
				x = a.Links[i]
			}
			if i < len(b.Links) {
				y = b.Links[i]
			}
			t.Errorf("  links: %d vs %d; link %d:\n%+v\nvs\n%+v", len(a.Links), len(b.Links), i, x, y)
			return
		}
	}
}

func TestRoundTripRepoPlans(t *testing.T) {
	files := repoPlans(t)
	files = append(files, "../../testdata/plans/basic.md", "../../testdata/plans/shapes.md") // shapes.md has those basic.md lacks
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(f)
		roundTrip(t, f, src)
	}
}

// TestRoundTripCorpus runs the same checks on every plan in the directories $GAD_CORPUS names
// (colon-separated), such as other repos' plans/ folders. Skipped when it's unset.
func TestRoundTripCorpus(t *testing.T) {
	dirs := os.Getenv("GAD_CORPUS")
	if dirs == "" {
		t.Skip("GAD_CORPUS not set")
	}
	for _, dir := range strings.Split(dirs, ":") {
		files, _ := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9][0-9]-*.md"))
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			roundTrip(t, f, src)
		}
	}
}

package mdplan

import (
	"errors"
	"strings"
	"testing"

	"gad/internal/plan"
)

// minimalTaskList is appended to header-only inputs so Parse has a Task List to read.
const minimalTaskList = `
## Task List

| # | Task | Status | Priority | Brief comments |
|---|------|--------|----------|----------|
|| **Phase 1: One** ||||
| 1.1 | A task | ⬜ TODO | High | |
`

// emptyAppendices is a plan's "## Blockers" and "## Links" with no rows.
const emptyAppendices = "\n## Blockers\n\n| Task | Waits on | Kind | Note | State |\n|------|----------|------|------|-------|\n\n" +
	"## Links\n\n| From | Kind | To | Note |\n|------|------|----|------|\n"

// withAppendices adds empty appendices to a test plan that has none.
func withAppendices(src string) string {
	if strings.Contains(src, "## Blockers") || strings.Contains(src, "## Links") {
		return src
	}
	return src + emptyAppendices
}

func parse(t *testing.T, src string) (plan.Document, []Warning) {
	t.Helper()
	d, w, err := Parse([]byte(withAppendices(src)), "test", plan.SeqIDs())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return d, w
}

func parseErr(t *testing.T, src string) *Error {
	t.Helper()
	_, _, err := Parse([]byte(withAppendices(src)), "test", plan.SeqIDs())
	var pe *Error
	if !errors.As(err, &pe) {
		t.Fatalf("want *mdplan.Error, got %v", err)
	}
	return pe
}

func hasWarning(ws []Warning, substr string) bool {
	for _, w := range ws {
		if strings.Contains(w.Message, substr) {
			return true
		}
	}
	return false
}

func TestHeaderNormal(t *testing.T) {
	d, w := parse(t, "# My `gad` Plan\n\nDo the thing.\n\n- **Created**: 2026-11-04\n- **Origin**: (none)\n"+minimalTaskList)
	if d.Plan.Title != "My `gad` Plan" {
		t.Errorf("title %q", d.Plan.Title)
	}
	if d.Plan.Objective == nil || *d.Plan.Objective != "Do the thing." {
		t.Errorf("objective %v", d.Plan.Objective)
	}
	if d.Plan.CreatedAt == nil || *d.Plan.CreatedAt != "2026-11-04" {
		t.Errorf("created_at %v", d.Plan.CreatedAt)
	}
	if len(w) != 0 {
		t.Errorf("warnings %v", w)
	}
}

func TestHeaderMultiParagraphObjective(t *testing.T) {
	d, _ := parse(t, "# T\n\nFirst paragraph,\nwrapped.\n\nSecond with a [link](x).\n\n- **Created**: 2026-11-04\n"+minimalTaskList)
	want := "First paragraph,\nwrapped.\n\nSecond with a [link](x)."
	if d.Plan.Objective == nil || *d.Plan.Objective != want {
		t.Errorf("objective %q, want %q", deref(d.Plan.Objective), want)
	}
}

func TestHeaderMissingCreated(t *testing.T) {
	d, w := parse(t, "# T\n\nObjective.\n\n- **Origin**: (none)\n"+minimalTaskList)
	if d.Plan.CreatedAt != nil {
		t.Errorf("created_at %q, want null", *d.Plan.CreatedAt)
	}
	if !hasWarning(w, "no **Created** line") {
		t.Errorf("warnings %v", w)
	}
}

func TestHeaderCreatedWithTrailingText(t *testing.T) {
	d, w := parse(t, "# T\n\n- **Created**: 2026-11-04 (revised 2026-11-10)\n"+minimalTaskList)
	if d.Plan.CreatedAt == nil || *d.Plan.CreatedAt != "2026-11-04" {
		t.Errorf("created_at %v", d.Plan.CreatedAt)
	}
	if !hasWarning(w, "text after the date") {
		t.Errorf("warnings %v", w)
	}
}

func TestHeaderBadDate(t *testing.T) {
	for _, date := range []string{"November 4", "2026-13-40"} {
		d, w := parse(t, "# T\n\n- **Created**: "+date+"\n"+minimalTaskList)
		if d.Plan.CreatedAt != nil || len(w) != 1 {
			t.Errorf("%s: created_at %v, warnings %v", date, d.Plan.CreatedAt, w)
		}
	}
}

func TestHeaderNoObjective(t *testing.T) {
	d, _ := parse(t, "# T\n\n- **Created**: 2026-11-04\n"+minimalTaskList)
	if d.Plan.Objective != nil {
		t.Errorf("objective %q, want null", *d.Plan.Objective)
	}
}

func TestNoTitle(t *testing.T) {
	if e := parseErr(t, "Just text.\n"+minimalTaskList); !strings.Contains(e.Error(), "no H1") {
		t.Errorf("got %v", e)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

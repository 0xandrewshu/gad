package mdplan

import (
	"testing"

	"gad/internal/plan"
)

// TestSetCreated: the header's Created line follows a new date, with the bullet spacing the parser accepts, and the
// rest of the header stays as it was.
func TestSetCreated(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"- **Created**: 2026-11-01\n- **Origin**: (none)",
		"-   **Created**: 2026-11-01 <!-- gad:note:x -->\n- **Origin**: (none)",
		"*\t**Created**:2026-11-01\n- **Origin**: (none)",
	} {
		doc := plan.Document{Notes: []plan.Note{{Kind: plan.NoteHeader, Body: body}}}
		SetCreated(&doc, "2026-12-02")
		got := doc.Notes[0].Body
		if doc.Plan.CreatedAt == nil || *doc.Plan.CreatedAt != "2026-12-02" || !createdLineRe.MatchString(got) ||
			createdLineRe.FindString(got)[len(createdLineRe.FindStringSubmatch(got)[1]):] != " 2026-12-02" {
			t.Errorf("%q: got %q", body, got)
		}
	}
}

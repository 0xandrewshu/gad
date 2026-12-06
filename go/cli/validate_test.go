package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// validateOut is `plans validate`'s stdout.
type validateOut struct {
	Plans []ValidateResult `json:"plans"`
}

func runValidate(t *testing.T, env map[string]string, files ...string) (int, validateOut, string) {
	t.Helper()
	var out, errb bytes.Buffer
	e := Env{
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(k string) string { return env[k] },
		NewID:  plan.NewID,
	}
	code := Run(e, append([]string{"plans", "validate"}, files...))
	var v validateOut
	if out.Len() > 0 {
		checkSchema(t, "plans-validate.v1.json", out.String())
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatalf("stdout isn't JSON: %v\n%s", err, out.String())
		}
	}
	return code, v, errb.String()
}

// writePlan copies testdata/plans/basic.md into a temp dir as <slug>.md, cut before the
// appendices when cut is true.
func writePlan(t *testing.T, dir, slug string, cut bool) string {
	t.Helper()
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	if cut {
		old, _, _ := strings.Cut(string(src), "\n## Blockers")
		src = []byte(old)
	}
	path := filepath.Join(dir, slug+".md")
	if err := os.WriteFile(path, src, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestValidateOK(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := writePlan(t, dir, "basic", false)
	before, _ := os.ReadFile(path)
	// $GAD_DB names a directory that doesn't exist: validate must never open it.
	code, v, stderr := runValidate(t, map[string]string{"GAD_DB": filepath.Join(dir, "nope", "x.db")}, path)
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if len(v.Plans) != 1 || !v.Plans[0].OK || v.Plans[0].Slug != "basic" || len(v.Plans[0].Errors) != 0 {
		t.Fatalf("got %+v", v)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Error("validate changed the plan file")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("validate wrote files: %v", entries)
	}
}

func TestValidateMissingAppendicesExits4(t *testing.T) {
	t.Parallel()
	path := writePlan(t, t.TempDir(), "old", true)
	code, v, stderr := runValidate(t, nil, path)
	if code != ExitFix {
		t.Fatalf("exit %d, want %d: %s", code, ExitFix, stderr)
	}
	if r := v.Plans[0]; r.OK || len(r.Errors) != 1 || r.Errors[0].Step != stepAppendices {
		t.Fatalf("got %+v", r)
	}
	for _, want := range []string{"run validate again", "| Task | Waits on | Kind | Note | State |"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, stderr)
		}
	}
}

// A failing plan wins over one that only lacks its appendices: exit 1, and every file is still
// reported, in argument order.
func TestValidateRoundTripFailureExits1(t *testing.T) {
	dir := t.TempDir()
	good := writePlan(t, dir, "a-old", true)
	bad := writePlan(t, dir, "b-bad", false)
	saved := validateRender
	t.Cleanup(func() { validateRender = saved })
	calls := 0
	validateRender = func(doc plan.Document) []byte {
		calls++
		md := saved(doc)
		if calls == 2 { // the second render differs from the first
			md = append(md, "\n<!-- changed -->\n"...)
		}
		return md
	}
	code, v, stderr := runValidate(t, nil, good, bad)
	if code != ExitError {
		t.Fatalf("exit %d, want %d: %s", code, ExitError, stderr)
	}
	if len(v.Plans) != 2 || v.Plans[0].Slug != "a-old" || v.Plans[1].Slug != "b-bad" {
		t.Fatalf("got %+v", v)
	}
	r := v.Plans[1]
	if r.OK || len(r.Errors) != 1 || r.Errors[0].Step != stepStable {
		t.Fatalf("got %+v", r)
	}
	if !strings.Contains(stderr, "validated 2 plans: 1 failed, 1 need appendices") {
		t.Errorf("stderr: %s", stderr)
	}
}

// A render that drops a row converts and saves fine, but changes the stored plan.
func TestValidateChangedPlanFails(t *testing.T) {
	path := writePlan(t, t.TempDir(), "basic", false)
	saved := validateRender
	t.Cleanup(func() { validateRender = saved })
	validateRender = func(doc plan.Document) []byte {
		doc.Plan.Title += " (changed)"
		return saved(doc)
	}
	code, v, stderr := runValidate(t, nil, path)
	if code != ExitError {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if r := v.Plans[0]; len(r.Errors) != 1 || r.Errors[0].Step != stepRoundTrip ||
		!strings.Contains(r.Errors[0].Message, "(changed)") {
		t.Fatalf("got %+v", r)
	}
}

func TestValidateConvertError(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "junk.md")
	if err := os.WriteFile(path, []byte("# Not a plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, v, _ := runValidate(t, nil, path, filepath.Join(t.TempDir(), "missing.md"))
	if code != ExitError {
		t.Fatalf("exit %d", code)
	}
	if v.Plans[0].Errors[0].Step != stepConvert || v.Plans[1].Errors[0].Step != stepRead {
		t.Fatalf("got %+v", v)
	}
}

func TestValidateSamePlanTwice(t *testing.T) {
	t.Parallel()
	path := writePlan(t, t.TempDir(), "basic", false)
	code, v, _ := runValidate(t, nil, path, path)
	if code != ExitError || !v.Plans[0].OK || v.Plans[1].Errors[0].Step != stepCreate {
		t.Fatalf("exit %d: %+v", code, v)
	}
}

func TestValidateUsage(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{}, {"plan.json"}, {"plans/.md"}, {"01a23373-4da6-7c02-8e24-936dfaeba125"}} {
		code, v, _ := runValidate(t, nil, args...)
		if code != ExitUsage || v.Plans != nil {
			t.Errorf("%v: exit %d, stdout %+v", args, code, v)
		}
	}
}

// A plan in an old format can have a problem on every line; the message keeps the first five.
func TestValidateCapsProblems(t *testing.T) {
	t.Parallel()
	pe := &mdplan.Error{}
	for i := range 8 {
		pe.Problems = append(pe.Problems, mdplan.Warning{Line: i + 1, Message: fmt.Sprintf("problem %d", i+1)})
	}
	msg := problems("x.md", pe)
	if !strings.Contains(msg, "x.md:5: problem 5") || strings.Contains(msg, "problem 6") ||
		!strings.Contains(msg, "and 3 more (gad plans convert x.md lists them all)") {
		t.Errorf("got %q", msg)
	}
	if got := problems("x.md", &mdplan.Error{Problems: pe.Problems[:2]}); got != "x.md:1: problem 1; x.md:2: problem 2" {
		t.Errorf("got %q", got)
	}
}

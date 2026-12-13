package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// `gad plans validate <file.md>...` checks that markdown plans convert, store and round-trip,
// with no side effects: it reads the files, and writes nothing but stdout and stderr. CI runs it
// on every plan (.github/workflows/check.yml), so a plan edit gad can't read fails the PR.

// validateRender renders a stored plan as markdown. Tests swap it to make the round trip fail.
var validateRender = mdplan.Render

// ValidateResult is one plan's result in `plans validate`'s output
// (schema/plans-validate.v1.json).
type ValidateResult struct {
	File     string          `json:"file"`
	Slug     string          `json:"slug"`
	OK       bool            `json:"ok"`
	Warnings []string        `json:"warnings"`
	Errors   []ValidateError `json:"errors"`
}

// ValidateError is one failed step of a plan's round trip.
type ValidateError struct {
	Step    string `json:"step"`
	Message string `json:"message"`
}

// The steps, in the order they run; each names what failed in an error.
const (
	stepRead       = "read"
	stepAppendices = "appendices" // no ## Blockers or ## Links: exit 4, the draft on stderr
	stepConvert    = "convert"
	stepCreate     = "create"
	stepReconvert  = "convert the render"
	stepUpdate     = "update from the render"
	stepRoundTrip  = "round trip"
	stepStable     = "stable render"
)

// runValidatePlans runs the round trip utils/checks/corpus-check.sh used to run, in-process, on each
// file, all stored in one fresh in-memory database, in argument order (so link text naming an
// earlier file's plan resolves as it would in a real database):
//
//	convert → create → get (the baseline) → render → convert the render → update → get, which
//	must equal the baseline → render again, which must equal the first render.
//
// It never opens --db or $GAD_DB (accepted, like every command, and ignored), and writes no file.
func runValidatePlans(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans validate")
	dbFlag(env, fs) // accepted and ignored: validate only ever uses an in-memory database
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) == 0 {
		return usageError(env, "plans validate: want one or more <file.md>")
	}
	for _, p := range pos {
		if !strings.HasSuffix(p, ".md") || filepath.Base(p) == ".md" {
			return usageError(env, "plans validate: %s: want a markdown plan file, <slug>.md", p)
		}
	}

	ctx := context.Background()
	st, err := store.OpenMemory(ctx)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // in memory: nothing to lose
	if env.change != nil {
		st.SetChange(*env.change)
	}

	out := struct {
		Plans []ValidateResult `json:"plans"`
	}{Plans: []ValidateResult{}}
	failed, needFix, warnings := 0, 0, 0
	for _, file := range pos {
		r := validatePlan(ctx, env, st, file)
		out.Plans = append(out.Plans, r)
		warnings += len(r.Warnings)
		switch {
		case r.OK:
		case len(r.Errors) == 1 && r.Errors[0].Step == stepAppendices:
			needFix++
		default:
			failed++
		}
	}

	fmt.Fprintf(env.Stderr, "validated %d plans: %d failed, %d need appendices, %d warnings\n", //nolint:errcheck // stderr: nowhere left to report a failed write
		len(out.Plans), failed, needFix, warnings)
	// The report goes to stdout whatever the result: validate saves nothing, so there's no
	// half-done change for a pipe to see.
	if code := output(env, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(out)
	}); code != ExitOK {
		return code
	}
	switch {
	case failed > 0:
		return ExitError
	case needFix > 0:
		return ExitFix
	}
	return ExitOK
}

// validatePlan runs the round trip on one file, storing it in st.
func validatePlan(ctx context.Context, env Env, st *store.Store, file string) ValidateResult {
	slug := strings.TrimSuffix(filepath.Base(file), ".md")
	r := ValidateResult{File: file, Slug: slug, Warnings: []string{}, Errors: []ValidateError{}}
	failStep := func(step, format string, a ...any) ValidateResult {
		r.Errors = append(r.Errors, ValidateError{Step: step, Message: fmt.Sprintf(format, a...)})
		return r
	}

	src, err := os.ReadFile(file) //nolint:gosec // reading the plan files named on the command line is the command's job
	if err != nil {
		return failStep(stepRead, "%v", err)
	}
	doc, warns, err := mdplan.Parse(src, slug, env.newID)
	for _, w := range warns {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s:%d: %s", file, w.Line, w.Message))
	}
	if err != nil {
		var me *mdplan.MissingAppendixError
		if errors.As(err, &me) {
			// The draft goes to stderr, as convert prints it; stdout keeps the first line.
			me.Retry = "run validate again"
			fmt.Fprintf(env.Stderr, "gad: %s: %v\n", file, me) //nolint:errcheck // stderr: nowhere left to report a failed write
			first, _, _ := strings.Cut(me.Error(), "\n")
			return failStep(stepAppendices, "%s", first)
		}
		return failStep(stepConvert, "%s", problems(file, err))
	}
	if err := doc.Validate(); err != nil {
		return failStep(stepConvert, "%v", err)
	}

	for _, b := range doc.Blockers {
		refused := len(mdplan.CheckQuestion(doc, b).Refuse) // the first ones
		for i, msg := range ops.QuestionWarnings(doc, b) {
			if i < refused {
				msg += " (from an agent, gad refuses a new one like this)"
			}
			r.Warnings = append(r.Warnings, file+": "+msg)
		}
	}

	var created store.SaveResult
	err = st.Update(ctx, func(tx *store.Tx) error {
		hint := func(id string, _ bool) string {
			return "another file given to validate is the same plan (" + id + ")"
		}
		created, err = ops.CreatePlan(ctx, tx, doc, file, hint)
		return err
	})
	if err != nil {
		return failStep(stepCreate, "%v", err)
	}
	id := created.Doc.Plan.ID
	baseline, baseJSON, err := loadEncoded(ctx, st, id)
	if err != nil {
		return failStep(stepCreate, "%v", err)
	}

	md := validateRender(baseline)
	redoc, _, err := mdplan.Parse(md, slug, env.newID)
	if err != nil {
		return failStep(stepReconvert, "%s", problems(file+" (rendered)", err))
	}
	var data bytes.Buffer
	if err := plan.Encode(&data, redoc); err != nil {
		return failStep(stepReconvert, "%v", err)
	}
	err = st.Update(ctx, func(tx *store.Tx) error {
		stored, err := ops.LoadPlan(ctx, tx, id)
		if err != nil {
			return err
		}
		_, err = ops.UpdateWholePlan(ctx, tx, stored, data.Bytes(), file+" (rendered)")
		return err
	})
	if err != nil {
		return failStep(stepUpdate, "%v", err)
	}

	after, afterJSON, err := loadEncoded(ctx, st, id)
	if err != nil {
		return failStep(stepUpdate, "%v", err)
	}
	if !bytes.Equal(baseJSON, afterJSON) {
		return failStep(stepRoundTrip, "render -> convert -> update changed the stored plan (`gad plans get`, %s)",
			firstDiff(baseJSON, afterJSON))
	}
	if md2 := validateRender(after); !bytes.Equal(md, md2) {
		return failStep(stepStable, "rendering the plan again gave different markdown (%s)", firstDiff(md, md2))
	}
	r.OK = true
	return r
}

// loadEncoded loads a stored plan and encodes it as `plans get` prints it.
func loadEncoded(ctx context.Context, st *store.Store, id string) (plan.Document, []byte, error) {
	doc, err := st.LoadByID(ctx, id)
	if err != nil {
		return doc, nil, err
	}
	var b bytes.Buffer
	if err := plan.Encode(&b, doc); err != nil {
		return doc, nil, err
	}
	return doc, b.Bytes(), nil
}

// problems flattens a parse error into one message: the first few problems, each as
// <file>:<line>: <message>.
func problems(file string, err error) string {
	var pe *mdplan.Error
	if !errors.As(err, &pe) {
		return err.Error()
	}
	const most = 5 // a plan in an old format can have one problem per line
	var msgs []string
	for _, p := range pe.Problems[:min(len(pe.Problems), most)] {
		msgs = append(msgs, fmt.Sprintf("%s:%d: %s", file, p.Line, p.Message))
	}
	if n := len(pe.Problems) - most; n > 0 {
		msgs = append(msgs, fmt.Sprintf("and %d more (gad plans convert %s lists them all)", n, file))
	}
	return strings.Join(msgs, "; ")
}

// firstDiff describes the first line where a and b differ: "line 12: "x" became "y"".
func firstDiff(a, b []byte) string {
	al, bl := bytes.Split(a, []byte("\n")), bytes.Split(b, []byte("\n"))
	for i := range max(len(al), len(bl)) {
		var x, y []byte
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if !bytes.Equal(x, y) {
			return fmt.Sprintf("line %d: %q became %q", i+1, trimLine(x), trimLine(y))
		}
	}
	return "no line differs"
}

func trimLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}

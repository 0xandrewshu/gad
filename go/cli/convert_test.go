package cli

import (
	"bytes"
	"flag"
	"os"
	"strings"
	"testing"

	"gad/internal/plan"
)

var update = flag.Bool("update", false, "rewrite golden files")

func runWith(stdin string, args ...string) (int, string, string) {
	return runWithIDs(stdin, plan.SeqIDs(), args...)
}

func runWithIDs(stdin string, ids plan.IDGen, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	e := Env{
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errb,
		Getenv: func(k string) string {
			if k == "GAD_SESSION" {
				return "human" // every write needs a session
			}
			return ""
		},
		NewID: ids,
	}
	code := Run(e, args)
	return code, out.String(), errb.String()
}

func TestConvertGolden(t *testing.T) {
	// Not parallel: with -update it rewrites basic.json, which TestConvertStdin reads.
	const golden = "../testdata/plans/basic.json"
	code, out, stderr := runWith("", "plans", "convert", "../testdata/plans/basic.md")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	if *update {
		if err := os.WriteFile(golden, []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if out != string(want) {
		t.Fatalf("output differs from %s (run with -update to rewrite):\n%s", golden, out)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr: %s", stderr)
	}
}

func TestConvertStdin(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runWith(string(src), "plans", "convert"); code != ExitUsage ||
		!strings.Contains(stderr, "--slug is required") {
		t.Fatalf("no --slug: exit %d, %s", code, stderr)
	}
	code, out, stderr := runWith(string(src), "plans", "convert", "--slug", "basic")
	want, _ := os.ReadFile("../testdata/plans/basic.json")
	if code != ExitOK || out != string(want) {
		t.Fatalf("stdin: exit %d, stderr %s", code, stderr)
	}
}

func TestConvertReportsLines(t *testing.T) {
	t.Parallel()
	path := t.TempDir() + "/bad.md"
	src := "# T\n\n- **Created**: 2026-11-04\n\n## Task List\n\n" +
		"| # | Task | Status | Priority | Brief comments |\n|---|---|---|---|---|\n" +
		"|| **Phase 1: P** ||||\n| 1.1 | A | ✅ Done | High | |\n| 1.2 | B | — | High | |\n"
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runWith("", "plans", "convert", path)
	if code != ExitError || out != "" {
		t.Fatalf("exit %d, stdout %q", code, out)
	}
	for _, want := range []string{path + ":10: warning: status", path + `:11: unknown status "—"`} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr)
		}
	}
}

func TestConvertMissingFile(t *testing.T) {
	t.Parallel()
	if code, _, stderr := runWith("", "plans", "convert", "nope.md"); code != ExitError ||
		!strings.Contains(stderr, "nope.md") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}

func TestConvertMissingAppendicesExits4(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	old, _, _ := strings.Cut(string(src), "\n## Blockers")
	code, out, errOut := runWith(old, "plans", "convert", "--slug", "basic")
	if code != ExitFix || out != "" {
		t.Fatalf("exit %d, stdout %q; want %d and nothing", code, out, ExitFix)
	}
	for _, want := range []string{
		`gad: <stdin>: has no "## Blockers" and "## Links" appendices; nothing was converted.`,
		"| Task | Waits on | Kind | Note | State |",
		"| From | Kind | To | Note |",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// runConvertPlan reads a markdown plan from a file or stdin and prints it as JSON. Warnings and
// errors go to stderr as <file>:<line>: <message>.
func runConvertPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans convert")
	slug := fs.String("slug", "", "plan slug (default: the filename without .md; required for stdin)")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "plans convert: want at most one file")
	}

	var src []byte
	var err error
	name := "<stdin>"
	if len(pos) == 1 && pos[0] != "-" {
		name = pos[0]
		src, err = os.ReadFile(name)
		if err != nil {
			return fail(env, "%v", err)
		}
		if *slug == "" {
			*slug = strings.TrimSuffix(filepath.Base(name), ".md")
		}
	} else {
		if *slug == "" {
			return usageError(env, "plans convert: --slug is required when reading stdin")
		}
		src, err = readStdin(env, argAt(pos, 0))
		if err != nil {
			return fail(env, "read stdin: %v", err)
		}
		if len(bytes.TrimSpace(src)) == 0 {
			return usageError(env, "plans convert: want a markdown plan: a file, or on stdin")
		}
	}

	doc, code := parseMarkdown(env, name, src, *slug, "run convert again")
	if code != ExitOK {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.Encode(w, doc) })
}

// parseMarkdown parses a markdown plan, printing its warnings and any errors to stderr as
// <file>:<line>: <message>. On failure it returns the exit code: ExitFix for a plan without its
// appendices (stderr has the drafted tables), else ExitError.
func parseMarkdown(env Env, name string, src []byte, slug, retry string) (plan.Document, int) {
	return readMarkdown(env, name, src, slug, retry, mdplan.Parse)
}

// readMarkdown is parseMarkdown with another reader of plans.
func readMarkdown(env Env, name string, src []byte, slug, retry string,
	parse func([]byte, string, plan.IDGen) (plan.Document, []mdplan.Warning, error),
) (plan.Document, int) {
	doc, warnings, err := parse(src, slug, env.newID)
	for _, w := range warnings {
		fmt.Fprintf(env.Stderr, "%s:%d: warning: %s\n", name, w.Line, w.Message) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if err != nil {
		var me *mdplan.MissingAppendixError
		if errors.As(err, &me) {
			me.Retry = retry
			fmt.Fprintf(env.Stderr, "gad: %s: %v\n", name, me) //nolint:errcheck // stderr: nowhere left to report a failed write
			return doc, ExitFix
		}
		var pe *mdplan.Error
		if errors.As(err, &pe) {
			for _, p := range pe.Problems {
				fmt.Fprintf(env.Stderr, "%s:%d: %s\n", name, p.Line, p.Message) //nolint:errcheck // stderr: nowhere left to report a failed write
			}
			return doc, ExitError
		}
		return doc, fail(env, "%s: %v", name, err)
	}
	// Parse already validates; check again so nothing invalid is ever used.
	if err := doc.Validate(); err != nil {
		return doc, fail(env, "%s: %v", name, err)
	}
	return doc, ExitOK
}

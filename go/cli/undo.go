package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// runUndoChanges takes back what some changes did, and keeps later work: the changes given by ID, or all of
// one session's (--of-session), in one plan or in every plan. The undo is a change too. Later work that's
// in the way stops it, unless --resolve says what to keep.
func runUndoChanges(env Env, args []string) int {
	fs := newFlagSet(env, "gad changes undo")
	dbPath := dbFlag(env, fs) // registers --session too, as the session that undoes
	session := fs.String("of-session", "", "undo everything this session changed")
	byRequest := fs.String("request", "", "undo everything gad changed for this request, by its number")
	how := fs.String("resolve", "", "when later work is in the way: later (keep it, undo the rest) or old (put the old text back)")
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	resolve := store.UndoResolve(*how)
	if resolve != store.UndoStop && resolve != store.UndoLater && resolve != store.UndoOld {
		return usageError(env, "changes undo: --resolve %q: want later or old", *how)
	}
	switch {
	case *byRequest != "" && (*session != "" || len(pos) > 0):
		return usageError(env, "changes undo: --request takes no <change> and no --of-session")
	case *session != "" && len(pos) > 1:
		return usageError(env, "changes undo: --of-session takes one <plan>, or none for every plan")
	case *session == "" && *byRequest == "" && len(pos) == 0:
		return usageError(env, "changes undo: want <change-id>..., or --of-session <id>")
	}
	for _, id := range pos {
		if !plan.ValidID(id) || (*session == "" && !slices.Contains(args, id)) { // a plan's name, which is its ID by now
			return usageError(env, "changes undo: a change is named by its ID, as in gad changes list; a <plan> goes with --of-session")
		}
	}
	what, first := "change", argAt(pos, 0)
	if *session != "" {
		what, first = "session", *session
	}
	if *byRequest != "" {
		what, first = "request", *byRequest
	}
	var res store.UndoResult
	code = refsCommand(env, *dbPath, *dryRun, what, first, "to see it: gad changes list",
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			ids := pos
			if *byRequest != "" {
				var err error
				if ids, err = tx.RequestChanges(ctx, *byRequest); err != nil {
					return nil, err
				}
			}
			if *session != "" {
				var err error
				if ids, err = tx.SessionUndoable(ctx, *session, argAt(pos, 0)); err != nil {
					return nil, err
				}
			}
			var err error
			res, _, err = tx.UndoRequest(ctx, ids, resolve, "")
			var conflicts *store.UndoError
			if errors.As(err, &conflicts) {
				return nil, errors.New(conflictText(conflicts.Conflicts, resolve))
			}
			if err != nil {
				return nil, err
			}
			return func(w io.Writer) error {
				enc := json.NewEncoder(w)
				enc.SetIndent("", "  ")
				enc.SetEscapeHTML(false)
				return enc.Encode(res)
			}, nil
		})
	if code == ExitOK || code == ExitSaved {
		_, _ = io.WriteString(env.Stderr, undoSummary(res, *dryRun))
	}
	return code
}

// conflictText lists what's in the way, one line each, and what can be done about it.
func conflictText(cs []store.UndoConflict, resolve store.UndoResolve) string {
	var b strings.Builder
	fmt.Fprintf(&b, "nothing undone: later work is in the way, in %s\n", count(len(cs), "place"))
	for _, c := range cs {
		fmt.Fprintf(&b, "  %s\n", c)
		if c.Field != "" {
			fmt.Fprintf(&b, "    to put back: %s\n    now:         %s\n", short(c.Old), short(c.Now))
		}
	}
	if resolve == store.UndoStop {
		b.WriteString("  --resolve=later keeps the later work and undoes the rest; --resolve=old puts the old text back over later edits")
	} else {
		fmt.Fprintf(&b, "  --resolve=%s can't settle all of it: change what's in the way first", resolve)
	}
	return b.String()
}

// short is a value on one line, cut to a readable length.
func short(v any) string {
	if v == nil {
		return "(nothing)"
	}
	r := []rune(strings.Join(strings.Fields(fmt.Sprint(v)), " "))
	if len(r) > 100 {
		return string(r[:99]) + "…"
	}
	return string(r)
}

func undoSummary(res store.UndoResult, dryRun bool) string {
	var b strings.Builder
	did := "undid"
	if dryRun {
		did = "would undo"
	}
	fmt.Fprintf(&b, "%s %s, in %s", did, count(len(res.Undone), "change"), count(len(res.Rows), "row"))
	if res.Request != "" {
		fmt.Fprintf(&b, ", as request %s", res.Request)
	}
	b.WriteString("\n")
	for _, r := range res.Rows {
		if r.Was != "" {
			fmt.Fprintf(&b, "  %s was %s, which another task has now\n", r.Ref, r.Was)
		}
	}
	for _, c := range res.Kept {
		fmt.Fprintf(&b, "  later work: %s\n", c)
	}
	if len(res.Started) > 0 {
		b.WriteString("  started or finished since, so check their code, which stays as it is:\n")
		for _, s := range res.Started {
			fmt.Fprintf(&b, "    %s %s (%s", s.Ref, s.Title, s.Status)
			if s.CommitHash != nil {
				fmt.Fprintf(&b, ", at commit %.7s", *s.CommitHash)
			}
			b.WriteString(")\n")
		}
	}
	return b.String()
}

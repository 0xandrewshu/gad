package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"gad/internal/store"
)

// changes undo's work on the database.

// UndoInput is what to undo: the changes IDs names, everything Session changed (in plan Plan, or every plan with ""),
// or everything gad changed for Request. Resolve says what to do when later work is in the way.
type UndoInput struct {
	IDs     []string
	Session string
	Plan    string
	Request string
	Resolve store.UndoResolve
}

// UndoChanges takes back what the changes did, and keeps later work. The undo is a change too.
func UndoChanges(ctx context.Context, tx *store.Tx, _ Deps, in UndoInput) (store.UndoResult, error) {
	switch in.Resolve {
	case store.UndoStop, store.UndoLater, store.UndoOld:
	default:
		return store.UndoResult{}, Usage(fmt.Sprintf("--resolve %q: want later or old", in.Resolve))
	}
	// One selector: IDs with a session or a request would be thrown away below, and something else undone.
	n := 0
	for _, set := range []bool{len(in.IDs) > 0, in.Session != "", in.Request != ""} {
		if set {
			n++
		}
	}
	if n != 1 {
		return store.UndoResult{}, Usage("want the changes to undo: their IDs, a session, or a request, and only one of them")
	}
	if in.Plan != "" && in.Session == "" {
		return store.UndoResult{}, Usage("a plan narrows a session's changes: give it with a session")
	}
	ids := in.IDs
	var err error
	if in.Request != "" {
		if ids, err = tx.RequestChanges(ctx, in.Request); err != nil {
			return store.UndoResult{}, err
		}
	}
	if in.Session != "" {
		if ids, err = tx.SessionUndoable(ctx, in.Session, in.Plan); err != nil {
			return store.UndoResult{}, err
		}
	}
	res, _, err := tx.UndoRequest(ctx, ids, in.Resolve, "")
	var conflicts *store.UndoError
	if errors.As(err, &conflicts) {
		return res, errors.New(conflictText(conflicts.Conflicts, in.Resolve))
	}
	return res, err
}

// conflictText lists what's in the way, one line each, and what can be done about it.
func conflictText(cs []store.UndoConflict, resolve store.UndoResolve) string {
	var b strings.Builder
	fmt.Fprintf(&b, "nothing undone: later work is in the way, in %s\n", CountOf(len(cs), "place"))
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

// UndoSummary is what an undo did, for stderr: a line, then one for each thing to look at.
func UndoSummary(res store.UndoResult, dryRun bool) string {
	var b strings.Builder
	did := "undid"
	if dryRun {
		did = "would undo"
	}
	fmt.Fprintf(&b, "%s %s, in %s", did, CountOf(len(res.Undone), "change"), CountOf(len(res.Rows), "row"))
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

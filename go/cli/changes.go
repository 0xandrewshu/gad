package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// ChangeList is the output of `gad changes list` (schema/changes.v1.json): the changes that
// touched a plan, and their items for it, both oldest first. Flat, like a plan document: each
// item names its change.
type ChangeList struct {
	Changes     []store.ChangeRow  `json:"changes"`
	ChangeItems []store.ChangeItem `json:"change_items"`
}

// commitRe is what --commit takes: a commit hash, or the start of one.
var commitRe = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// runListChanges prints a plan's history, or one session's changes in every plan. It works for a
// deleted plan too. --session, --workspace, --branch, --commit, --agent, --host and --user keep only the
// changes that match.
func runListChanges(env Env, args []string) int {
	fs := newFlagSet(env, "gad changes list")
	dbPath := dbFlag(env, fs) // registers --session too, as the session to record a write under
	agent := fs.String("agent", "", "only changes made by this agent ($AI_AGENT when it ran)")
	host := fs.String("host", "", "only changes made on this host")
	user := fs.String("user", "", "only changes made by this user ($USER when it ran)")
	workspace := fs.String("workspace", "", "only changes made in this workspace, an ID or slug of `gad workspaces list`")
	branch := fs.String("branch", "", "only changes made on this branch, in any directory")
	commit := fs.String("commit", "", "only changes made with this commit checked out; its first 4 characters or more")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	// Read from the arguments, not the flag: its default is this command's own session.
	session, bySession := flagValue(args, "session")
	if len(pos) > 1 || (len(pos) == 0 && !bySession && *workspace == "") {
		return usageError(env, "changes list: want one <plan-id>, or --session <id> or --workspace <slug> for its changes in every plan")
	}
	if *commit != "" && !commitRe.MatchString(*commit) {
		return usageError(env, "changes list: --commit %q: want 4 to 64 characters of a commit hash", *commit)
	}
	if len(pos) == 1 && !plan.ValidID(pos[0]) {
		return fail(env, "plan_id %s is not a lowercase UUIDv7", pos[0])
	}
	var st *store.Store
	if len(pos) == 1 {
		if st, code = openFor(env, *dbPath, "plan", pos[0]); st == nil {
			return code
		}
	} else {
		var err error
		if st, err = openExisting(env, *dbPath); errors.Is(err, errNoDB) {
			return fail(env, "no database at %s", *dbPath)
		} else if err != nil {
			return fail(env, "%v", err)
		}
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	var list ChangeList
	ctx := context.Background()
	in := map[string]bool{} // the IDs of the workspaces that --workspace and --branch keep
	byWorkspace := *workspace != "" || *branch != ""
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		if byWorkspace {
			all, err := tx.Workspaces(ctx)
			if err != nil {
				return err
			}
			if *workspace != "" {
				w, err := findWorkspace(all, *workspace)
				if err != nil {
					return err
				}
				all = []store.Workspace{w}
			}
			for _, w := range all {
				in[w.ID] = *branch == "" || is(w.Branch, *branch)
			}
		}
		switch {
		case len(pos) == 1:
			list.Changes, list.ChangeItems, err = tx.Changes(ctx, pos[0])
		case bySession:
			list.Changes, list.ChangeItems, err = tx.SessionChanges(ctx, session)
		default:
			for id := range in { // only --workspace's
				list.Changes, list.ChangeItems, err = tx.WorkspaceChanges(ctx, id)
			}
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if len(pos) == 1 && len(list.Changes) == 0 {
		return fail(env, "plan not found: %s (no changes recorded for it)", pos[0])
	}
	if bySession || byWorkspace || *commit != "" || *agent != "" || *host != "" || *user != "" {
		list = list.filter(func(c store.ChangeRow) bool {
			return (!bySession || is(c.Session, session)) && (*agent == "" || is(c.Agent, *agent)) &&
				(*host == "" || is(c.Host, *host)) && (*user == "" || is(c.User, *user)) &&
				(!byWorkspace || c.WorkspaceID != nil && in[*c.WorkspaceID]) &&
				(*commit == "" || c.CommitHash != nil && strings.HasPrefix(*c.CommitHash, strings.ToLower(*commit)))
		})
	}
	return output(env, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(list)
	})
}

// getPlanAsOf prints a plan as it was right after a change.
func getPlanAsOf(env Env, dbPath, planID, changeID string) int {
	st, code := openFor(env, dbPath, "plan", planID)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	var doc plan.Document
	ctx := context.Background()
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		doc, err = tx.PlanAsOf(ctx, planID, changeID)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return fail(env, "%v (as of change %s)", err, changeID)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, func(w io.Writer) error { return plan.Encode(w, doc) })
}

// filter keeps the changes keep accepts, and their items.
func (l ChangeList) filter(keep func(store.ChangeRow) bool) ChangeList {
	out := ChangeList{Changes: []store.ChangeRow{}, ChangeItems: []store.ChangeItem{}}
	ids := map[string]bool{}
	for _, c := range l.Changes {
		if keep(c) {
			out.Changes = append(out.Changes, c)
			ids[c.ID] = true
		}
	}
	for _, i := range l.ChangeItems {
		if ids[i.ChangeID] {
			out.ChangeItems = append(out.ChangeItems, i)
		}
	}
	return out
}

// is reports whether a nullable field holds v.
func is(field *string, v string) bool { return field != nil && *field == v }

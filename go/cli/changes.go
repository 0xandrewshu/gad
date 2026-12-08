package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"

	"gad/internal/ops"

	"gad/internal/plan"
)

// ChangeList is the output of `gad changes list` (ops.ChangeList).
type ChangeList = ops.ChangeList

// commitRe is what --commit takes: a commit hash, or the start of one.
var commitRe = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// runListChanges prints a plan's history, or one session's changes in every plan. It works for a
// deleted plan too. --session, --workspace, --machine, --branch, --commit, --agent, --host and --user keep only the
// changes that match.
func runListChanges(env Env, args []string) int {
	fs := newFlagSet(env, "gad changes list")
	dbPath := dbFlag(env, fs) // registers --session too, as the session to record a write under
	agent := fs.String("agent", "", "only changes made by this agent ($AI_AGENT when it ran)")
	host := fs.String("host", "", "only changes made on this host")
	user := fs.String("user", "", "only changes made by this user ($USER when it ran)")
	workspace := fs.String("workspace", "", "only changes made in this workspace, an ID or slug of `gad workspaces list`")
	machine := fs.String("machine", "", "only changes made on this machine, an ID or slug of `gad machines list`")
	branch := fs.String("branch", "", "only changes made on this branch, in any directory")
	commit := fs.String("commit", "", "only changes made with this commit checked out; its first 4 characters or more")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	// Read from the arguments, not the flag: its default is this command's own session.
	session, bySession := flagValue(args, "session")
	if len(pos) > 1 || (len(pos) == 0 && !bySession && *workspace == "" && *machine == "") {
		return usageError(env, "changes list: want one <plan-id>, or --session <id>, --workspace <slug> or --machine <slug> for its changes in every plan")
	}
	if *commit != "" && !commitRe.MatchString(*commit) {
		return usageError(env, "changes list: --commit %q: want 4 to 64 characters of a commit hash", *commit)
	}
	if len(pos) == 1 && !plan.ValidID(pos[0]) && (!env.remoteFor(*dbPath) || !ops.IsRef("plan", pos[0])) {
		return fail(env, "plan_id %s is not a lowercase UUIDv7", pos[0])
	}
	in := ops.ChangesInput{
		PlanID: argAt(pos, 0), Session: session, BySession: bySession, Workspace: *workspace, Machine: *machine,
		Branch: *branch, Commit: *commit, Agent: *agent, Host: *host, User: *user,
	}
	if env.remoteFor(*dbPath) {
		q := url.Values{
			"plan": {in.PlanID}, "workspace": {in.Workspace}, "machine": {in.Machine}, "branch": {in.Branch},
			"commit": {in.Commit}, "agent": {in.Agent}, "host": {in.Host}, "user": {in.User},
		}
		if bySession {
			q["session"] = []string{session}
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/changes", query: q})
	}
	if len(pos) == 0 {
		if st, err := openExisting(env, *dbPath); errors.Is(err, errNoDB) {
			return fail(env, "no database at %s", *dbPath)
		} else if err != nil {
			return fail(env, "%v", err)
		} else {
			st.Close() //nolint:errcheck // only read from: nothing to lose
		}
	}
	list, code, ok := viewOp(env, *dbPath, "plan", in.PlanID, ops.ListChanges, in)
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(list)
	})
}

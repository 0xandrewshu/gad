package cli

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gad/internal/ops"
)

// runSearchPlans finds text in a plan, or in every active plan of the repo, without regard to case.
func runSearchPlans(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans search")
	dbPath := dbFlag(env, fs)
	limit := fs.Int("limit", 50, "print at most this many lines; 0 for all")
	planStatus := planStatusFlag(fs)
	allRepos := allReposFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `plans search: want [<plan>] "<text>"`)
	}
	ids, text := pos[:len(pos)-1], pos[len(pos)-1]
	switch {
	case strings.TrimSpace(text) == "":
		return usageError(env, "plans search: the text is empty")
	case len(ids) == 1 && strings.TrimSpace(ids[0]) == "": // a server would take plan= for no plan, and search them all
		return usageError(env, `plans search: the <plan> is empty; to search every plan, give only the "<text>"`)
	case len(ids) == 1 && (flagSet(fs, "plan-status") || *allRepos):
		return usageError(env, "plans search: --plan-status and --all-repos are for searching across plans; drop them, or the <plan>")
	case !validPlanStatus(*planStatus):
		return usageError(env, "plans search: --plan-status %q: want %s or all", *planStatus, joinStatuses())
	case *limit < 0:
		return usageError(env, "plans search: --limit is 0 or more")
	}
	in := ops.SearchInput{IDs: ids, Text: text, PlanStatus: *planStatus, Limit: *limit}
	if env.remoteFor(*dbPath) {
		q := url.Values{"q": {text}, "plan_status": {*planStatus}, "limit": {strconv.Itoa(*limit)}, "repo": env.repoNames(*allRepos || len(ids) == 1)}
		if len(ids) == 1 {
			q.Set("plan", ids[0])
		}
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/search", query: q})
	}
	found := ops.Found{Matches: []ops.FoundLine{}}
	st, err := openExisting(env, *dbPath)
	switch {
	case errors.Is(err, errNoDB) && len(ids) == 0: // no database yet means no plans
	case errors.Is(err, errNoDB):
		return fail(env, "plan not found: %s (no database at %s)", ids[0], *dbPath)
	case err != nil:
		return fail(env, "%v", err)
	default:
		st.Close() //nolint:errcheck // only read from: nothing to lose
		in.Repos = env.repoNames(*allRepos || len(ids) == 1)
		var code int
		var ok bool
		if found, code, ok = viewOp(env, *dbPath, "plan", argAt(ids, 0), ops.SearchPlans, in); !ok {
			return code
		}
	}
	if note := found.LimitNote(*limit); note != "" {
		fmt.Fprintln(env.Stderr, note) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return output(env, encodeIndented(found))
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gad/internal/ops"
	"gad/internal/plan"

	"gad/api"
	"gad/internal/config"
)

// serverClient is the HTTP client for calls to a gad server. It follows no redirect: Go's client would re-send the body
// and the Gad-Where header to wherever one points, keep the token on a downgrade from https to http on the same host,
// and turn a 302 after a POST into a GET whose 200 would read as saved. A server that answers
// with one is misconfigured, or isn't the one configured.
var serverClient = &http.Client{CheckRedirect: func(req *http.Request, _ []*http.Request) error {
	return fmt.Errorf("%w to %s", errRedirect, req.URL.Redacted())
}}

// errRedirect is a server's answer that points elsewhere: gad doesn't follow it.
var errRedirect = errors.New("the server answered with a redirect, which gad doesn't follow; check its url in [servers] of ~/.config/gad/config.toml")

// checkServer asks the gad server at url for its protocols before a first call, and says which side to update when
// they don't share one.
func checkServer(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/api/version", nil)
	if err != nil {
		return err
	}
	resp, err := serverClient.Do(req)
	if err != nil {
		if errors.Is(err, errRedirect) {
			return fmt.Errorf("%s: %w", url, err)
		}
		return fmt.Errorf("can't reach %s: %w", url, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read in full below
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	var info api.VersionInfo
	if resp.StatusCode != http.StatusOK || json.Unmarshal(raw, &info) != nil || info.Changes == "" {
		return fmt.Errorf("%s answered %s to /api/version; is it a gad server? (gad serve, and serve.hosts on that machine)", url, resp.Status)
	}
	return api.CheckProtocol(info)
}

// remoteFor reports whether a command whose database is path goes to the server in effect (server.name, GAD_SERVER):
// one is set, and --db, GAD_DB or a db.path closer to the command doesn't name a database of this machine instead.
func (env Env) remoteFor(path string) bool {
	c := env.Config
	return c != nil && c.Server != "" && path == c.DBPath && !env.dbGiven()
}

// call is one command's call to a server (Note 1): the refs it was given go in path as typed, its flags in query, and
// its input, as it read it, in body.
type call struct {
	method, path string
	query        url.Values
	body         []byte
	markdown     bool   // body is markdown, not JSON
	argument     bool   // body was given as an argument, not on stdin: errors name it <argument>
	dryRun       bool   // --dry-run: the server rolls back
	hint         string // how to see a write's result, if its output can't be written
	stderrLast   bool   // the command prints its stderr lines after its output, not before
	// reshape, when set, changes a read's answer before it's printed: for what an older server may not do itself.
	reshape func(body []byte) ([]byte, error)
	// honored, when set, refuses an answer whose headers show the server didn't do what was asked: for what an older
	// server ignores.
	honored func(http.Header) error
}

// callTimeout bounds one call.
var callTimeout = 2 * time.Minute

// answer is a server's answer to a call that succeeded.
type answer struct {
	body   []byte
	header http.Header
}

// doCall sends c to the server in effect, with this machine's token and where the command runs (api.Where). On a
// failure it prints the error as the command would, `gad: <error>`, and returns the exit code the server gave.
func (env Env) doCall(c call) (answer, int) {
	conf := env.Config
	tokens, err := config.ReadTokens(conf.GlobalDir)
	if err != nil {
		return answer{}, fail(env, "%s: %v", env.cmd, err)
	}
	tok := tokens[conf.ServerURL]
	if tok.Token == "" {
		return answer{}, fail(env, "%s: this machine hasn't joined the server %s (%s): run gad machines join %s <code>, with a code from gad machines invite on that machine",
			env.cmd, conf.Server, conf.ServerURL, conf.Server)
	}
	where, err := json.Marshal(env.where())
	if err != nil {
		return answer{}, fail(env, "%s: %v", env.cmd, err)
	}
	if strings.Contains(c.path, commaInRef) { // no ID, slug or number has one
		return answer{}, usageError(env, "%s: a reference has a comma, which no ID or slug has; give each one as its own argument", env.cmd)
	}
	if len(c.body) > api.MaxCallBody {
		return answer{}, fail(env, "%s: the input is %d MB, over the %d MB a server takes", env.cmd, len(c.body)>>20, api.MaxCallBody>>20)
	}
	q := url.Values{}
	for k, v := range c.query {
		q[k] = v
	}
	if c.dryRun {
		q.Set("dry_run", "1")
	}
	if env.force != nil && *env.force {
		q.Set("force", "1")
	}
	if c.argument {
		q.Set("input", "argument")
	}
	target := conf.ServerURL + c.path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	var body io.Reader
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	req, err := http.NewRequestWithContext(ctx, c.method, target, body)
	if err != nil {
		return answer{}, fail(env, "%s: %v", env.cmd, err)
	}
	req.Header.Set("Authorization", "Bearer "+tok.Token)
	req.Header.Set(api.WhereHeader, string(where))
	req.Header.Set(api.ProtocolHeader, strconv.Itoa(api.Protocol))
	switch {
	case c.markdown:
		req.Header.Set("Content-Type", "text/markdown; charset=utf-8")
	case c.body != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	resp, err := serverClient.Do(req)
	if err != nil {
		env.logCall(c, nil, start)
		switch {
		case errors.Is(err, errRedirect):
			return answer{}, fail(env, "%s: %s (%s): %v", env.cmd, conf.Server, conf.ServerURL, err)
		case errors.Is(err, context.DeadlineExceeded):
			return answer{}, fail(env, "%s", env.timedOut(c))
		}
		return answer{}, fail(env, "%s: can't reach the server %s (%s): %v", env.cmd, conf.Server, conf.ServerURL, err)
	}
	defer resp.Body.Close() //nolint:errcheck // read in full below
	env.logCall(c, resp, start)
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxAnswer)+1))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return answer{}, fail(env, "%s", env.timedOut(c))
		}
		return answer{}, fail(env, "%s: the server %s: %v", env.cmd, conf.ServerURL, err)
	}
	if len(raw) > maxAnswer {
		return answer{}, fail(env, "%s: the server %s answered more than %d MB, more than this gad reads", env.cmd, conf.ServerURL, maxAnswer>>20)
	}
	if resp.StatusCode/100 != 2 {
		var e api.V1Error
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return answer{}, fail(env, "%s: the server %s answered %s; is it a gad server?", env.cmd, conf.ServerURL, resp.Status)
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			msg := fmt.Sprintf("%s: the server %s (%s) refused this machine's token: %s", env.cmd, conf.Server, conf.ServerURL, e.Error)
			if !strings.Contains(e.Error, "machines join") && !strings.Contains(e.Error, "machines invite") {
				msg += fmt.Sprintf(". To join it again: gad machines join %s <code>, with a code from gad machines invite on that machine", conf.Server)
			}
			return answer{}, fail(env, "%s", msg)
		}
		switch e.Exit {
		case ExitUsage:
			return answer{}, usageError(env, "%s", e.Error)
		case ExitFix:
			fail(env, "%s", e.Error)
			return answer{}, ExitFix
		}
		return answer{}, fail(env, "%s", e.Error)
	}
	for _, w := range resp.Header.Values(api.WarningHeader) {
		fmt.Fprintf(env.Stderr, "gad: warning: %s\n", w) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if env.saved != nil {
		env.saved.after = append(env.saved.after, resp.Header.Values(api.WarningAfterHeader)...)
	}
	return answer{body: raw, header: resp.Header}, ExitOK
}

// timedOut says a call ran out of time. The server may have saved a write before its answer came, so a retry could
// repeat it: check first.
func (env Env) timedOut(c call) string {
	conf := env.Config
	msg := fmt.Sprintf("%s: the server %s (%s) didn't answer within %s", env.cmd, conf.Server, conf.ServerURL, callTimeout)
	if c.method != http.MethodGet && !c.dryRun {
		msg += "; it may have saved the change before it answered: check with a get, or gad changes list, before trying again"
	}
	return msg
}

// logCall logs a call to the server, with the request ID the server logs it under, to match the two logs. It logs the
// method, never the path, which holds what the command was given.
func (env Env) logCall(c call, resp *http.Response, start time.Time) {
	if env.Logger == nil {
		return
	}
	attrs := []any{"cmd", env.cmd, "server", env.Config.Server, "method", c.method, "duration_ms", time.Since(start).Milliseconds()}
	if resp == nil {
		env.Logger.Error("server call failed", attrs...)
		return
	}
	env.Logger.Info("server call", append(attrs, "status", resp.StatusCode, "request_id", resp.Header.Get("X-Request-Id"))...)
}

// callServer sends c and prints the answer as the command prints its own: warnings and its other stderr lines, the
// body on stdout, and for a dry run that nothing was saved.
func (env Env) callServer(c call) int {
	a, code := env.doCall(c)
	if code != ExitOK {
		return code
	}
	if c.honored != nil {
		if err := c.honored(a.header); err != nil {
			return fail(env, "%v", err)
		}
	}
	lines := func() {
		for _, line := range a.header.Values(api.StderrHeader) {
			if text, err := strconv.Unquote(line); err == nil {
				line = text
			}
			fmt.Fprintln(env.Stderr, line) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
	if !c.stderrLast {
		lines()
	}
	write := c.method != http.MethodGet
	if c.reshape != nil {
		body, err := c.reshape(a.body)
		if err != nil {
			return fail(env, "%v", err)
		}
		a.body = body
	}
	code = writeSaved(env, bytes.NewBuffer(a.body), write && !c.dryRun, c.hint)
	if code == ExitOK && write {
		code = dryRunNote(env, c.dryRun)
	}
	if c.stderrLast && (code == ExitOK || code == ExitSaved) {
		lines()
	}
	return code
}

// fetchServer sends c and decodes the answer as an O: for a command that does more with what the server has (tasks
// check). On a failure it has printed the error, and ok is false.
func fetchServer[O any](env Env, c call) (out O, code int, ok bool) {
	a, code := env.doCall(c)
	if code != ExitOK {
		return out, code, false
	}
	if err := json.Unmarshal(a.body, &out); err != nil {
		return out, fail(env, "%s: the server %s answered something this gad can't read: %v", env.cmd, env.Config.ServerURL, err), false
	}
	return out, ExitOK, true
}

// joinRefs puts several references in one path segment, as the server's {tasks} takes them. A comma inside one is
// %2C, which doCall refuses: the server splits on commas, so tasks delete 'a,b' would delete two.
func joinRefs(refs []string) string {
	esc := make([]string, len(refs))
	for i, r := range refs {
		esc[i] = strings.ReplaceAll(url.PathEscape(r), ",", commaInRef)
	}
	return strings.Join(esc, ",")
}

// commaInRef is a comma inside a reference, in a path joinRefs made.
const commaInRef = "%2C"

// maxAnswer is the most of an answer a client reads (api.MaxAnswer); a var, for tests.
var maxAnswer = api.MaxAnswer

// where is what a call says about where the command runs: its provenance, and for a write the checkout.
func (env Env) where() api.Where {
	w := api.Where{Command: env.cmd}
	if c := env.change; c != nil {
		w.Session, w.Actor, w.Agent, w.User, w.Cwd, w.Host = c.Session, c.Actor, c.Agent, c.User, c.Cwd, c.Host
		w.UserAsked = c.UserAsked
		if c.Place != nil {
			p := c.Place()
			w.Repo, w.Directory, w.Branch, w.Commit = p.Repo, p.Directory, p.Branch, p.Commit
		}
	}
	return w
}

// remoteInput reads a command's input as it is, to send to a server, which parses it: the argument when it's JSON, or
// stdin. errNoInput when stdin is empty. argument says the input was the argument, which errors name <argument>.
func remoteInput(env Env, arg string) (data []byte, argument bool, err error) {
	data, name, err := readInput(env, arg)
	if err != nil {
		return nil, false, err
	}
	return data, name == "<argument>", nil
}

// The five verbs of a noun whose commands take the same shapes (blockers, comments, notes, phases, links), through a
// server: each sends what the command was given, after the checks it makes before opening a database.

// remoteGet is `<noun> get <ref>…`: the references go in the path as given.
func (env Env) remoteGet(noun string, refs []string) int {
	return env.callServer(call{method: http.MethodGet, path: "/api/v1/" + noun + "/" + joinRefs(refs)})
}

// remoteCreate is `<noun> create [json]`: the input as given.
func (env Env) remoteCreate(noun, arg string, dryRun bool) int {
	body, argument, err := remoteInput(env, arg)
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	return env.callServer(call{
		method: http.MethodPost, path: "/api/v1/" + noun, body: body, argument: argument, dryRun: dryRun,
		hint: "to see the result: gad " + noun + " list <plan-id>",
	})
}

// remoteUpdate is `<noun> update <ref> [json]` or `<noun> update [body]`, read as updateArgs reads it.
func (env Env) remoteUpdate(pos []string, noun, one, table string, dryRun bool) int {
	usage := fmt.Sprintf("%s update: want <%s-id> [json], or a body with several %s", noun, one, noun)
	if len(pos) > 2 {
		return usageError(env, "%s", usage)
	}
	var id, arg string
	switch {
	case len(pos) == 2:
		id, arg = pos[0], pos[1]
	case len(pos) == 1 && (plan.ValidID(pos[0]) || ops.IsRef(table, pos[0])):
		id = pos[0]
	case len(pos) == 1:
		arg = pos[0]
	}
	body, argument, err := remoteInput(env, arg)
	if errors.Is(err, errNoInput) && id == "" {
		return usageError(env, "%s on stdin", usage)
	}
	if err != nil {
		return failInput(env, err, wantFields)
	}
	c := call{
		method: http.MethodPatch, path: "/api/v1/" + noun, body: body, argument: argument, dryRun: dryRun,
		hint: "to see the result: gad " + noun + " get <" + one + "-id>",
	}
	if id != "" {
		c.path, c.hint = c.path+"/"+url.PathEscape(id), "to see the result: gad "+noun+" get "+id
	}
	return env.callServer(c)
}

// remoteDelete is `<noun> delete <ref>…` or a body on stdin, read as deleteArgs reads it.
func (env Env) remoteDelete(pos []string, noun, one string, dryRun bool) int {
	return env.remoteDeleteWith(pos, noun, one, dryRun, nil)
}

// remoteDeleteWith is remoteDelete with the command's own options in the query.
func (env Env) remoteDeleteWith(pos []string, noun, one string, dryRun bool, q url.Values) int {
	if len(pos) > 0 {
		if _, err := idsInputFor(pos, noun, one); err != nil {
			return fail(env, "%v", err)
		}
		return env.callServer(call{method: http.MethodDelete, path: "/api/v1/" + noun + "/" + joinRefs(pos), query: q, dryRun: dryRun, hint: lostDeletes})
	}
	body, _, err := remoteInput(env, "")
	if errors.Is(err, errNoInput) {
		return usageError(env, "%s delete: want <%s-id>…, or a body with a %s list on stdin", noun, one, noun)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	return env.callServer(call{method: http.MethodDelete, path: "/api/v1/" + noun, body: body, query: q, dryRun: dryRun, hint: lostDeletes})
}

// boolQuery is a flag as a query value: "1", or "" to leave it out.
func boolQuery(b bool) string {
	if b {
		return "1"
	}
	return ""
}

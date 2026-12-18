// Package agent runs one coding agent in the background and returns its reply.
// The agent has a full shell, so it can do whatever the user
// running gad can (SECURITY.md). The flags only keep it from the hooks, MCP servers, plugins
// and skills of the user or the project.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"gad/internal/shellenv"
)

// Request is what an agent is asked.
type Request struct {
	Dir     string   // the root of the git checkout it works in and can read
	AddDirs []string // the roots of more checkouts it can read, such as other repos' (--add-dir)
	// ReadDirs are the roots of more checkouts it can read, like AddDirs, but whose AGENTS.md it isn't
	// given: those of the folders the user opened to agents (Repos).
	ReadDirs []string
	// Folders are folders it can read whole, but their git repos' .git and git-ignored files and every .env: those
	// of agents.read_dirs. Their AGENTS.md isn't given to it either.
	Folders []string
	Prompt  string
	Schema  string // the JSON schema of the reply
	Session string // recorded on what the agent changes with gad
	// ClaudeSession is the ID (a UUID) that Claude Code keeps the run's transcript under. Empty, Run picks one.
	ClaudeSession string
	Model         Model
	// ReadOnly gives it no shell, only the tools that read files, so it can't change anything: for an agent that reviews
	// another's work.
	ReadOnly bool
}

// Model is what a run is done with, as the config has it (agents.author, agents.reviewer). Empty is Claude Code's default.
type Model struct {
	Name   string `json:"name"`
	Effort string `json:"effort"`
}

// Reply is what it answered.
type Reply struct {
	Output  json.RawMessage // a value that fits the schema
	Session string          // the agent's own session ID, which names its transcript
}

// Problem is why there's no reply.
type Problem string

const (
	NotInstalled Problem = "not_installed"
	Outdated     Problem = "outdated" // it lacks a flag that gad gives it
	NotLoggedIn  Problem = "not_logged_in"
	UsageLimit   Problem = "usage_limit"
	TooSlow      Problem = "too_slow"
	Stopped      Problem = "stopped"
	BadReply     Problem = "bad_reply" // it finished without a reply that fits
	Failed       Problem = "failed"    // anything else
)

// Error is a run that gave no reply.
type Error struct {
	Problem Problem
	Detail  string // what the agent or the system said, if anything
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return string(e.Problem)
	}
	return string(e.Problem) + ": " + e.Detail
}

// Claude runs Claude Code. The zero value is ready to use.
type Claude struct {
	Timeout time.Duration // 0 means DefaultTimeout
	// Gad is the gad program that the agent's `gad` runs, on the database at DB. With either empty, it's whatever
	// its PATH finds.
	Gad, DB string
	// Server, in place of DB, is the gad server that the agent's `gad` talks to, as server.name has it: a client
	// daemon's runs.
	Server string
	// Home is the daemon's global config folder ($GAD_HOME), where its server's name and token are: the agent's `gad`
	// reads them there, though the run's environment has no GAD_ variables. "" is the default folder.
	Home string
	// Env is the environment for a program started in a folder: gad serve's is what the user's shell sets up there
	// (shellenv), so that claude and what it runs find the tools and versions they would in a terminal. Nil is this
	// process's own.
	Env func(ctx context.Context, dir string) []string
	Log *slog.Logger // where it says which folders it left out of a run, and which claude it started; nil says nothing
}

const (
	// DefaultTimeout is far more than most replies take. A reply that works at a high effort can run for minutes.
	DefaultTimeout = 10 * time.Minute

	maxOutput = 4 << 20
	maxErrors = 64 << 10
	stopGrace = 3 * time.Second // between asking the agent to stop and killing it
)

// claudeCommand is the program. No setting names it, so a cloned repo's config can't choose what runs.
const claudeCommand = "claude"

// Installed reports whether there's an agent to run: a claude on the PATH of the home folder's environment.
func (c Claude) Installed() bool {
	home, _ := os.UserHomeDir() //nolint:errcheck // without one, the folder it's started in is the working one
	_, err := shellenv.LookPath(claudeCommand, c.environ(context.Background(), home))
	return err == nil
}

// environ is the environment for a program started in dir.
func (c Claude) environ(ctx context.Context, dir string) []string {
	if c.Env == nil {
		return os.Environ()
	}
	return c.Env(ctx, dir)
}

// Run starts an agent, waits for its reply, and returns it. Every error is an *Error. When ctx ends,
// the agent and whatever it started are stopped.
func (c Claude) Run(ctx context.Context, r Request) (Reply, error) {
	base := c.environ(ctx, r.Dir)
	claudePath, err := shellenv.LookPath(claudeCommand, base) // absolute: it runs in another directory
	if err != nil {
		return Reply{}, &Error{NotInstalled, err.Error()}
	}
	var dirs []string // the rules below name files as the agent sees them
	add := func(d string, must bool) error {
		d, err := filepath.EvalSymlinks(d)
		if err == nil {
			d, err = filepath.Abs(d)
		}
		switch {
		case err != nil && must:
			return err
		case err == nil && !slices.Contains(dirs, d):
			dirs = append(dirs, d)
		}
		return nil
	}
	for _, d := range append([]string{r.Dir}, r.AddDirs...) {
		if err := add(d, true); err != nil {
			return Reply{}, failed(err)
		}
	}
	own := len(dirs) // the first ones, whose instructions it gets
	for _, d := range r.ReadDirs {
		_ = add(d, false) // one gone since it was found is left out
	}
	checkouts := len(dirs) // the rest are folders, read whole
	for _, d := range r.Folders {
		_ = add(d, false)
	}
	dir := dirs[0]
	timeout := c.Timeout
	if timeout == 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeoutCause(ctx, timeout, errTooSlow)
	defer cancel()

	// Files, not arguments: a checkout can have more ignored files than fit on a command line.
	tmp, err := os.MkdirTemp("", "gad-agent-")
	if err != nil {
		return Reply{}, failed(err)
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // a leftover holds file names and AGENTS.md, readable only by the user
	// A checkout it works in has to be checked. One it's only given to read, or a folder, is skipped when it can't be:
	// the run goes on without it.
	closed := make([][]string, len(dirs))
	var skipped []skip
	left := map[int]bool{} // the dirs skipped, by their place
	for i, d := range dirs {
		var inside []skip
		if i >= checkouts {
			var keep []string
			for j, k := range dirs[:checkouts] {
				if !left[j] {
					keep = append(keep, k)
				}
			}
			closed[i], inside, err = folderClosed(ctx, d, keep...)
		} else {
			closed[i], err = ignored(ctx, d)
		}
		switch {
		case err == nil:
			skipped = append(skipped, inside...)
		case i < own || ctx.Err() != nil:
			return Reply{}, stopOr(ctx, fmt.Errorf("list the files that git ignores in %s, to keep the agent out of them: %w", d, err))
		default:
			left[i], skipped = true, append(skipped, skip{d, err.Error()})
		}
	}
	home, _ := os.UserHomeDir() // without one, any checkout around a folder counts
	if home != "" {
		if h, err := filepath.EvalSymlinks(home); err == nil {
			home = h // as dirs are
		}
	}
	around, refused, err := enclosingClosed(ctx, dirs[checkouts:], home)
	if err != nil {
		return Reply{}, stopOr(ctx, err)
	}
	for i, names := range around {
		closed[checkouts+i] = append(closed[checkouts+i], names...)
		if why := refused[i]; why != nil && !left[checkouts+i] {
			left[checkouts+i], skipped = true, append(skipped, skip{dirs[checkouts+i], why.Error()})
		}
	}
	var out []string // the folders skipped whole
	var kept []string
	var keptClosed [][]string
	for i, d := range dirs {
		if left[i] {
			out = append(out, d)
		} else {
			kept, keptClosed = append(kept, d), append(keptClosed, closed[i])
		}
	}
	dirs, closed = kept, keptClosed // the first own of them are as they were
	for _, s := range skipped {
		if c.Log != nil {
			c.Log.Warn("an agent can't read a folder: gad couldn't check what to keep it out of", "folder", s.dir, "why", s.why)
		}
	}
	var env []string // more of the agent's environment
	if !r.ReadOnly && c.Gad != "" && (c.DB != "" || c.Server != "") {
		if env, err = c.gadOnPath(tmp, r.Session, shellenv.Get(base, "PATH")); err != nil {
			return Reply{}, failed(err)
		}
	}
	r.Prompt += skippedPrompt(skipped)
	if !r.ReadOnly {
		r.Prompt += shellPrompt
	}
	settings, err := settings(dirs, closed, out)
	if err != nil {
		return Reply{}, failed(err)
	}
	settingsFile := filepath.Join(tmp, "settings.json")
	if err := os.WriteFile(settingsFile, settings, 0o600); err != nil {
		return Reply{}, failed(err)
	}
	instructionsFile := ""
	if text := allInstructions(dirs[:own], closed[:own]); text != nil {
		instructionsFile = filepath.Join(tmp, "instructions.md")
		if err := os.WriteFile(instructionsFile, text, 0o600); err != nil {
			return Reply{}, failed(err)
		}
	}

	// Claude Code keeps the transcript under this ID. It's chosen before the run, so that the log names it for one that
	// gives no reply too.
	id := r.ClaudeSession
	if id == "" {
		id = uuid.NewString()
	}
	// claudePath is where claudeCommand ("claude") was found, in an absolute folder on the PATH that the user's shell sets
	// up in r.Dir. No gad setting or request names the program, and it starts without a shell. What
	// varies (the model, the effort, the folders) is one argument each, and the prompt is on stdin.
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command
	cmd := exec.CommandContext(ctx, claudePath, append(args(settingsFile, instructionsFile, r, dirs[1:]), "--session-id", id)...) //nolint:gosec // as above
	if c.Log != nil {
		c.Log.Info("Agent session", "claude_session", id, "run", r.Session, "folder", dir)
		c.Log.Debug("Starting an agent", "claude", claudePath, "model", r.Model.Name, "effort", r.Model.Effort, "folder", dir, "path", shellenv.Get(base, "PATH"))
	}
	cmd.Dir, cmd.Env = dir, append(environ(base, dir), env...)
	cmd.Stdin = strings.NewReader(r.Prompt)
	stdout, stderr := &capped{max: maxOutput, full: cancel}, &capped{max: maxErrors}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// A process group of its own, so that stopping it also stops what it started. SIGINT would look like
	// a reply: Claude Code then exits 0.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = stopGrace
	if err := cmd.Start(); err != nil {
		return Reply{}, stopOr(ctx, err)
	}
	err = cmd.Wait()
	if ctx.Err() != nil || errors.Is(err, exec.ErrWaitDelay) {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // whatever of the group didn't stop when asked
	}
	if stdout.over {
		return Reply{}, &Error{BadReply, "it wrote too much"}
	}
	if ctx.Err() != nil {
		return Reply{}, stopOr(ctx, ctx.Err())
	}
	return read(stdout.Bytes(), stderr.String(), err)
}

var errTooSlow = errors.New("too slow")

func failed(err error) error { return &Error{Failed, err.Error()} }

// stopOr is err, unless it's only because ctx ended.
func stopOr(ctx context.Context, err error) error {
	switch {
	case ctx.Err() == nil:
		return failed(err)
	case errors.Is(context.Cause(ctx), errTooSlow):
		return &Error{TooSlow, ""}
	}
	return &Error{Stopped, ""}
}

// args are the flags that give the agent the tools to read files, and a shell unless r is ReadOnly, without the hooks, MCP
// servers, plugins and skills of the user or the project. An older Claude Code that doesn't know one of them refuses to start.
func args(settingsFile, instructionsFile string, r Request, addDirs []string) []string {
	tools := "Read,Grep,Glob"
	if !r.ReadOnly {
		tools += ",Bash"
	}
	a := []string{
		"-p", "--restricted", "--strict-mcp-config", "--disable-slash-commands",
		"--tools", tools, "--permission-mode", "dontAsk", "--permission-prompts", "none",
		"--settings", settingsFile,
	}
	if instructionsFile != "" {
		a = append(a, "--append-system-prompt-file", instructionsFile)
	}
	if r.Model.Name != "" {
		a = append(a, "--model", r.Model.Name)
	}
	if r.Model.Effort != "" {
		a = append(a, "--effort", r.Model.Effort)
	}
	for _, d := range addDirs {
		a = append(a, "--add-dir", d)
	}
	return append(a, "--output-format", "json", "--json-schema", r.Schema)
}

// keep are the variables that Claude Code needs to log in, or to find where it's set up.
var keep = []string{"CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}

// environ is env without what would make the run part of another session: an agent may have started gad.
func environ(env []string, dir string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(keep, k) {
			return false
		}
		return k == "PWD" || k == "OLDPWD" || k == "AI_AGENT" ||
			strings.HasPrefix(k, "CLAUDE") || strings.HasPrefix(k, "GAD_") || strings.HasPrefix(k, "GIT_")
	})
	return append(out, "PWD="+dir)
}

// ignored is what the agent is kept out of, relative to dir, a folder with a slash at the end: what git
// ignores there and in the repos inside it, such as submodules, and git's own folders, whose config can hold a password.
func ignored(ctx context.Context, dir string) ([]string, error) {
	closed := []string{".git", ".git/"}
	names, err := lsFiles(ctx, dir, "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	closed = append(closed, names...)

	// git lists no files inside another repo, only its folder.
	var inner []string
	others, err := lsFiles(ctx, dir, "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for _, name := range others {
		if strings.HasSuffix(name, "/") {
			inner = append(inner, name)
		}
	}
	staged, err := lsFiles(ctx, dir, "--stage")
	if err != nil {
		return nil, err
	}
	for _, line := range staged {
		if info, name, _ := strings.Cut(line, "\t"); strings.HasPrefix(info, "160000 ") { // a submodule
			inner = append(inner, name+"/")
		}
	}
	for _, name := range inner {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(filepath.Join(path, ".git")); err != nil { // not checked out
			closed = append(closed, name)
			continue
		}
		names, err := ignored(ctx, path)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			closed = append(closed, name+n)
		}
	}
	return closed, nil
}

func lsFiles(ctx context.Context, dir string, flags ...string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "ls-files", "-z"}, flags...)...) //nolint:gosec // a fixed git subcommand; dir is one argument
	// dir is the root of a checkout. If git can't read it, a repo around it would have the wrong answer.
	cmd.Env = append(environ(os.Environ(), dir), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			err = errors.New(said)
		}
		return nil, err
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == 0 }), nil
}

// settings keeps the agent out of what is closed in each checkout, and of every .env: its reply can end up
// in a committed plan.
func settings(dirs []string, closed [][]string, skipped []string) ([]byte, error) {
	var deny []string
	for _, s := range skipped {
		// Not one with a checkout it can read inside it: the rule would close that too.
		if !slices.ContainsFunc(dirs, func(d string) bool { return strings.HasPrefix(d, s+"/") }) {
			deny = append(deny, "Read(/"+literal(s)+"/**)")
		}
	}
	for i, dir := range dirs {
		deny = append(deny, "Read(/"+literal(dir)+"/**/.env)", "Read(/"+literal(dir)+"/**/.env.*)", "Read(/"+literal(dir)+"/**/.git/**)")
		for _, name := range closed[i] {
			deny = append(deny, rule(dir, name))
		}
	}
	// Every command is allowed. The deny rules hold the file tools only: a shell reads past them.
	return json.Marshal(map[string]any{"permissions": map[string]any{"allow": []string{"Bash"}, "deny": deny}})
}

// rule denies a file, or a folder and all in it when name ends with a slash. The path has to be absolute
// and start with two slashes: with one it's relative to the settings file, and denies nothing.
func rule(dir, name string) string {
	path := "Read(/" + literal(dir+"/"+name)
	if strings.HasSuffix(name, "/") {
		path += "**"
	}
	return path + ")"
}

var (
	specialRe = regexp.MustCompile(`[^a-zA-Z0-9/._@%+=:~*-]`)
	foreignRe = regexp.MustCompile(`[^\x00-\x7F]+`)
)

// literal is a path as a pattern. A character that could mean something there becomes "?", which stands
// for any one character, and letters such as é become "*", since a disk can store them in more than one
// way. At worst the rule covers another file too.
func literal(path string) string {
	path = strings.ReplaceAll(path, "*", "?")
	return specialRe.ReplaceAllString(foreignRe.ReplaceAllString(path, "*"), "?")
}

// allInstructions are those of each checkout: the one of a single checkout as it is, and with several each under
// a heading that names its folder.
func allInstructions(dirs []string, closed [][]string) []byte {
	if len(dirs) == 1 {
		return instructions(dirs[0], closed[0])
	}
	var b bytes.Buffer
	for i, dir := range dirs {
		if text := instructions(dir, closed[i]); text != nil {
			fmt.Fprintf(&b, "# The instructions of %s\n\n%s\n\n", dir, bytes.TrimSpace(text))
		}
	}
	if b.Len() == 0 {
		return nil
	}
	return b.Bytes()
}

// instructions are the project's, which the flags leave out. They're read here, so that a link to a file
// outside the checkout isn't followed, or one to a file in closed, which the agent couldn't read either.
func instructions(dir string, closed []string) []byte {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close() //nolint:errcheck // opened for reading
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if info, err := root.Stat(name); err != nil || !info.Mode().IsRegular() || info.Size() > maxInstructions {
			continue
		}
		if path, err := filepath.EvalSymlinks(filepath.Join(dir, name)); err != nil || isClosed(dir, path, closed) {
			continue
		}
		if text, err := root.ReadFile(name); err == nil && len(bytes.TrimSpace(text)) > 0 {
			return text
		}
	}
	return nil
}

const maxInstructions = 256 << 10

// isClosed reports whether a file is in closed, or in a folder that is. A disk may not tell a from A.
func isClosed(dir, path string, closed []string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return true
	}
	rel = strings.ToLower(filepath.ToSlash(rel))
	if base := filepath.Base(rel); base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	return slices.ContainsFunc(closed, func(name string) bool {
		name = strings.ToLower(name)
		return rel == name || (strings.HasSuffix(name, "/") && strings.HasPrefix(rel, name))
	})
}

// capped keeps the first max bytes written to it. full, when given, is called once there are more.
type capped struct {
	bytes.Buffer
	max  int
	over bool
	full func()
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.Len(); len(p) > room {
		c.Buffer.Write(p[:room])
		if !c.over && c.full != nil {
			c.full()
		}
		c.over = c.full != nil
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// ReadFrom keeps io.Copy from going around Write.
func (c *capped) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{c}, r)
}

var (
	loginRe = regexp.MustCompile(`(?i)not logged in|/login|invalid api key|oauth token|authentication`)
	limitRe = regexp.MustCompile(`(?i)\b(usage|session|weekly|daily|rate|hour|opus|sonnet|plan)\b.{0,12}\blimit|limit reached|(hit|reached) your .{0,30}limit`)
	flagRe  = regexp.MustCompile(`(?i)unknown option`)
)

// read makes a reply of what the agent printed, once it has exited by itself.
func read(stdout []byte, stderr string, exit error) (Reply, error) {
	var out struct {
		IsError bool            `json:"is_error"`
		Status  *int            `json:"api_error_status"`
		Result  string          `json:"result"`
		Output  json.RawMessage `json:"structured_output"`
		Session string          `json:"session_id"`
	}
	said := short(stderr)
	if err := json.Unmarshal(stdout, &out); err != nil {
		switch {
		case exit == nil:
			return Reply{}, &Error{BadReply, "its output isn't JSON"}
		case flagRe.MatchString(stderr):
			return Reply{}, &Error{Outdated, said}
		case said == "":
			said = exit.Error()
		}
		return Reply{}, &Error{classify(stderr+string(stdout), nil), said}
	}
	if out.IsError || exit != nil {
		if out.Result != "" {
			said = short(out.Result)
		} else if said == "" && exit != nil {
			said = exit.Error()
		}
		return Reply{}, &Error{classify(out.Result+stderr, out.Status), said}
	}
	// Exit 0 alone isn't a reply: one that can't fit the schema has none.
	if o := bytes.TrimSpace(out.Output); len(o) == 0 || bytes.Equal(o, []byte("null")) {
		return Reply{}, &Error{BadReply, short(out.Result)}
	}
	return Reply{Output: out.Output, Session: out.Session}, nil
}

func classify(said string, status *int) Problem {
	switch {
	case status != nil && *status == 401, loginRe.MatchString(said):
		return NotLoggedIn
	case status != nil && *status == 429, limitRe.MatchString(said):
		return UsageLimit
	}
	return Failed
}

// short is the start of s on one line, for a message.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 300 {
		return string(r[:300]) + "…"
	}
	return s
}

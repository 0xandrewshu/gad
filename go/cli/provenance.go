package cli

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gad/internal/config"
	"gad/internal/store"
)

// Where a change was made: the agent, host,
// user, working directory and session of the gad command that wrote it. A command that writes
// needs a session ID, checked in Run before the command opens the database.

// humanSession is the session a person sets, GAD_SESSION=human: recorded, with no transcript to
// check.
const humanSession = "human"

// sessionIDRe is what a session ID may contain: it becomes part of a file name to look for.
var sessionIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// writes reports whether noun verb, run with args, may write to the database: create, update and
// delete on every noun, `sync push`, `tasks next`, `tasks move`, `changes undo`, `requests cancel`, `requests apply`, `requests discard`, `requests propose`, `requests reopen`, `requests retry`, `requests unlink`, `plans replace`, `plans copy`, `plans tag`, `plans review`, `artifacts import`, `machines invite`, `machines merge`, `machines revoke`, and `start` and `finish`, unless --dry-run is given.
func writes(noun, verb string, args []string) bool {
	crud := slices.Contains([]string{"create", "update", "delete"}, verb)
	if !crud && !slices.Contains([]string{"sync push", "tasks next", "tasks move", "changes undo", "runs start", "tasks start", "tasks finish", "requests cancel", "requests apply", "requests discard", "requests propose", "requests reopen", "requests retry", "requests unlink", "plans replace", "plans copy", "plans tag", "plans review", "artifacts import", "machines invite", "machines merge", "machines revoke"}, noun+" "+verb) {
		return false
	}
	v, dry := flagValue(args, "dry-run")
	if b, err := strconv.ParseBool(v); dry && err == nil {
		return !b // --dry-run=false writes; a bare flag followed by a positional is a dry run
	}
	return !dry
}

// flagValue finds --name (or -name) in args, before any "--", and returns its value: the next
// argument, or what follows "=". ok is false when the flag isn't there. A bare boolean flag
// gives "true" when nothing follows it or the next argument is another flag.
func flagValue(args []string, name string) (value string, ok bool) {
	for i, a := range args {
		if a == "--" {
			break
		}
		f, isFlag := strings.CutPrefix(a, "--")
		if !isFlag {
			if f, isFlag = strings.CutPrefix(a, "-"); !isFlag {
				continue
			}
		}
		if f == name {
			if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				return args[i+1], true
			}
			return "true", true
		}
		if v, ok := strings.CutPrefix(f, name+"="); ok {
			return v, true
		}
	}
	return "", false
}

// flagCount counts how many times --name (or -name) appears in args, before any "--".
func flagCount(args []string, name string) int {
	n := 0
	for i := range args {
		if args[i] == "--" {
			break
		}
		if _, ok := flagValue(args[i:i+1], name); ok {
			n++
		}
	}
	return n
}

// session works out the session ID for a command, from --session, else $GAD_SESSION, else
// $CLAUDE_CODE_SESSION_ID, and checks it when the command writes. It returns the ID and, for a
// write that can't go ahead, the message to refuse it with.
func (env Env) session(args []string, write bool) (id string, refuse string) {
	fromClaude := false
	if flagCount(args, "session") > 1 {
		// The flag package keeps the last value; refuse rather than check one and record another.
		return "", "--session is given more than once"
	}
	if flagCount(args, "dry-run") > 1 {
		// The same for --dry-run: writes reads the first value, the command would use the last.
		return "", "--dry-run is given more than once"
	}
	if v, ok := flagValue(args, "session"); ok {
		id = v
	} else if v := env.Getenv("GAD_SESSION"); v != "" {
		id = v
	} else if v := env.Getenv("CLAUDE_CODE_SESSION_ID"); v != "" {
		id, fromClaude = v, true
	}
	if !write {
		return id, ""
	}
	if c := env.Getenv("CLAUDE_CODE_SESSION_ID"); c != "" && id == c {
		fromClaude = true // the same Claude Code session, passed by --session or GAD_SESSION
	}
	const how = "pass --session <id>, or set GAD_SESSION (GAD_SESSION=human for a person, in your shell profile); " +
		"in Claude Code, CLAUDE_CODE_SESSION_ID is used"
	switch {
	case id == "":
		return id, "this command writes, and every write records its session: " + how
	case id == humanSession:
		if name := env.agentEnv(); name != "" {
			return id, "session human marks a change as a person's, and " + name + " is set, so an agent is running this command: " +
				"use the session ID your agent has (CLAUDE_CODE_SESSION_ID in Claude Code). A person working in this " +
				"terminal unsets " + name + " first, or uses a shell without it"
		}
		return id, ""
	case !sessionIDRe.MatchString(id):
		return id, fmt.Sprintf("session %q: want letters, digits, '.', '_' and '-' only", id)
	}
	if path := env.Getenv("GAD_TRANSCRIPT"); path != "" {
		if !env.exists(path) {
			return id, fmt.Sprintf("session %s: GAD_TRANSCRIPT %s doesn't exist", id, path)
		}
		return id, ""
	}
	if fromClaude || strings.HasPrefix(env.Getenv("AI_AGENT"), "claude-code") {
		// A Claude Code transcript is ~/.claude/projects/<project>/<id>.jsonl. The project folder
		// is named after where Claude Code started, which isn't always the working directory (a
		// worktree), so look in all of them.
		home := env.Getenv("HOME")
		matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
		if home == "" || len(matches) == 0 {
			return id, fmt.Sprintf("session %s: no Claude Code transcript ~/.claude/projects/*/%s.jsonl; "+
				"check the ID, or set GAD_TRANSCRIPT to the transcript's path", id, id)
		}
	}
	return id, ""
}

// agentEnv names the environment variable that shows an agent is running the command, or "" when none
// does: CLAUDE_CODE_SESSION_ID, CLAUDECODE or AI_AGENT. It is a guard against a mistake, not a lock: an agent
// that clears the variables passes.
func (env Env) agentEnv() string {
	for _, k := range []string{"CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "AI_AGENT"} {
		if env.Getenv(k) != "" {
			return k
		}
	}
	return ""
}

// exists reports whether path names a file, through env.Stat when it's set.
func (env Env) exists(path string) bool {
	if env.Stat == nil {
		return false
	}
	return env.Stat(path) == nil
}

// provenance fills the change's agent, host, user and working directory from the environment.
// The working directory is written with ~ for the home directory, so it doesn't repeat the
// username, which `user` holds.
func (env Env) provenance(id string) (agent, host, user, cwd, session string) {
	agent, user, session = env.Getenv("AI_AGENT"), env.Getenv("USER"), id
	if env.Hostname != nil {
		host, _ = env.Hostname()
	}
	if env.Getwd != nil {
		if wd, err := env.Getwd(); err == nil {
			cwd = tildeHome(wd, env.Getenv("HOME"))
		}
	}
	return agent, host, user, cwd, session
}

// placeAt returns a function that finds the checkout dir is in, as it is when it's called: in `gad serve`,
// the branch and commit change between writes.
func (env Env) placeAt(dir string) func() store.Place {
	return func() store.Place {
		r := env.repoAt(dir)
		if r.Name == "" {
			return store.Place{}
		}
		p := store.Place{Repo: r.Name, Directory: tildeHome(r.Worktree, env.Getenv("HOME")), Branch: r.Branch, Commit: r.Commit}
		if env.Hostname != nil {
			p.Host, _ = env.Hostname()
		}
		return p
	}
}

// tildeHome writes dir with a leading home directory as ~: /Users/me/code/gad is ~/code/gad.
func tildeHome(dir, home string) string {
	home = strings.TrimRight(home, "/")
	if home == "" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(dir, home+"/"); ok {
		return "~/" + rest
	}
	return dir
}

// machine is the computer env runs on, for the change to name: the ID in the
// global layer's machine.toml, or, before the file exists, one the first change gives it. Nil without a config (tests
// that record nothing about the machine they run on) or a hostname.
func (env Env) machine() (*store.Machine, error) {
	if env.self != nil {
		return env.self, nil
	}
	if env.Config == nil || env.Config.GlobalDir == "" || env.Hostname == nil {
		return nil, nil
	}
	host, err := env.Hostname()
	if err != nil || host == "" {
		return nil, nil //nolint:nilerr // without a hostname the change records no machine, as it records no host
	}
	dir := env.Config.GlobalDir
	m, err := config.ReadMachine(dir)
	if err != nil {
		return nil, err
	}
	return &store.Machine{ID: m.ID, Host: host, Save: func(id, title string) error {
		return config.WriteMachine(dir, config.Machine{ID: id, Name: title})
	}, Load: func() (string, error) {
		m, err := config.ReadMachine(dir)
		return m.ID, err
	}}, nil
}

// onThisMachine returns a test of whether a workspace is on the machine env runs on: by its machine ID, or, before
// this machine has one (no machine.toml yet) or for a workspace with none, by the hostname.
func (env Env) onThisMachine() func(store.Workspace) bool {
	var id, host string
	m, err := env.machine()
	if err == nil {
		// gad serve's first write, or another gad meanwhile, may have just given it one.
		id, err = m.Current()
	}
	if err != nil {
		// machine.toml is there but can't be read: the hostname may be another machine's too, so match nothing.
		return func(store.Workspace) bool { return false }
	}
	if env.Hostname != nil {
		host, _ = env.Hostname() //nolint:errcheck // "" then: no workspace matches it
	}
	return func(w store.Workspace) bool {
		if id != "" && w.MachineID != nil {
			return *w.MachineID == id
		}
		return host != "" && host == w.Host
	}
}

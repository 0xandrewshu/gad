package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"gad/internal/ops"
	"gad/internal/shellenv"
	"gad/internal/skills"
)

// respondWindow is the auto-compact window gad respond gives Claude Code by default. Claude Code keeps 33k of it free,
// so it compacts at about 167k. A compaction leaves the session near where it started, since it brings the skill and
// the files it read back in, so a window not far above that start compacts again after a few replies. Each wake
// re-reads the whole context, so a smaller window costs less per wake, but each compaction writes the context to the
// cache again, at many times a read's price: a wide window compacts seldom, and leaves room for a setup that starts
// larger.
const respondWindow = 200_000

// respondSkill is the skill the session it opens runs.
const respondSkill = "gad-respond"

// runRespond is `gad respond`: it replaces itself with a Claude Code session in this folder that runs /gad-respond,
// with a small auto-compact window, so a person starts a listener with one command. What follows -- goes to claude as
// it is. It refuses, before it starts anything, what would leave a session that can't listen: no claude, no skill, no
// terminal, an agent running it, or a machine on a gad server, where the wait is refused. --dry-run prints the command.
func runRespond(env Env, args []string) int {
	env.cmd = "respond"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("respond"))
		return printHelp(env, text, ExitOK)
	}
	ours, theirs := args, []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		ours, theirs = args[:i], args[i+1:]
	}
	fs := newFlagSet(env, "gad respond")
	scope := fs.String("scope", "global", "global listens for every repo's replies, repo for this folder's repo only")
	window := fs.String("compact", strconv.Itoa(respondWindow), "Claude Code's auto-compact window, in tokens (100000 or more), or auto")
	anySkill := fs.Bool("any-skill", false, "start even when the skill the session would run isn't this gad's")
	dryRun := fs.Bool("dry-run", false, "print the command, and start nothing")
	pos, code, done := parseFlags(fs, ours)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "respond: takes no argument; put claude's after --, such as gad respond -- --model sonnet")
	}
	if *scope != "global" && *scope != "repo" {
		return usageError(env, "respond: --scope is global or repo, not %q", *scope)
	}
	if n, err := strconv.Atoi(*window); *window != "auto" && (err != nil || n < 100_000) {
		return usageError(env, "respond: --compact wants a number of tokens, 100000 or more, or auto, not %q", *window)
	}
	if !*dryRun {
		if v := env.agentEnv(); v != "" {
			return fail(env, "respond: an agent is running it ($%s is set): it opens a session for a person, so run it in your own terminal; an agent's session runs /gad-respond instead", v)
		}
		if !env.inTerminal() {
			return fail(env, "respond: it opens an interactive Claude Code session, so it wants a terminal; run it in one")
		}
	}
	if env.remoteFor(defaultDB(env)) {
		return fail(env, "respond: this machine uses a gad server, and the listener's wait reads the local database; run it where the database is")
	}
	path := env.Getenv("PATH")
	claude, err := shellenv.LookPath("claude", []string{"PATH=" + path})
	if err != nil {
		return fail(env, "respond: claude isn't on PATH: install Claude Code, or add the folder it's in to PATH")
	}
	cwd, err := env.Getwd()
	if err != nil {
		return fail(env, "respond: %v", err)
	}
	skill, ok := env.findSkill(cwd)
	if !ok {
		return fail(env, "respond: the /%s skill isn't installed: gad skills install --yes", respondSkill)
	}
	// The screen clears as the session opens, so a warning would go unseen: refuse a skill that isn't this gad's,
	// since the session would then listen as that one says, such as an older one with a cron job.
	if same, _, err := sameSkill(skills.FS(), respondSkill, skill); !*anySkill && (err != nil || !same) {
		fix := "gad skills install --yes --replace"
		if !env.homeSkill(skill) {
			fix = "rebuild gad if you changed the skill, else gad skills install --scope repo --yes --replace"
		} else if repo, ok := env.repoSkill(cwd); ok {
			if same, _, err := sameSkill(skills.FS(), respondSkill, repo); err == nil && same {
				fix = "Claude Code takes your own before the repo's, which is this gad's; " + fix
			}
		}
		return fail(env, "respond: the /%s skill a session here would run (%s) isn't this gad's: %s, or --any-skill to start it anyway", respondSkill, skill, fix)
	}

	prompt := "/" + respondSkill
	if *scope == "repo" {
		prompt += " repo"
	}
	argv := append([]string{"claude", "--autocompact", *window, prompt}, theirs...)
	// The session runs gad by name. Have that be this gad, so it listens on this gad's database: a checkout's bin/gad
	// uses the checkout's own, and the gad on PATH, which delegated to it, then wouldn't again (GAD_DELEGATED).
	gad, onPath := env.selfOnPath(path)
	environ := os.Environ()
	if !onPath {
		path = filepath.Dir(gad) + string(os.PathListSeparator) + path
		environ = setEnv(environ, "PATH", path)
	}
	shown := shellLine(argv)
	if !onPath {
		shown = "PATH=" + ops.ShellArg(filepath.Dir(gad)) + ":$PATH " + shown
	}
	if *dryRun {
		_, _ = fmt.Fprintln(env.Stdout, shown)
		_, _ = fmt.Fprintf(env.Stderr, "gad: dry run: nothing started; it would run in %s, with the gad at %s\n", cwd, gad)
		return ExitOK
	}
	_, _ = fmt.Fprintf(env.Stderr, "gad: respond: %s (in %s, with the gad at %s)\n", shown, cwd, gad)
	exec := env.Exec
	if exec == nil {
		exec = syscall.Exec
	}
	if err := exec(claude, argv, environ); err != nil {
		return fail(env, "respond: start %s: %v", claude, err)
	}
	return ExitOK // reached only with a stand-in Exec
}

// inTerminal reports whether gad runs in a terminal: its input and its output both are one.
func (env Env) inTerminal() bool {
	if env.Terminal != nil {
		return env.Terminal()
	}
	out, ok := env.Stdout.(io.Reader)
	return isTerminal(env.Stdin) && ok && isTerminal(out)
}

// findSkill returns the folder of the skill a Claude Code session in dir runs as /gad-respond: the user's own
// (~/.claude/skills) before the repo's (.claude/skills in its git repo), as Claude Code takes them.
func (env Env) findSkill(dir string) (string, bool) {
	if home := env.Getenv("HOME"); home != "" {
		if p := filepath.Join(home, ".claude", "skills", respondSkill); isDir(p) {
			return p, true
		}
	}
	return env.repoSkill(dir)
}

// repoSkill returns the folder of the repo's own /gad-respond, in the git repo dir is in: the nearest, from dir up to
// the repo's root, as Claude Code loads a project's skills from the folder it starts in and the ones above it.
func (env Env) repoSkill(dir string) (string, bool) {
	root := gitRoot(dir)
	if !exists(filepath.Join(root, ".git")) { // a file in a worktree
		return "", false
	}
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if p := filepath.Join(d, ".claude", "skills", respondSkill); isDir(p) {
			return p, true
		}
		if d == root || filepath.Dir(d) == d {
			return filepath.Join(root, ".claude", "skills", respondSkill), false
		}
	}
}

// homeSkill reports whether the skill folder is under the user's ~/.claude.
func (env Env) homeSkill(skill string) bool {
	home := env.Getenv("HOME")
	return home != "" && strings.HasPrefix(skill, filepath.Join(home, ".claude")+string(filepath.Separator))
}

// selfOnPath returns this gad's path, and whether the gad that PATH finds first is this one. Unknown is taken as yes,
// so that PATH is left alone.
func (env Env) selfOnPath(path string) (string, bool) {
	if env.Executable == nil {
		return "gad", true
	}
	exe, err := env.Executable()
	if err != nil {
		return "gad", true
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	found, err := shellenv.LookPath("gad", []string{"PATH=" + path})
	if err != nil {
		return exe, filepath.Base(exe) != "gad" // a gad by another name can't be found by name: leave PATH
	}
	if real, err := filepath.EvalSymlinks(found); err == nil {
		found = real
	}
	return exe, found == exe || filepath.Base(exe) != "gad"
}

// isDir reports whether path is a folder.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// setEnv returns environ with key set to value, replacing what it had.
func setEnv(environ []string, key, value string) []string {
	out := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
	return append(out, key+"="+value)
}

// shellLine is argv as a line to paste into a shell.
func shellLine(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = ops.ShellArg(a)
	}
	return strings.Join(quoted, " ")
}

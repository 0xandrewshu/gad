// Package cli implements the gad commands. Handlers take their streams as arguments so tests can
// call them directly.
package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/release"
	"gad/internal/service"
	"gad/internal/shellenv"
	"gad/internal/store"
)

// Exit codes.
const (
	ExitOK    = 0
	ExitError = 1
	ExitUsage = 2
	ExitSaved = 3 // the change was saved, but its output couldn't be written
	ExitFix   = 4 // the input needs a fix stderr describes (a plan without its appendices); retry after it
	ExitIdle  = 5 // gad inbox wait's limit ended with nothing queued: its JSON is on stdout, and the caller waits again
)

// Env holds a command's streams and environment.
type Env struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	Getenv func(string) string
	NewID  plan.IDGen // makes IDs for convert; tests pass plan.SeqIDs

	// Where a change is made, recorded on each one (provenance.go). Nil leaves the field empty,
	// so tests record nothing about the machine they run on.
	Hostname func() (string, error)
	Getwd    func() (string, error)
	Stat     func(path string) error // checks a session's transcript exists
	// Executable is the running binary's path, for `gad config show` and its log dir. Nil: unknown.
	Executable func() (string, error)
	started    os.FileInfo // its file when gad started, before an update could replace it. Nil: unknown

	// MergedPRs lists a branch's merged PRs, for gad tasks check. Nil asks GitHub with gh.
	MergedPRs func(ctx context.Context, branch string) ([]gitrepo.PR, error)

	// ShellEnv reads the environment the user's shell sets up in a folder, for what gad serve and gad daemon poll
	// start there: agents, and gh. Nil: this process's own, so tests never run the machine's shell.
	ShellEnv *shellenv.Resolver

	// Repo says which git repo a directory is in (repo.go). Nil: none, so tests don't depend on theirs.
	Repo func(dir string) gitrepo.Repo

	// Services is what keeps the daemon running (daemon.go). Nil: nothing, so tests never touch the machine's.
	Services func() (*service.Manager, error)

	// Config is the merged global and repo config (internal/config); it gives --db and --actor
	// their defaults. Nil falls back to $GAD_DB, else ./gad.db, and $GAD_ACTOR, so tests that
	// build an Env never read the machine's config.
	Config *config.Resolved
	// Logger gets a start and an end line per command (logging.go). Nil logs nothing.
	Logger *slog.Logger
	// PollLogger gets the lines for the client daemons' polls, which would fill Logger's file. Nil: they go to Logger, at debug.
	PollLogger *slog.Logger
	// Warnings, such as the config's, were printed before the command ran: they're logged after its start line,
	// with its source, so the Admin page's Logs tab can say which gad they came from.
	Warnings []string
	// Now is the clock for judging staleness (`plans list`). Nil means time.Now; tests fix it.
	Now func() time.Time
	// Exec replaces gad with another program (gad respond). Nil: syscall.Exec, so tests pass a stand-in.
	Exec func(path string, argv, environ []string) error
	// Terminal says whether gad runs in a terminal (gad respond). Nil: whether its stdin and stdout are one.
	Terminal func() bool

	// change is who's running which command, recorded on whatever the command writes. Run sets
	// it; --actor (registered with --db) fills in the actor.
	change *store.Change
	// self is the machine env runs on, once resolved (Env.machine): shared by every change it makes, so the first
	// write's ID reaches the rest. Nil until then.
	self  *store.Machine
	saved *saved    // what the command saved, for afterSave; nil for gad serve, which copies after each save
	force *bool     // --force, on commands that register it with forceFlag
	dbSet *bool     // --db was given: its database, even the one configured, and never a server's
	refs  *resolver // turns slug references into IDs (resolve.go); dbFlag points it at --db
	// flagSets collects every FlagSet the command makes, so logged can name the flags it parsed.
	flagSets *[]*flag.FlagSet
	cmd      string // the command running ("tasks get"), or its noun alone: usageError's see line
}

// DefaultEnv uses the process's streams and environment.
func DefaultEnv() Env {
	var started os.FileInfo
	if exe, err := os.Executable(); err == nil {
		started, _ = os.Stat(exe) //nolint:errcheck // nil then
	}
	return Env{
		started: started,
		Stdin:   os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Getenv: os.Getenv, NewID: plan.NewID,
		Hostname: os.Hostname, Getwd: os.Getwd, Executable: os.Executable,
		Stat:     func(path string) error { _, err := os.Stat(path); return err },
		Repo:     gitrepo.Find,
		ShellEnv: &shellenv.Resolver{},
		Services: func() (*service.Manager, error) {
			home, _ := os.UserHomeDir() //nolint:errcheck // New reports a missing home
			return service.New(runtime.GOOS, home, os.Getuid(), os.Getenv, service.Exec)
		},
	}
}

// commands maps noun, then verb, to a handler: `gad plans convert`. CRUD verbs are list, get,
// create, update and delete; a noun may add its own (convert).
var commands = map[string]map[string]func(env Env, args []string) int{
	"plans": {
		"apply":    retired("plans apply", "gad sync push <dir>/<slug>.md"),
		"convert":  runConvertPlan,
		"create":   runCreatePlan,
		"copy":     runCopyPlan,
		"delete":   runDeletePlan,
		"get":      runGetPlan,
		"list":     runListPlans,
		"pull":     retired("plans pull", "gad sync pull <plan-id> [--dir plans]"),
		"render":   runRenderPlan,
		"replace":  runReplaceText,
		"review":   runReviewPlan,
		"search":   runSearchPlans,
		"tag":      runTagPlan,
		"tags":     runPlanTags,
		"update":   runUpdatePlan,
		"validate": runValidatePlans,
		"files":    runPlanFiles,
	},
	"artifacts": {
		"create": runCreateArtifact,
		"delete": runDeleteArtifact,
		"get":    runGetArtifact,
		"import": runImportArtifacts,
		"list":   runListArtifacts,
		"update": runUpdateArtifact,
	},
	"blockers": {
		"create": runCreateBlocker,
		"delete": runDeleteBlocker,
		"get":    runGetBlocker,
		"list":   runListBlockers,
		"update": runUpdateBlocker,
	},
	"machines": {
		"get":    runGetMachine,
		"invite": runInviteMachine,
		"join":   runJoinMachine,
		"list":   runListMachines,
		"merge":  runMergeMachine,
		"revoke": runRevokeMachine,
		"update": runUpdateMachine,
	},
	"changes": {
		"list": runListChanges,
		"undo": runUndoChanges,
	},
	"comments": {
		"create": runCreateComment,
		"delete": runDeleteComment,
		"get":    runGetComment,
		"list":   runListComments,
		"update": runUpdateComment,
	},
	"links": {
		"create": runCreateLink,
		"delete": runDeleteLink,
		"get":    runGetLink,
		"list":   runListLinks,
		"update": runUpdateLink,
	},
	"log": {
		"create": runCreateLog,
	},
	"notes": {
		"create": runCreateNote,
		"delete": runDeleteNote,
		"get":    runGetNote,
		"list":   runListNotes,
		"update": runUpdateNote,
	},
	"phases": {
		"create": runCreatePhase,
		"delete": runDeletePhase,
		"get":    runGetPhase,
		"list":   runListPhases,
		"update": runUpdatePhase,
	},
	"config": {
		"init": runConfigInit,
		"logs": runConfigLogs,
		"show": runConfigShow,
	},
	"daemon": {
		"poll":    runDaemonPoll,
		"restart": runDaemonRestart,
		"start":   runDaemonStart,
		"status":  runDaemonStatus,
		"stop":    runDaemonStop,
	},
	"skills": {
		"install": runSkillsInstall,
	},
	"sync": {
		"pull": runSyncPull,
		"push": runSyncPush,
	},
	"db": {
		"backup":         runBackup,
		"backup-ls":      runListBackups,
		"backup-restore": runRestoreBackup,
		"clear-repo":     runRepoDBClear,
		"copy-global":    runRepoDBCopyGlobal,
		"migrate":        runMigrate,
		"set-config":     runRepoDBSetConfig,
	},
	"inbox": {
		"wait": runInboxWait,
	},
	"runs": {
		"list":  runListRuns,
		"start": runStartRun,
	},
	"requests": {
		"apply":   runApplyRequest,
		"cancel":  runCancelRequest,
		"create":  runCreateRequest,
		"discard": runDiscardRequest,
		"get":     runGetRequest,
		"list":    runListRequests,
		"propose": runProposeRequest,
		"reopen":  runReopenRequest,
		"retry":   runRetryRequest,
		"unlink":  runUnlinkRequest,
		"update":  runUpdateRequest,
	},
	"workspaces": {
		"get":  runGetWorkspace,
		"list": runListWorkspaces,
	},
	"tasks": {
		"create": runCreateTask,
		"delete": runDeleteTask,
		"get":    runGetTask,
		"list":   runListTasks,
		"move":   runMoveTask,
		"next":   runNextTask,
		"start":  runStartTask,
		"finish": runFinishTask,
		"check":  runCheckTask,
		"update": runUpdateTask,
	},
}

// Run runs gad with args (without the program name) and returns the exit code.
func Run(env Env, args []string) int {
	return logged(env, args, dispatch)
}

// lookalikes are words that aren't commands but that people type for one: each names the command it suggests.
var lookalikes = map[string]string{"upgrade": "update"}

// dispatch runs the command args names, or answers a request for help.
func dispatch(env Env, args []string) int {
	if len(args) == 0 {
		return printHelp(env, topHelp(), ExitUsage)
	}
	if isHelpArg(args[0]) {
		return printHelp(env, topHelp(), ExitOK)
	}
	if args[0] == "help" {
		return runHelp(env, args[1:])
	}
	if args[0] == "schema" {
		return runSchema(env, args[1:])
	}
	if args[0] == "serve" {
		return runServe(env, args[1:])
	}
	if isVersionArg(args[0]) {
		return runVersion(env, args[1:])
	}
	if args[0] == "update" {
		return runUpdate(env, args[1:])
	}
	if args[0] == "uninstall" {
		return runUninstall(env, args[1:])
	}
	if args[0] == "respond" {
		return runRespond(env, args[1:])
	}
	noun := args[0]
	verbs, ok := commands[noun]
	if !ok {
		if meant, ok := lookalikes[noun]; ok {
			env.cmd = meant
			return usageError(env, "unknown command %q. Did you mean gad %s?", noun, meant)
		}
		return usageError(env, "unknown noun %q (nouns: %s)", noun, strings.Join(helpNouns(), ", "))
	}
	env.cmd = noun
	nounHelp, _ := helpText(nounHelpPath(noun))
	if len(args) < 2 {
		return printHelp(env, nounHelp, ExitUsage)
	}
	if isHelpArg(args[1]) {
		return printHelp(env, nounHelp, ExitOK)
	}
	verb := args[1]
	run, ok := verbs[verb]
	if !ok {
		return usageError(env, "%s: unknown verb %q (verbs: %s)", noun, verb, strings.Join(nounVerbs(noun), ", "))
	}
	if _, gone := retiredCommands[noun+" "+verb]; gone {
		return run(env, nil) // its error names the replacement, and points at that one's help
	}
	env.cmd = noun + " " + verb
	if wantsHelp(args[2:]) {
		// Before the session check: asking for help writes nothing, so it needs no session.
		text, _ := helpText(commandHelpPath(noun, verb))
		return printHelp(env, text, ExitOK)
	}
	if noun == "notes" {
		warnf(env, "%s", notesGoing)
	}
	id, refuse := env.session(args[2:], writes(noun, verb, args[2:]))
	if refuse != "" {
		// Before the command opens the database: nothing is saved.
		_, _ = fmt.Fprintf(env.Stderr, "gad: %s: %s\n  see: gad help session\n", env.cmd, refuse)
		return ExitUsage
	}
	actor := env.Getenv("GAD_ACTOR")
	if env.Config != nil {
		actor = env.Config.Actor // GAD_ACTOR, else the config layers, else "unknown"
	}
	env.change = &store.Change{Actor: actor, Command: env.cmd}
	env.change.Agent, env.change.Host, env.change.User, env.change.Cwd, env.change.Session = env.provenance(id)
	if writes(noun, verb, args[2:]) {
		env.change.Place = sync.OnceValue(env.placeAt(".")) // one command, one checkout: ask git once
		m, err := env.machine()
		if err != nil {
			return fail(env, "%s: %v", env.cmd, err)
		}
		env.self, env.change.Machine = m, m
	}
	env.force = new(bool)
	env.dbSet = new(bool)
	env.refs = &resolver{}
	env.refs.env = env
	env.saved = &saved{}
	code := run(env, args[2:])
	env.afterSave()
	return code
}

// retired is the handler of a command that's gone: a usage error naming its replacement.
func retired(name, instead string) func(Env, []string) int {
	return func(env Env, _ []string) int {
		env.cmd = retiredCommands[name]
		return usageError(env, "%s is retired; use %s", name, instead)
	}
}

// usageError prints a one-line error and the help to read next, and returns ExitUsage. The
// message names its command itself ("tasks get: want …"); env.cmd picks the help.
func usageError(env Env, format string, a ...any) int {
	fmt.Fprintf(env.Stderr, "gad: "+format+"\n", a...)       //nolint:errcheck // stderr: nowhere left to report a failed write
	fmt.Fprintf(env.Stderr, "  see: %s\n", seeAlso(env.cmd)) //nolint:errcheck // stderr: nowhere left to report a failed write
	return ExitUsage
}

// newFlagSet returns a FlagSet that doesn't exit, and reports a bad flag in one line plus the
// command's help to read, instead of the flag package's listing of every flag.
func newFlagSet(env Env, name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(flagErrors{w: env.Stderr, cmd: strings.TrimPrefix(name, "gad ")})
	fs.Usage = func() {} // -h and --help never get here: Run answers them with the command's help
	if env.flagSets != nil {
		*env.flagSets = append(*env.flagSets, fs)
	}
	return fs
}

// flagErrors is a FlagSet's output. The flag package writes only a parse error to it (Usage is
// silenced), one line per write: it gets the "gad: <cmd>: " prefix and a see line.
type flagErrors struct {
	w   io.Writer
	cmd string
}

func (f flagErrors) Write(p []byte) (int, error) {
	_, err := fmt.Fprintf(f.w, "gad: %s: %s\n  see: %s\n", f.cmd, strings.TrimSpace(string(p)), seeAlso(f.cmd))
	return len(p), err
}

// parseFlags parses args, allowing flags before and after positional arguments, and returns the
// positional arguments. It maps flag errors to exit codes: done is true when the caller should
// return code straight away. Everything after a "--" is positional.
func parseFlags(fs *flag.FlagSet, args []string) (pos []string, code int, done bool) {
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, ExitOK, true
			}
			return nil, ExitUsage, true
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return pos, 0, false
		}
		// Parse stops at the first positional or just after "--"; tell them apart.
		consumed := len(args) - len(rest)
		if consumed > 0 && args[consumed-1] == "--" {
			return append(pos, rest...), 0, false
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
}

// defaultDB is --db's default: the config's db.path (which already applies $GAD_DB), or without
// a config, $GAD_DB, else ./gad.db.
func defaultDB(env Env) string {
	if env.Config != nil {
		return env.Config.DBPath
	}
	if v := env.Getenv("GAD_DB"); v != "" {
		return v
	}
	return "gad.db"
}

// dbFlag registers --db with its default from defaultDB.
func dbFlag(env Env, fs *flag.FlagSet) *string {
	def := defaultDB(env)
	if env.change != nil {
		fs.StringVar(&env.change.Actor, "actor", env.change.Actor, "who is writing, recorded on each change (env GAD_ACTOR; default unknown)")
		fs.StringVar(&env.change.Session, "session", env.change.Session, "the session writing, recorded on each change (env GAD_SESSION, else CLAUDE_CODE_SESSION_ID; GAD_SESSION=human for a person)")
		fs.StringVar(&env.change.UserAsked, "user-asked", env.change.UserAsked, "the user's own words asking for this change: an agent's change to a plan's Agent Instructions needs them")
	}
	db := &def
	fs.Var(&dbValue{path: db, env: env}, "db", "SQLite database path, or repo for this checkout's own, .config/gad/gad.db, or global for the one every checkout shares (env GAD_DB, else db.path or db.use in .config/gad/config.toml, else a gad built in a checkout uses that checkout's own and an installed one the shared one)")
	if env.refs != nil {
		env.refs.db = db
	}
	return db
}

// The --db values that aren't a path: repoDB names the checkout's own database (config.Resolved.LocalDB), and globalDB
// the one every checkout shares.
const (
	repoDB   = config.UseRepo
	globalDB = config.UseGlobal
)

// dbValue is --db: a path, repo or global.
type dbValue struct {
	path *string
	env  Env
}

func (v *dbValue) String() string {
	if v == nil || v.path == nil {
		return ""
	}
	return *v.path
}

func (v *dbValue) Set(s string) error {
	switch s {
	case repoDB:
		p, err := v.env.repoDB()
		if err != nil {
			return err
		}
		s = p
	case globalDB:
		if v.env.Config == nil || v.env.Config.SharedDB == "" {
			return errors.New("--db global: no config loaded, so gad can't tell where the shared database is")
		}
		s = v.env.Config.SharedDB
	}
	*v.path = s
	if v.env.dbSet != nil {
		*v.env.dbSet = true
	}
	return nil
}

// repoDB is the checkout's own database: .config/gad/gad.db in the one this gad was built in, else in the repo whose
// .config/gad/config.toml gad read.
func (env Env) repoDB() (string, error) {
	if env.Config == nil || env.Config.LocalRoot() == "" {
		return "", fmt.Errorf("--db %s: no %s/%s in this directory or above, so no checkout's database to use", repoDB, config.RepoDir, config.FileName)
	}
	return env.Config.LocalDB(), nil
}

// forceFlag registers --force on a command that saves task statuses: it keeps a status that
// disagrees with the task's blockers instead of refusing it (store.SetForce).
func forceFlag(env Env, fs *flag.FlagSet) {
	if env.force != nil {
		fs.BoolVar(env.force, "force", false, "save task statuses that disagree with their blockers (🚫 with none open, ⬜ or ⌛ while some are)")
	}
}

// dbGiven reports whether --db was given: then a command uses that database, even when it's the configured one.
func (env Env) dbGiven() bool { return env.dbSet != nil && *env.dbSet }

// noServer refuses the database of this machine while a server is in effect (server.name, GAD_SERVER), unless --db
// named it: commands never fall back to a local database when a server is set. A command the server
// serves calls it before it gets here; this is for the rest.
func noServer(env Env, path string) error {
	c := env.Config
	if c == nil || c.Server == "" || path != c.DBPath || env.dbGiven() {
		return nil
	}
	return fmt.Errorf("%s isn't available through a server yet (gad config show names the server, %s); run it on the server's machine, "+
		"or give it a database on this machine with --db or GAD_DB", env.cmd, c.Server)
}

// mayUpgrade refuses to let a gad built in a checkout upgrade the shared database: the migration may
// never be merged, and every other gad would refuse the database from then on. The same goes for a prerelease,
// whose migration may still change. An installed release may, and so may any gad with another database.
func mayUpgrade(env Env, path string, from, to int64) error {
	return mayMigrate(env, path, from, to, false)
}

// mayMigrate is mayUpgrade, except that with asked, a prerelease may upgrade the shared database: gad db migrate asks.
func mayMigrate(env Env, path string, from, to int64, asked bool) error {
	if env.Config == nil || !sameFile(path, env.Config.SharedDB) {
		return nil
	}
	root, ok, err := env.Config.BuiltIn(env.exe(), env.Getenv("HOME"))
	if err != nil {
		return fmt.Errorf("%s is the shared database, and gad can't tell if this is an installed gad, the only one that may upgrade it: %w", path, err)
	}
	if !ok {
		if v := buildVersion(); prerelease(v) && !asked {
			return &PrereleaseMigrationError{Path: path, Version: v, From: from, To: to, Back: env.lastRelease()}
		}
		return nil
	}
	return fmt.Errorf("%s is the shared database, at version %d, and this gad, built in %s, would upgrade it to %d. "+
		"Only an installed gad may do that. If this checkout's migrations are in a release, install it (docs/releasing.md) and run "+
		"GAD_DELEGATED=1 gad plans list --db global. If not, %s", path, from, root, to, env.useOwnDB())
}

// useOwnDB says how a gad built in a checkout gets off the shared database, which it uses only when told to.
func (env Env) useOwnDB() string {
	if env.Config.BuildRoot == "" { // a gad kept in another project: the shared database is its default
		return "give the repo its own database, with --db " + repoDB
	}
	return "use this checkout's own database, the default: leave out --db " + globalDB + " and GAD_DB, " +
		"and if its config picks the shared one, run gad db set-config default"
}

// tooNew rewords a store.NewerError for a gad built in a checkout: it isn't updated but rebased and built again, and its
// own database can be one that another branch's build upgraded.
func (env Env) tooNew(err error) error {
	var e *store.NewerError
	if env.Config == nil || env.Config.BuildRoot == "" || !errors.As(err, &e) {
		return err
	}
	switch {
	case samePath(e.Path, env.Config.SharedDB):
		return fmt.Errorf("%s is the shared database, at version %d, and this gad, built in %s, only knows versions up to %d: "+
			"rebase this checkout's branch onto main, then run make gad", e.Path, e.Have, env.Config.BuildRoot, e.Known)
	case samePath(e.Path, env.Config.LocalDB()):
		return fmt.Errorf("%s is this checkout's own database, at version %d, and this gad only knows versions up to %d: "+
			"a build of another branch upgraded it. To replace it with a copy of the shared one, which drops what was saved only in it: "+
			"%s db copy-global --force", e.Path, e.Have, e.Known, ops.ShellArg(env.exe()))
	}
	return err
}

// fillLocal makes the checkout's own database as a copy of the shared one, when path is that database and it's missing.
// Nothing to copy is fine: it then starts empty, made under the copy's lock (store.CreateEmpty). It's for a checkout of
// gad only (config.Resolved.CopiesGlobal).
func fillLocal(env Env, path string) error {
	c := env.Config
	if c == nil || !c.CopiesGlobal() || !samePath(path, c.LocalDB()) || samePath(path, c.SharedDB) || exists(path) {
		return nil
	}
	if fi, err := os.Stat(c.SharedDB); errors.Is(err, os.ErrNotExist) || err == nil && fi.Size() == 0 {
		return store.CreateEmpty(path)
	} else if err != nil {
		return err
	}
	ctx := context.Background()
	have, known, err := store.Version(ctx, c.SharedDB)
	if err != nil {
		return fmt.Errorf("read the version of %s, to copy it: %w", c.SharedDB, err)
	}
	if have > known {
		return env.tooNew(&store.NewerError{Path: c.SharedDB, Have: have, Known: known})
	}
	switch err := store.CopyFile(ctx, c.SharedDB, path); {
	case errors.Is(err, os.ErrExist): // another gad made it meanwhile
		return nil
	case err != nil:
		return fmt.Errorf("copy the shared database %s to this checkout's own: %w", c.SharedDB, err)
	}
	fmt.Fprintf(env.Stderr, "gad: made this checkout's own database, %s, as a copy of the shared one, %s\n", path, c.SharedDB) //nolint:errcheck // stderr: nowhere left to report a failed write
	return nil
}

// PrereleaseMigrationError is a prerelease's refusal to migrate the shared database by itself: gad db migrate does it.
// gad serve tells it apart, to stay down until then.
type PrereleaseMigrationError struct {
	Path     string // the shared database
	Version  string // this gad's
	From, To int64  // the database's version, and the one this gad needs
	Back     string // the release to go back to, or "" when gad doesn't know one
}

func (e *PrereleaseMigrationError) Error() string {
	back := "gad update --version <a release>"
	if e.Back != "" {
		back = "gad update --version " + e.Back
	}
	return fmt.Sprintf("this gad, %s, needs database version %d, and %s is at version %d. A prerelease doesn't migrate the "+
		"shared database by itself: its migrations can still change before the release, and once they're applied, gads "+
		"older than %s refuse the database. To apply them, after a backup: gad db migrate. To go back instead: %s",
		e.Version, e.To, e.Path, e.From, e.Version, back)
}

// lastRelease is the newest release that the update checks found, as gad update --version takes it, or "".
func (env Env) lastRelease() string {
	if env.Config == nil {
		return ""
	}
	v, ok := release.ParseVersion(release.LoadState(env.Config.GlobalDir).Latest)
	if !ok || v.Prerelease() {
		return ""
	}
	return plainVersion(v)
}

// prereleaseHelp is what to do when a prerelease is refused the shared database.
const prereleaseHelp = "To try the prerelease, give it another database with --db or GAD_DB, such as a copy of a backup " +
	"(docs/releasing.md, \"Prereleases\"). To go back to a release: gad update --version X.Y.Z"

// prerelease reports whether a gad of this version is a dev, alpha, beta or rc build.
func prerelease(version string) bool {
	v, ok := release.ParseVersion(version)
	return ok && v.Prerelease()
}

// isShared reports whether path is the shared database, which may not be there.
func isShared(env Env, path string) (bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false, err
	}
	shared := env.Config.SharedDB
	return abs == filepath.Clean(shared) || sameFile(abs, shared) ||
		(filepath.Base(abs) == filepath.Base(shared) && sameFile(filepath.Dir(abs), filepath.Dir(shared))), nil
}

// mayCreate refuses to let a gad built in a checkout, or a prerelease, create the shared database, for the same reason. An
// empty file counts as missing: SQLite makes one on the way to a database.
func mayCreate(env Env, path string) error { return mayCreateAs(env, path, false) }

// mayCreateAs is mayCreate, except that with asked, a prerelease may create the shared database: gad db migrate asks.
func mayCreateAs(env Env, path string, asked bool) error {
	if env.Config == nil {
		return nil
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if same, err := isShared(env, path); err != nil || !same {
		return err
	}
	root, ok, err := env.Config.BuiltIn(env.exe(), env.Getenv("HOME"))
	if err != nil {
		return fmt.Errorf("%s is the shared database, and gad can't tell if this is an installed gad, the only one that may create it: %w", path, err)
	}
	if !ok {
		if v := buildVersion(); prerelease(v) && !asked {
			return fmt.Errorf("%s is the shared database, which doesn't exist yet, and this gad, the prerelease %s, would create it. "+
				"A prerelease doesn't by itself: once it has, gads older than it refuse the database. To create it anyway: gad db migrate. %s",
				path, v, prereleaseHelp)
		}
		return nil
	}
	return fmt.Errorf("%s is the shared database, which doesn't exist yet, and this gad, built in %s, would create it. "+
		"Only an installed gad may do that. Run this command with the installed one (docs/releasing.md): GAD_DELEGATED=1 gad ... "+
		"Or %s", path, root, env.useOwnDB())
}

// samePath is sameFile, also for a file that doesn't exist yet.
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	return absA == absB || sameFile(absA, absB) ||
		filepath.Base(absA) == filepath.Base(absB) && sameFile(filepath.Dir(absA), filepath.Dir(absB))
}

// refreshLocal brings the checkout's own database up to date with the shared one for `gad serve`, when path is that
// database. One that can't be is served as it is, with a warning. A missing one is made when it's opened (fillLocal).
func refreshLocal(env Env, path string) {
	c := env.Config
	if c == nil || c.BuildRoot == "" || !samePath(path, c.LocalDB()) || samePath(path, c.SharedDB) || !exists(path) {
		return
	}
	warn := func(format string, a ...any) {
		fmt.Fprintf(env.Stderr, "gad: warning: this checkout's own database, %s, %s\n", path, fmt.Sprintf(format, a...)) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if fi, err := os.Stat(c.SharedDB); errors.Is(err, os.ErrNotExist) || err == nil && fi.Size() == 0 {
		return // nothing to bring it up to date with
	} else if err != nil {
		warn("couldn't be brought up to date with the shared one: %v", err)
		return
	}
	writes := func(n int) string {
		if n == 1 {
			return "1 write"
		}
		return fmt.Sprintf("%d writes", n)
	}
	r, err := store.Refresh(context.Background(), c.SharedDB, path, backupOptions(env, path))
	var newer *store.NewerError
	switch {
	case errors.As(err, &newer) && samePath(newer.Path, path):
		// Opening it refuses it and says what to do, unless dev mode builds a gad that knows its version first.
	case err != nil:
		warn("couldn't be brought up to date with the shared one: %v", env.tooNew(err))
	case r.State == store.RefreshDone:
		fmt.Fprintf(env.Stderr, "gad: brought this checkout's own database, %s, up to date with the shared one, which was %s ahead; a backup from before is at %s\n", path, writes(r.Behind), r.Backup) //nolint:errcheck // stderr: nowhere left to report a failed write
	case r.State == store.RefreshInUse:
		warn("is %s behind the shared one, and stays so because another gad has it open. To bring it up to date, stop that one and run gad serve again", writes(r.Behind))
	case r.State == store.RefreshOwn:
		warn("is %s behind the shared one, and stays so because it has %s of its own. To replace it and drop those: %s db copy-global --force", writes(r.Behind), writes(r.Own), ops.ShellArg(env.exe()))
	}
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// openStore opens (creating if needed) the database at path, recording env's actor and command
// on what it writes, and printing each status the blocked sync moves as a warning.
func openStore(env Env, path string) (*store.Store, error) {
	return openStoreWith(env, path, backupOptions(env, path))
}

// openStoreWith is openStore with other options for the database's backups.
func openStoreWith(env Env, path string, o store.BackupOptions) (*store.Store, error) {
	if err := noServer(env, path); err != nil {
		return nil, err
	}
	if err := fillLocal(env, path); err != nil {
		return nil, err
	}
	if err := mayCreate(env, path); err != nil {
		return nil, err
	}
	// The default database lives in ~/.config/gad, which may not exist yet.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the database's directory: %w", err)
	}
	st, err := store.OpenIf(context.Background(), path, func(from, to int64) error { return mayUpgrade(env, path, from, to) }, o)
	if err != nil {
		return st, env.tooNew(err)
	}
	if b := st.Backup(); b != "" {
		fmt.Fprintf(env.Stderr, "gad: upgraded %s; a backup from before is at %s\n", path, b) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if env.change != nil {
		st.SetChange(*env.change)
	}
	if env.saved != nil {
		st.SetSaved(func(ids []string) {
			env.saved.db = path
			for _, id := range ids {
				if !slices.Contains(env.saved.plans, id) {
					env.saved.plans = append(env.saved.plans, id)
				}
			}
		})
	}
	if env.force != nil {
		st.SetForce(*env.force)
	}
	st.SetWarn(func(msg string) { fmt.Fprintf(env.Stderr, "gad: warning: %s\n", msg) }) //nolint:errcheck // stderr: nowhere left to report a failed write
	if env.Logger != nil {
		st.SetSlow(func(w store.WriteTiming) { logSlowWrite(env.Logger, w) })
	}
	return st, nil
}

// logSlowWrite logs a write transaction that waited long for the database's write lock, or held it long: what held it
// when another gad's write fails with "database is locked".
func logSlowWrite(log *slog.Logger, w store.WriteTiming) {
	attrs := []any{"waited_ms", w.Waited.Milliseconds(), "held_ms", w.Held.Milliseconds(), "caller", w.Caller, "command", w.By.Command, "session", w.By.Session}
	if w.Err != nil {
		attrs = append(attrs, "error", w.Err.Error())
	}
	log.Warn("Slow database write", attrs...)
}

// fail prints an error and returns ExitError.
func fail(env Env, format string, a ...any) int {
	fmt.Fprintf(env.Stderr, "gad: "+format+"\n", a...) //nolint:errcheck // stderr: nowhere left to report a failed write
	return ExitError
}

// newID makes an ID with env.NewID, or plan.NewID when it's unset.
func (env Env) newID() string {
	if env.NewID == nil {
		return plan.NewID()
	}
	return env.NewID()
}

// errNoDB is returned by openExisting when the database file doesn't exist.
var errNoDB = errors.New("no database")

// openExisting opens the database at path, but never creates an empty one: commands that only read or
// change stored plans have nothing to do without it.
func openExisting(env Env, path string) (*store.Store, error) {
	if err := noServer(env, path); err != nil {
		return nil, err
	}
	if err := fillLocal(env, path); err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil, errNoDB
	} else if err != nil {
		return nil, err
	}
	return openStore(env, path)
}

// openFor opens the existing database for a command about the <what> (plan, phase or task) with
// the given ID. On failure it has printed the error, and returns the exit code with a nil store.
func openFor(env Env, dbPath, what, id string) (*store.Store, int) {
	st, err := openExisting(env, dbPath)
	if errors.Is(err, errNoDB) {
		return nil, fail(env, "%s not found: %s (no database at %s)", what, id, dbPath)
	}
	if err != nil {
		return nil, fail(env, "%v", err)
	}
	return st, ExitOK
}

// loadPlan opens the existing database and loads the plan with the given ID. On failure it has
// already printed the error, and returns the exit code with a nil store.
func loadPlan(env Env, dbPath, id string) (*store.Store, plan.Document, int) {
	st, code := openFor(env, dbPath, "plan", id)
	if st == nil {
		return nil, plan.Document{}, code
	}
	doc, err := st.LoadByID(context.Background(), id)
	if err != nil {
		st.Close() //nolint:errcheck // only read from: nothing to lose
		if errors.Is(err, store.ErrNotFound) {
			return nil, plan.Document{}, fail(env, "plan not found: %s", id)
		}
		return nil, plan.Document{}, fail(env, "%v", err)
	}
	return st, doc, ExitOK
}

// output encodes to a buffer first, so a failed encode prints nothing, then copies to stdout.
// It's for commands that save nothing; a command that saves uses encoded and writeSaved.
func output(env Env, encode func(io.Writer) error) int {
	out, err := encoded(encode)
	if err != nil {
		return fail(env, "%v", err)
	}
	return writeSaved(env, out, false, "")
}

// encoded runs encode into a buffer. A command that changes data calls it inside its
// transaction, before the commit, so a failed encode saves nothing.
func encoded(encode func(io.Writer) error) (*bytes.Buffer, error) {
	var out bytes.Buffer
	if err := encode(&out); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return &out, nil
}

// writeSaved copies output encoded before a commit to stdout. If the write fails after a change
// was saved (saved is false for a dry run or a read), the error says so and the exit code is
// ExitSaved, so a caller knows not to retry; hint tells them how to see the result.
func writeSaved(env Env, out *bytes.Buffer, saved bool, hint string) int {
	_, err := io.Copy(env.Stdout, out)
	switch {
	case err == nil:
		return ExitOK
	case !saved:
		return fail(env, "write: %v", err)
	}
	fmt.Fprintf(env.Stderr, "gad: saved, but couldn't write the output: %v\n  %s\n", err, hint) //nolint:errcheck // stderr: nowhere left to report a failed write
	return ExitSaved
}

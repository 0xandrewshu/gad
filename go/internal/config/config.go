// Package config finds and merges gad's two config layers: the global one in ~/.config/gad and
// an optional repo layer in <repo>/.config/gad, found by walking up from the working directory.
//
// Precedence, highest first: a flag (applied by the caller), an env var, the repo layer, the
// global layer, the built-in default. A relative path resolves against its own layer's root: the
// global dir, or the repo root (the directory holding .config/gad/). See config.example.toml.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/BurntSushi/toml"
)

// Example is the global example config, every key commented out with its default.
//
//go:embed config.example.toml
var Example string

// AgentLines are the lines for a repo's AGENTS.md that tell agents to work from gad, which `gad config init --repo` prints.
//
//go:embed agents.md
var AgentLines string

// RepoExample is the starting .config/gad/config.toml that `gad config init --repo` writes.
//
//go:embed repo.example.toml
var RepoExample string

// File names inside a layer.
const (
	RepoDir  = ".config/gad" // the repo layer's directory, under the repo root
	FileName = "config.toml" // the config file in either layer
	DBName   = "gad.db"      // the default database, in the global dir
	EnvName  = "env"         // in RepoDir: where a checkout's ports were before its config.toml had them; no longer read
)

// Keys, as `gad config show` names them.
const (
	KeyDBPath        = "db.path"
	KeyDBUse         = "db.use"
	KeyLogLevel      = "log.level"
	KeyLogMaxSizeMB  = "log.max_size_mb"
	KeyLogBackups    = "log.max_backups"
	KeyLogHours      = "log.rotate_hours"
	KeyPollHours     = "log.poll_rotate_hours"
	KeyPollBackups   = "log.poll_max_backups"
	KeyActor         = "identity.actor"
	KeyMaxManual     = "db.max_manual_backups"
	KeyMaxAuto       = "db.max_auto_backups"
	KeyBackupFolder  = "db.backup_folder"
	KeyBinaryPath    = "binary.path"
	KeyTrustedDirs   = "delegation.trusted_dirs"
	KeyReadDirs      = "agents.read_dirs"
	KeyParallel      = "agents.parallel"
	KeyAuthorModel   = "agents.author.model"
	KeyAuthorEffort  = "agents.author.effort"
	KeyReviewModel   = "agents.reviewer.model"
	KeyReviewEffort  = "agents.reviewer.effort"
	KeyStaleDays     = "plans.stale_after_days"
	KeyServePort     = "serve.port"
	KeyServeHosts    = "serve.hosts"
	KeyServeAgents   = "serve.agents"
	KeyServeAPIPort  = "serve.api_port"
	KeyServer        = "server.name"
	KeyUpdateAuto    = "update.auto"
	KeyUpdateHours   = "update.check_hours"
	KeyUpdateChannel = "update.channel"
	KeyUpdateRCRepo  = "update.rc_repo"
	KeyUpdateDevRepo = "update.dev_repo"
)

// Keys lists every key in the order `gad config show` prints them.
var Keys = []string{KeyDBPath, KeyDBUse, KeyMaxManual, KeyMaxAuto, KeyBackupFolder, KeyServer, KeyLogLevel, KeyLogMaxSizeMB, KeyLogBackups, KeyLogHours, KeyPollHours, KeyPollBackups, KeyActor, KeyBinaryPath, KeyTrustedDirs, KeyReadDirs, KeyParallel, KeyAuthorModel, KeyAuthorEffort, KeyReviewModel, KeyReviewEffort, KeyStaleDays, KeyServePort, KeyServeHosts, KeyServeAgents, KeyServeAPIPort, KeyUpdateAuto, KeyUpdateHours, KeyUpdateChannel, KeyUpdateRCRepo, KeyUpdateDevRepo}

// Sources of a value.
const (
	SourceDefault = "default"
	SourceGlobal  = "global"
	SourceRepo    = "repo"
	SourceUnset   = "unset" // a key with no default that no layer set (binary.path)
	SourceFlag    = "flag"  // server.name from --server (Pick)
	SourceBuild   = "build" // db.path, for a gad built in a checkout: that checkout's own database
	// SourceBuildFile is the config.toml of the checkout gad was built in, when it's run from elsewhere.
	SourceBuildFile = "build:.config/gad/config.toml"
)

// Defaults.
const (
	DefaultLogLevel      = "info"
	DefaultLogMaxSizeMB  = 5
	DefaultLogBackups    = 3
	DefaultLogHours      = 24 // log.rotate_hours: gad.log also rotates when its first line is this old
	DefaultPollHours     = 3  // log.poll_rotate_hours: the same for poll.log, the client daemons' polls
	DefaultPollBackups   = 1  // log.poll_max_backups
	DefaultMaxManual     = 10 // db.max_manual_backups
	DefaultMaxAuto       = 20 // db.max_auto_backups
	DefaultActor         = "unknown"
	DefaultStaleDays     = 14 // plans.stale_after_days: a plan untouched this many days is stale
	DefaultServePort     = 8989
	DefaultAPIPort       = 8990
	DefaultUpdateAuto    = true // an installed gad installs new releases by itself
	DefaultUpdateHours   = 24
	DefaultUpdateChannel = ChannelRelease
)

// The values of db.use, as --db also takes them: the checkout's own database, or the one every checkout shares.
const (
	UseRepo   = "repo"
	UseGlobal = "global"
)

// LogLevels are the accepted values of log.level, lowest first.
var LogLevels = []string{"debug", "info", "warn", "error"}

// file is one layer's config.toml. Pointers tell a key left out from one set to its zero value.
type file struct {
	Binary struct {
		Path *string `toml:"path"`
	} `toml:"binary"`
	DB struct {
		Path *string `toml:"path"`
		Use  *string `toml:"use"` // only a repo's config may have it
		backupsTable
	} `toml:"db"`
	Log struct {
		Level     *string `toml:"level"`
		MaxSizeMB *int    `toml:"max_size_mb"`
		Backups   *int    `toml:"max_backups"`
		Hours     *int    `toml:"rotate_hours"`
		PollHours *int    `toml:"poll_rotate_hours"`
		PollKeep  *int    `toml:"poll_max_backups"`
	} `toml:"log"`
	Identity struct {
		Actor *string `toml:"actor"`
	} `toml:"identity"`
	Delegation struct {
		TrustedDirs *[]string `toml:"trusted_dirs"`
		ReadDirs    *[]string `toml:"read_dirs"` // retired: agents.read_dirs's old name, read with a warning
	} `toml:"delegation"`
	Agents struct {
		ReadDirs *[]string `toml:"read_dirs"`
		agentsTable
	} `toml:"agents"`
	Plans struct {
		StaleAfterDays *int    `toml:"stale_after_days"`
		Repo           *string `toml:"repo"` // retired: read only to warn that it does nothing now
	} `toml:"plans"`
	Serve struct {
		Port  *int     `toml:"port"`
		Hosts []string `toml:"hosts"` // only the global config may have it
		// Agents false: gad serve runs no agents itself. The global config's is for a server on the shared database, and
		// a checkout's for a server on that checkout's own: see Resolved.AgentsOn.
		Agents  *bool `toml:"agents"`
		APIPort *int  `toml:"api_port"`
	} `toml:"serve"`
	Server struct {
		Name *string `toml:"name"`
	} `toml:"server"`
	Servers map[string]serverTable `toml:"servers"` // only the global config may have it
	Update  updateTable            `toml:"update"`
}

// serverTable is one [servers.<name>]: a gad server on another machine.
type serverTable struct {
	URL *string `toml:"url"`
}

// updateTable is [update], which only the global config may have.
type updateTable struct {
	Auto       *bool   `toml:"auto"`
	CheckHours *int    `toml:"check_hours"`
	Channel    *string `toml:"channel"`
	RCRepo     *string `toml:"rc_repo"`
	DevRepo    *string `toml:"dev_repo"`
}

// backupsTable is what only the global config may have of [db]: how many backups stay, and where.
type backupsTable struct {
	MaxManual *int    `toml:"max_manual_backups"`
	MaxAuto   *int    `toml:"max_auto_backups"`
	Folder    *string `toml:"backup_folder"`
}

// agentsTable is what only the global config may have of [agents]: what its agents run as, and how many at a time.
type agentsTable struct {
	Parallel *int       `toml:"parallel"`
	Author   modelTable `toml:"author"`
	Reviewer modelTable `toml:"reviewer"`
}

type modelTable struct {
	Model  *string `toml:"model"`
	Effort *string `toml:"effort"`
}

// Resolved is the merged config. Paths are absolute, except a DBPath taken from $GAD_DB, which
// is used as given (relative to the working directory), as it always has been.
type Resolved struct {
	GlobalDir string // the global layer's directory, whether or not it exists
	RepoRoot  string // the directory holding .config/gad/config.toml; empty when there's no repo layer
	// BuildRoot is the checkout of gad's own repo that the running gad was built in (LoadBuild); empty for an installed gad.
	BuildRoot string
	// RepoTrusted is true when RepoRoot is trusted (Trusted): a delegation.trusted_dirs entry, or
	// under one and not inside another git repo there. An untrusted repo layer is cut down to a db.path inside the repo (untrustedLayer).
	RepoTrusted bool
	// Warnings are problems that don't stop gad, such as an untrusted repo layer, for the caller
	// to print as "gad: warning: <text>".
	Warnings []string
	DBPath   string
	DBUse    string // db.use: UseRepo, UseGlobal, or empty when unset
	SharedDB string // the global layer's database, whatever DBPath is
	// Backups is the rest of [db], from the global config only.
	Backups     Backups
	LogLevel    string
	LogMaxBytes int64
	LogBackups  int           // rotated logs kept: gad.log.1 (newest) to gad.log.<LogBackups>
	LogWindow   time.Duration // gad.log rotates when its first line is this old; 0 rotates by size only
	PollWindow  time.Duration // the same for poll.log
	PollBackups int           // rotated poll logs kept
	Actor       string
	BinaryPath  string   // the repo layer's [binary] path; empty when unset
	TrustedDirs []string // from the global layer only; ~ expanded
	// ReadDirs are the folders every agent gad serve starts may read, besides the checkouts it reads
	// anyway (agents.read_dirs): the repo layer's when it's trusted, else the global one; ~ expanded.
	ReadDirs []string
	// Agents is the rest of [agents], from the global config only.
	Agents Agents
	// StaleDays is plans.stale_after_days: `gad plans list` marks a plan stale when its
	// updated_at is at least this many days old.
	StaleDays int
	// ServePort is serve.port, the port `gad serve` shows the page on without --port.
	ServePort int
	// ServeAPIPort is serve.api_port, the port it answers gad on other machines on without --api-port.
	ServeAPIPort int
	// ServeHosts is serve.hosts: the names `gad serve` answers to besides localhost, such as the one a TLS proxy in front
	// of it passes on, lowercase. From the global config only.
	ServeHosts []string
	// ServeAgents is the global config's serve.agents: whether gad serve runs agents itself. Not for a server on a
	// checkout's own database: see AgentsOn.
	ServeAgents bool
	ownAgents   bool   // serve.agents in LocalRoot's config.toml, for a server on LocalDB
	ownAgentsIn string // where it's set, a Source; SourceDefault when it isn't
	// Update is [update]: whether and how often gad looks for a new release by itself.
	Update Update
	// Server is server.name: the server in [servers] that commands go to instead of a database on this machine. Empty
	// for none, or when a db.path or GAD_DB closer to the command overrides it. ServerURL is its url.
	Server    string
	ServerURL string
	// Servers is every [servers.<name>] url of the global config, by name.
	Servers map[string]string

	// Sources names where each key's value came from: a Source* constant or "env:<NAME>".
	Sources map[string]string
	// Values holds each key's value as `gad config show` prints it.
	Values map[string]any
}

// Backups is how many backups of a database stay, and where the shared database's go.
type Backups struct {
	MaxManual int    // those that `gad db backup` makes
	MaxAuto   int    // daily ones, and those from before a restore
	Folder    string // empty: beside the database
}

// Home returns the global layer's directory: $GAD_HOME, else $XDG_CONFIG_HOME/gad (when it's
// absolute, as the XDG spec requires), else ~/.config/gad. It never uses os.UserConfigDir,
// which is ~/Library/Application Support on macOS.
func Home(getenv func(string) string, home string) (string, error) {
	if v := getenv("GAD_HOME"); v != "" {
		p, err := expand(v, home)
		if err != nil {
			return "", fmt.Errorf("GAD_HOME: %w", err)
		}
		return filepath.Abs(p)
	}
	if v := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(v) {
		return filepath.Join(v, "gad"), nil
	}
	if home == "" {
		return "", errors.New("can't find the global config dir: set HOME or GAD_HOME")
	}
	return filepath.Join(home, ".config", "gad"), nil
}

// FindRepo walks up from dir looking for .config/gad/config.toml and returns the directory holding it.
// It stops before home, compared by identity (os.SameFile), so ~/.config/gad is never a repo layer
// even when HOME is a symlink, and at the filesystem root. It passes over global, the global
// layer's directory, which $XDG_CONFIG_HOME can put outside home. A stat error other than "doesn't
// exist" (such as an unreadable .config/gad) is returned, and so is a .gad/ left from before the
// layer moved, so gad never quietly falls back to another layer's database or starts an empty one.
func FindRepo(dir, home, global string) (string, bool, error) {
	dir = filepath.Clean(dir)
	var homeInfo os.FileInfo
	if home != "" {
		homeInfo, _ = os.Stat(home) //nolint:errcheck // a missing home just never matches
	}
	for {
		if homeInfo != nil {
			if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, homeInfo) {
				return "", false, nil
			}
		}
		if err := checkMoved(dir); err != nil {
			return "", false, err
		}
		fi, err := os.Stat(filepath.Join(dir, RepoDir, FileName))
		switch {
		case err == nil && sameDir(filepath.Join(dir, RepoDir), global):
			// the global layer, not a repo's
		case err == nil && fi.Mode().IsRegular():
			return dir, true, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR):
			return "", false, fmt.Errorf("looking for a repo config: %w", err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, nil
		}
		dir = parent
	}
}

// oldRepoDir is where a repo's layer was until 2026-12-02.
const oldRepoDir = ".gad"

// checkMoved is an error when dir still has its config or database in .gad/, or when that can't be
// checked.
func checkMoved(dir string) error {
	old, now := filepath.Join(dir, oldRepoDir), filepath.Join(dir, RepoDir)
	unmoved := false
	for _, name := range []string{FileName, DBName} {
		was, err := exists(filepath.Join(old, name))
		if err != nil {
			return err
		}
		if !was {
			continue
		}
		unmoved = true
		both, err := exists(filepath.Join(now, name))
		if err != nil {
			return err
		}
		if both {
			return fmt.Errorf("%s is now %s, and both have a %s: keep the one you want in %s, and move the other away",
				old, now, name, now)
		}
	}
	if !unmoved {
		return nil
	}
	return fmt.Errorf("%s is now %s: stop any gad serve, then run (cd %q && mkdir -p %s && mv -n %s/* %s/ && rmdir %s)",
		old, now, dir, RepoDir, oldRepoDir, RepoDir, oldRepoDir)
}

// exists reports whether path exists. An error other than "doesn't exist" is returned.
func exists(path string) (bool, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return err == nil, err
}

func sameDir(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// Defaults is the config with no file read and no env var applied but those that say where the global
// layer is. `gad update` runs with it when Load fails, such as on a key that only a newer gad knows.
func Defaults(getenv func(string) string) (*Resolved, error) {
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir() //nolint:errcheck // Home reports a missing home
	}
	global, err := Home(getenv, home)
	if err != nil {
		return nil, err
	}
	db := filepath.Join(global, DBName)
	return &Resolved{
		GlobalDir: global, DBPath: db, SharedDB: db, LogLevel: DefaultLogLevel,
		LogMaxBytes: DefaultLogMaxSizeMB << 20, LogBackups: DefaultLogBackups, Actor: DefaultActor,
		LogWindow: DefaultLogHours * time.Hour, PollWindow: DefaultPollHours * time.Hour, PollBackups: DefaultPollBackups,
		Backups:   Backups{MaxManual: DefaultMaxManual, MaxAuto: DefaultMaxAuto},
		StaleDays: DefaultStaleDays, ServePort: DefaultServePort, ServeAPIPort: DefaultAPIPort,
		Sources: map[string]string{
			KeyDBPath: SourceDefault, KeyDBUse: SourceUnset, KeyLogLevel: SourceDefault, KeyLogMaxSizeMB: SourceDefault, KeyLogBackups: SourceDefault, KeyLogHours: SourceDefault, KeyPollHours: SourceDefault, KeyPollBackups: SourceDefault,
			KeyMaxManual: SourceDefault, KeyMaxAuto: SourceDefault, KeyBackupFolder: SourceUnset,
			KeyActor: SourceDefault, KeyBinaryPath: SourceUnset, KeyTrustedDirs: SourceDefault, KeyReadDirs: SourceDefault, KeyStaleDays: SourceDefault,
			KeyParallel: SourceDefault, KeyAuthorModel: SourceDefault, KeyAuthorEffort: SourceDefault, KeyReviewModel: SourceDefault, KeyReviewEffort: SourceDefault,
			KeyServePort: SourceDefault, KeyServeAPIPort: SourceDefault, KeyUpdateAuto: SourceDefault, KeyUpdateHours: SourceDefault, KeyUpdateChannel: SourceDefault, KeyUpdateRCRepo: SourceUnset, KeyUpdateDevRepo: SourceUnset, KeyServer: SourceUnset,
			KeyServeHosts: SourceDefault, KeyServeAgents: SourceDefault,
		},
		TrustedDirs: []string{}, ReadDirs: []string{}, Agents: DefaultAgents, Update: defaultUpdate, Servers: map[string]string{}, ServeHosts: []string{}, ServeAgents: false,
	}, nil
}

// Load finds both layers from cwd and merges them with the env vars GAD_DB, GAD_ACTOR,
// GAD_LOG_LEVEL and GAD_API_PORT. A missing file is no error; a malformed one, or one with an
// unknown key, is.
func Load(getenv func(string) string, cwd string) (*Resolved, error) {
	return LoadBuild(getenv, cwd, "")
}

// LoadBuild is Load for a gad built in build, a checkout of gad's own repo; empty for an installed gad. Unless something
// closer to the command says otherwise, such a gad uses the checkout's own database, so that its migrations, which may
// never be released, stay out of the one every checkout shares. It's that checkout's also when it runs in another
// project: which database and server it uses is then read from its own checkout, not from that project.
func LoadBuild(getenv func(string) string, cwd, build string) (*Resolved, error) {
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir() //nolint:errcheck // Home reports a missing home
	}
	r, err := Defaults(getenv)
	if err != nil {
		return nil, err
	}
	global := r.GlobalDir

	g, err := readFile(filepath.Join(global, FileName))
	if err != nil {
		return nil, err
	}
	if g != nil {
		if g.Binary.Path != nil {
			return nil, fmt.Errorf("%s: [binary] belongs in a repo's %s/%s, not the global config", filepath.Join(global, FileName), RepoDir, FileName)
		}
		if g.DB.Use != nil {
			return nil, fmt.Errorf("%s: %s belongs in a repo's %s/%s, not the global config", filepath.Join(global, FileName), KeyDBUse, RepoDir, FileName)
		}
		if err := r.readServers(g.Servers); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(global, FileName), err)
		}
		if g.Serve.Hosts != nil {
			if r.ServeHosts, err = serveHosts(g.Serve.Hosts); err != nil {
				return nil, fmt.Errorf("%s: %s: %w", filepath.Join(global, FileName), KeyServeHosts, err)
			}
			r.Sources[KeyServeHosts] = SourceGlobal
		}
		if g.Serve.Agents != nil {
			r.ServeAgents, r.Sources[KeyServeAgents] = *g.Serve.Agents, SourceGlobal
		}
		if err := r.readAgents(g.Agents.agentsTable); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(global, FileName), err)
		}
		if err := r.readBackups(g.DB.backupsTable, global, home); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(global, FileName), err)
		}
		if err := r.apply(g, global, SourceGlobal, home); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(global, FileName), err)
		}
	}

	r.SharedDB = r.DBPath
	r.BuildRoot = build

	root, ok, err := FindRepo(cwd, home, global)
	if err != nil {
		return nil, err
	}
	elsewhere := build != "" && (!ok || !sameDir(root, build))
	if ok {
		r.RepoRoot = root
		path := filepath.Join(root, RepoDir, FileName)
		f, err := readFile(path)
		if err != nil {
			return nil, err
		}
		if f == nil { // removed since FindRepo saw it
			f = &file{}
		}
		if f.Delegation.TrustedDirs != nil {
			return nil, fmt.Errorf("%s: %s is read from the global config only: a repo can't trust itself", path, KeyTrustedDirs)
		}
		if f.Update != (updateTable{}) {
			return nil, fmt.Errorf("%s: [update] is read from the global config only: a repo doesn't decide which gad is installed", path)
		}
		if f.DB.backupsTable != (backupsTable{}) {
			return nil, fmt.Errorf("%s: %s, %s and %s are read from the global config only: a repo doesn't decide which of your backups are deleted, or where they go",
				path, KeyMaxManual, KeyMaxAuto, KeyBackupFolder)
		}
		if f.Serve.Hosts != nil {
			return nil, fmt.Errorf("%s: %s is read from the global config only: a repo can't open gad serve to other names", path, KeyServeHosts)
		}
		if f.Agents.agentsTable != (agentsTable{}) {
			return nil, fmt.Errorf("%s: [agents] parallel, author and reviewer are read from the global config only: "+
				"a repo doesn't decide which model runs, or what it costs", path)
		}
		if f.Servers != nil {
			return nil, fmt.Errorf("%s: [servers] is read from the global config only: a repo can pick a server with [server] name, "+
				"but not say where one is", path)
		}
		if elsewhere {
			f.DB.Path, f.DB.Use, f.Server.Name = nil, nil, nil
		}
		var nestedIn string
		r.RepoTrusted, nestedIn = r.trust(root)
		if !r.RepoTrusted {
			kept, ignored, err := untrustedLayer(f, root, home)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			f = kept
			what := "nothing (it sets no key, or only a db.path inside the repo)"
			if len(ignored) > 0 {
				what = strings.Join(ignored, ", ")
			}
			why := fmt.Sprintf("%s isn't under delegation.trusted_dirs in %s", root, filepath.Join(global, FileName))
			if nestedIn != "" {
				why = fmt.Sprintf("%s is inside another git repo, %s, so delegation.trusted_dirs in %s has to list it by itself",
					root, nestedIn, filepath.Join(global, FileName))
			}
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s is untrusted: %s. "+
				"gad uses only a db.path inside the repo from it, and ignores %s", path, why, what))
		}
		if err := r.apply(f, root, SourceRepo, home); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		// A config.toml moved as it was would have gad start an empty database in the old folder.
		if old := filepath.Join(root, oldRepoDir); r.Sources[KeyDBPath] == SourceRepo && strings.HasPrefix(r.DBPath, old+string(filepath.Separator)) {
			return nil, fmt.Errorf("%s: %s is in %s, which is now %s: change it to %q", path, KeyDBPath, old,
				filepath.Join(root, RepoDir), RepoDir+filepath.ToSlash(strings.TrimPrefix(r.DBPath, old)))
		}
		if r.RepoTrusted {
			if err := r.oldEnvFile(root); err != nil {
				return nil, err
			}
		}
	}

	if elsewhere {
		if err := r.applyBuildFile(home); err != nil {
			return nil, err
		}
	}
	if build != "" && rank(r.Sources[KeyDBPath]) < rank(SourceBuild) {
		r.DBPath, r.Sources[KeyDBPath] = r.LocalDB(), SourceBuild
	}

	if v := getenv("GAD_DB"); v != "" {
		r.DBPath, r.Sources[KeyDBPath] = v, "env:GAD_DB"
	}
	if v := getenv("GAD_SERVER"); v != "" {
		if getenv("GAD_DB") != "" {
			return nil, errors.New("GAD_DB and GAD_SERVER are both set: unset one. GAD_DB is a database on this machine, GAD_SERVER a server")
		}
		if err := r.pick(v, "env:GAD_SERVER"); err != nil {
			return nil, fmt.Errorf("GAD_SERVER: %w", err)
		}
	}
	r.closest()
	if v := getenv("GAD_ACTOR"); v != "" {
		r.Actor, r.Sources[KeyActor] = v, "env:GAD_ACTOR"
	}
	if v := getenv("GAD_LOG_LEVEL"); v != "" {
		if !slices.Contains(LogLevels, v) {
			return nil, fmt.Errorf("GAD_LOG_LEVEL: %q is not one of %s", v, strings.Join(LogLevels, ", "))
		}
		r.LogLevel, r.Sources[KeyLogLevel] = v, "env:GAD_LOG_LEVEL"
	}
	for _, p := range r.envPorts() {
		if v := getenv(p.env); v != "" {
			if *p.port, err = parsePort(v); err != nil {
				return nil, fmt.Errorf("%s: %w", p.env, err)
			}
			r.Sources[p.key] = "env:" + p.env
		}
	}

	if err := r.readOwnAgents(); err != nil {
		return nil, err
	}
	r.warnDeprecatedEnv(getenv)
	agents := r.ServeAgents
	if r.DBPath == r.LocalDB() && r.DBPath != r.SharedDB { // what a gad serve here would do
		agents, r.Sources[KeyServeAgents] = r.ownAgents, r.ownAgentsIn
	}

	r.Values = map[string]any{
		KeyDBPath: r.DBPath, KeyDBUse: r.DBUse, KeyLogLevel: r.LogLevel, KeyLogMaxSizeMB: r.LogMaxBytes >> 20, KeyLogBackups: r.LogBackups,
		KeyLogHours: int(r.LogWindow.Hours()), KeyPollHours: int(r.PollWindow.Hours()), KeyPollBackups: r.PollBackups,
		KeyMaxManual: r.Backups.MaxManual, KeyMaxAuto: r.Backups.MaxAuto, KeyBackupFolder: r.Backups.Folder,
		KeyActor: r.Actor, KeyBinaryPath: r.BinaryPath, KeyTrustedDirs: r.TrustedDirs, KeyReadDirs: r.ReadDirs, KeyStaleDays: r.StaleDays,
		KeyParallel: r.Agents.Parallel, KeyAuthorModel: r.Agents.Author.Name, KeyAuthorEffort: r.Agents.Author.Effort, KeyReviewModel: r.Agents.Reviewer.Name, KeyReviewEffort: r.Agents.Reviewer.Effort,
		KeyServePort: r.ServePort, KeyServeHosts: r.ServeHosts, KeyServeAgents: agents, KeyServeAPIPort: r.ServeAPIPort, KeyUpdateAuto: r.Update.Auto, KeyUpdateHours: int(r.Update.Every.Hours()),
		KeyUpdateChannel: r.Update.Channel, KeyUpdateRCRepo: r.Update.RCRepo, KeyUpdateDevRepo: r.Update.DevRepo,
		KeyServer: r.Server,
	}
	return r, nil
}

// The settings AgentsOn names, for the page.
const (
	agentsOwnSetting    = KeyServeAgents + " in " + RepoDir + "/" + FileName
	agentsSharedSetting = KeyServeAgents + " in the global " + FileName
)

// AgentsOn says whether a gad serve runs agents itself, and the setting that decides it. own is whether its database is
// the checkout's own (LocalDB). That server and the one on the shared database are set apart: the global config's
// serve.agents is the shared one's, and the checkout's config.toml's is its own, off when it leaves it out. So turning
// one on or off leaves the other as it is, and a checkout on the shared database follows the shared one's.
func (r *Resolved) AgentsOn(own bool) (on bool, setting string) {
	if own {
		return r.ownAgents, agentsOwnSetting
	}
	return r.ServeAgents, agentsSharedSetting
}

// readOwnAgents reads serve.agents from the config.toml of the checkout whose database LocalDB is, if the user trusts
// it: the repo layer when gad runs in it, else the checkout this gad was built in. Unlike the other keys, it doesn't
// fall back to the global config's.
func (r *Resolved) readOwnAgents() error {
	r.ownAgentsIn = SourceDefault
	root := r.LocalRoot()
	if root == "" || !r.Trusted(root) {
		return nil
	}
	f, err := readFile(filepath.Join(root, RepoDir, FileName))
	if err != nil || f == nil || f.Serve.Agents == nil {
		return err
	}
	r.ownAgents, r.ownAgentsIn = *f.Serve.Agents, SourceRepo
	if r.RepoRoot == "" || !sameDir(root, r.RepoRoot) {
		r.ownAgentsIn = SourceBuildFile
	}
	return nil
}

// readBackups checks the global config's backup settings and keeps them.
func (r *Resolved) readBackups(t backupsTable, global, home string) error {
	for _, m := range []struct {
		key string
		set *int
		to  *int
	}{{KeyMaxManual, t.MaxManual, &r.Backups.MaxManual}, {KeyMaxAuto, t.MaxAuto, &r.Backups.MaxAuto}} {
		if m.set == nil {
			continue
		}
		if *m.set < 1 || *m.set > 1000 {
			return fmt.Errorf("%s: must be 1 to 1000, not %d", m.key, *m.set)
		}
		*m.to, r.Sources[m.key] = *m.set, SourceGlobal
	}
	if t.Folder != nil {
		p, err := resolvePath(*t.Folder, global, home)
		if err != nil {
			return fmt.Errorf("%s: %w", KeyBackupFolder, err)
		}
		r.Backups.Folder, r.Sources[KeyBackupFolder] = p, SourceGlobal
	}
	return nil
}

// applyBuildFile overlays which database or server the config.toml of BuildRoot picks, for a gad that runs outside it.
func (r *Resolved) applyBuildFile(home string) error {
	path := filepath.Join(r.BuildRoot, RepoDir, FileName)
	f, err := readFile(path)
	if err != nil || f == nil {
		return err
	}
	if !r.Trusted(r.BuildRoot) {
		if f, _, err = untrustedLayer(f, r.BuildRoot, home); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	picks := &file{DB: f.DB, Server: f.Server}
	if err := r.apply(picks, r.BuildRoot, SourceBuildFile, home); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// LocalRoot is the checkout whose own database "repo" means (--db, db.use): the one gad was built in, else the one it
// runs in. Empty when there's neither.
func (r *Resolved) LocalRoot() string {
	if r.BuildRoot != "" {
		return r.BuildRoot
	}
	return r.RepoRoot
}

// LocalDB is LocalRoot's own database, whether or not it exists; empty without a LocalRoot.
func (r *Resolved) LocalDB() string {
	if r.LocalRoot() == "" {
		return ""
	}
	return filepath.Join(r.LocalRoot(), RepoDir, DBName)
}

// CopiesGlobal reports whether gad may fill a missing LocalDB with a copy of the shared database, which holds every
// repo's plans. It's for checkouts of gad, where git ignores it: the one this gad was built in, or a trusted repo with a
// build of its own (binary.path), which is what tells a checkout of gad here. In another project the copy could be
// committed, and a repo that isn't trusted can name a database in itself too.
func (r *Resolved) CopiesGlobal() bool {
	return r.BuildRoot != "" || r.RepoTrusted && r.BinaryPath != ""
}

// hostName is what serve.hosts may list: a DNS name, such as box.example.com, with no scheme or port.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// serveHosts checks serve.hosts and returns the names in lowercase.
func serveHosts(hosts []string) ([]string, error) {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		l := strings.ToLower(strings.TrimSuffix(h, "."))
		if !hostName.MatchString(l) || len(l) > 253 {
			return nil, fmt.Errorf("%q: want a host name such as box.example.com, with no scheme or port", h)
		}
		out = append(out, l)
	}
	return out, nil
}

// serverName is what a [servers.<name>] may be called.
var serverName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// readServers checks the global config's [servers] and keeps each url, without a trailing slash.
func (r *Resolved) readServers(servers map[string]serverTable) error {
	for name, s := range servers {
		if !serverName.MatchString(name) {
			return fmt.Errorf("[servers.%s]: a server's name is lowercase letters, digits, - and _", name)
		}
		if s.URL == nil {
			return fmt.Errorf("[servers.%s]: url is missing", name)
		}
		u, err := serverURL(*s.URL)
		if err != nil {
			return fmt.Errorf("[servers.%s] url: %w", name, err)
		}
		r.Servers[name] = u
	}
	return nil
}

// serverURL checks a server's url and returns it without a trailing slash. Its token goes with every command, so
// plain http is only for this machine (an SSH tunnel): another machine is reached over https, through a TLS proxy.
func serverURL(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("%q: %w", s, err)
	}
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return "", fmt.Errorf("%q: want https://<host>, or http://localhost:<port> through an SSH tunnel", s)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("%q: no host", s)
	case u.User != nil:
		return "", fmt.Errorf("%q: no user or password in the url: gad joins with a token of its own", s)
	case u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
		return "", fmt.Errorf("%q: just the scheme, host and port, with no path", s)
	case u.Scheme == "http" && !loopback(u.Hostname()):
		return "", fmt.Errorf("%q: plain http only to this machine (localhost, through an SSH tunnel); use https", s)
	}
	return u.Scheme + "://" + u.Host, nil
}

func loopback(host string) bool {
	return strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1"
}

// pick makes name the server in effect, from source.
func (r *Resolved) pick(name, source string) error {
	u, ok := r.Servers[name]
	if !ok {
		return fmt.Errorf("no server named %q: add [servers.%s] url to %s%s", name, name, filepath.Join(r.GlobalDir, FileName), known(r.Servers))
	}
	r.Server, r.ServerURL, r.Sources[KeyServer] = name, u, source
	return nil
}

func known(servers map[string]string) string {
	if len(servers) == 0 {
		return ""
	}
	names := make([]string, 0, len(servers))
	for n := range servers {
		names = append(names, n)
	}
	slices.Sort(names)
	return " (it has " + strings.Join(names, ", ") + ")"
}

// Pick is --server: commands go to the server called name, whatever the config and env vars say. An explicit --db
// is the caller's to refuse beside it.
func (r *Resolved) Pick(name string) error {
	if err := r.pick(name, SourceFlag); err != nil {
		return err
	}
	if r.Values != nil {
		r.Values[KeyServer] = r.Server
	}
	return nil
}

// closest decides between a database on this machine and a server: the closer of db.path and server.name wins, an
// env var over the repo layer over the build (SourceBuild) over the global one. A layer that sets both is refused when it's read (apply), and so
// are both env vars, so they never tie. The default database loses to any server.name.
func (r *Resolved) closest() {
	if r.Server == "" || rank(r.Sources[KeyDBPath]) <= rank(r.Sources[KeyServer]) {
		return
	}
	r.Sources[KeyServer] = fmt.Sprintf("overridden by %s (%s)", KeyDBPath, r.Sources[KeyDBPath])
	r.Server, r.ServerURL = "", ""
}

// rank orders a value's sources, nearest the command highest.
func rank(source string) int {
	switch {
	case source == SourceFlag:
		return 5
	case strings.HasPrefix(source, "env:"):
		return 4
	case source == SourceRepo || source == SourceBuildFile:
		return 3
	case source == SourceBuild:
		return 2
	case source == SourceGlobal:
		return 1
	}
	return 0
}

// BuiltIn returns the checkout that the gad at exe was built in: the one whose repo layer is above it.
// ok is false for an installed gad; an error means it can't tell.
func (r *Resolved) BuiltIn(exe, home string) (root string, ok bool, err error) {
	if exe == "" {
		return "", false, nil
	}
	return FindRepo(filepath.Dir(realPath(exe)), home, r.GlobalDir)
}

// untrustedLayer cuts an untrusted repo layer down to what it may set: a db.path that resolves
// inside the repo root (so a cloned repo can't point gad at another database), or db.use, which names
// only that repo's database, under the same rule, or the one gad uses anyway. It returns the
// keys it dropped, in Keys order, a database outside the repo marked as such.
func untrustedLayer(f *file, root, home string) (*file, []string, error) {
	kept := &file{}
	var ignored []string
	if f.DB.Use != nil {
		// A link there, or on the way there, can lead to another database as a path can.
		if *f.DB.Use == UseRepo && !within(root, filepath.Join(root, RepoDir, DBName)) {
			ignored = append(ignored, KeyDBUse+" (outside the repo)")
		} else {
			kept.DB.Use = f.DB.Use
		}
	}
	if f.DB.Path != nil {
		p, err := resolvePath(*f.DB.Path, root, home)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", KeyDBPath, err)
		}
		if within(root, p) {
			kept.DB.Path = f.DB.Path
		} else {
			ignored = append(ignored, KeyDBPath+" (outside the repo)")
		}
	}
	for key, set := range map[string]bool{
		KeyServer:   f.Server.Name != nil, // an untrusted repo could send this machine's commands, and its token, anywhere
		KeyLogLevel: f.Log.Level != nil, KeyLogMaxSizeMB: f.Log.MaxSizeMB != nil, KeyLogBackups: f.Log.Backups != nil,
		KeyLogHours: f.Log.Hours != nil, KeyPollHours: f.Log.PollHours != nil, KeyPollBackups: f.Log.PollKeep != nil,
		KeyActor: f.Identity.Actor != nil, KeyBinaryPath: f.Binary.Path != nil, KeyStaleDays: f.Plans.StaleAfterDays != nil,
		KeyServePort: f.Serve.Port != nil, KeyServeAPIPort: f.Serve.APIPort != nil, KeyServeAgents: f.Serve.Agents != nil,
		KeyReadDirs: f.readDirs() != nil,
	} {
		if set {
			ignored = append(ignored, key)
		}
	}
	slices.SortFunc(ignored, func(a, b string) int {
		return slices.Index(Keys, strings.Fields(a)[0]) - slices.Index(Keys, strings.Fields(b)[0])
	})
	return kept, ignored, nil
}

// within reports whether p is root or under it, comparing whole components with symlinks
// resolved. A p that doesn't exist yet is resolved through its parent directory. A symlink that
// can't be resolved (dangling, or a loop) is never within: its target could be anywhere, and
// SQLite would create the database there.
func within(root, p string) bool {
	var real string
	switch fi, err := os.Lstat(p); {
	case err != nil:
		real = filepath.Join(realPath(filepath.Dir(p)), filepath.Base(p))
	case fi.Mode()&os.ModeSymlink != 0:
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return false
		}
		real = r
	default:
		real = realPath(p)
	}
	rel, err := filepath.Rel(realPath(root), real)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// readFile decodes one layer's config.toml: nil when it doesn't exist.
func readFile(path string) (*file, error) {
	var f file
	md, err := toml.DecodeFile(path, &f)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		keys := make([]string, len(extra))
		for i, k := range extra {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("%s: unknown key %s (allowed: %s)", path, strings.Join(keys, ", "), strings.Join(Keys, ", "))
	}
	return &f, nil
}

// apply overlays the keys f sets, resolving relative paths against root.
func (r *Resolved) apply(f *file, root, source, home string) error {
	if f.DB.Path != nil && f.Server.Name != nil {
		return fmt.Errorf("%s and %s are both set: keep one. %s is a database on this machine, %s a server", KeyDBPath, KeyServer, KeyDBPath, KeyServer)
	}
	if f.DB.Use != nil {
		switch {
		case f.DB.Path != nil:
			return fmt.Errorf("%s and %s are both set: keep one", KeyDBPath, KeyDBUse)
		case f.Server.Name != nil:
			return fmt.Errorf("%s and %s are both set: keep one. %s picks a database on this machine, %s a server", KeyDBUse, KeyServer, KeyDBUse, KeyServer)
		}
		switch *f.DB.Use {
		case UseRepo:
			r.DBPath = filepath.Join(root, RepoDir, DBName)
		case UseGlobal:
			r.DBPath = r.SharedDB
		default:
			return fmt.Errorf("%s: %q is not %s or %s", KeyDBUse, *f.DB.Use, UseRepo, UseGlobal)
		}
		r.DBUse, r.Sources[KeyDBUse], r.Sources[KeyDBPath] = *f.DB.Use, source, source
	}
	if f.Server.Name != nil {
		if err := r.pick(*f.Server.Name, source); err != nil {
			return fmt.Errorf("%s: %w", KeyServer, err)
		}
	}
	if f.DB.Path != nil {
		p, err := resolvePath(*f.DB.Path, root, home)
		if err != nil {
			return fmt.Errorf("%s: %w", KeyDBPath, err)
		}
		r.DBPath, r.Sources[KeyDBPath] = p, source
	}
	if f.Binary.Path != nil {
		p, err := resolvePath(*f.Binary.Path, root, home)
		if err != nil {
			return fmt.Errorf("%s: %w", KeyBinaryPath, err)
		}
		r.BinaryPath, r.Sources[KeyBinaryPath] = p, source
	}
	if f.Log.Level != nil {
		if !slices.Contains(LogLevels, *f.Log.Level) {
			return fmt.Errorf("%s: %q is not one of %s", KeyLogLevel, *f.Log.Level, strings.Join(LogLevels, ", "))
		}
		r.LogLevel, r.Sources[KeyLogLevel] = *f.Log.Level, source
	}
	if f.Log.MaxSizeMB != nil {
		if *f.Log.MaxSizeMB < 1 {
			return fmt.Errorf("%s: must be at least 1, not %d", KeyLogMaxSizeMB, *f.Log.MaxSizeMB)
		}
		r.LogMaxBytes, r.Sources[KeyLogMaxSizeMB] = int64(*f.Log.MaxSizeMB)<<20, source
	}
	if f.Log.Backups != nil {
		if *f.Log.Backups < 0 || *f.Log.Backups > 100 {
			return fmt.Errorf("%s: must be 0 to 100, not %d", KeyLogBackups, *f.Log.Backups)
		}
		r.LogBackups, r.Sources[KeyLogBackups] = *f.Log.Backups, source
	}
	for _, h := range []struct {
		key string
		set *int
		to  *time.Duration
	}{{KeyLogHours, f.Log.Hours, &r.LogWindow}, {KeyPollHours, f.Log.PollHours, &r.PollWindow}} {
		if h.set == nil {
			continue
		}
		if *h.set < 0 || *h.set > 24*365 {
			return fmt.Errorf("%s: must be 0 (rotate by size only) to %d, not %d", h.key, 24*365, *h.set)
		}
		*h.to, r.Sources[h.key] = time.Duration(*h.set)*time.Hour, source
	}
	if f.Log.PollKeep != nil {
		if *f.Log.PollKeep < 0 || *f.Log.PollKeep > 100 {
			return fmt.Errorf("%s: must be 0 to 100, not %d", KeyPollBackups, *f.Log.PollKeep)
		}
		r.PollBackups, r.Sources[KeyPollBackups] = *f.Log.PollKeep, source
	}
	if f.Identity.Actor != nil {
		r.Actor, r.Sources[KeyActor] = *f.Identity.Actor, source
	}
	if f.Plans.StaleAfterDays != nil {
		if *f.Plans.StaleAfterDays < 0 {
			return fmt.Errorf("%s: must be 0 or more, not %d", KeyStaleDays, *f.Plans.StaleAfterDays)
		}
		r.StaleDays, r.Sources[KeyStaleDays] = *f.Plans.StaleAfterDays, source
	}
	where := filepath.Join(root, FileName) // the global layer's root is its directory
	if source == SourceRepo {
		where = filepath.Join(root, RepoDir, FileName)
	}
	if f.Plans.Repo != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("plans.repo does nothing now: gad keeps plans and their files in its database "+
			"(gad artifacts import <dir> brings in a plans repo's files). Remove it from %s", where))
	}
	if f.Serve.Port != nil {
		if err := checkPort(*f.Serve.Port); err != nil {
			return fmt.Errorf("%s: %w", KeyServePort, err)
		}
		r.ServePort, r.Sources[KeyServePort] = *f.Serve.Port, source
	}
	if f.Serve.APIPort != nil {
		if err := checkPort(*f.Serve.APIPort); err != nil {
			return fmt.Errorf("%s: %w", KeyServeAPIPort, err)
		}
		r.ServeAPIPort, r.Sources[KeyServeAPIPort] = *f.Serve.APIPort, source
	}
	if err := r.Update.apply(f.Update); err != nil {
		return err
	}
	if f.Update.Auto != nil {
		r.Sources[KeyUpdateAuto] = source
	}
	if f.Update.CheckHours != nil {
		r.Sources[KeyUpdateHours] = source
	}
	if f.Update.Channel != nil {
		r.Sources[KeyUpdateChannel] = source
	}
	if f.Update.RCRepo != nil {
		r.Sources[KeyUpdateRCRepo] = source
	}
	if f.Update.DevRepo != nil {
		r.Sources[KeyUpdateDevRepo] = source
	}
	if f.Delegation.TrustedDirs != nil {
		dirs, err := dirsOf(KeyTrustedDirs, *f.Delegation.TrustedDirs, home)
		if err != nil {
			return err
		}
		r.TrustedDirs, r.Sources[KeyTrustedDirs] = dirs, source
	}
	if f.Delegation.ReadDirs != nil {
		if f.Agents.ReadDirs != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("delegation.read_dirs is now %s, which %s also sets, so gad uses that one: "+
				"remove delegation.read_dirs", KeyReadDirs, where))
		} else {
			r.Warnings = append(r.Warnings, fmt.Sprintf("delegation.read_dirs is now %s: rename it in %s", KeyReadDirs, where))
		}
	}
	if list := f.readDirs(); list != nil {
		// A repo's replaces the global one, and may be relative to the repo root ("../other"); a global one is absolute.
		dirs, err := dirsOf(KeyReadDirs, *list, home)
		if source == SourceRepo {
			dirs, err = nil, nil
			for _, d := range *list {
				p, err := resolvePath(d, root, home)
				if err != nil {
					return fmt.Errorf("%s: %w", KeyReadDirs, err)
				}
				dirs = append(dirs, p)
			}
		}
		if err != nil {
			return err
		}
		r.ReadDirs, r.Sources[KeyReadDirs] = dirs, source
	}
	return nil
}

// dirsOf is a list of folders from the config, each absolute or under ~/, with ~ expanded.
func dirsOf(key string, list []string, home string) ([]string, error) {
	dirs := make([]string, 0, len(list))
	for _, d := range list {
		if d != "~" && !strings.HasPrefix(d, "~/") && !filepath.IsAbs(d) {
			return nil, fmt.Errorf("%s: %q must be absolute or start with ~/", key, d)
		}
		p, err := expand(d, home)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		dirs = append(dirs, filepath.Clean(p))
	}
	return dirs, nil
}

// The env vars that set serve.port and serve.api_port. A checkout's .config/gad/env had them too, and envServeAgents, a
// checkout's serve.agents, before its config.toml did.
const (
	envPort        = "GAD_UI_PORT"
	envAPIPort     = "GAD_API_PORT"
	envServeAgents = "GAD_SERVE_AGENTS"
)

type envPortKey struct {
	env, key string
	port     *int
}

func (r *Resolved) envPorts() []envPortKey {
	return []envPortKey{{envPort, KeyServePort, &r.ServePort}, {envAPIPort, KeyServeAPIPort, &r.ServeAPIPort}}
}

// ServeAgentMark is AI_AGENT in the environment of an agent that gad serve starts. Its gad has GAD_DB, GAD_SERVER and
// GAD_ACTOR set by that server, to keep it on the server's database, not by the user, so it gets no warning for them.
const ServeAgentMark = "gad-serve"

// deprecatedEnv is each env var that overrides a setting, and what to use in its place. They still work, with a warning,
// until a later release removes them: a config.toml is the one place for settings.
var deprecatedEnv = []struct{ name, instead string }{
	{"GAD_DB", "--db, or db.path or db.use in a config.toml"},
	{"GAD_SERVER", "server.name in a config.toml"},
	{"GAD_ACTOR", "--actor, or identity.actor in a config.toml"},
	{"GAD_LOG_LEVEL", "log.level in a config.toml"},
	{envPort, "--port, or serve.port in a config.toml"},
	{envAPIPort, "--api-port, or serve.api_port in a config.toml"},
}

// warnDeprecatedEnv adds a warning for each deprecated env var that's set.
func (r *Resolved) warnDeprecatedEnv(getenv func(string) string) {
	if getenv("AI_AGENT") == ServeAgentMark {
		return
	}
	for _, d := range deprecatedEnv {
		if getenv(d.name) != "" {
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s is deprecated, and a later release won't read it: use %s", d.name, d.instead))
		}
	}
}

// oldEnvFile warns about a checkout's .config/gad/env that still sets what its config.toml now does: gad doesn't read
// it any more.
func (r *Resolved) oldEnvFile(root string) error {
	path := filepath.Join(root, RepoDir, EnvName)
	b, err := os.ReadFile(path) //nolint:gosec // the .config/gad/env of a repo the user trusts
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var set []string
	for line := range strings.Lines(string(b)) {
		for _, name := range []string{envPort, envAPIPort, envServeAgents} {
			if strings.HasPrefix(strings.TrimSpace(line), name+"=") && !slices.Contains(set, name) {
				set = append(set, name)
			}
		}
	}
	if len(set) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%s sets %s, but gad doesn't read that file any more: put them in %s as "+
			"port, api_port and agents under [serve], then delete it (in gad's own repo, ./bin/wt ports does both)",
			path, strings.Join(set, ", "), filepath.Join(root, RepoDir, FileName)))
	}
	return nil
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("%q is not a port", s)
	}
	return n, checkPort(n)
}

func checkPort(n int) error {
	if n < 1 || n > 65535 {
		return fmt.Errorf("must be 1 to 65535, not %d", n)
	}
	return nil
}

// resolvePath expands a leading ~/ and joins a relative path to root.
func resolvePath(p, root, home string) (string, error) {
	if p == "" {
		return "", errors.New("empty path")
	}
	p, err := expand(p, home)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p), nil
}

// expand replaces a leading ~ or ~/ with home; ~user is an error.
func expand(p, home string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		if strings.HasPrefix(p, "~") {
			return "", fmt.Errorf("%q: only ~/ is expanded, not ~user", p)
		}
		return p, nil
	}
	if home == "" {
		return "", fmt.Errorf("%q: HOME is not set", p)
	}
	return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
}

// Trusted reports whether dir is one of r.TrustedDirs, or under one and not inside another git
// repo below it. Both sides have their symlinks resolved, and paths compare whole components:
// ~/code/app doesn't trust ~/code/apps.
func (r *Resolved) Trusted(dir string) bool {
	ok, _ := r.trust(dir)
	return ok
}

// trust is Trusted, and when dir is under a trusted dir but inside another git repo there, that
// repo's root, for the warning.
func (r *Resolved) trust(dir string) (ok bool, nestedIn string) {
	dir = realPath(dir)
	for _, t := range r.TrustedDirs {
		t = realPath(t)
		rel, err := filepath.Rel(t, dir)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		outer := enclosingRepo(dir, t)
		if outer == "" {
			return true, ""
		}
		nestedIn = outer
	}
	return false, nestedIn
}

// enclosingRepo is the nearest directory from dir's parent up to top, top included, that holds a
// .git, other than a repo dir is a linked worktree of: a repo cloned or copied into a trusted
// checkout (into an ignored tmp/, a submodule, a vendored folder) isn't trusted with it. Empty
// when there's none, or when dir is top.
func enclosingRepo(dir, top string) string {
	for d := dir; d != top; {
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
		if _, err := os.Lstat(filepath.Join(d, ".git")); err != nil {
			continue
		}
		if !worktreeOf(dir, d) {
			return d
		}
	}
	return ""
}

// worktreeOf reports whether dir is a linked worktree of the repo at main, as git records one:
// dir/.git is a file naming main's .git/worktrees/<name>, whose gitdir file names dir/.git back.
// Only git writes inside main's .git, so a copied folder can't fake the second half. dir/.git must be a file of its own,
// not a symlink to a real worktree's.
func worktreeOf(dir, main string) bool {
	if fi, err := os.Lstat(filepath.Join(dir, ".git")); err != nil || !fi.Mode().IsRegular() {
		return false
	}
	b, err := os.ReadFile(filepath.Join(dir, ".git")) //nolint:gosec // only read and compared, never run
	if err != nil {
		return false
	}
	link, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !ok {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(dir, link)
	}
	link = realPath(link)
	if fi, err := os.Stat(filepath.Join(main, ".git")); err != nil || !fi.IsDir() ||
		filepath.Dir(link) != realPath(filepath.Join(main, ".git", "worktrees")) {
		return false
	}
	back, err := os.ReadFile(filepath.Join(link, "gitdir")) //nolint:gosec // a fixed file in git's own directory
	if err != nil {
		return false
	}
	backlink := strings.TrimSpace(string(back))
	if !filepath.IsAbs(backlink) { // git worktree add --relative-paths writes it relative to the record
		backlink = filepath.Join(link, backlink)
	}
	return realPath(backlink) == realPath(filepath.Join(dir, ".git"))
}

// realPath resolves symlinks in p, or returns it cleaned when it can't be resolved.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// readDirs is agents.read_dirs, else its old name, delegation.read_dirs; nil when neither is set.
func (f *file) readDirs() *[]string {
	if f.Agents.ReadDirs != nil {
		return f.Agents.ReadDirs
	}
	return f.Delegation.ReadDirs
}

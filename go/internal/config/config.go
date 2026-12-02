// Package config finds and merges gad's two config layers: the global one in ~/.config/gad and
// an optional repo layer in <repo>/.gad, found by walking up from the working directory.
//
// Precedence, highest first: a flag (applied by the caller), an env var, the repo layer, the
// global layer, the built-in default. A relative path resolves against its own layer's root: the
// global dir, or the repo root (the directory holding .gad/). See config.example.toml.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
)

// Example is the global example config, every key commented out with its default.
//
//go:embed config.example.toml
var Example string

// RepoExample is the starting .gad/config.toml that `gad config init --repo` writes.
//
//go:embed repo.example.toml
var RepoExample string

// File names inside a layer.
const (
	RepoDir  = ".gad"        // the repo layer's directory, beside the repo's files
	FileName = "config.toml" // the config file in either layer
	DBName   = "gad.db"      // the default database, in the global dir
)

// Keys, as `gad config show` names them.
const (
	KeyDBPath       = "db.path"
	KeyLogLevel     = "log.level"
	KeyLogMaxSizeMB = "log.max_size_mb"
	KeyLogBackups   = "log.max_backups"
	KeyActor        = "identity.actor"
	KeyBinaryPath   = "binary.path"
	KeyTrustedDirs  = "delegation.trusted_dirs"
	KeyStaleDays    = "plans.stale_after_days"
)

// Keys lists every key in the order `gad config show` prints them.
var Keys = []string{KeyDBPath, KeyLogLevel, KeyLogMaxSizeMB, KeyLogBackups, KeyActor, KeyBinaryPath, KeyTrustedDirs, KeyStaleDays}

// Sources of a value.
const (
	SourceDefault = "default"
	SourceGlobal  = "global"
	SourceRepo    = "repo"
	SourceUnset   = "unset" // a key with no default that no layer set (binary.path)
)

// Defaults.
const (
	DefaultLogLevel     = "info"
	DefaultLogMaxSizeMB = 5
	DefaultLogBackups   = 3
	DefaultActor        = "unknown"
	DefaultStaleDays    = 14 // plans.stale_after_days: a plan untouched this many days is stale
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
	} `toml:"db"`
	Log struct {
		Level     *string `toml:"level"`
		MaxSizeMB *int    `toml:"max_size_mb"`
		Backups   *int    `toml:"max_backups"`
	} `toml:"log"`
	Identity struct {
		Actor *string `toml:"actor"`
	} `toml:"identity"`
	Delegation struct {
		TrustedDirs *[]string `toml:"trusted_dirs"`
	} `toml:"delegation"`
	Plans struct {
		StaleAfterDays *int `toml:"stale_after_days"`
	} `toml:"plans"`
}

// Resolved is the merged config. Paths are absolute, except a DBPath taken from $GAD_DB, which
// is used as given (relative to the working directory), as it always has been.
type Resolved struct {
	GlobalDir string // the global layer's directory, whether or not it exists
	RepoRoot  string // the directory holding .gad/config.toml; empty when there's no repo layer
	// RepoTrusted is true when RepoRoot is under a delegation.trusted_dirs entry. An untrusted
	// repo layer is cut down to a db.path inside the repo (untrustedLayer).
	RepoTrusted bool
	// Warnings are problems that don't stop gad, such as an untrusted repo layer, for the caller
	// to print as "gad: warning: <text>".
	Warnings    []string
	DBPath      string
	LogLevel    string
	LogMaxBytes int64
	LogBackups  int // rotated logs kept: gad.log.1 (newest) to gad.log.<LogBackups>
	Actor       string
	BinaryPath  string   // the repo layer's [binary] path; empty when unset
	TrustedDirs []string // from the global layer only; ~ expanded
	// StaleDays is plans.stale_after_days: `gad plans list` marks a plan stale when its
	// updated_at is at least this many days old.
	StaleDays int

	// Sources names where each key's value came from: a Source* constant or "env:<NAME>".
	Sources map[string]string
	// Values holds each key's value as `gad config show` prints it.
	Values map[string]any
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

// FindRepo walks up from dir looking for .gad/config.toml and returns the directory holding it.
// It stops before home, compared by identity (os.SameFile), so ~/.gad is never a repo layer even
// when HOME is a symlink, and at the filesystem root. A stat error other than "doesn't exist"
// (such as an unreadable .gad) is returned, so gad never quietly falls back to another
// layer's database.
func FindRepo(dir, home string) (string, bool, error) {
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
		fi, err := os.Stat(filepath.Join(dir, RepoDir, FileName))
		switch {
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

// Load finds both layers from cwd and merges them with the env vars GAD_DB, GAD_ACTOR and
// GAD_LOG_LEVEL. A missing file is no error; a malformed one, or one with an unknown key, is.
func Load(getenv func(string) string, cwd string) (*Resolved, error) {
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir() //nolint:errcheck // Home reports a missing home
	}
	global, err := Home(getenv, home)
	if err != nil {
		return nil, err
	}
	r := &Resolved{
		GlobalDir: global, DBPath: filepath.Join(global, DBName), LogLevel: DefaultLogLevel,
		LogMaxBytes: DefaultLogMaxSizeMB << 20, LogBackups: DefaultLogBackups, Actor: DefaultActor,
		StaleDays: DefaultStaleDays,
		Sources: map[string]string{
			KeyDBPath: SourceDefault, KeyLogLevel: SourceDefault, KeyLogMaxSizeMB: SourceDefault, KeyLogBackups: SourceDefault,
			KeyActor: SourceDefault, KeyBinaryPath: SourceUnset, KeyTrustedDirs: SourceDefault, KeyStaleDays: SourceDefault,
		},
		TrustedDirs: []string{},
	}

	g, err := readFile(filepath.Join(global, FileName))
	if err != nil {
		return nil, err
	}
	if g != nil {
		if g.Binary.Path != nil {
			return nil, fmt.Errorf("%s: [binary] belongs in a repo's %s/%s, not the global config", filepath.Join(global, FileName), RepoDir, FileName)
		}
		if err := r.apply(g, global, SourceGlobal, home); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(global, FileName), err)
		}
	}

	root, ok, err := FindRepo(cwd, home)
	if err != nil {
		return nil, err
	}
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
			return nil, fmt.Errorf("%s: [delegation] is read from the global config only: a repo can't trust itself", path)
		}
		r.RepoTrusted = r.Trusted(root)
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
			r.Warnings = append(r.Warnings, fmt.Sprintf("%s is untrusted: %s isn't under delegation.trusted_dirs in %s. "+
				"gad uses only a db.path inside the repo from it, and ignores %s", path, root, filepath.Join(global, FileName), what))
		}
		if err := r.apply(f, root, SourceRepo, home); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}

	if v := getenv("GAD_DB"); v != "" {
		r.DBPath, r.Sources[KeyDBPath] = v, "env:GAD_DB"
	}
	if v := getenv("GAD_ACTOR"); v != "" {
		r.Actor, r.Sources[KeyActor] = v, "env:GAD_ACTOR"
	}
	if v := getenv("GAD_LOG_LEVEL"); v != "" {
		if !slices.Contains(LogLevels, v) {
			return nil, fmt.Errorf("GAD_LOG_LEVEL: %q is not one of %s", v, strings.Join(LogLevels, ", "))
		}
		r.LogLevel, r.Sources[KeyLogLevel] = v, "env:GAD_LOG_LEVEL"
	}

	r.Values = map[string]any{
		KeyDBPath: r.DBPath, KeyLogLevel: r.LogLevel, KeyLogMaxSizeMB: r.LogMaxBytes >> 20, KeyLogBackups: r.LogBackups,
		KeyActor: r.Actor, KeyBinaryPath: r.BinaryPath, KeyTrustedDirs: r.TrustedDirs, KeyStaleDays: r.StaleDays,
	}
	return r, nil
}

// untrustedLayer cuts an untrusted repo layer down to what it may set: a db.path that resolves
// inside the repo root (so a cloned repo can't point gad at another database). It returns the
// keys it dropped, in Keys order, a db.path outside the repo marked as such.
func untrustedLayer(f *file, root, home string) (*file, []string, error) {
	kept := &file{}
	var ignored []string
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
		KeyLogLevel: f.Log.Level != nil, KeyLogMaxSizeMB: f.Log.MaxSizeMB != nil, KeyLogBackups: f.Log.Backups != nil,
		KeyActor: f.Identity.Actor != nil, KeyBinaryPath: f.Binary.Path != nil, KeyStaleDays: f.Plans.StaleAfterDays != nil,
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
	if f.Identity.Actor != nil {
		r.Actor, r.Sources[KeyActor] = *f.Identity.Actor, source
	}
	if f.Plans.StaleAfterDays != nil {
		if *f.Plans.StaleAfterDays < 0 {
			return fmt.Errorf("%s: must be 0 or more, not %d", KeyStaleDays, *f.Plans.StaleAfterDays)
		}
		r.StaleDays, r.Sources[KeyStaleDays] = *f.Plans.StaleAfterDays, source
	}
	if f.Delegation.TrustedDirs != nil {
		dirs := make([]string, 0, len(*f.Delegation.TrustedDirs))
		for _, d := range *f.Delegation.TrustedDirs {
			if d != "~" && !strings.HasPrefix(d, "~/") && !filepath.IsAbs(d) {
				return fmt.Errorf("%s: %q must be absolute or start with ~/", KeyTrustedDirs, d)
			}
			p, err := expand(d, home)
			if err != nil {
				return fmt.Errorf("%s: %w", KeyTrustedDirs, err)
			}
			dirs = append(dirs, filepath.Clean(p))
		}
		r.TrustedDirs, r.Sources[KeyTrustedDirs] = dirs, source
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

// Trusted reports whether dir is one of r.TrustedDirs or anywhere under one. Both sides have
// their symlinks resolved, and paths compare whole components: ~/code/app doesn't trust
// ~/code/apps.
func (r *Resolved) Trusted(dir string) bool {
	dir = realPath(dir)
	for _, t := range r.TrustedDirs {
		rel, err := filepath.Rel(realPath(t), dir)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}

// realPath resolves symlinks in p, or returns it cleaned when it can't be resolved.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

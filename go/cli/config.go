package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"gad/internal/config"
	"gad/internal/logx"
)

// configShow is what `gad config show` prints: the settings a config.toml can hold, and the facts gad
// works out for itself, which no config file sets.
type configShow struct {
	Settings map[string]configValue `json:"settings"`
	Runtime  configRuntime          `json:"runtime"`
}

type configRuntime struct {
	Mode          string `json:"mode"` // local (built in a checkout of gad's repo) or global (installed); empty: can't tell
	Exe           string `json:"exe"`
	BuiltIn       string `json:"built_in"`       // the checkout of gad's repo that exe is in; empty: an installed gad
	DelegatedFrom string `json:"delegated_from"` // the gad that handed this command over
	GlobalDir     string `json:"global_dir"`
	GlobalFile    string `json:"global_file"`
	RepoRoot      string `json:"repo_root"` // empty: no repo layer
	RepoFile      string `json:"repo_file"`
	RepoTrusted   bool   `json:"repo_trusted"` // false: only an in-repo db.path applies
	LogDir        string `json:"log_dir"`
}

type configValue struct {
	Value  any    `json:"value"`
	Source string `json:"source"` // default, global, repo, repo:.config/gad/env, unset or env:<NAME>
}

// loadedConfig is env.Config, or a usage error when none was loaded.
func loadedConfig(env Env, cmd string) (*config.Resolved, int) {
	if env.Config == nil {
		return nil, fail(env, "%s: no config loaded", cmd)
	}
	return env.Config, ExitOK
}

func (env Env) exe() string {
	if env.Executable == nil {
		return ""
	}
	exe, _ := env.Executable() //nolint:errcheck // unknown is shown as ""
	return exe
}

// logDir is where this binary logs (logx.Dir).
func (env Env) logDir(cfg *config.Resolved) string {
	return logx.Dir(env.exe(), env.Getenv("HOME"), cfg.GlobalDir)
}

// runConfigShow prints every config key's resolved value and where it came from.
func runConfigShow(env Env, args []string) int {
	flags := newFlagSet(env, "gad config show")
	dbFlag(env, flags) // accepted, like every command, and ignored: config commands never open the database
	pos, code, done := parseFlags(flags, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "config show: takes no arguments")
	}
	cfg, code := loadedConfig(env, "config show")
	if cfg == nil {
		return code
	}
	mode := "global"
	builtIn, err := env.builtIn()
	if builtIn != "" {
		mode = "local"
	}
	if err != nil {
		mode = ""                                                                                               // the rest is still worth printing
		fmt.Fprintf(env.Stderr, "gad: warning: can't tell whether this gad was built in a checkout: %v\n", err) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	out := configShow{Settings: map[string]configValue{}, Runtime: configRuntime{
		Mode: mode, Exe: env.exe(), BuiltIn: builtIn, DelegatedFrom: env.Getenv(config.EnvDelegatedFrom),
		GlobalDir: cfg.GlobalDir, GlobalFile: filepath.Join(cfg.GlobalDir, config.FileName),
		RepoRoot: cfg.RepoRoot, RepoTrusted: cfg.RepoTrusted, LogDir: env.logDir(cfg),
	}}
	if cfg.RepoRoot != "" {
		out.Runtime.RepoFile = filepath.Join(cfg.RepoRoot, config.RepoDir, config.FileName)
	}
	for _, k := range config.Keys {
		out.Settings[k] = configValue{Value: cfg.Values[k], Source: cfg.Sources[k]}
	}
	return output(env, func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(map[string]configShow{"config": out})
	})
}

// runConfigInit writes the global config.example.toml (always) and config.toml (only when
// missing). With --repo it writes .config/gad/config.toml at the git root, or the working directory
// outside git, and refuses to replace one.
func runConfigInit(env Env, args []string) int {
	flags := newFlagSet(env, "gad config init")
	dbFlag(env, flags) // accepted, like every command, and ignored: config commands never open the database
	repo := flags.Bool("repo", false, "write this repo's .config/gad/config.toml instead of the global config")
	pos, code, done := parseFlags(flags, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "config init: takes no arguments")
	}
	cfg, code := loadedConfig(env, "config init")
	if cfg == nil {
		return code
	}
	out := struct {
		Written []string `json:"written"`
		Kept    []string `json:"kept"`                // files that existed and were left alone
		Agents  string   `json:"agents_md,omitempty"` // with --repo: lines for the repo's AGENTS.md
	}{Written: []string{}, Kept: []string{}}

	if *repo {
		cwd, err := env.Getwd()
		if err != nil {
			return fail(env, "config init: %v", err)
		}
		path := filepath.Join(gitRoot(cwd), config.RepoDir, config.FileName)
		switch err := writeNew(path, config.RepoExample, 0o755); {
		case errors.Is(err, fs.ErrExist):
			return fail(env, "config init: %s already exists; edit it instead", path)
		case err != nil:
			return fail(env, "config init: %v", err)
		}
		out.Written, out.Agents = append(out.Written, path), config.AgentLines
		fmt.Fprintf(env.Stderr, "Add these lines to this repo's AGENTS.md (or CLAUDE.md), so that agents work from gad:\n\n%s\n", config.AgentLines) //nolint:errcheck // stderr: nowhere left to report a failed write
	} else {
		example := filepath.Join(cfg.GlobalDir, "config.example.toml")
		if err := os.MkdirAll(cfg.GlobalDir, 0o700); err != nil {
			return fail(env, "config init: %v", err)
		}
		if err := os.WriteFile(example, []byte(config.Example), 0o600); err != nil {
			return fail(env, "config init: %v", err)
		}
		out.Written = append(out.Written, example)
		path := filepath.Join(cfg.GlobalDir, config.FileName)
		switch err := writeNew(path, config.Example, 0o700); {
		case errors.Is(err, fs.ErrExist):
			out.Kept = append(out.Kept, path)
		case err != nil:
			return fail(env, "config init: %v", err)
		default:
			out.Written = append(out.Written, path)
		}
	}
	// The files are already written: a failed stdout write is ExitSaved, not a plain failure.
	buf, err := encoded(func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(out)
	})
	if err != nil {
		return fail(env, "config init: %v", err)
	}
	return writeSaved(env, buf, len(out.Written) > 0, "see the config with: gad config show")
}

// writeNew creates path (and its directory, with dirMode) holding body, or returns fs.ErrExist if
// it exists. It writes a temporary file in the same directory and hard-links it into place, so
// path appears complete or not at all, and an existing file is never replaced.
func writeNew(path, body string, dirMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // best effort: the link below is what matters
	if _, err := tmp.WriteString(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil { //nolint:gosec // a config file meant to be read and committed
		return err
	}
	return os.Link(tmp.Name(), path) // fails with fs.ErrExist when path exists
}

// gitRoot is the nearest directory at or above dir holding .git (a directory, or a worktree's
// file), else dir.
func gitRoot(dir string) string {
	for d := filepath.Clean(dir); ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return dir
		}
		d = parent
	}
}

// runConfigLogs prints the last -n lines of this binary's gad.log.
func runConfigLogs(env Env, args []string) int {
	flags := newFlagSet(env, "gad config logs")
	dbFlag(env, flags) // accepted, like every command, and ignored: config commands never open the database
	n := flags.Int("n", 50, "how many lines, from the end")
	pos, code, done := parseFlags(flags, args)
	if done {
		return code
	}
	if len(pos) > 0 || *n < 1 {
		return usageError(env, "config logs: takes no arguments, and -n must be at least 1")
	}
	cfg, code := loadedConfig(env, "config logs")
	if cfg == nil {
		return code
	}
	path := filepath.Join(env.logDir(cfg), logx.FileName)
	f, err := os.Open(path) //nolint:gosec // gad's own log
	if errors.Is(err, fs.ErrNotExist) {
		return fail(env, "config logs: no log at %s", path)
	}
	if err != nil {
		return fail(env, "config logs: %v", err)
	}
	defer f.Close() //nolint:errcheck // read only
	ring := make([]string, 0, *n)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if len(ring) == *n {
			ring = ring[1:]
		}
		ring = append(ring, sc.Text())
	}
	if err := sc.Err(); err != nil {
		return fail(env, "config logs: %s: %v", path, err)
	}
	return output(env, func(w io.Writer) error {
		for _, l := range ring {
			if _, err := fmt.Fprintln(w, l); err != nil {
				return err
			}
		}
		return nil
	})
}

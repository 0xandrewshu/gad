package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Delegation env vars. GAD_DELEGATED stops a gad from delegating again (set it by hand to force
// the binary you ran); GAD_DELEGATED_FROM names the binary that handed the command over.
const (
	EnvDelegated     = "GAD_DELEGATED"
	EnvDelegatedFrom = "GAD_DELEGATED_FROM"
)

// Decision is what a gad should do with a repo layer's [binary] path.
type Decision struct {
	Exec    string // the binary to exec instead of running in-process; empty to run in-process
	Warning string // a warning to print on stderr (without the "gad: warning: " prefix)
}

// Handover reads only what the handover decision needs: the global delegation.trusted_dirs and
// the repo layer's binary.path. It reads leniently, ignoring unknown keys and unreadable or
// malformed files (which give nothing to hand over to), so an installed gad that is older than
// the repo's config still hands the command to the repo's build. Whichever gad runs the command
// then loads the config strictly (Load). It returns nil when there's nothing to hand over to.
func Handover(getenv func(string) string, cwd string) *Resolved {
	home := getenv("HOME")
	if home == "" {
		home, _ = os.UserHomeDir() //nolint:errcheck // no home: Home fails below
	}
	global, err := Home(getenv, home)
	if err != nil {
		return nil
	}
	root, ok, err := FindRepo(cwd, home, global)
	if err != nil || !ok {
		return nil
	}
	var repo struct {
		Binary struct {
			Path string `toml:"path"`
		} `toml:"binary"`
	}
	if _, err := toml.DecodeFile(filepath.Join(root, RepoDir, FileName), &repo); err != nil || repo.Binary.Path == "" {
		return nil
	}
	bin, err := resolvePath(repo.Binary.Path, root, home)
	if err != nil {
		return nil
	}
	var g struct {
		Delegation struct {
			TrustedDirs []string `toml:"trusted_dirs"`
		} `toml:"delegation"`
	}
	// A failed decode can leave part of trusted_dirs filled in (a type error after a valid entry),
	// so any error means nothing is trusted. A missing file is the same. Unknown keys aren't errors.
	if _, err := toml.DecodeFile(filepath.Join(global, FileName), &g); err != nil {
		return nil
	}
	r := &Resolved{GlobalDir: global, RepoRoot: root, BinaryPath: bin}
	for _, d := range g.Delegation.TrustedDirs {
		if p, err := expand(d, home); err == nil && filepath.IsAbs(p) {
			r.TrustedDirs = append(r.TrustedDirs, filepath.Clean(p))
		}
	}
	return r
}

// Delegation decides whether self, the running binary, hands the command to the repo's binary.
// It runs in-process, silently, when GAD_DELEGATED is set, when no repo layer sets binary.path,
// when the repo isn't under trusted_dirs (Load warns about an untrusted repo layer), or when
// that path is self. It warns and runs in-process when the binary isn't built.
func (r *Resolved) Delegation(self string, getenv func(string) string) Decision {
	if r == nil || getenv(EnvDelegated) != "" || r.RepoRoot == "" || r.BinaryPath == "" || !r.Trusted(r.RepoRoot) {
		return Decision{}
	}
	bin, err := os.Stat(r.BinaryPath)
	if err != nil || !bin.Mode().IsRegular() || bin.Mode().Perm()&0o111 == 0 {
		return Decision{Warning: fmt.Sprintf("%s sets binary.path to %s, which isn't built; running %s",
			filepath.Join(r.RepoRoot, RepoDir, FileName), r.BinaryPath, self)}
	}
	if me, err := os.Stat(self); err == nil && os.SameFile(me, bin) {
		return Decision{}
	}
	return Decision{Exec: r.BinaryPath}
}

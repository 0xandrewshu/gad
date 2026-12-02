package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDelegation(t *testing.T) {
	base := t.TempDir()
	base, _ = filepath.EvalSymlinks(base)
	repo := filepath.Join(base, "co", "gad")
	bin := filepath.Join(repo, "gad")
	self := filepath.Join(base, "bin", "gad")
	write(t, bin, "#!/bin/sh\n")
	write(t, self, "#!/bin/sh\n")
	must(t, os.Chmod(bin, 0o755))
	must(t, os.Chmod(self, 0o755))
	notExec := filepath.Join(repo, "plain")
	write(t, notExec, "")

	trusted := []string{filepath.Join(base, "co")}
	r := func(binPath string, dirs []string) *Resolved {
		return &Resolved{RepoRoot: repo, BinaryPath: binPath, TrustedDirs: dirs, GlobalDir: "/g"}
	}
	none := env(map[string]string{})
	for _, tc := range []struct {
		name     string
		r        *Resolved
		self     string
		getenv   func(string) string
		exec     string
		warnWith string
	}{
		{name: "delegates", r: r(bin, trusted), self: self, getenv: none, exec: bin},
		{name: "guard set", r: r(bin, trusted), self: self, getenv: env(map[string]string{EnvDelegated: "1"})},
		{name: "no repo layer", r: &Resolved{BinaryPath: bin, TrustedDirs: trusted}, self: self, getenv: none},
		{name: "no binary.path", r: r("", trusted), self: self, getenv: none},
		{name: "is self", r: r(bin, trusted), self: bin, getenv: none},
		{name: "untrusted, silent (Load warns)", r: r(bin, []string{filepath.Join(base, "other")}), self: self, getenv: none},
		{name: "untrusted and not built, silent", r: r(filepath.Join(repo, "missing"), nil), self: self, getenv: none},
		{name: "not built", r: r(filepath.Join(repo, "missing"), trusted), self: self, getenv: none, warnWith: "isn't built"},
		{name: "not executable", r: r(notExec, trusted), self: self, getenv: none, warnWith: "isn't built"},
		{name: "nil config", r: nil, self: self, getenv: none},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := tc.r.Delegation(tc.self, tc.getenv)
			if d.Exec != tc.exec {
				t.Errorf("Exec = %q, want %q", d.Exec, tc.exec)
			}
			if (tc.warnWith == "") != (d.Warning == "") || !strings.Contains(d.Warning, tc.warnWith) {
				t.Errorf("Warning = %q, want it to contain %q", d.Warning, tc.warnWith)
			}
		})
	}
}

// TestHandoverIsLenient: an unknown key or table in either file doesn't stop the handover read,
// which is the point: an older installed gad must still reach the repo's newer build.
func TestHandoverIsLenient(t *testing.T) {
	home, g, repo := layout(t, trust+"[future]\nx = 1\n", "[binary]\npath = \"gad\"\nnew_key = true\n[later]\ny = 2\n")
	r := Handover(env(map[string]string{"HOME": home}), filepath.Join(repo, "sub"))
	if r == nil {
		t.Fatal("Handover = nil, want the repo's binary")
	}
	want(t, r.BinaryPath, filepath.Join(repo, "gad"))
	want(t, r.GlobalDir, g)
	want(t, r.Trusted(repo), true)
	if _, err := Load(env(map[string]string{"HOME": home}), repo); err == nil {
		t.Error("Load accepted the unknown keys; it should stay strict")
	}
	// No binary.path, a malformed repo file, or no repo layer: nothing to hand over to.
	for _, body := range []string{"[db]\npath = \"x.db\"\n", "[binary\n"} {
		home, _, repo := layout(t, trust, body)
		if r := Handover(env(map[string]string{"HOME": home}), repo); r != nil {
			t.Errorf("Handover(%q) = %+v, want nil", body, r)
		}
	}
	home, _, _ = layout(t, trust, "")
	if r := Handover(env(map[string]string{"HOME": home}), home); r != nil {
		t.Errorf("Handover with no repo layer = %+v, want nil", r)
	}
}

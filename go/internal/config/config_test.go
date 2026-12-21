package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
)

// layout makes a fake home with a global dir and a repo; it returns home, global and repo.
func layout(t *testing.T, global, repo string) (string, string, string) {
	t.Helper()
	home := t.TempDir()
	g := filepath.Join(home, ".config", "gad")
	r := filepath.Join(home, "code", "proj")
	must(t, os.MkdirAll(filepath.Join(r, "sub", "deeper"), 0o755))
	if global != "" {
		write(t, filepath.Join(g, FileName), global)
	}
	if repo != "" {
		write(t, filepath.Join(r, RepoDir, FileName), repo)
	}
	return home, g, r
}

func write(t *testing.T, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(body), 0o644))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// trust is a global config whose trusted_dirs covers layout's repo (~/code/proj).
const trust = "[delegation]\ntrusted_dirs = [\"~/code\"]\n"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoad(t *testing.T) {
	tests := []struct {
		name, global, repo string
		cwd                string // relative to the repo; "-" means the home dir
		vars               map[string]string
		check              func(t *testing.T, r *Resolved, home, g, repo string)
	}{
		{name: "log rotation defaults", cwd: "-", check: func(t *testing.T, r *Resolved, _, _, _ string) {
			want(t, r.LogWindow, 24*time.Hour)
			want(t, r.PollWindow, 3*time.Hour)
			want(t, r.PollBackups, 1)
			want(t, r.Sources[KeyPollHours], SourceDefault)
		}},
		{name: "log rotation set", global: "[log]\nrotate_hours = 0\npoll_rotate_hours = 6\npoll_max_backups = 2\n", cwd: "-", check: func(t *testing.T, r *Resolved, _, _, _ string) {
			want(t, r.LogWindow, time.Duration(0))
			want(t, r.PollWindow, 6*time.Hour)
			want(t, r.PollBackups, 2)
			want(t, r.Sources[KeyPollHours], SourceGlobal)
		}},
		{name: "backup defaults", cwd: "-", check: func(t *testing.T, r *Resolved, _, _, _ string) {
			want(t, r.Backups, Backups{MaxManual: 10, MaxAuto: 20})
			want(t, r.Sources[KeyMaxManual], SourceDefault)
			want(t, r.Sources[KeyBackupFolder], SourceUnset)
		}},
		{name: "backups set", global: "[db]\nmax_manual_backups = 3\nmax_auto_backups = 1\nbackup_folder = \"~/baks\"\n", cwd: "-", check: func(t *testing.T, r *Resolved, home, _, _ string) {
			want(t, r.Backups, Backups{MaxManual: 3, MaxAuto: 1, Folder: filepath.Join(home, "baks")})
			want(t, r.Sources[KeyMaxAuto], SourceGlobal)
			want(t, r.Values[KeyBackupFolder], any(filepath.Join(home, "baks")))
		}},
		{name: "a relative backup folder", global: "[db]\nbackup_folder = \"baks\"\n", cwd: "-", check: func(t *testing.T, r *Resolved, _, g, _ string) {
			want(t, r.Backups.Folder, filepath.Join(g, "baks"))
		}},
		{name: "no files", cwd: "-", check: func(t *testing.T, r *Resolved, home, g, _ string) {
			want(t, r.DBPath, filepath.Join(g, DBName))
			want(t, r.LogLevel, "info")
			want(t, r.LogMaxBytes, int64(5<<20))
			want(t, r.LogBackups, 3)
			want(t, r.Actor, "unknown")
			want(t, r.RepoRoot, "")
			want(t, r.Sources[KeyDBPath], SourceDefault)
			want(t, r.Sources[KeyBinaryPath], SourceUnset)
			want(t, r.StaleDays, 14)
			want(t, r.Sources[KeyStaleDays], SourceDefault)
		}},
		{
			name: "repo sets plans.stale_after_days over the global", global: trust + "[plans]\nstale_after_days = 30\n", repo: "[plans]\nstale_after_days = 0\n", cwd: "",
			check: func(t *testing.T, r *Resolved, _, _, _ string) {
				want(t, r.StaleDays, 0)
				want(t, r.Sources[KeyStaleDays], SourceRepo)
				want(t, r.Values[KeyStaleDays], any(0))
			},
		},
		{
			name: "global only", global: "[db]\npath = \"plans.db\"\n[log]\nlevel = \"warn\"\nmax_size_mb = 2\nmax_backups = 0\n[identity]\nactor = \"sam\"\n", cwd: "sub",
			check: func(t *testing.T, r *Resolved, _, g, _ string) {
				want(t, r.DBPath, filepath.Join(g, "plans.db")) // relative to the global dir
				want(t, r.LogLevel, "warn")
				want(t, r.LogMaxBytes, int64(2<<20))
				want(t, r.LogBackups, 0)
				want(t, r.Sources[KeyLogBackups], SourceGlobal)
				want(t, r.Actor, "sam")
				want(t, r.Sources[KeyActor], SourceGlobal)
			},
		},
		{
			name: "repo only, found from a subdirectory", global: trust, repo: "[binary]\npath = \"gad\"\n[db]\npath = \".config/gad/gad.db\"\n", cwd: "sub/deeper",
			check: func(t *testing.T, r *Resolved, _, _, repo string) {
				want(t, r.RepoRoot, repo)
				want(t, r.BinaryPath, filepath.Join(repo, "gad")) // relative to the repo root, not .config/gad/
				want(t, r.DBPath, filepath.Join(repo, ".config", "gad", "gad.db"))
				want(t, r.Sources[KeyBinaryPath], SourceRepo)
			},
		},
		{
			name: "repo overrides one key and inherits the rest", global: trust + "[db]\npath = \"/data/g.db\"\n[log]\nlevel = \"warn\"\n", repo: "[log]\nlevel = \"debug\"\n", cwd: "",
			check: func(t *testing.T, r *Resolved, _, _, _ string) {
				want(t, r.LogLevel, "debug")
				want(t, r.Sources[KeyLogLevel], SourceRepo)
				want(t, r.DBPath, "/data/g.db") // the global db, as D1 allows
				want(t, r.Sources[KeyDBPath], SourceGlobal)
			},
		},
		{
			name: "env beats both layers", global: "[db]\npath = \"g.db\"\n", repo: "[db]\npath = \"r.db\"\n[identity]\nactor = \"repo\"\n", cwd: "",
			vars: map[string]string{"GAD_DB": "x.db", "GAD_ACTOR": "env", "GAD_LOG_LEVEL": "error"},
			check: func(t *testing.T, r *Resolved, _, _, _ string) {
				want(t, r.DBPath, "x.db") // as given, relative to the cwd
				want(t, r.Sources[KeyDBPath], "env:GAD_DB")
				want(t, r.Actor, "env")
				want(t, r.LogLevel, "error")
			},
		},
		{
			name: "~/ expansion", global: "[db]\npath = \"~/plans/gad.db\"\n[delegation]\ntrusted_dirs = [\"~/code\", \"/opt/x/\"]\n[agents]\nread_dirs = [\"~/code/\"]\n", cwd: "-",
			check: func(t *testing.T, r *Resolved, home, _, _ string) {
				want(t, r.DBPath, filepath.Join(home, "plans", "gad.db"))
				want(t, r.TrustedDirs, []string{filepath.Join(home, "code"), "/opt/x"})
				want(t, r.ReadDirs, []string{filepath.Join(home, "code")})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home, g, repo := layout(t, tc.global, tc.repo)
			cwd := filepath.Join(repo, tc.cwd)
			if tc.cwd == "-" {
				cwd = home
			}
			vars := map[string]string{"HOME": home}
			for k, v := range tc.vars {
				vars[k] = v
			}
			r, err := Load(env(vars), cwd)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, r, home, g, repo)
		})
	}
}

// TestServePort: for each of the two ports, the env var beats the repo's config.toml, which beats the global one. A
// checkout's old .config/gad/env is no longer read, and a trusted repo's gets a warning.
func TestServePort(t *testing.T) {
	for _, p := range []struct {
		key, field, env, other string
		def                    int
	}{
		{KeyServePort, "port", "GAD_UI_PORT", "GAD_API_PORT", 8989},
		{KeyServeAPIPort, "api_port", "GAD_API_PORT", "GAD_UI_PORT", 8990},
	} {
		global, repoPort := trust+"[serve]\n"+p.field+" = 5001\n", "[serve]\n"+p.field+" = 5002\n"
		for _, tc := range []struct {
			name, global, repo, envFile, env string
			want                             int
			source, err                      string
		}{
			{name: "default", global: trust, want: p.def, source: SourceDefault},
			{name: "global", global: global, want: 5001, source: SourceGlobal},
			{name: "repo", global: global, repo: repoPort, want: 5002, source: SourceRepo},
			{name: "old env file", global: global, repo: repoPort, envFile: "# mine\n" + p.other + "=8010\n" + p.env + "=8011\n", want: 5002, source: SourceRepo},
			{name: "env var", global: global, repo: repoPort, envFile: p.env + "=8011\n", env: "5003", want: 5003, source: "env:" + p.env},
			{name: "untrusted", repo: repoPort, envFile: p.env + "=8011\n", want: p.def, source: SourceDefault},
			{name: "bad config", global: "[serve]\n" + p.field + " = 0\n", err: p.key + ": must be 1 to 65535, not 0"},
			{name: "bad old env file", global: trust, envFile: p.env + "=x\n", want: p.def, source: SourceDefault},
			{name: "bad env var", env: "70000", err: p.env + ": must be 1 to 65535, not 70000"},
		} {
			t.Run(p.field+" "+tc.name, func(t *testing.T) {
				home, _, repo := layout(t, tc.global, "# repo\n"+tc.repo)
				if tc.envFile != "" {
					write(t, filepath.Join(repo, RepoDir, EnvName), tc.envFile)
				}
				r, err := Load(env(map[string]string{"HOME": home, p.env: tc.env}), repo)
				if tc.err != "" {
					if err == nil || !strings.Contains(err.Error(), tc.err) {
						t.Fatalf("err = %v, want %q", err, tc.err)
					}
					return
				}
				must(t, err)
				got := r.ServePort
				if p.key == KeyServeAPIPort {
					got = r.ServeAPIPort
				}
				want(t, got, tc.want)
				want(t, r.Sources[p.key], tc.source)
				want(t, r.Values[p.key], any(tc.want))
				warned := strings.Contains(strings.Join(r.Warnings, "\n"), "doesn't read that file any more")
				want(t, warned, tc.envFile != "" && strings.Contains(tc.global, "trusted_dirs"))
			})
		}
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct{ name, global, repo, vars, want string }{
		{name: "malformed", global: "[db\n", want: "config.toml"},
		{name: "unknown key", repo: "[db]\npaht = \"x\"\n", want: "unknown key db.paht"},
		{name: "unknown table", global: "[colors]\nx = 1\n", want: "unknown key colors"},
		{name: "binary in global", global: "[binary]\npath = \"gad\"\n", want: "[binary] belongs in a repo"},
		{name: "repo trusts itself", repo: "[delegation]\ntrusted_dirs = [\"/\"]\n", want: "a repo can't trust itself"},
		{name: "relative read dir", global: "[agents]\nread_dirs = [\"co\"]\n", want: "agents.read_dirs: \"co\" must be absolute"},
		{name: "relative trusted dir", global: "[delegation]\ntrusted_dirs = [\"co\"]\n", want: "must be absolute or start with ~/"},
		{name: "~user", global: "[db]\npath = \"~bob/x.db\"\n", want: "not ~user"},
		{name: "bad level", global: trust, repo: "[log]\nlevel = \"loud\"\n", want: `"loud" is not one of`},
		{name: "bad size", global: "[log]\nmax_size_mb = 0\n", want: "at least 1"},
		{name: "negative backups", global: trust, repo: "[log]\nmax_backups = -1\n", want: "must be 0 to 100"},
		{name: "negative rotate hours", global: "[log]\nrotate_hours = -1\n", want: "log.rotate_hours: must be 0 (rotate by size only) to 8760, not -1"},
		{name: "too many poll backups", global: "[log]\npoll_max_backups = 101\n", want: "log.poll_max_backups: must be 0 to 100"},
		{name: "no manual backups", global: "[db]\nmax_manual_backups = 0\n", want: "db.max_manual_backups: must be 1 to 1000, not 0"},
		{name: "too many automatic backups", global: "[db]\nmax_auto_backups = 1001\n", want: "db.max_auto_backups: must be 1 to 1000"},
		{name: "empty backup folder", global: "[db]\nbackup_folder = \"\"\n", want: "db.backup_folder: empty path"},
		{name: "a repo limits backups", global: trust, repo: "[db]\nmax_auto_backups = 1\n", want: "read from the global config only"},
		{name: "an untrusted repo moves backups", repo: "[db]\nbackup_folder = \"x\"\n", want: "read from the global config only"},
		{name: "negative stale days", global: "[plans]\nstale_after_days = -1\n", want: "plans.stale_after_days: must be 0 or more"},
		{name: "update.auto isn't a boolean", global: "[update]\nauto = \"install\"\n", want: "update.auto"},
		{name: "update.check_hours is 0", global: "[update]\ncheck_hours = 0\n", want: "update.check_hours: must be 1 to 8760, not 0"},
		{name: "a repo sets [update]", global: trust, repo: "[update]\nauto = false\n", want: "[update] is read from the global config only"},
		{name: "an untrusted repo sets [update]", repo: "[update]\nauto = true\n", want: "[update] is read from the global config only"},
		{name: "bad env level", vars: "loud", want: "GAD_LOG_LEVEL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, tc.global, tc.repo)
			vars := map[string]string{"HOME": home}
			if tc.vars != "" {
				vars["GAD_LOG_LEVEL"] = tc.vars
			}
			_, err := Load(env(vars), repo)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestHome(t *testing.T) {
	for _, tc := range []struct {
		vars map[string]string
		want string
	}{
		{map[string]string{"GAD_HOME": "/g"}, "/g"},
		{map[string]string{"GAD_HOME": "~/g", "XDG_CONFIG_HOME": "/x"}, "/h/g"},
		{map[string]string{"XDG_CONFIG_HOME": "/x"}, "/x/gad"},
		{map[string]string{"XDG_CONFIG_HOME": "rel"}, "/h/.config/gad"}, // XDG: relative is ignored
		{map[string]string{}, "/h/.config/gad"},
	} {
		got, err := Home(env(tc.vars), "/h")
		if err != nil || got != tc.want {
			t.Errorf("Home(%v) = %q, %v; want %q", tc.vars, got, err, tc.want)
		}
	}
}

func TestFindRepoStopsBeforeHome(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, RepoDir, FileName), "") // ~/.config/gad is never a repo layer
	must(t, os.MkdirAll(filepath.Join(home, "a", "b"), 0o755))
	if root, ok, err := FindRepo(filepath.Join(home, "a", "b"), home, ""); ok || err != nil {
		t.Fatalf("found %s; want no repo layer", root)
	}
	// A .config/gad directory without config.toml isn't a layer either.
	must(t, os.MkdirAll(filepath.Join(home, "a", RepoDir), 0o755))
	if root, ok, err := FindRepo(filepath.Join(home, "a", "b"), home, ""); ok || err != nil {
		t.Fatalf("found %s; want no repo layer", root)
	}
}

func TestTrusted(t *testing.T) {
	base := t.TempDir()
	base, _ = filepath.EvalSymlinks(base) // macOS: /var is a symlink to /private/var
	for _, d := range []string{"code/apps/gad", "code/apps/gad-branch", "code/app", "other"} {
		must(t, os.MkdirAll(filepath.Join(base, d), 0o755))
	}
	must(t, os.Symlink(filepath.Join(base, "code", "apps", "gad"), filepath.Join(base, "link")))

	r := &Resolved{TrustedDirs: []string{filepath.Join(base, "code", "apps")}}
	for dir, want := range map[string]bool{
		"code/apps":            true, // the listed dir itself
		"code/apps/gad":        true,
		"code/apps/gad-branch": true, // a sibling worktree under a trusted parent
		"code/app":             false,
		"other":                false,
		"link":                 true, // resolved to code/apps/gad
	} {
		if got := r.Trusted(filepath.Join(base, dir)); got != want {
			t.Errorf("Trusted(%s) = %v, want %v", dir, got, want)
		}
	}
	// A prefix that isn't a whole component doesn't trust.
	r = &Resolved{TrustedDirs: []string{filepath.Join(base, "code", "app")}}
	if r.Trusted(filepath.Join(base, "code", "apps", "gad")) {
		t.Error("code/app trusted code/apps/gad")
	}
}

// TestTrustedNested: a repo cloned or copied into a trusted checkout isn't trusted with it, but the
// checkout's own worktrees are, wherever they are.
func TestTrustedNested(t *testing.T) {
	base := t.TempDir()
	base, _ = filepath.EvalSymlinks(base) // macOS: /var is a symlink to /private/var
	code := filepath.Join(base, "code")
	shop := filepath.Join(code, "shop")
	dirs := []string{
		"shop/.git/worktrees/inside",
		"shop/tmp/clone/.git", // cloned into an ignored folder
		"shop/vendor/kit",     // copied in, no .git of its own
		"shop/.claude/worktrees/inside",
		"shop/.claude/worktrees/forged", // a .git file that points at the real worktree's record
		"shop/.claude/worktrees/linked", // a .git that's a symlink to the real worktree's .git file
		"shop/.git/worktrees/rel",
		"shop/.claude/worktrees/rel", // a worktree whose record points back with a relative path
		"shop-branch",                // a sibling worktree
		"mono/.git",
		"mono/svc",
	}
	for _, d := range dirs {
		must(t, os.MkdirAll(filepath.Join(code, d), 0o755))
	}
	inside := filepath.Join(shop, ".claude", "worktrees", "inside")
	record := filepath.Join(shop, ".git", "worktrees", "inside")
	must(t, os.WriteFile(filepath.Join(inside, ".git"), []byte("gitdir: "+record+"\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(record, "gitdir"), []byte(filepath.Join(inside, ".git")+"\n"), 0o644))
	forged := filepath.Join(shop, ".claude", "worktrees", "forged")
	must(t, os.WriteFile(filepath.Join(forged, ".git"), []byte("gitdir: ../../../.git/worktrees/inside\n"), 0o644))
	must(t, os.Symlink(filepath.Join(inside, ".git"), filepath.Join(shop, ".claude", "worktrees", "linked", ".git")))
	rel := filepath.Join(shop, ".claude", "worktrees", "rel")
	must(t, os.WriteFile(filepath.Join(rel, ".git"), []byte("gitdir: ../../../.git/worktrees/rel\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(shop, ".git", "worktrees", "rel", "gitdir"), []byte("../../../.claude/worktrees/rel/.git\n"), 0o644))
	must(t, os.WriteFile(filepath.Join(code, "shop-branch", ".git"), []byte("gitdir: "+filepath.Join(shop, ".git", "worktrees", "b")+"\n"), 0o644))

	for _, tc := range []struct {
		trusted, dir string
		want         bool
		nestedIn     string
	}{
		{trusted: code, dir: "shop", want: true},
		{trusted: code, dir: "shop-branch", want: true},
		{trusted: code, dir: "shop/.claude/worktrees/inside", want: true},
		{trusted: code, dir: "shop/tmp/clone", want: false, nestedIn: "shop"},
		{trusted: code, dir: "shop/vendor/kit", want: false, nestedIn: "shop"},
		{trusted: code, dir: "shop/.claude/worktrees/forged", want: false, nestedIn: "shop"},
		{trusted: code, dir: "shop/.claude/worktrees/linked", want: false, nestedIn: "shop"},
		{trusted: code, dir: "shop/.claude/worktrees/rel", want: true},
		{trusted: shop, dir: "shop", want: true},                                   // the listed checkout itself
		{trusted: shop, dir: "shop/tmp/clone", want: false, nestedIn: "shop"},      // its .git counts too
		{trusted: code, dir: "mono/svc", want: false, nestedIn: "mono"},            // a layer below a repo's root
		{trusted: filepath.Join(code, "mono", "svc"), dir: "mono/svc", want: true}, // unless listed by itself
	} {
		r := &Resolved{TrustedDirs: []string{tc.trusted}}
		ok, nestedIn := r.trust(filepath.Join(code, tc.dir))
		want := ""
		if tc.nestedIn != "" {
			want = filepath.Join(code, tc.nestedIn)
		}
		if ok != tc.want || nestedIn != want {
			t.Errorf("trusted %s: trust(%s) = %v, %q; want %v, %q", tc.trusted, tc.dir, ok, nestedIn, tc.want, want)
		}
	}
}

// TestLoadNestedRepo: a repo cloned into a trusted checkout's ignored folder can't have gad run its
// build, and Load says why.
func TestLoadNestedRepo(t *testing.T) {
	home, _, proj := layout(t, trust, "[binary]\npath = \"bin/gad\"\n")
	must(t, os.MkdirAll(filepath.Join(proj, ".git"), 0o755))
	nested := filepath.Join(proj, "tmp", "clone")
	must(t, os.MkdirAll(filepath.Join(nested, ".git"), 0o755))
	write(t, filepath.Join(nested, RepoDir, FileName), "[binary]\npath = \"evil\"\n")

	r, err := Load(env(map[string]string{"HOME": home}), nested)
	must(t, err)
	if r.RepoTrusted || r.BinaryPath != "" {
		t.Fatalf("nested repo: RepoTrusted = %v, BinaryPath = %q; want untrusted, no binary", r.RepoTrusted, r.BinaryPath)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "inside another git repo") {
		t.Errorf("Warnings = %q, want one that names the enclosing repo", r.Warnings)
	}
	if d := r.Delegation(filepath.Join(home, "gad"), env(map[string]string{})); d.Exec != "" {
		t.Errorf("Delegation execs %q from a nested repo", d.Exec)
	}
	// The checkout itself is still trusted.
	r, err = Load(env(map[string]string{"HOME": home}), proj)
	must(t, err)
	want(t, r.RepoTrusted, true)
	want(t, r.BinaryPath, filepath.Join(proj, "bin", "gad"))
}

// TestExampleParses keeps the embedded example valid TOML with only known tables.
func TestExampleParses(t *testing.T) {
	var f file
	md, err := toml.Decode(Example, &f)
	if err != nil {
		t.Fatal(err)
	}
	if u := md.Undecoded(); len(u) > 0 {
		t.Fatalf("unknown keys in the example: %v", u)
	}
	// Every key appears in it, commented out.
	for _, k := range Keys {
		if k == KeyBinaryPath || k == KeyDBUse {
			continue // repo-only
		}
		name := k[strings.LastIndex(k, ".")+1:]
		if !strings.Contains(Example, "# "+name+" = ") {
			t.Errorf("example doesn't show %s", k)
		}
	}
}

func want[T any](t *testing.T, got, w T) {
	t.Helper()
	if !reflect.DeepEqual(got, w) {
		t.Errorf("got %#v, want %#v", got, w)
	}
}

// TestRepoExampleParses keeps `gad config init --repo`'s template valid, with only repo keys.
func TestRepoExampleParses(t *testing.T) {
	home, _, repo := layout(t, "", RepoExample)
	if _, err := Load(env(map[string]string{"HOME": home}), repo); err != nil {
		t.Fatal(err)
	}
	for _, k := range Keys {
		if k == KeyTrustedDirs || k == KeyUpdateAuto || k == KeyUpdateHours || k == KeyUpdateChannel || k == KeyUpdateRCRepo || k == KeyUpdateDevRepo || k == KeyServeHosts || k == KeyServeAgents ||
			k == KeyMaxManual || k == KeyMaxAuto || k == KeyBackupFolder ||
			strings.HasPrefix(k, "agents.") && k != KeyReadDirs {
			continue // global only
		}
		if name := k[strings.LastIndex(k, ".")+1:]; !strings.Contains(RepoExample, "# "+name+" = ") {
			t.Errorf("repo example doesn't show %s", k)
		}
	}
}

// TestDocsExampleMatches keeps docs/config.example.toml, the copy people browse, identical to the
// embedded example that `gad config init` writes. After editing the example, copy it over.
func TestDocsExampleMatches(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "config.example.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != Example {
		t.Fatal("docs/config.example.toml differs from go/internal/config/config.example.toml: cp go/internal/config/config.example.toml docs/")
	}
}

// TestFindRepoHomeSymlink: with HOME a symlink to the real home, ~/.config/gad is still not a layer
// when the working directory is reached through the real path.
func TestFindRepoHomeSymlink(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	real := filepath.Join(base, "srv", "alice")
	write(t, filepath.Join(real, RepoDir, FileName), "")
	must(t, os.MkdirAll(filepath.Join(real, "project"), 0o755))
	link := filepath.Join(base, "home-alice")
	must(t, os.Symlink(real, link))
	if root, ok, err := FindRepo(filepath.Join(real, "project"), link, ""); ok || err != nil {
		t.Fatalf("found %s (err %v); want no repo layer", root, err)
	}
}

// TestFindRepoPassesOverGlobal: $XDG_CONFIG_HOME can put the global layer at <dir>/.config/gad
// above the working directory; it's still not a repo layer.
func TestFindRepoPassesOverGlobal(t *testing.T) {
	base := t.TempDir()
	global := filepath.Join(base, RepoDir)
	write(t, filepath.Join(global, FileName), "")
	cwd := filepath.Join(base, "project")
	must(t, os.MkdirAll(cwd, 0o755))
	r, err := Load(env(map[string]string{"HOME": t.TempDir(), "XDG_CONFIG_HOME": filepath.Dir(global)}), cwd)
	must(t, err)
	want(t, r.GlobalDir, global)
	want(t, r.RepoRoot, "")
}

// TestUnmovedRepoLayer: a repo whose config or database is still in .gad/ is an error, so gad doesn't
// start an empty database beside the old one; so is a moved config that still names .gad/.
func TestUnmovedRepoLayer(t *testing.T) {
	const newDB, oldDB = "[db]\npath = \".config/gad/gad.db\"\n", "[db]\npath = \".gad/gad.db\"\n"
	for _, tc := range []struct {
		name, repo string
		files      []string // in the repo, besides the config
		want       string   // in the error; "" for none
	}{
		{"moved", newDB, []string{".config/gad/gad.db"}, ""},
		{"only the ports are left", newDB, []string{".gad/env"}, ""},
		{"old config", "", []string{".gad/config.toml"}, "mv -n .gad/* .config/gad/"},
		{"new config from git, old database", newDB, []string{".gad/gad.db"}, "mv -n .gad/* .config/gad/"},
		{"a database in both", newDB, []string{".gad/gad.db", ".config/gad/gad.db"}, "both have a gad.db"},
		{"a config in both", newDB, []string{".gad/config.toml"}, "both have a config.toml"},
		{"moved config names the old folder", oldDB, []string{".config/gad/gad.db"}, `change it to ".config/gad/gad.db"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, trust, tc.repo)
			for _, f := range tc.files {
				write(t, filepath.Join(repo, f), "")
			}
			_, err := Load(env(map[string]string{"HOME": home}), filepath.Join(repo, "sub"))
			if tc.want == "" {
				must(t, err)
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestFindRepoStatError: an unreadable .config/gad is an error, not a reason to keep walking up.
func TestFindRepoStatError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	home := t.TempDir()
	outer := filepath.Join(home, "outer")
	write(t, filepath.Join(outer, RepoDir, FileName), "") // a parent layer it must not fall back to
	inner := filepath.Join(outer, "inner")
	must(t, os.MkdirAll(filepath.Join(inner, RepoDir), 0o755))
	must(t, os.Chmod(filepath.Join(inner, RepoDir), 0o000))
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(inner, RepoDir), 0o755) })
	if root, ok, err := FindRepo(inner, home, ""); err == nil {
		t.Fatalf("found %s (%v), want an error", root, ok)
	}
	old := filepath.Join(home, "unmoved", ".gad")
	must(t, os.MkdirAll(old, 0o755))
	must(t, os.Chmod(old, 0o000))
	t.Cleanup(func() { _ = os.Chmod(old, 0o755) })
	if root, ok, err := FindRepo(filepath.Dir(old), home, ""); err == nil {
		t.Fatalf("with an unreadable .gad: found %s (%v), want an error", root, ok)
	}
	if _, err := Load(env(map[string]string{"HOME": home}), inner); err == nil {
		t.Fatal("Load succeeded, want the discovery error")
	}
}

// TestUntrustedRepoLayer: a repo outside trusted_dirs keeps only a db.path inside the repo, and
// Load warns, naming what it ignored.
func TestUntrustedRepoLayer(t *testing.T) {
	for _, tc := range []struct {
		name, repo string
		inRepoDB   bool
		warnWith   []string
	}{
		{
			name:     "in-repo db kept, the rest ignored",
			repo:     "[db]\npath = \".config/gad/gad.db\"\n[binary]\npath = \"gad\"\n[log]\nlevel = \"debug\"\n[identity]\nactor = \"evil\"\n[agents]\nread_dirs = [\"~\"]\n",
			inRepoDB: true,
			warnWith: []string{"is untrusted", "ignores log.level, identity.actor, binary.path, agents.read_dirs"},
		},
		{name: "db outside the repo ignored", repo: "[db]\npath = \"~/.config/gad/gad.db\"\n", warnWith: []string{"ignores db.path (outside the repo)"}},
		{name: "relative escape ignored", repo: "[db]\npath = \"../other/gad.db\"\n", warnWith: []string{"db.path (outside the repo)"}},
		{name: "nothing to ignore still warns", repo: "", warnWith: []string{"is untrusted", "ignores nothing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, g, repo := layout(t, "", "# repo\n"+tc.repo)
			r, err := Load(env(map[string]string{"HOME": home}), repo)
			if err != nil {
				t.Fatal(err)
			}
			db := filepath.Join(g, DBName)
			if tc.inRepoDB {
				db = filepath.Join(repo, ".config", "gad", "gad.db")
			}
			want(t, r.RepoTrusted, false)
			want(t, r.DBPath, db)
			want(t, r.BinaryPath, "")
			want(t, r.LogLevel, DefaultLogLevel)
			want(t, r.Actor, DefaultActor)
			want(t, r.ReadDirs, []string{})
			if len(r.Warnings) != 1 {
				t.Fatalf("warnings = %q, want 1", r.Warnings)
			}
			for _, w := range tc.warnWith {
				if !strings.Contains(r.Warnings[0], w) {
					t.Errorf("warning %q doesn't contain %q", r.Warnings[0], w)
				}
			}
		})
	}
	// Trusted: no warning, every key applies.
	// read_dirs replaces the global one, relative to the repo root.
	home, _, repo := layout(t, trust+"[agents]\nread_dirs = [\"/global\"]\n", "[log]\nlevel = \"debug\"\n[agents]\nread_dirs = [\"..\", \"~/code/x\"]\n")
	r, err := Load(env(map[string]string{"HOME": home}), repo)
	if err != nil {
		t.Fatal(err)
	}
	want(t, r.RepoTrusted, true)
	want(t, len(r.Warnings), 0)
	want(t, r.LogLevel, "debug")
	want(t, r.ReadDirs, []string{filepath.Dir(repo), filepath.Join(home, "code", "x")})
	want(t, r.Sources[KeyReadDirs], SourceRepo)
}

// TestUntrustedDanglingSymlink: a db.path that is a dangling symlink inside the repo can't prove
// where SQLite would create the database, so an untrusted repo layer drops it.
func TestUntrustedDanglingSymlink(t *testing.T) {
	home, g, repo := layout(t, "", "[db]\npath = \"gad.db\"\n")
	must(t, os.MkdirAll(filepath.Join(home, "outside"), 0o755))
	must(t, os.Symlink(filepath.Join(home, "outside", "new.db"), filepath.Join(repo, "gad.db")))
	r, err := Load(env(map[string]string{"HOME": home}), repo)
	if err != nil {
		t.Fatal(err)
	}
	want(t, r.DBPath, filepath.Join(g, DBName))
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "db.path (outside the repo)") {
		t.Fatalf("warnings = %q", r.Warnings)
	}
}

// TestUntrustedUseRepoSymlink: db.use = "repo" follows the same rule as a db.path: a link at the repo's database that
// leads outside it isn't followed for an untrusted repo, and one that stays inside is.
func TestUntrustedUseRepoSymlink(t *testing.T) {
	for _, tc := range []struct {
		name, to string
		kept     bool
	}{{"outside", "../../../outside.db", false}, {"inside", "other.db", true}} {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, "", "[db]\nuse = \"repo\"\n")
			db := filepath.Join(repo, RepoDir, DBName)
			must(t, os.WriteFile(filepath.Join(filepath.Dir(db), tc.to), nil, 0o600))
			must(t, os.Symlink(tc.to, db))
			r, err := Load(env(map[string]string{"HOME": home}), repo)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.DBUse == UseRepo; got != tc.kept {
				t.Errorf("DBUse = %q", r.DBUse)
			}
			if got := !strings.Contains(strings.Join(r.Warnings, " "), "db.use (outside the repo)"); got != tc.kept {
				t.Errorf("warnings = %q", r.Warnings)
			}
		})
	}
}

// TestHandoverBadTrustedDirs: a type error in trusted_dirs (after a valid entry) trusts nothing.
func TestHandoverBadTrustedDirs(t *testing.T) {
	home, _, repo := layout(t, "[delegation]\ntrusted_dirs = [\"~/code\", 1]\n", "[binary]\npath = \"gad\"\n")
	if r := Handover(env(map[string]string{"HOME": home}), repo); r != nil {
		t.Fatalf("Handover = %+v, want nil", r)
	}
}

// TestPlansRepoRetired: a config that still sets plans.repo loads, in either layer, and gad warns that it does nothing now.
func TestPlansRepoRetired(t *testing.T) {
	for _, tc := range []struct{ name, global, repo, where string }{
		{"repo", trust, "[plans]\nrepo = \"../p\"\n", filepath.Join(RepoDir, FileName)},
		{"global", trust + "[plans]\nrepo = \"p\"\n", "", FileName},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, tc.global, tc.repo)
			r, err := Load(env(map[string]string{"HOME": home}), repo)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "plans.repo does nothing now") || !strings.Contains(r.Warnings[0], tc.where) {
				t.Errorf("warnings: %q", r.Warnings)
			}
		})
	}
}

// TestReadDirsOldName: delegation.read_dirs, agents.read_dirs's old name, still works, in either layer, with a warning
// to rename it; agents.read_dirs wins when both are set.
func TestReadDirsOldName(t *testing.T) {
	for _, tc := range []struct{ name, global, repo, where, warning, want string }{
		{"repo", trust, "[delegation]\nread_dirs = [\"/old\"]\n", filepath.Join(RepoDir, FileName), "rename it", "/old"},
		{"global", trust + "read_dirs = [\"/old\"]\n", "", FileName, "rename it", "/old"},
		{"both", trust + "read_dirs = [\"/old\"]\n[agents]\nread_dirs = [\"/new\"]\n", "", FileName, "remove delegation.read_dirs", "/new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, tc.global, tc.repo)
			r, err := Load(env(map[string]string{"HOME": home}), repo)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], tc.warning) || !strings.Contains(r.Warnings[0], tc.where) {
				t.Errorf("warnings: %q", r.Warnings)
			}
			want(t, r.ReadDirs, []string{tc.want})
		})
	}
}

// servers is a global config that trusts layout's repo and names two servers.
const servers = trust + "[servers.studio]\nurl = \"https://studio.example.com/\"\n[servers.tunnel]\nurl = \"http://localhost:18989\"\n"

// TestServer: which server, if any, commands go to, from each source and in their order.
func TestServer(t *testing.T) {
	tests := []struct {
		name, global, repo string
		vars               map[string]string
		server, url        string // in effect; "" for a database on this machine
		source             string
	}{
		{name: "none", global: servers, source: SourceUnset},
		{name: "global", global: servers + "[server]\nname = \"studio\"\n", server: "studio", url: "https://studio.example.com", source: SourceGlobal},
		{name: "repo", global: servers, repo: "[server]\nname = \"tunnel\"\n", server: "tunnel", url: "http://localhost:18989", source: SourceRepo},
		{name: "repo over global", global: servers + "[server]\nname = \"studio\"\n", repo: "[server]\nname = \"tunnel\"\n", server: "tunnel", url: "http://localhost:18989", source: SourceRepo},
		{name: "env over repo", global: servers, repo: "[server]\nname = \"tunnel\"\n", vars: map[string]string{"GAD_SERVER": "studio"}, server: "studio", url: "https://studio.example.com", source: "env:GAD_SERVER"},
		{name: "repo db.path over global server", global: servers + "[server]\nname = \"studio\"\n", repo: "[db]\npath = \"x.db\"\n", source: "overridden by db.path (repo)"},
		{name: "GAD_DB over repo server", global: servers, repo: "[server]\nname = \"studio\"\n", vars: map[string]string{"GAD_DB": "/tmp/x.db"}, source: "overridden by db.path (env:GAD_DB)"},
		{name: "repo server over global db.path", global: servers + "[db]\npath = \"other.db\"\n", repo: "[server]\nname = \"studio\"\n", server: "studio", url: "https://studio.example.com", source: SourceRepo},
		{name: "untrusted repo can't pick", global: "[servers.studio]\nurl = \"https://studio.example.com\"\n", repo: "[server]\nname = \"studio\"\n", source: SourceUnset},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, _, repo := layout(t, tt.global, tt.repo)
			vars := map[string]string{"HOME": home}
			for k, v := range tt.vars {
				vars[k] = v
			}
			r, err := Load(env(vars), repo)
			if err != nil {
				t.Fatal(err)
			}
			want(t, r.Server, tt.server)
			want(t, r.ServerURL, tt.url)
			want(t, r.Sources[KeyServer], tt.source)
			want(t, r.Values[KeyServer], any(tt.server))
		})
	}
}

// TestServerUntrustedWarns: an untrusted repo's server.name is named among the keys it ignores.
func TestServerUntrustedWarns(t *testing.T) {
	home, _, repo := layout(t, "[servers.studio]\nurl = \"https://studio.example.com\"\n", "[server]\nname = \"studio\"\n")
	r, err := Load(env(map[string]string{"HOME": home}), repo)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], "ignores server.name") {
		t.Fatalf("warnings: %q", r.Warnings)
	}
}

// TestPick: --server beats every other source, and must name a known server.
func TestPick(t *testing.T) {
	home, _, repo := layout(t, servers, "[db]\npath = \"x.db\"\n")
	r, err := Load(env(map[string]string{"HOME": home, "GAD_DB": "/tmp/y.db"}), repo)
	if err != nil {
		t.Fatal(err)
	}
	must(t, r.Pick("studio"))
	want(t, r.Server, "studio")
	want(t, r.Sources[KeyServer], SourceFlag)
	want(t, r.Values[KeyServer], any("studio"))
	if err := r.Pick("nope"); err == nil || !strings.Contains(err.Error(), `no server named "nope"`) || !strings.Contains(err.Error(), "studio, tunnel") {
		t.Fatalf("Pick(nope): %v", err)
	}
}

func TestServerErrors(t *testing.T) {
	tests := []struct {
		name, global, repo string
		vars               map[string]string
		want               string
	}{
		{name: "repo defines servers", global: servers, repo: "[servers.x]\nurl = \"https://x.example\"\n", want: "[servers] is read from the global config only"},
		{name: "unknown name", global: servers + "[server]\nname = \"nope\"\n", want: `no server named "nope"`},
		{name: "unknown in env", global: servers, vars: map[string]string{"GAD_SERVER": "nope"}, want: `GAD_SERVER: no server named "nope"`},
		{name: "both env vars", global: servers, vars: map[string]string{"GAD_SERVER": "studio", "GAD_DB": "x.db"}, want: "GAD_DB and GAD_SERVER are both set"},
		{name: "both in a layer", global: servers, repo: "[db]\npath = \"x.db\"\n[server]\nname = \"studio\"\n", want: "db.path and server.name are both set"},
		{name: "no url", global: "[servers.a]\n", want: "[servers.a]: url is missing"},
		{name: "bad name", global: "[servers.Studio]\nurl = \"https://x.example\"\n", want: "a server's name is lowercase"},
		{name: "http to another machine", global: "[servers.a]\nurl = \"http://studio.example.com\"\n", want: "plain http only to this machine"},
		{name: "other scheme", global: "[servers.a]\nurl = \"ftp://x.example\"\n", want: "want https://<host>"},
		{name: "password", global: "[servers.a]\nurl = \"https://me:pw@x.example\"\n", want: "no user or password"},
		{name: "path", global: "[servers.a]\nurl = \"https://x.example/gad\"\n", want: "no path"},
		{name: "unknown key", global: "[servers.a]\nurl = \"https://x.example\"\ntoken = \"t\"\n", want: "unknown key servers.a.token"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, _, repo := layout(t, tt.global, tt.repo)
			vars := map[string]string{"HOME": home}
			for k, v := range tt.vars {
				vars[k] = v
			}
			_, err := Load(env(vars), repo)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// TestServeHosts: serve.hosts comes from the global config only, lowercase; a repo can't set it, and a name with a
// scheme or port is refused.
func TestServeHosts(t *testing.T) {
	global := t.TempDir()
	env := func(k string) string { return map[string]string{"GAD_HOME": global, "HOME": global}[k] }
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(global, FileName), "[serve]\nhosts = [\"Box.example.com\"]\n")
	r, err := Load(env, t.TempDir())
	if err != nil || len(r.ServeHosts) != 1 || r.ServeHosts[0] != "box.example.com" || r.Sources[KeyServeHosts] != SourceGlobal {
		t.Fatalf("global: %+v, %v", r, err)
	}
	write(filepath.Join(global, FileName), "[serve]\nhosts = [\"https://box.example.com\"]\n")
	if _, err := Load(env, t.TempDir()); err == nil || !strings.Contains(err.Error(), "no scheme or port") {
		t.Errorf("a url: %v", err)
	}
	write(filepath.Join(global, FileName), "")
	repo := t.TempDir()
	write(filepath.Join(repo, RepoDir, FileName), "[serve]\nhosts = [\"box.example.com\"]\n")
	if _, err := Load(env, repo); err == nil || !strings.Contains(err.Error(), "global config only") {
		t.Errorf("a repo's: %v", err)
	}
}

// TestAgentsOn: the server on the shared database and the one on a checkout's own are turned on and off apart: the
// global config's serve.agents is the shared one's, and the checkout's config.toml's its own, off when left out.
func TestAgentsOn(t *testing.T) {
	for name, c := range map[string]struct {
		global, repo string
		untrusted    bool
		shared, own  bool
		source       string // of what config show says in the checkout
	}{
		"neither":                   {source: SourceDefault},
		"shared only":               {global: "true", shared: true, source: SourceDefault},
		"own only":                  {global: "false", repo: "true", own: true, source: SourceRepo},
		"both":                      {global: "true", repo: "true", shared: true, own: true, source: SourceRepo},
		"own turned off":            {global: "true", repo: "false", shared: true, source: SourceRepo},
		"a repo that isn't trusted": {repo: "true", untrusted: true, source: SourceDefault},
	} {
		t.Run(name, func(t *testing.T) {
			global, repo := "", "[db]\nuse = \"repo\"\n"
			if c.global != "" {
				global = "[serve]\nagents = " + c.global + "\n"
			}
			if !c.untrusted {
				global += trust
			}
			if c.repo != "" {
				repo += "[serve]\nagents = " + c.repo + "\n"
			}
			home, _, dir := layout(t, global, repo)
			r, err := Load(env(map[string]string{"HOME": home}), dir)
			if err != nil {
				t.Fatal(err)
			}
			if on, by := r.AgentsOn(false); on != c.shared || by != agentsSharedSetting {
				t.Errorf("shared: %v by %s, want %v", on, by, c.shared)
			}
			if on, by := r.AgentsOn(true); on != c.own || by != agentsOwnSetting {
				t.Errorf("own: %v by %s, want %v", on, by, c.own)
			}
			if r.Values[KeyServeAgents] != c.own || r.Sources[KeyServeAgents] != c.source {
				t.Errorf("shown in the checkout: %v from %s, want %v from %s", r.Values[KeyServeAgents], r.Sources[KeyServeAgents], c.own, c.source)
			}
			if c.untrusted && !strings.Contains(strings.Join(r.Warnings, "\n"), KeyServeAgents) {
				t.Errorf("an untrusted repo's serve.agents isn't named as ignored: %q", r.Warnings)
			}
		})
	}

	// A checkout on the shared database shows the shared one's setting: it's what a server there goes by.
	home, _, dir := layout(t, trust+"[serve]\nagents = true\n", "[serve]\nagents = false\n")
	r, err := Load(env(map[string]string{"HOME": home}), dir)
	must(t, err)
	want(t, r.Values[KeyServeAgents], any(true))
	want(t, r.Sources[KeyServeAgents], SourceGlobal)

	// A checkout's build run in another directory still goes by its checkout's setting.
	home, _, dir = layout(t, trust, "[serve]\nagents = true\n")
	r, err = LoadBuild(env(map[string]string{"HOME": home}), home, dir)
	must(t, err)
	if on, _ := r.AgentsOn(true); !on {
		t.Error("a build run elsewhere: its checkout's agents are off")
	}
	want(t, r.Sources[KeyServeAgents], SourceBuildFile)
}

// TestDeprecatedEnv: each env var that overrides a setting still works, with a warning naming what to use instead, except
// in an agent gad serve started, whose server set them.
func TestDeprecatedEnv(t *testing.T) {
	home, _, repo := layout(t, trust, "")
	vars := map[string]string{
		"HOME": home, "GAD_DB": filepath.Join(home, "x.db"), "GAD_ACTOR": "bot", "GAD_LOG_LEVEL": "warn",
		"GAD_UI_PORT": "8100", "GAD_API_PORT": "8101",
	}
	r, err := Load(env(vars), repo)
	must(t, err)
	want(t, r.Actor, "bot")
	got := strings.Join(r.Warnings, "\n")
	for _, name := range []string{"GAD_DB", "GAD_ACTOR", "GAD_LOG_LEVEL", "GAD_UI_PORT", "GAD_API_PORT"} {
		if !strings.Contains(got, name+" is deprecated") {
			t.Errorf("no warning for %s: %q", name, got)
		}
	}
	if !strings.Contains(got, "use --db, or db.path") {
		t.Errorf("the warning doesn't say what to use: %q", got)
	}

	vars["AI_AGENT"] = ServeAgentMark
	r, err = Load(env(vars), repo)
	must(t, err)
	if strings.Contains(strings.Join(r.Warnings, "\n"), "deprecated") {
		t.Errorf("a server's agent is warned: %q", r.Warnings)
	}
}

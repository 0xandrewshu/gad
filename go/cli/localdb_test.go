package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gad/internal/plan"
	"gad/internal/store"
)

// localTest is a checkout of gad's repo, a global dir with a shared database, and another project beside them.
type localTest struct {
	t                           *testing.T
	root, global, home, project string
	shared, local               string // the two databases
}

// newLocalTest makes them, with pick as the [db] or [server] lines of the checkout's config. Neither database exists yet.
func newLocalTest(t *testing.T, pick string) localTest {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	l := localTest{t: t, root: checkout(t), global: filepath.Join(base, "g"), home: filepath.Join(base, "home"), project: filepath.Join(base, "shop")}
	l.shared, l.local = filepath.Join(l.global, "gad.db"), filepath.Join(l.root, ".config", "gad", "gad.db")
	writeCfg(t, filepath.Join(l.global, "config.toml"), fmt.Sprintf("[delegation]\ntrusted_dirs = [%q, %q]\n[servers.box]\nurl = \"https://box.example.com\"\n", l.root, l.project))
	writeCfg(t, filepath.Join(l.root, ".config", "gad", "config.toml"), "[binary]\npath = \"bin/gad\"\n"+pick)
	writeCfg(t, filepath.Join(l.project, ".config", "gad", "config.toml"), "")
	return l
}

// The two gads: the checkout's build, and an installed one.
func (l localTest) built() string { return filepath.Join(l.root, "bin", "gad") }

const installedGad = "/usr/local/bin/gad"

func (l localTest) env(exe, cwd string, vars map[string]string) (Env, *bytes.Buffer, *bytes.Buffer, error) {
	getenv := func(k string) string {
		if v, ok := vars[k]; ok {
			return v
		}
		return map[string]string{"HOME": l.home, "GAD_HOME": l.global, "GAD_SESSION": "s"}[k]
	}
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Getenv: getenv, NewID: plan.NewID,
		Getwd: func() (string, error) { return cwd, nil }, Executable: func() (string, error) { return exe, nil },
	}
	c, _, err := LoadConfig(env, cwd)
	env.Config = c
	return env, &out, &errb, err
}

// run runs a gad in cwd.
func (l localTest) run(exe, cwd string, args ...string) (int, string, string) {
	l.t.Helper()
	env, out, errb, err := l.env(exe, cwd, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	code := Run(env, args)
	return code, out.String(), errb.String()
}

// make makes a database that holds one plan, called slug, at a version below this gad's newest by older.
func (l localTest) make(path, slug string, older int64) {
	l.t.Helper()
	st, err := store.Open(context.Background(), path)
	if err != nil {
		l.t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		l.t.Fatal(err)
	}
	if code, _, errOut := l.run(installedGad, l.home, "plans", "create", `{"title":"`+slug+`","slug":"`+slug+`"}`, "--db", path); code != ExitOK {
		l.t.Fatalf("plans create: %s", errOut)
	}
	if older > 0 {
		l.move(path, -older)
	}
}

// move takes a database's migrations back by n versions, or, for n above 0, only says that it's n versions further than
// this gad knows.
func (l localTest) move(path string, n int64) {
	l.t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, path)
	if err != nil {
		l.t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test
	p, err := store.NewProvider(st.DB())
	if err != nil {
		l.t.Fatal(err)
	}
	_, known, err := p.GetVersions(ctx)
	if err != nil {
		l.t.Fatal(err)
	}
	if n < 0 {
		_, err = p.DownTo(ctx, known+n)
	} else {
		_, err = st.DB().ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)", known+n)
	}
	if err != nil {
		l.t.Fatal(err)
	}
}

// behind is how many versions the database at path is behind this gad.
func (l localTest) behind(path string) int64 {
	l.t.Helper()
	have, known, err := store.Version(context.Background(), path)
	if err != nil {
		l.t.Fatal(err)
	}
	return known - have
}

// TestWhichDatabase is the table in docs/local_gad.md ("Which database gad uses"), row by row: which database a command
// uses, whether it first copies the shared one, and whether it migrates it. Both databases start one version behind.
func TestWhichDatabase(t *testing.T) {
	t.Parallel()
	const (
		local, global, unset = "local", "global", ""
		never, ifNeeded      = false, true
	)
	picks := map[string]string{unset: "", local: "[db]\npath = \".config/gad/gad.db\"\n", global: "[db]\nuse = \"global\"\n"}
	for i, c := range []struct {
		built, flag bool
		config      string
		has         bool
		use         string
		copies      bool
		migrates    bool
	}{
		{true, true, unset, true, global, false, never},
		{true, true, unset, false, global, false, never},
		{true, true, local, true, global, false, never},
		{true, true, local, false, global, false, never},
		{true, true, global, true, global, false, never},
		{true, true, global, false, global, false, never},
		{true, false, unset, true, local, false, ifNeeded},
		{true, false, unset, false, local, true, ifNeeded},
		{true, false, local, true, local, false, ifNeeded},
		{true, false, local, false, local, true, ifNeeded},
		{true, false, global, true, global, false, never},
		{true, false, global, false, global, false, never},
		{false, true, unset, true, global, false, ifNeeded},
		{false, true, unset, false, global, false, ifNeeded},
		{false, true, local, true, global, false, ifNeeded},
		{false, true, local, false, global, false, ifNeeded},
		{false, true, global, true, global, false, ifNeeded},
		{false, true, global, false, global, false, ifNeeded},
		{false, false, unset, true, global, false, ifNeeded},
		{false, false, unset, false, global, false, ifNeeded},
		{false, false, local, true, local, false, ifNeeded},
		{false, false, local, false, local, true, ifNeeded},
		{false, false, global, true, global, false, ifNeeded},
		{false, false, global, false, global, false, ifNeeded},
	} {
		t.Run(fmt.Sprintf("row %d", i+1), func(t *testing.T) {
			t.Parallel()
			l := newLocalTest(t, picks[c.config])
			l.make(l.shared, "in-global", 1)
			if c.has {
				l.make(l.local, "in-local", 1)
			}
			exe, args := installedGad, []string{"plans", "list", "--all-repos"}
			if c.built {
				exe = l.built()
			}
			if c.flag {
				args = append(args, "--db", "global")
			}
			code, out, errOut := l.run(exe, l.root, args...)
			used := l.shared
			if c.use == local {
				used = l.local
			}
			if !c.migrates {
				if code == ExitOK || !strings.Contains(errOut, l.shared+" is the shared database") || l.behind(l.shared) != 1 {
					t.Fatalf("the shared database is older, so it's refused: exit %d, %d behind, %s", code, l.behind(l.shared), errOut)
				}
				// Once an installed gad has upgraded it, the same command works.
				if code, _, errOut := l.run(installedGad, l.home, "plans", "list"); code != ExitOK {
					t.Fatal(errOut)
				}
				code, out, errOut = l.run(exe, l.root, args...)
			}
			if code != ExitOK {
				t.Fatalf("exit %d: %s", code, errOut)
			}
			want := map[bool]string{true: "in-local", false: "in-global"}[c.use == local && !c.copies]
			if !strings.Contains(out, `"slug": "`+want+`"`) || strings.Count(out, `"slug"`) != 1 {
				t.Errorf("want only the plan %s: %s", want, out)
			}
			if got := strings.Contains(errOut, "made this checkout's own database"); got != c.copies {
				t.Errorf("says that it copied: %v, want %v: %s", got, c.copies, errOut)
			}
			if got := exists(l.local); got != (c.has || c.copies) {
				t.Errorf("a local database: %v", got)
			}
			if n := l.behind(used); n != 0 {
				t.Errorf("%s is %d versions behind", used, n)
			}
			if c.use == local && l.behind(l.shared) != 1 {
				t.Error("the shared database was migrated")
			}
		})
	}
}

// TestLocalDatabaseEdges are the edge cases below that table.
func TestLocalDatabaseEdges(t *testing.T) {
	t.Parallel()
	list := []string{"plans", "list", "--all-repos"}
	refused := func(t *testing.T, l localTest, exe string, args []string, want ...string) {
		t.Helper()
		code, _, errOut := l.run(exe, l.root, args...)
		for _, w := range want {
			if code == ExitOK || !strings.Contains(errOut, w) {
				t.Errorf("exit %d, want %q: %s", code, w, errOut)
			}
		}
	}
	t.Run("the shared database is newer than a local build", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 0)
		l.move(l.shared, 1)
		refused(t, l, l.built(), append(list, "--db", "global"), l.shared+" is the shared database", "rebase this checkout's branch onto main")
		refused(t, l, l.built(), list, "rebase this checkout's branch onto main") // nothing to copy that it could open
		refused(t, l, l.built(), []string{"db", "copy-global"}, "rebase this checkout's branch onto main")
		refused(t, l, installedGad, append(list, "--db", "repo"), "so update this one")
		if exists(l.local) {
			t.Error("it was copied anyway")
		}
	})
	t.Run("the local database is newer than the build", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 0)
		l.make(l.local, "in-local", 0)
		l.move(l.local, 1)
		refused(t, l, l.built(), list, "this checkout's own database", l.built()+" db copy-global --force")
		if code, _, errOut := l.run(l.built(), l.root, "db", "copy-global", "--force"); code != ExitOK {
			t.Fatal(errOut)
		}
		if code, out, errOut := l.run(l.built(), l.root, list...); code != ExitOK || !strings.Contains(out, "in-global") {
			t.Errorf("after the command it names: exit %d, %s%s", code, out, errOut)
		}
	})
	t.Run("no shared database", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		if code, out, errOut := l.run(l.built(), l.root, list...); code != ExitOK || strings.Contains(out, "slug") {
			t.Errorf("exit %d: %s%s", code, out, errOut)
		}
		if code, _, errOut := l.run(l.built(), l.root, "plans", "create", `{"title":"Demo","slug":"demo"}`); code != ExitOK {
			t.Error(errOut)
		}
		if !exists(l.local) || exists(l.shared) {
			t.Errorf("local %v, shared %v", exists(l.local), exists(l.shared))
		}
	})
	t.Run("a local build in another project", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 0)
		theirs := filepath.Join(l.project, ".config", "gad", "gad.db")
		writeCfg(t, filepath.Join(l.project, ".config", "gad", "config.toml"), "[db]\npath = \".config/gad/gad.db\"\n")
		for _, args := range [][]string{list, append(list, "--db", "repo")} {
			if code, out, errOut := l.run(l.built(), l.project, args...); code != ExitOK || !strings.Contains(out, "in-global") {
				t.Errorf("%v: exit %d: %s%s", args, code, out, errOut)
			}
		}
		if !exists(l.local) || exists(theirs) {
			t.Errorf("the checkout's %v, the project's %v", exists(l.local), exists(theirs))
		}
		// Its own checkout's config counts there too.
		writeCfg(t, filepath.Join(l.root, ".config", "gad", "config.toml"), "[db]\nuse = \"global\"\n")
		env, _, _, err := l.env(l.built(), l.project, nil)
		if err != nil || env.Config.DBPath != l.shared || env.Config.Sources["db.path"] != "build:.config/gad/config.toml" {
			t.Errorf("%v, %+v", err, env.Config)
		}
	})
	t.Run("a repo that isn't a checkout of gad", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 0)
		writeCfg(t, filepath.Join(l.project, ".config", "gad", "config.toml"), "[db]\npath = \".config/gad/gad.db\"\n")
		theirs := filepath.Join(l.project, ".config", "gad", "gad.db")
		if code, out, errOut := l.run(installedGad, l.project, list...); code != ExitOK || strings.Contains(out, "in-global") || exists(theirs) {
			t.Errorf("exit %d: %s%s", code, out, errOut)
		}
		if code, _, errOut := l.run(installedGad, l.project, "plans", "create", `{"title":"Demo","slug":"demo"}`); code != ExitOK {
			t.Error(errOut)
		}
		if _, out, _ := l.run(installedGad, l.project, list...); strings.Contains(out, "in-global") || !strings.Contains(out, "demo") {
			t.Errorf("want only its own plan: %s", out)
		}
	})
	t.Run("a checkout that isn't trusted", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "[db]\npath = \".config/gad/gad.db\"\n")
		l.make(l.shared, "in-global", 0)
		writeCfg(t, filepath.Join(l.global, "config.toml"), "")
		if _, out, errOut := l.run(installedGad, l.root, list...); strings.Contains(out, "in-global") || exists(l.local) {
			t.Errorf("an untrusted repo got a copy: %s%s", out, errOut)
		}
	})
	t.Run("several commands at once", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 1)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if code, out, errOut := l.run(l.built(), l.root, list...); code != ExitOK || !strings.Contains(out, "in-global") {
					t.Errorf("exit %d: %s%s", code, out, errOut)
				}
			})
		}
		wg.Wait()
		if left, _ := filepath.Glob(l.local + ".copying*"); len(left) > 0 {
			t.Errorf("left over: %v", left)
		}
	})
	t.Run("a -wal left by a deleted database", func(t *testing.T) {
		t.Parallel()
		l := newLocalTest(t, "")
		l.make(l.shared, "in-global", 0)
		if err := os.WriteFile(l.local+"-wal", []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, errOut := l.run(l.built(), l.root, list...); code != ExitOK || !strings.Contains(out, "in-global") {
			t.Errorf("exit %d: %s%s", code, out, errOut)
		}
	})
}

// TestLocalBeatsTheGlobalServer: a local build's own database wins over a server that the global config picks, and loses to
// one picked closer to the command.
func TestLocalBeatsTheGlobalServer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		global, repo, exe string
		vars              map[string]string
		server            string
	}{
		"the global config's":                       {global: "[server]\nname = \"box\"\n"},
		"the global config's, for an installed gad": {global: "[server]\nname = \"box\"\n", exe: installedGad, server: "box"},
		"the checkout's config's":                   {repo: "[server]\nname = \"box\"\n", server: "box"},
		"GAD_SERVER":                                {vars: map[string]string{"GAD_SERVER": "box"}, server: "box"},
	} {
		l := newLocalTest(t, c.repo)
		if c.global != "" {
			b, err := os.ReadFile(filepath.Join(l.global, "config.toml"))
			if err != nil {
				t.Fatal(err)
			}
			writeCfg(t, filepath.Join(l.global, "config.toml"), string(b)+c.global)
		}
		exe := c.exe
		if exe == "" {
			exe = l.built()
		}
		env, _, _, err := l.env(exe, l.root, c.vars)
		if err != nil {
			t.Fatal(err)
		}
		if env.Config.Server != c.server {
			t.Errorf("%s: server %q, want %q", name, env.Config.Server, c.server)
		}
	}
}

// TestDBUseRefused: db.use is a repo's to set, to one of two words, and not beside another choice.
func TestDBUseRefused(t *testing.T) {
	t.Parallel()
	for pick, want := range map[string]string{
		"[db]\nuse = \"mine\"\n":                             "is not repo or global",
		"[db]\nuse = \"global\"\npath = \"x.db\"\n":          "db.path and db.use are both set",
		"[db]\nuse = \"global\"\n[server]\nname = \"box\"\n": "db.use and server.name are both set",
	} {
		l := newLocalTest(t, pick)
		if _, _, _, err := l.env(installedGad, l.root, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", pick, err, want)
		}
	}
	l := newLocalTest(t, "")
	writeCfg(t, filepath.Join(l.global, "config.toml"), "[db]\nuse = \"global\"\n")
	if _, _, _, err := l.env(installedGad, l.root, nil); err == nil || !strings.Contains(err.Error(), "not the global config") {
		t.Errorf("in the global config: %v", err)
	}
}

// TestServeRefreshesTheLocalDatabase: the `gad serve` of a local build that the user starts does it, and the one that dev
// mode runs behind it doesn't.
func TestServeRefreshesTheLocalDatabase(t *testing.T) {
	l := newLocalTest(t, "")
	t.Setenv("PATH", filepath.Join(l.root, "path")) // its node and make only print what they were asked
	l.make(l.shared, "in-global", 0)
	if code, _, errOut := l.run(l.built(), l.root, "plans", "list"); code != ExitOK {
		t.Fatal(errOut)
	}
	add := func(db, slug string) {
		t.Helper()
		if code, _, errOut := l.run(installedGad, l.root, "plans", "create", `{"title":"`+slug+`","slug":"`+slug+`"}`, "--db", db); code != ExitOK {
			t.Fatal(errOut)
		}
	}
	serve := func(want string, args ...string) {
		t.Helper()
		code, _, errOut := l.run(l.built(), l.root, append([]string{"serve"}, args...)...)
		if code != ExitOK || !strings.Contains(errOut, "node ") {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if want == "" && strings.Contains(errOut, "own database") || !strings.Contains(errOut, want) {
			t.Errorf("want %q: %s", want, errOut)
		}
	}
	has := func(slug string) bool {
		_, out, _ := l.run(l.built(), l.root, "plans", "list", "--all-repos")
		return strings.Contains(out, `"slug": "`+slug+`"`)
	}
	serve("")
	add("global", "second")
	serve("", "--db", "global") // it serves another database
	if has("second") {
		t.Fatal("refreshed though it isn't the one served")
	}
	serve("up to date with the shared one")
	if !has("second") {
		t.Error("not refreshed")
	}
	add("repo", "mine")
	add("global", "third")
	serve("is 1 write behind the shared one, and stays so because it has 1 write of its own")
	if !has("mine") || has("third") {
		t.Error("its own plan was lost")
	}
}

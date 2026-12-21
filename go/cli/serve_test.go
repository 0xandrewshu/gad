package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gad/api"
	"gad/internal/agent"
	"gad/internal/config"
	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
)

func TestServeUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"serve", "--help"}, ExitOK, "gad serve "},
		{[]string{"help", "serve"}, ExitOK, "gad serve "},
		{[]string{"serve", "x"}, ExitUsage, "gad: serve: takes no arguments\n  see: gad serve --help"},
		{[]string{"serve", "--port", "65536"}, ExitUsage, "gad: serve: --port 65536: want 0 to 65535"},
		{[]string{"serve", "--nope"}, ExitUsage, "gad: serve: flag provided but not defined"},
	} {
		code, stdout, stderr := run(t, nil, tc.args...)
		if code != tc.code || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: exit %d, stdout %q, stderr %q; want exit %d and %q", tc.args, code, stdout, stderr, tc.code, tc.want)
		}
	}
}

// TestServePortTaken: it says so and never picks another port, nor makes the database.
func TestServePortTaken(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // test cleanup
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	db := filepath.Join(t.TempDir(), "gad.db")
	code, _, stderr := run(t, nil, "serve", "--port", port, "--db", db)
	if want := "gad: serve: port " + port + " is in use; give another with --port\n"; code != ExitError || stderr != want {
		t.Errorf("exit %d, stderr %q; want 1 and %q", code, stderr, want)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("the database was made: %v", err)
	}
}

// TestServeAPIPortTaken: an API port in use fails the start, rather than serving without it, and the log has an error that
// says so.
func TestServeAPIPortTaken(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // test cleanup
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	db := filepath.Join(t.TempDir(), "gad.db")
	var stderr, log bytes.Buffer
	env := Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: &stderr, Getenv: func(string) string { return "" }, Logger: slog.New(slog.NewJSONHandler(&log, nil))}
	code := Run(env, []string{"serve", "--port", "0", "--api-port", port, "--db", db})
	said := "serve: port " + port + ", for the API, is in use, so neither the page nor the API started"
	if code != ExitError || !strings.Contains(stderr.String(), "gad: "+said) {
		t.Errorf("exit %d, stderr %q; want 1 and the API port named", code, &stderr)
	}
	if !strings.Contains(log.String(), `"level":"ERROR","msg":"`+said) {
		t.Errorf("no error in the log: %s", &log)
	}
}

// TestServedFiles: by default, plans/ of the repo gad runs in and only that repo's plans; a --dir, any
// plan's, since an archive can be a repo of its own.
func TestServedFiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{".git", "sub", "archive"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "sub"))
	env := Env{Repo: func(string) gitrepo.Repo { return gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop"} }}

	f, err := servedFiles(env, "")
	if err != nil || f.Root != root || f.Plans != "plans" || strings.Join(f.Repos, " ") != "github.com/acme/shop shop" {
		t.Errorf("default: %+v, %v", f, err)
	}
	f, err = servedFiles(env, "../archive")
	if err != nil || f.Root != root || f.Plans != "archive" || len(f.Repos) != 0 {
		t.Errorf("--dir: %+v, %v", f, err)
	}
	if _, err := servedFiles(env, "nope"); err == nil {
		t.Error("--dir nope: no error")
	}
}

// TestServeOutsideRepo: no plan's files are read from the folder gad runs in, and no agent is started there. A
// --dir that isn't in a repo has files but no agents.
func TestServeOutsideRepo(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "plans"), 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	env := Env{Getenv: func(string) string { return "" }, Repo: func(d string) gitrepo.Repo {
		if d == "" {
			t.Error("asked which repo no folder is in")
		}
		return gitrepo.Repo{}
	}}
	for arg, root := range map[string]string{"": "", "plans": filepath.Join(dir, "plans")} {
		f, err := servedFiles(env, arg)
		if err != nil || f.Root != root || len(f.Repos) != 0 {
			t.Errorf("--dir %q: %+v, %v; want root %q", arg, f, err, root)
		}
		a := env.agents(f, "gad.db")
		if a.Dir != "" || len(a.Repos) != 0 {
			t.Errorf("--dir %q: agents in %q for %v, want none", arg, a.Dir, a.Repos)
		}
		a.Close()
	}
	env.Repo = func(string) gitrepo.Repo { return gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop"} }
	env.Config = &config.Resolved{ServeAgents: true, Agents: config.Agents{Parallel: 3, Author: config.Model{Name: "claude-sonnet-5-5", Effort: "xhigh"}, Reviewer: config.Model{Name: "claude-opus-5-5", Effort: "low"}}}
	a := env.agents(api.Files{Root: dir}, "gad.db")
	defer a.Close()
	if a.Parallel != 3 || a.Author != (agent.Model{Name: "claude-sonnet-5-5", Effort: "xhigh"}) || a.Reviewer != (agent.Model{Name: "claude-opus-5-5", Effort: "low"}) {
		t.Errorf("%d agents as %+v, read by %+v", a.Parallel, a.Author, a.Reviewer)
	}
	if a.Dir != dir || strings.Join(a.Repos, " ") != "github.com/acme/shop shop" {
		t.Errorf("in a repo: agents in %q for %v", a.Dir, a.Repos)
	}
}

// TestServeAgentsApart: the agents of a server on the shared database and of one on the checkout's own are turned on and
// off apart, and each says which setting turned its own off.
func TestServeAgentsApart(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	shared, repo := filepath.Join(home, ".config", "gad"), filepath.Join(home, "shop", ".config", "gad")
	write := func(path, body string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for _, on := range []string{"shared", "own"} {
		write(filepath.Join(shared, "config.toml"), fmt.Sprintf("[serve]\nagents = %v\n[delegation]\ntrusted_dirs = [\"~\"]\n", on == "shared"))
		write(filepath.Join(repo, "config.toml"), fmt.Sprintf("[db]\nuse = \"repo\"\n[serve]\nagents = %v\n", on == "own"))
		getenv := func(k string) string { return map[string]string{"HOME": home}[k] }
		cfg, err := config.Load(getenv, filepath.Join(home, "shop"))
		if err != nil {
			t.Fatal(err)
		}
		env := Env{Getenv: getenv, Config: cfg}
		for which, db := range map[string]string{"shared": cfg.SharedDB, "own": cfg.LocalDB()} {
			a := env.agents(api.Files{}, db)
			by := map[string]string{"shared": "serve.agents in the global config.toml", "own": "serve.agents in .config/gad/config.toml"}[which]
			if a.Off == (which == on) || a.Off && a.OffBy != by {
				t.Errorf("turned on for %s: the server on the %s database is off: %v by %q", on, which, a.Off, a.OffBy)
			}
			a.Close()
		}
	}
}

// servedPost sends body to the API on db, as `gad serve` would run it, and fails unless it's saved.
func servedPost(t *testing.T, db, path, body string) {
	t.Helper()
	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	st.SetChange(Env{Getenv: func(k string) string { return map[string]string{"AI_AGENT": "robot", "GAD_SESSION": "its"}[k] }}.userChange())
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Host = "localhost"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.New(api.Config{Store: st}).ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("POST %s: %d %s", path, w.Code, w.Body)
	}
}

// TestServeAnswerKept: a push of the plan's file from before an answer keeps the answer, and the
// answer is recorded as the user's, not as the agent's that started the server.
func TestServeAnswerKept(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	oldQuestion(t, md, "Which? | ⬜ TODO | High | ")
	f, _ := pushOK(t, md, db)
	before := getQuestion(t, f.Slug, db)
	servedPost(t, db, "/api/plans/"+f.Slug+"/questions/1.3/answer", `{"note": "The first", "updated_at": "`+before.UpdatedAt+`"}`)

	editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
	pushOK(t, md, db)
	if got := getQuestion(t, f.Slug, db); !got.Open || got.Status != "ready" || got.Outcome == nil || *got.Outcome != "The first" {
		t.Errorf("after the push: %+v", got)
	}
	changes := mustRun(t, "changes", "list", f.Slug, "--db", db)
	if !strings.Contains(changes, `"actor": "user"`) || !strings.Contains(changes, `"session": "human"`) || strings.Contains(changes, "robot") {
		t.Errorf("changes: %s", changes)
	}
}

// TestServeOutcomeLikeCLI: saying an action is done on the page stores what `gad blockers update` does.
func TestServeOutcomeLikeCLI(t *testing.T) {
	t.Parallel()
	var got [2]string
	for i := range got {
		db := storedDB(t)
		out := mustRun(t, "blockers", "create", `{"holds": ["`+task2B1ID+`"], "kind": "user_action", "title": "say yes"}`, "--db", db)
		var b struct {
			Blocker plan.StoredBlocker `json:"blocker"`
		}
		if err := json.Unmarshal([]byte(out), &b); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			mustRun(t, "blockers", "update", b.Blocker.ID, `{"outcome": "Yes"}`, "--db", db)
		} else {
			servedPost(t, db, "/api/plans/basic/blockers/"+b.Blocker.ID+"/outcome", `{"outcome": "Yes", "updated_at": "`+b.Blocker.UpdatedAt+`"}`)
		}
		idOrTime := regexp.MustCompile(`"(?:[0-9a-f]{8}-[0-9a-f-]{27}|[0-9]{4}-[0-9]{2}-[0-9]{2}T[^"]*)"`)
		got[i] = idOrTime.ReplaceAllString(mustRun(t, "plans", "get", "--json", "basic", "--db", db), `"-"`)
	}
	if got[0] != got[1] || !strings.Contains(got[0], `"outcome": "Yes"`) {
		t.Errorf("the CLI's:\n%s\nthe page's:\n%s", got[0], got[1])
	}
}

// TestCheckoutOf: an agent reads a plan of another repo in the checkout it was stored from, else in the one of its
// repo used last on this machine. A folder that's no longer a checkout of the repo, or another machine's, is passed over.
func TestCheckoutOf(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	for i, w := range [][3]string{
		{"box", "~/old", "2026-12-01T00:00:00Z"},
		{"box", "~/new", "2026-12-02T00:00:00Z"},
		{"box", "~/gone", "2026-12-03T00:00:00Z"},
		{"elsewhere", "~/far", "2026-12-04T00:00:00Z"},
	} {
		if _, err := st.DB().Exec(`INSERT INTO workspaces (id, slug, host, repo, directory, created_at, updated_at) VALUES (?, ?, ?, 'github.com/acme/api', ?, ?, ?)`,
			plan.NewID(), fmt.Sprint("w", i), w[0], w[1], w[2], w[2]); err != nil {
			t.Fatal(err)
		}
	}
	env := Env{
		Getenv:   func(k string) string { return map[string]string{"HOME": home}[k] },
		Hostname: func() (string, error) { return "box", nil },
		Repo: func(d string) gitrepo.Repo {
			switch filepath.Base(d) {
			case "old", "new", "far", "stored":
				return gitrepo.Repo{Name: "github.com/acme/api", Folder: "api", Worktree: d}
			}
			return gitrepo.Repo{Name: "github.com/acme/other", Worktree: d}
		},
	}
	find := env.checkoutOf()
	repo := "github.com/acme/api"
	for name, tc := range map[string]struct {
		origin plan.StoredPlan
		want   string
	}{
		"its own checkout": {plan.StoredPlan{Repo: &repo, Worktree: strPtr("~/stored")}, filepath.Join(home, "stored")},
		"the newest":       {plan.StoredPlan{Repo: &repo, Worktree: strPtr("~/moved")}, filepath.Join(home, "new")},
		"no repo":          {plan.StoredPlan{}, ""},
		// Stored before the repo had a remote, under its folder name.
		"a folder name": {plan.StoredPlan{Repo: strPtr("api"), Worktree: strPtr("~/moved")}, filepath.Join(home, "new")},
		"no checkout":   {plan.StoredPlan{Repo: strPtr("github.com/acme/web")}, ""},
	} {
		var got string
		if err := st.View(context.Background(), func(tx *store.Tx) error { got = find(context.Background(), tx, tc.origin); return nil }); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

func strPtr(s string) *string { return &s }

// TestCheckoutOfByMachine: with two machines that share a hostname, an agent reads only this machine's checkout, even
// when the other's was used last. workspaces get says the same.
func TestCheckoutOfByMachine(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "gad.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	const mine, theirs = "01a24ead-0000-7000-8000-00000000000a", "01a24ead-0000-7000-8000-00000000000b"
	for i, m := range []string{mine, theirs} {
		if _, err := st.DB().Exec(`INSERT INTO machines (id, slug, title, host, created_at, updated_at)
			VALUES (?, ?, 'box', 'box', '2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z')`, m, fmt.Sprint("box-", i)); err != nil {
			t.Fatal(err)
		}
	}
	for i, w := range [][3]string{
		{mine, "~/mine", "2026-12-01T00:00:00Z"},
		{theirs, "~/theirs", "2026-12-02T00:00:00Z"},
	} {
		if _, err := st.DB().Exec(`INSERT INTO workspaces (id, slug, host, machine_id, repo, directory, created_at, updated_at)
			VALUES (?, ?, 'box', ?, 'github.com/acme/api', ?, ?, ?)`, plan.NewID(), fmt.Sprint("w", i), w[0], w[1], w[2], w[2]); err != nil {
			t.Fatal(err)
		}
	}
	env := Env{
		Getenv:   func(k string) string { return map[string]string{"HOME": home}[k] },
		Hostname: func() (string, error) { return "box", nil },
		Repo: func(d string) gitrepo.Repo {
			return gitrepo.Repo{Name: "github.com/acme/api", Folder: "api", Worktree: d}
		},
		self: &store.Machine{ID: mine, Host: "box"},
	}
	repo := "github.com/acme/api"
	var got string
	var all []store.Workspace
	if err := st.View(context.Background(), func(tx *store.Tx) (err error) {
		got = env.checkoutOf()(context.Background(), tx, plan.StoredPlan{Repo: &repo})
		all, err = tx.Workspaces(context.Background())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "mine"); got != want {
		t.Errorf("checkout %q, want %q", got, want)
	}
	here := env.onThisMachine()
	for _, w := range all {
		if here(w) != (w.Directory == "~/mine") {
			t.Errorf("%s: on this machine %v", w.Directory, here(w))
		}
	}
}

// TestOnThisMachineReloads: gad serve, started before machine.toml existed, matches by the ID another gad wrote to it
// since, not by the hostname another machine may share; and matches nothing when the file can't be read.
func TestOnThisMachineReloads(t *testing.T) {
	t.Parallel()
	const mine, theirs = "01a24ead-0000-7000-8000-00000000000a", "01a24ead-0000-7000-8000-00000000000b"
	onID := func(id string) store.Workspace { return store.Workspace{Host: "box", MachineID: &id} }
	file := ""
	var readErr error
	env := Env{
		Hostname: func() (string, error) { return "box", nil },
		self:     &store.Machine{Host: "box", Load: func() (string, error) { return file, readErr }},
	}
	if here := env.onThisMachine(); !here(onID(theirs)) {
		t.Error("before machine.toml: a workspace on this hostname isn't matched")
	}
	file = mine
	if here := env.onThisMachine(); here(onID(theirs)) || !here(onID(mine)) {
		t.Error("once machine.toml has an ID: matched by hostname, not by it")
	}
	env.self = &store.Machine{Host: "box", Load: func() (string, error) { return "", errors.New("permission denied") }}
	if here := env.onThisMachine(); here(onID(theirs)) || here(store.Workspace{Host: "box"}) {
		t.Error("machine.toml unreadable: a workspace was matched by hostname")
	}
}

// TestServeCommittedDatabase: a repo's config chooses a database, and there's no git repo to show it wasn't downloaded
// with the files, so serve doesn't open it.
func TestServeCommittedDatabase(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	writeCfg(t, filepath.Join(repo, ".config", "gad", "config.toml"), "[db]\npath = \".config/gad/gad.db\"\n")
	db := filepath.Join(repo, ".config", "gad", "gad.db")
	writeCfg(t, db, "not gad's")
	env, _, errb := configEnv(t, filepath.Join(base, "g"), repo, nil)
	want := "gad: serve: " + whyDatabaseIsChecked + ". Not using the database " + db + ": " + gitrepo.ErrNotInRepo.Error() + "\n"
	if code := Run(env, []string{"serve", "--port", "0", "--api-port", "0"}); code != ExitError || !strings.HasSuffix(errb.String(), want) {
		t.Errorf("exit %d, stderr %q; want 1 and %q", code, errb, want)
	}
}

// TestServeCopiedRepo: a downloaded copy of a repo, without its .git, in a folder that another repo ignores, can't have
// gad serve open the database its config chose, though that repo ignores the database too.
func TestServeCopiedRepo(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	cmd := exec.Command("git", "init", "-q", base)
	for _, kv := range os.Environ() { // not the variables a git hook sets, which would point git at another repo
		if k, _, _ := strings.Cut(kv, "="); !strings.HasPrefix(k, "GIT_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	writeCfg(t, filepath.Join(base, ".gitignore"), "downloads/\n")
	copied := filepath.Join(base, "downloads", "shop")
	writeCfg(t, filepath.Join(copied, ".config", "gad", "config.toml"), "[db]\npath = \".config/gad/gad.db\"\n")
	db := filepath.Join(copied, ".config", "gad", "gad.db")
	writeCfg(t, db, "not gad's")
	env, _, errb := configEnv(t, filepath.Join(t.TempDir(), "g"), copied, nil)
	if code := Run(env, []string{"serve", "--port", "0", "--api-port", "0"}); code != ExitError ||
		!strings.Contains(errb.String(), "Not using the database "+db) || !strings.Contains(errb.String(), "copy of a repo") {
		t.Errorf("exit %d, stderr %q; want 1 and a refusal of the copy's database", code, errb)
	}
}

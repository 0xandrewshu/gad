package cli

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gad/api"
	"gad/internal/gitrepo"
	"gad/internal/plan"
	"gad/internal/store"
)

func TestServeUsage(t *testing.T) {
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
		a := env.agents(f)
		if a.Dir != "" || len(a.Repos) != 0 {
			t.Errorf("--dir %q: agents in %q for %v, want none", arg, a.Dir, a.Repos)
		}
		a.Close()
	}
	env.Repo = func(string) gitrepo.Repo { return gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop"} }
	a := env.agents(api.Files{Root: dir})
	defer a.Close()
	if a.Dir != dir || strings.Join(a.Repos, " ") != "github.com/acme/shop shop" {
		t.Errorf("in a repo: agents in %q for %v", a.Dir, a.Repos)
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
	md, db := syncDir(t)
	editFile(t, md, "| 1.2 | Second |", "| 1.3 | **Decision:** Which? | ⬜ TODO | High | |\n| 1.2 | Second |")
	f, _ := pushOK(t, md, db)
	before := decodeTask(t, mustRun(t, "tasks", "get", f.Slug+":1.3", "--db", db))
	servedPost(t, db, "/api/plans/"+f.Slug+"/tasks/1.3/answer", `{"note": "The first", "updated_at": "`+before.UpdatedAt+`"}`)

	editFile(t, md, "| 1.2 | Second |", "| 1.2 | Second, edited |")
	pushOK(t, md, db)
	got := decodeTask(t, mustRun(t, "tasks", "get", f.Slug+":1.3", "--db", db))
	if got.Status != plan.StatusCompleted || got.Comments == nil || *got.Comments != "The first" {
		t.Errorf("after the push: %s, %v", got.Status, got.Comments)
	}
	changes := mustRun(t, "changes", "list", f.Slug, "--db", db)
	if !strings.Contains(changes, `"actor": "user"`) || !strings.Contains(changes, `"session": "human"`) || strings.Contains(changes, "robot") {
		t.Errorf("changes: %s", changes)
	}
}

// TestServeOutcomeLikeCLI: clearing a blocker on the page gives what `gad blockers update` gives.
func TestServeOutcomeLikeCLI(t *testing.T) {
	var got [2]string
	for i := range got {
		db := storedDB(t)
		out := mustRun(t, "blockers", "create", `{"task_id": "`+task2B1ID+`", "kind": "user", "title": "say yes"}`, "--db", db)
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
		got[i] = idOrTime.ReplaceAllString(mustRun(t, "plans", "get", "basic", "--db", db), `"-"`)
	}
	if got[0] != got[1] || !strings.Contains(got[0], "blocker cleared (user: say yes): Yes") {
		t.Errorf("the CLI's:\n%s\nthe page's:\n%s", got[0], got[1])
	}
}

package cli

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
)

// checkout makes a stand-in for gad's repo, with a make and a node in path/ that print how they were run.
func checkout(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".git/HEAD", ".config/gad/config.toml", "bin/gad", "ui/dev.js", "go/api/server.go", "path/make", "path/node"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\necho \"${0##*/} $* in $PWD\"\n[ \"$FAIL\" != \"${0##*/}\" ]\n"
		if err := os.WriteFile(p, []byte(script), 0o700); err != nil { //nolint:gosec // the stand-ins must be executable
			t.Fatal(err)
		}
	}
	return root
}

func devEnv(exe string, vars map[string]string, stderr *bytes.Buffer) Env {
	return Env{
		Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: stderr,
		Getenv:     func(k string) string { return vars[k] },
		Executable: func() (string, error) { return exe, nil },
		Config:     &config.Resolved{GlobalDir: "/nowhere/gad"},
	}
}

// TestDevRoot: only a gad built in a checkout of gad's own repo serves in dev mode.
func TestDevRoot(t *testing.T) {
	root, other := checkout(t), checkout(t)
	if err := os.Remove(filepath.Join(other, "ui/dev.js")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, exe string
		vars      map[string]string
		want      string
	}{
		{"local", filepath.Join(root, "bin/gad"), nil, root},
		{"local, run by dev.js", filepath.Join(root, "bin/gad"), map[string]string{envServePlain: "1"}, ""},
		{"installed", filepath.Join(t.TempDir(), "gad"), nil, ""},
		{"in another repo that uses gad", filepath.Join(other, "bin/gad"), nil, ""},
		{"unknown", "", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(root) // where it's run doesn't matter
			got, err := devRoot(devEnv(tc.exe, tc.vars, &bytes.Buffer{}))
			if err != nil || got != tc.want {
				t.Errorf("%q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestServeDev: a local gad says it's in dev mode, on stderr and in the log, and runs its checkout's
// ui/dev.js from the directory it was run in, with the flags given.
func TestServeDev(t *testing.T) {
	root := checkout(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(root, "path")+":/bin:/usr/bin")
	t.Chdir(cwd)

	mk := "[ui ] Local gad, built in " + root + ": starting in dev mode, which follows changes in ui/ and go/\n" +
		"make -s -C " + root + " ui/node_modules in " + cwd + "\n"
	node := "node " + root + "/ui/dev.js"
	for _, tc := range []struct {
		name, fail string
		args       []string
		code       int
		want       string
	}{
		{"no flags", "", nil, ExitOK, mk + node + " in " + cwd + "\n"},
		{"flags", "", []string{"--port", "5000", "--db", "my.db", "--dir", "/archive"}, ExitOK, mk + node + " --db=my.db --dir=/archive --port=5000 in " + cwd + "\n"},
		{"make fails", "make", nil, ExitError, mk + "gad: serve: dev mode: make: exit status 1\n"},
		{"node fails", "node", nil, ExitError, mk + node + " in " + cwd + "\ngad: serve: dev mode: node: exit status 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FAIL", tc.fail)
			var stderr, log bytes.Buffer
			env := devEnv(filepath.Join(root, "bin/gad"), nil, &stderr)
			env.Logger = slog.New(slog.NewJSONHandler(&log, nil))
			if code := Run(env, append([]string{"serve"}, tc.args...)); code != tc.code || stderr.String() != tc.want {
				t.Errorf("exit %d, stderr:\n%s\nwant exit %d and:\n%s", code, &stderr, tc.code, tc.want)
			}
			if !strings.Contains(log.String(), `"msg":"dev mode","source":"ui","root":"`+root+`"`) {
				t.Errorf("not in the log: %s", &log)
			}
		})
	}
}

// TestDevPagePort: only a gad serve that ui/dev.js runs leaves the page to Vite.
func TestDevPagePort(t *testing.T) {
	for _, tc := range []struct {
		vars map[string]string
		want int
	}{
		{map[string]string{envServePlain: "1", envDevPagePort: "8000"}, 8000},
		{map[string]string{envDevPagePort: "8000"}, 0},
		{map[string]string{envServePlain: "1", envDevPagePort: "x"}, 0},
		{map[string]string{envServePlain: "1", envDevPagePort: "70000"}, 0},
		{map[string]string{envServePlain: "1"}, 0},
	} {
		if got := devEnv("/usr/bin/gad", tc.vars, &bytes.Buffer{}).devPagePort(); got != tc.want {
			t.Errorf("%v: %d, want %d", tc.vars, got, tc.want)
		}
	}
}

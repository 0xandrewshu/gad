package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gad/internal/service"
)

// daemonFixture is a machine with a fake launchd, whose gad serve is only what the daemon commands ask: /api/version and
// /api/server on the API port, and /config.json on the page's.
type daemonFixture struct {
	t         *testing.T
	global    string
	exe       string
	plist     string
	env       map[string]string
	servePID  int  // the process that answers on the daemon's port; launchd's is 42
	broken    bool // gad serve stops as soon as it starts
	badConfig bool
	srv       []*http.Server
	old       bool // the daemon is from before the API port: its API is on the page's
	starts    int
	apiPort   string // serve.api_port in its global config
	ports     string // the [serve] of its global config, in the uninstall tests
}

func newDaemonFixture(t *testing.T) *daemonFixture {
	t.Helper()
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.4.0"
	home := t.TempDir()
	f := &daemonFixture{
		t: t, global: filepath.Join(home, "gad"), exe: filepath.Join(t.TempDir(), "gad"), servePID: 42, env: map[string]string{},
		plist: filepath.Join(home, "Library", "LaunchAgents", "dev.gad.daemon.plist"),
	}
	t.Cleanup(f.end)
	// The tests' daemons never take the real 8990, which this machine's own daemon may have.
	f.apiPort = freePort(t)
	if err := os.MkdirAll(f.global, 0o700); err != nil {
		t.Fatal(err)
	}
	writeCfg(t, filepath.Join(f.global, "config.toml"), "[serve]\napi_port = "+f.apiPort+"\n")
	return f
}

func (f *daemonFixture) end() {
	for _, s := range f.srv {
		_ = s.Close()
	}
	f.srv = nil
}

func (f *daemonFixture) launchctl(_ context.Context, name string, args ...string) (string, int, error) {
	switch {
	case name != "launchctl":
		f.t.Errorf("ran %s %v", name, args)
	case args[0] == "print" && len(f.srv) == 0:
		if _, err := os.Stat(f.plist); err == nil && f.broken {
			return "x = {\n\tstate = spawn scheduled\n}\n", 0, nil
		}
		return "Could not find service", 113, nil
	case args[0] == "print":
		return "x = {\n\tpath = " + f.plist + "\n\tpid = 42\n}\n", 0, nil
	case args[0] == "bootout":
		f.end()
		f.broken = false
	case args[0] == "bootstrap":
		f.starts++
		if f.broken {
			return "", 0, nil
		}
		b, err := os.ReadFile(f.plist)
		if err != nil {
			f.t.Fatal(err)
		}
		arg := func(name string) string {
			return regexp.MustCompile(name + `=(\d+)`).FindStringSubmatch(string(b))[1]
		}
		if f.old {
			f.srv = []*http.Server{serveVersion(f.t, f.servePID, arg("--port"))}
		} else {
			f.srv = []*http.Server{servePage(f.t, arg("--port"), arg("--api-port")), serveVersion(f.t, f.servePID, arg("--api-port"))}
		}
	}
	return "", 0, nil
}

func serveVersion(t *testing.T, pid int, port string) *http.Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // a test's own server
		// As gad serve answers: only /api/server says when it started.
		more := ""
		switch r.URL.Path {
		case "/api/version":
		case "/api/server":
			more = `,"started_at":"2026-12-07T09:30:00Z"`
		default:
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"version":"v0.4.0","pid":` + strconv.Itoa(pid) + more + `}`))
	})}
	go srv.Serve(ln) //nolint:errcheck // ends with Close
	return srv
}

// servePage is a gad serve's page port: it says only where the API is.
func servePage(t *testing.T, port, apiPort string) *http.Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { //nolint:gosec // a test's own server
		if r.URL.Path != "/config.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"api_port":` + apiPort + `}`))
	})}
	go srv.Serve(ln) //nolint:errcheck // ends with Close
	return srv
}

func (f *daemonFixture) run(args ...string) (code int, d daemonStatus, stdout, stderr string) {
	f.t.Helper()
	getenv := func(k string) string {
		if k == "GAD_HOME" {
			return f.global
		}
		return f.env[k]
	}
	cfg, warning, err := DaemonConfig(getenv, append([]string{"daemon"}, args...))
	if err != nil {
		f.t.Fatal(err)
	}
	if (warning != "") != f.badConfig {
		f.t.Errorf("%v: warning %q", args, warning)
	}
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb, Getenv: getenv, Config: cfg, Getwd: os.Getwd,
		Executable: func() (string, error) { return f.exe, nil },
		Services: func() (*service.Manager, error) {
			return service.New("darwin", filepath.Dir(f.global), 501, getenv, f.launchctl)
		},
	}
	code = Run(env, append(append([]string{"daemon"}, args...), "--json")) // the status is decoded
	if out.Len() > 0 {
		var doc struct{ Daemon daemonStatus }
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			f.t.Fatalf("%v: %s", err, &out)
		}
		d = doc.Daemon
	}
	return code, d, out.String(), errb.String()
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // only its number is wanted
	return strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
}

func TestDaemon(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	f.env["GAD_DB"], f.env["GAD_UI_PORT"], f.env["GAD_API_PORT"] = "/elsewhere/gad.db", "1", "2" // of this shell, not the daemon's
	off := daemonStatus{Status: daemonDown, DB: filepath.Join(f.global, "gad.db"), Log: filepath.Join(f.global, "logs", "gad.log"), Service: f.plist}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d != off {
		t.Errorf("status before: exit %d, %+v, %s", code, d, stderr)
	}
	if code, d, _, stderr := f.run("stop"); code != ExitOK || d != off || !strings.Contains(stderr, "There was no daemon") {
		t.Errorf("stop before: exit %d, %+v, %s", code, d, stderr)
	}

	on := off
	on.Status, on.Installed, on.Running, on.Version, on.StartedAt, on.PID = daemonUp, true, true, "v0.4.0", "2026-12-07T09:30:00Z", 42
	port := freePort(t)
	on.URL, on.APIURL = "http://127.0.0.1:"+port, "http://127.0.0.1:"+f.apiPort
	code, d, _, stderr := f.run("start", "--port", port)
	if code != ExitOK || d != on || !strings.Contains(stderr, "gad uses another one, /elsewhere/gad.db") {
		t.Fatalf("start: exit %d, %+v, %s", code, d, stderr)
	}
	delete(f.env, "GAD_DB")
	if code, d, _, stderr := f.run("start", "--port", port); code != ExitOK || d != on || f.starts != 2 || stderr != "" {
		t.Errorf("start again: exit %d, %+v, %d starts, %s", code, d, f.starts, stderr)
	}
	port = freePort(t)
	on.URL = "http://127.0.0.1:" + port
	if code, d, _, stderr := f.run("start", "--port", port); code != ExitOK || d != on {
		t.Errorf("another port: exit %d, %+v, %s", code, d, stderr)
	}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d != on {
		t.Errorf("status: exit %d, %+v, %s", code, d, stderr)
	}
	starts := f.starts
	if code, d, _, stderr := f.run("restart"); code != ExitOK || d != on || f.starts != starts+1 || stderr != "" {
		t.Errorf("restart keeps its port: exit %d, %+v, %d starts, %s", code, d, f.starts, stderr)
	}
	port = freePort(t)
	on.URL = "http://127.0.0.1:" + port
	if code, d, _, stderr := f.run("restart", "--port", port); code != ExitOK || d != on {
		t.Errorf("restart --port: exit %d, %+v, %s", code, d, stderr)
	}
	apiPort := freePort(t)
	on.APIURL = "http://127.0.0.1:" + apiPort
	if code, d, _, stderr := f.run("restart", "--api-port", apiPort); code != ExitOK || d != on {
		t.Errorf("restart --api-port: exit %d, %+v, %s", code, d, stderr)
	}
	if code, d, _, stderr := f.run("restart"); code != ExitOK || d != on {
		t.Errorf("restart keeps both ports: exit %d, %+v, %s", code, d, stderr)
	}
	if code, d, _, stderr := f.run("stop"); code != ExitOK || d != off || stderr != "" {
		t.Errorf("stop: exit %d, %+v, %s", code, d, stderr)
	}

	// With no daemon, restart starts one on serve.port and serve.api_port.
	on.APIURL = "http://127.0.0.1:" + f.apiPort
	port = freePort(t)
	on.URL = "http://127.0.0.1:" + port
	writeCfg(t, filepath.Join(f.global, "config.toml"), "[serve]\nport = "+port+"\napi_port = "+f.apiPort+"\n")
	if code, d, _, stderr := f.run("restart"); code != ExitOK || d != on || !strings.Contains(stderr, "no daemon to restart") {
		t.Errorf("restart with none: exit %d, %+v, %s", code, d, stderr)
	}
	if code, _, _, stderr := f.run("stop"); code != ExitOK {
		t.Errorf("stop: %s", stderr)
	}
	port = freePort(t)
	on.URL = "http://127.0.0.1:" + port
	if code, d, _, stderr := f.run("restart", "--port", port); code != ExitOK || d != on || !strings.Contains(stderr, "no daemon to restart") {
		t.Errorf("restart --port with none: exit %d, %+v, %s", code, d, stderr)
	}
	if code, _, _, stderr := f.run("stop"); code != ExitOK {
		t.Errorf("stop: %s", stderr)
	}
	// A restart that fails says nothing about having started one.
	f.broken = true
	if code, _, _, stderr := f.run("restart"); code != ExitError || strings.Contains(stderr, "no daemon to restart") {
		t.Errorf("failed restart: exit %d, %s", code, stderr)
	}
}

// TestDaemonOtherServer: a gad serve that took the daemon's port isn't the daemon.
func TestDaemonOtherServer(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	port := freePort(t)
	if code, _, _, stderr := f.run("start", "--port", port); code != ExitOK {
		t.Fatal(stderr)
	}
	f.end()
	f.srv = []*http.Server{serveVersion(t, 7, port)}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d.Running || d.Version != "" || d.StartedAt != "" || !d.Installed || d.Status != daemonError {
		t.Errorf("exit %d, %+v, %s", code, d, stderr)
	}
	// restart refuses, and leaves the daemon's service as it was.
	starts := f.starts
	if code, _, _, stderr := f.run("restart"); code != ExitError || !strings.Contains(stderr, "a gad serve is already running on port "+port) || f.starts != starts {
		t.Errorf("restart: exit %d, %d starts, %s", code, f.starts, stderr)
	}
	if _, err := os.Stat(f.plist); err != nil {
		t.Errorf("restart removed the service: %v", err)
	}
}

// TestDaemonStopBadConfig: the daemon can be stopped with a config that gad can't read, and not started.
func TestDaemonStopBadConfig(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	if code, _, _, stderr := f.run("start", "--port", freePort(t)); code != ExitOK {
		t.Fatal(stderr)
	}
	writeCfg(t, filepath.Join(f.global, "config.toml"), "nonsense")
	f.badConfig = true
	if code, d, _, stderr := f.run("stop"); code != ExitOK || d.Installed || f.srv != nil {
		t.Errorf("exit %d, %+v, %s", code, d, stderr)
	}
	if _, _, err := DaemonConfig(func(k string) string { return map[string]string{"GAD_HOME": f.global}[k] }, []string{"daemon", "start"}); err == nil {
		t.Error("start took the config")
	}
}

// TestDaemonRefused: what can't work leaves no service behind.
func TestDaemonRefused(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	fails := func(want string, exit int, args ...string) {
		t.Helper()
		code, _, stdout, stderr := f.run(args...)
		if code != exit || stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want exit %d and %q", args, code, stdout, stderr, exit, want)
		}
		if _, err := os.Stat(f.plist); !os.IsNotExist(err) {
			t.Errorf("%v: left a service: %v", args, err)
		}
	}
	fails("--port 0: want 1 to 65535", ExitUsage, "start", "--port", "0")
	fails("takes no arguments", ExitUsage, "status", "x")
	fails("the page and the API need a port each, and both are "+f.apiPort, ExitUsage, "start", "--port", f.apiPort)

	port := freePort(t)
	srv := serveVersion(t, 7, port)
	fails("a gad serve is already running on port "+port, ExitError, "start", "--port", port)
	_ = srv.Close()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	taken := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	fails("port "+taken+" is in use", ExitError, "start", "--port", taken)
	_ = ln.Close()
	if f.starts != 0 {
		t.Errorf("%d starts", f.starts)
	}

	f.broken = true
	fails("stopped right after it started, so it's removed again. See "+filepath.Join(f.global, "logs", "gad.log"), ExitError, "start", "--port", port)
	version = ""
	fails("the daemon has to be an installed release", ExitError, "start", "--port", port)

	// Tests and unknown systems have no service manager.
	code, _, stderr := run(t, nil, "daemon", "status")
	if code != ExitError || !strings.Contains(stderr, "no config loaded") {
		t.Errorf("no config: exit %d, %s", code, stderr)
	}
}

// TestServeBesideDaemon: gad serve takes the next free port when the daemon has the default one, but not when it
// was told which port, or when something else has it.
func TestServeBesideDaemon(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	port := freePort(t)
	if code, _, _, stderr := f.run("start", "--port", port); code != ExitOK {
		t.Fatal(stderr)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	// The database is a directory, so each serve ends once it has a port.
	serve := func(services bool, args ...string) string {
		t.Helper()
		env, _, errb := configEnv(t, f.global, t.TempDir(), map[string]string{"GAD_UI_PORT": port, "GAD_DB": t.TempDir()})
		if services {
			env.Services = func() (*service.Manager, error) {
				return service.New("darwin", filepath.Dir(f.global), 501, func(string) string { return "" }, f.launchctl)
			}
		}
		if code := Run(env, append([]string{"serve"}, args...)); code != ExitError {
			t.Errorf("exit %d", code)
		}
		return errb.String()
	}
	inUse := "port " + port + " is in use; give another with --port"
	m := regexp.MustCompile(`The gad daemon has port ` + port + `, so this one is on (\d+)`).FindStringSubmatch(serve(true))
	if m == nil {
		t.Fatal("it didn't move")
	}
	if at, err := strconv.Atoi(m[1]); err != nil || at <= n || at > n+10 {
		t.Errorf("moved from %d to %s", n, m[1])
	}
	if got := serve(true, "--port", port); !strings.Contains(got, inUse) {
		t.Errorf("--port: %s", got)
	}
	if got := serve(false); !strings.Contains(got, inUse) {
		t.Errorf("no daemon: %s", got)
	}
}

// TestDaemonOld: a daemon from before the API port, whose service names none and whose API is on its page's port, is
// still running, and not broken.
func TestDaemonOld(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	port := freePort(t)
	f.old = true
	if code, _, _, stderr := f.run("start", "--port", port); code != ExitOK {
		t.Fatal(stderr)
	}
	b, err := os.ReadFile(f.plist)
	if err != nil {
		t.Fatal(err)
	}
	b = regexp.MustCompile(`\s*<string>--api-port=\d+</string>`).ReplaceAll(b, nil)
	if err := os.WriteFile(f.plist, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d.Status != daemonUp || d.Version != "v0.4.0" || d.APIURL != "" {
		t.Errorf("old daemon: exit %d, %+v, %s", code, d, stderr)
	}
	// Updated, it runs from the same service, and answers on the config's API port.
	f.end()
	f.srv = []*http.Server{servePage(t, port, f.apiPort), serveVersion(t, 42, f.apiPort)}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d.Status != daemonUp || d.StartedAt == "" {
		t.Errorf("updated, old service: exit %d, %+v, %s", code, d, stderr)
	}
	// Its API had to move off the config's port: the page says where it is.
	f.end()
	other := freePort(t)
	f.srv = []*http.Server{servePage(t, port, other), serveVersion(t, 42, other)}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d.Status != daemonUp || d.StartedAt == "" {
		t.Errorf("updated, API elsewhere: exit %d, %+v, %s", code, d, stderr)
	}
}

// TestDaemonOldOnAPIPort: a service from before there were two ports, whose page is on the API's usual one, restarts with
// the API on the next.
func TestDaemonOldOnAPIPort(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	page, err := strconv.Atoi(f.apiPort)
	if err != nil {
		t.Fatal(err)
	}
	next := strconv.Itoa(page + 1)
	if err := portFree(t.Context(), page+1, "--api-port"); err != nil {
		t.Skip(err)
	}
	if code, _, _, stderr := f.run("start", "--port", f.apiPort, "--api-port", freePort(t)); code != ExitOK {
		t.Fatal(stderr)
	}
	b, err := os.ReadFile(f.plist)
	if err != nil {
		t.Fatal(err)
	}
	b = regexp.MustCompile(`\s*<string>--api-port=\d+</string>`).ReplaceAll(b, nil)
	if err := os.WriteFile(f.plist, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, d, _, stderr := f.run("restart"); code != ExitOK || d.APIURL != "http://127.0.0.1:"+next {
		t.Errorf("restart: exit %d, %+v, %s", code, d, stderr)
	}
}

// TestDaemonWithoutAPI: a daemon whose page answers while something else has its API port isn't running.
func TestDaemonWithoutAPI(t *testing.T) {
	f := newDaemonFixture(t)
	t.Chdir(t.TempDir())
	port := freePort(t)
	if code, _, _, stderr := f.run("start", "--port", port); code != ExitOK {
		t.Fatal(stderr)
	}
	f.end()
	f.srv = []*http.Server{servePage(t, port, f.apiPort), serveVersion(t, 7, f.apiPort)}
	if code, d, _, stderr := f.run("status"); code != ExitOK || d.Status != daemonError || d.Running {
		t.Errorf("another gad serve has the API port: exit %d, %+v, %s", code, d, stderr)
	}
}

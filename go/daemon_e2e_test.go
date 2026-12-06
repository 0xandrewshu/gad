package main

import (
	"encoding/json"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestDaemonService runs the daemon under this machine's own launchd or systemd: it starts, comes back after a crash,
// follows an update, and is gone after a stop. It adds a service for the user who runs it, so it only does that
// when asked: GAD_TEST_DAEMON=1. CI asks, on Linux.
func TestDaemonService(t *testing.T) {
	t.Parallel()
	if os.Getenv("GAD_TEST_DAEMON") != "1" {
		t.Skip("adds a service to this machine; GAD_TEST_DAEMON=1 runs it")
	}
	m := newMachine(t, "v0.4.0")
	m.gh.Publish(t, "v0.5.0", releaseBuild(t, "v0.5.0"))
	m.write(m.home+"/config.toml", "[update]\nauto = false\n", 0o600)
	if runtime.GOOS == "linux" { // systemd looks for units in the home it was started with. launchd is told the file
		m.env = append(m.env, "HOME="+os.Getenv("HOME"))
	}
	type status struct {
		Installed, Running bool
		Version, DB, URL   string
		PID                int
	}
	daemon := func(args ...string) status {
		t.Helper()
		stdout, stderr, code := m.run(append(append([]string{"daemon"}, args...), "--json")...)
		var doc struct{ Daemon status }
		if err := json.Unmarshal([]byte(stdout), &doc); code != 0 || err != nil {
			t.Fatalf("gad daemon %v: exit %d, %v\n%s%s", args, code, err, stdout, stderr)
		}
		return doc.Daemon
	}
	until := func(what string, ok func(status) bool) status {
		t.Helper()
		var s status
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			if s = daemon("status"); ok(s) {
				return s
			}
		}
		t.Fatalf("%s: still %+v", what, s)
		return s
	}

	if s := daemon("status"); s.Installed || s.PID != 0 {
		t.Fatalf("there's a daemon already, which this test would replace: %+v", s)
	}
	t.Cleanup(func() { m.run("daemon", "stop") })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	_ = ln.Close()

	first := daemon("start", "--port", port)
	if !first.Running || first.Version != "v0.4.0" || !strings.HasSuffix(first.URL, ":"+port) || !strings.HasPrefix(first.DB, m.home) {
		t.Fatalf("started: %+v", first)
	}
	if err := syscall.Kill(first.PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	back := until("after a crash", func(s status) bool { return s.Running && s.PID != first.PID })

	if _, stderr, code := m.run("update"); code != 0 {
		t.Fatalf("gad update: exit %d, %s", code, stderr)
	}
	if s := until("after an update", func(s status) bool { return s.Version == "v0.5.0" }); s.PID != back.PID {
		t.Errorf("the update changed the process from %d to %d", back.PID, s.PID)
	}
	if s := daemon("stop"); s.Installed || s.Running || s.PID != 0 {
		t.Errorf("stopped: %+v", s)
	}
	if err := syscall.Kill(back.PID, 0); err == nil {
		t.Error("its process is still there")
	}
}

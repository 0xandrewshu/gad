package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestServeRestarts: after gad update, a running server becomes the new gad: the same process, on the same address,
// with the same database.
func TestServeRestarts(t *testing.T) {
	t.Parallel()
	m := newMachine(t, "v0.2.0")
	m.gh.Publish(t, "v0.3.0", releaseBuild(t, "v0.3.0"))

	cmd := exec.Command(m.exe, "serve", "--port", "0")
	cmd.Dir, cmd.Env = m.cwd, m.env
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill() //nolint:errcheck // already stopped, unless the test failed
	defer time.AfterFunc(60*time.Second, func() { _ = cmd.Process.Kill() }).Stop()
	lines := bufio.NewScanner(stderr)
	var apiPorts []string // as each start says it
	opened := func() string {
		t.Helper()
		var all []string
		for lines.Scan() {
			all = append(all, lines.Text())
			if m := regexp.MustCompile(`Serving .* on port (\d+)`).FindStringSubmatch(lines.Text()); m != nil {
				apiPorts = append(apiPorts, m[1])
			}
			if url := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(lines.Text()); url != "" {
				return url
			}
		}
		t.Fatalf("no address in %q", all)
		return ""
	}
	version := func() string {
		t.Helper()
		resp, err := http.Get("http://127.0.0.1:" + apiPorts[len(apiPorts)-1] + "/api/version") //nolint:gosec // the server this test started
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close() //nolint:errcheck // only read
		var v struct{ Version string }
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v.Version
	}

	url := opened()
	if v := version(); v != "v0.2.0" {
		t.Fatalf("serves %s", v)
	}
	m.update(updateOutput{From: "v0.2.0", To: "v0.3.0", Updated: true}, "restarts by itself as v0.3.0 within 10 minutes")
	if again := opened(); again != url {
		t.Errorf("now at %s, was at %s", again, url)
	}
	if len(apiPorts) != 2 || apiPorts[0] != apiPorts[1] {
		t.Errorf("the API's port before and after: %v", apiPorts)
	}
	if v := version(); v != "v0.3.0" {
		t.Errorf("serves %s after the update", v)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	for lines.Scan() {
		if strings.Contains(lines.Text(), "error") {
			t.Error(lines.Text())
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("after Ctrl-C: %v, want exit 0", err)
	}
}

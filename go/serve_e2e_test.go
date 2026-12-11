package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"gad/schema"
)

// TestServe runs the built `gad serve`: GET /api/plans must match plans.v1.json and be what
// `gad plans list` prints on the same database, and Ctrl-C must stop it with exit 0.
func TestServe(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	db := filepath.Join(t.TempDir(), "gad.db")
	doc, err := os.ReadFile("testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	runGad(t, bin, doc, "plans", "create", "--db", db)

	cmd := exec.Command(bin, "serve", "--port", "0", "--db", db)
	cmd.Dir = t.TempDir()
	cmd.Env = gadEnv(t)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill() //nolint:errcheck // already stopped, unless the test failed
	// A server that never answers would hang the reads below.
	defer time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() }).Stop()
	// The first line says what it serves, which ui/dev.js waits for, and the second where.
	lines := bufio.NewReader(stderr)
	line, err := lines.ReadString('\n')
	if err != nil || !regexp.MustCompile(`^\[api\] Serving .* on port \d+\n$`).MatchString(line) {
		t.Fatalf("first line on stderr: %q, %v", line, err)
	}
	first := line
	line, err = lines.ReadString('\n')
	if err != nil {
		t.Fatalf("no address on stderr: %v", err)
	}
	url := regexp.MustCompile(`http://127\.0\.0\.1:\d+`).FindString(line)
	if url == "" {
		t.Fatalf("no address in %q", line)
	}

	// The API has a port of its own, which has every /api route and no page, and the page's port has none of the API.
	apiURL := "http://127.0.0.1:" + regexp.MustCompile(`on port (\d+)`).FindStringSubmatch(first)[1]
	if apiURL == url {
		t.Fatalf("one port for both: %s", url)
	}
	for at, want := range map[string]int{apiURL + "/api/version": http.StatusOK, apiURL + "/": http.StatusNotFound, url + "/api/v1/plans/x": http.StatusServiceUnavailable, url + "/api/plans": http.StatusNotFound, url + "/config.json": http.StatusOK} {
		r, err := http.Get(at) //nolint:gosec // the server this test started
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close() //nolint:errcheck // only the status matters
		if r.StatusCode != want {
			t.Errorf("GET %s: %d, want %d", at, r.StatusCode, want)
		}
		if want != http.StatusOK || !strings.HasSuffix(at, "/api/version") {
			if _, err := lines.ReadString('\n'); err != nil { // its line in the terminal
				t.Fatal(err)
			}
		}
	}

	resp, err := http.Get(apiURL + "/api/plans") //nolint:gosec // the server this test started
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close() //nolint:errcheck // test cleanup after reads
	got, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/plans: %d, %v\n%s", resp.StatusCode, err, got)
	}
	// The terminal shows each request.
	line, err = lines.ReadString('\n')
	if err != nil || !regexp.MustCompile(`^\[api\] Request received: time=\d\d:\d\d:\d\d request_id=\w+ method=GET url=/api/plans remote_addr=127\.0\.0\.1:\d+ status=200 bytes=\d+ duration_ms=\d+\n$`).MatchString(line) {
		t.Errorf("the request's line: %q, %v", line, err)
	}
	// It's what gad plans list prints, with what the Plans page shows besides.
	var listed, cli struct{ Plans []map[string]any }
	if err := json.Unmarshal(got, &listed); err != nil {
		t.Fatal(err)
	}
	want := runGad(t, bin, nil, "plans", "list", "--db", db)
	if err := json.Unmarshal(want, &cli); err != nil {
		t.Fatal(err)
	}
	for _, p := range listed.Plans {
		for _, k := range []string{"workspaces", "yours", "agent_working", "agent_at", "request", "created_time", "substate"} {
			if _, ok := p[k]; !ok {
				t.Errorf("GET /api/plans has no %s", k)
			}
			delete(p, k)
		}
	}
	if !reflect.DeepEqual(listed, cli) {
		t.Errorf("GET /api/plans:\n%s\ngad plans list:\n%s", got, want)
	}
	s, err := schema.Compile("plans.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	cliValue, err := jsonschema.UnmarshalJSON(bytes.NewReader(want))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validate(cliValue); err != nil {
		t.Errorf("gad plans list doesn't match schema/plans.v1.json: %v", err)
	}

	var list struct {
		Plans []struct{ Slug, Title string }
	}
	if err := json.Unmarshal(got, &list); err != nil || len(list.Plans) != 1 {
		t.Fatalf("GET /api/plans: %v, %+v", err, list)
	}
	one, err := http.Get(apiURL + "/api/plans/" + list.Plans[0].Slug)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Body.Close() //nolint:errcheck // test cleanup after reads
	var page struct {
		Title            string
		Sections, Phases []any
	}
	if err := json.NewDecoder(one.Body).Decode(&page); err != nil || page.Title != list.Plans[0].Title || len(page.Sections) == 0 || len(page.Phases) == 0 {
		t.Errorf("GET /api/plans/%s: %d, %v, %+v", list.Plans[0].Slug, one.StatusCode, err, page)
	}

	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("after Ctrl-C: %v, want exit 0", err)
	}
}

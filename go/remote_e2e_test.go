package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestTwoMachines runs the built gad as one server and two machines: a gad
// serve with a database of its own, and two clients with homes of their own, so each has its own machine ID. Each
// joins the server with a code from gad machines invite, then starts and finishes a task of a plan there. The server's
// gad machines list and change history then say which machine did what.
func TestTwoMachines(t *testing.T) {
	t.Parallel()
	bin := buildGad(t)
	srvDB := filepath.Join(t.TempDir(), "server.db")
	srvEnv := gadEnv(t)
	basic, err := os.ReadFile("testdata/plans/basic.json")
	if err != nil {
		t.Fatal(err)
	}
	runIn(t, bin, srvEnv, basic, "plans", "create", "--db", srvDB)
	runIn(t, bin, srvEnv, []byte(`{"phase_id": "00000000-0000-7000-8000-000000000002", "title": "Third"}`), "tasks", "create", "--db", srvDB) // 1.3

	var ports [2]int // the page's and the API's
	var held []net.Listener
	for i := range ports {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ports[i] = ln.Addr().(*net.TCPAddr).Port
		held = append(held, ln) // so the second can't be the first
	}
	for _, ln := range held {
		ln.Close() //nolint:errcheck // only to find free ports, which gad serve takes next
	}
	serve := exec.Command(bin, "serve", "--port", fmt.Sprint(ports[0]), "--api-port", fmt.Sprint(ports[1]), "--db", srvDB)
	serve.Dir, serve.Env = t.TempDir(), srvEnv
	var serveLog bytes.Buffer
	serve.Stdout, serve.Stderr = &serveLog, &serveLog
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = serve.Process.Kill()
		_ = serve.Wait()
		if t.Failed() {
			t.Logf("gad serve said:\n%s", serveLog.String())
		}
	})
	url := fmt.Sprintf("http://127.0.0.1:%d", ports[1]) // what the other machines are given
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		if resp, err := http.Get(url + "/api/version"); err == nil { //nolint:noctx // a test's poll
			resp.Body.Close() //nolint:errcheck // only the status matters
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Since(start) > 20*time.Second {
			t.Fatalf("gad serve didn't answer on %s", url)
		}
	}

	// Two machines, each with its own home: its machine ID, its token, and the server by name.
	type client struct {
		name, home string
		env        []string
		id         string
	}
	var clients []*client
	for _, name := range []string{"alpha", "beta"} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[servers.box]\nurl = \""+url+"\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		var env []string
		for _, kv := range os.Environ() {
			// Not this shell's gad settings, nor its Claude Code session, which the transcript check would look for.
			if !strings.HasPrefix(kv, "GAD_") && !strings.HasPrefix(kv, "XDG_CONFIG_HOME=") && !strings.HasPrefix(kv, "CLAUDE") && !strings.HasPrefix(kv, "AI_AGENT=") {
				env = append(env, kv)
			}
		}
		env = append(env, "GAD_HOME="+home, "GAD_DELEGATED=1", "GAD_SESSION=agent-"+name)
		c := &client{name: name, home: home, env: env}
		var invite struct{ Code string }
		decode(t, runIn(t, bin, srvEnv, nil, "machines", "invite", "--db", srvDB), &invite)
		var joined struct {
			Machine struct{ ID string }
		}
		decode(t, runIn(t, bin, env, nil, "machines", "join", "box", invite.Code), &joined)
		c.id = joined.Machine.ID
		if c.id == "" {
			t.Fatalf("%s joined as no machine", name)
		}
		c.env = append(c.env, "GAD_SERVER=box")
		clients = append(clients, c)
	}
	if clients[0].id == clients[1].id {
		t.Fatalf("both machines joined as %s", clients[0].id)
	}

	// Each starts and finishes its own task through the server.
	tasks := map[string]string{"alpha": "basic:1.3", "beta": "basic:2B.1"}
	for _, c := range clients {
		runIn(t, bin, c.env, nil, "tasks", "start", tasks[c.name])
		runIn(t, bin, c.env, nil, "tasks", "finish", tasks[c.name], "--no-code", "--log", "Done on "+c.name+".")
	}

	// The server knows both machines, and its history says which made each change.
	var list struct {
		Machines []struct{ ID, Host string }
	}
	decode(t, runIn(t, bin, srvEnv, nil, "machines", "list", "--db", srvDB), &list)
	for _, c := range clients {
		if !slices.ContainsFunc(list.Machines, func(m struct{ ID, Host string }) bool { return m.ID == c.id }) {
			t.Errorf("machines list has no %s (%s): %+v", c.name, c.id, list.Machines)
		}
	}
	var changes struct {
		Changes []struct {
			Command   string  `json:"command"`
			Session   *string `json:"session"`
			MachineID *string `json:"machine_id"`
		} `json:"changes"`
	}
	decode(t, runIn(t, bin, srvEnv, nil, "changes", "list", "basic", "--db", srvDB), &changes)
	did := map[string][]string{} // commands, by machine
	for _, ch := range changes.Changes {
		if ch.MachineID != nil && ch.Session != nil && strings.HasPrefix(*ch.Session, "agent-") {
			did[*ch.MachineID] = append(did[*ch.MachineID], *ch.Session+" "+ch.Command)
		}
	}
	for _, c := range clients {
		got := did[c.id]
		slices.Sort(got)
		want := []string{"agent-" + c.name + " tasks finish", "agent-" + c.name + " tasks start"}
		if !slices.Equal(got, want) {
			t.Errorf("changes by %s's machine: %q, want %q", c.name, got, want)
		}
	}
	// And a task's worked_in names the machine it was finished on.
	var task struct {
		Task struct {
			WorkedIn struct {
				Machine struct{ ID string }
			} `json:"worked_in"`
		}
	}
	decode(t, runIn(t, bin, clients[1].env, nil, "tasks", "get", "basic:1.3"), &task)
	if task.Task.WorkedIn.Machine.ID != clients[0].id {
		t.Errorf("basic:1.3 worked in on %q, want alpha's %s", task.Task.WorkedIn.Machine.ID, clients[0].id)
	}
}

// runIn runs the built gad with env, in a temp directory, and fails the test unless it succeeds.
func runIn(t *testing.T, bin string, env []string, stdin []byte, args ...string) []byte {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = t.TempDir(), env, bytes.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("gad %s: %v\n%s", strings.Join(args, " "), err, errb.String())
	}
	return out.Bytes()
}

func decode(t *testing.T, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
}

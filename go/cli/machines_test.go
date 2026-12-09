package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/config"
	"gad/internal/gitrepo"
)

// machinesWorld is two machines, each with its own global config dir and hostname, writing to one database.
type machinesWorld struct {
	t      *testing.T
	dir    string
	db     string
	global map[string]string // the global dir, by hostname
}

func newMachinesWorld(t *testing.T) *machinesWorld {
	dir := t.TempDir()
	return &machinesWorld{t: t, dir: dir, db: filepath.Join(dir, "gad.db"), global: map[string]string{
		"mac.local": filepath.Join(dir, "mac"), "Build Box": filepath.Join(dir, "box"),
	}}
}

// gad runs a command on the machine with that hostname, in a checkout of github.com/acme/shop on main.
func (w *machinesWorld) gad(host, stdin string, args ...string) (code int, stdout, stderr string) {
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb,
		Getenv:   func(k string) string { return map[string]string{"GAD_SESSION": "human", "HOME": w.dir}[k] },
		Hostname: func() (string, error) { return host, nil },
		Repo: func(string) gitrepo.Repo {
			return gitrepo.Repo{Name: "github.com/acme/shop", Worktree: filepath.Join(w.dir, "shop"), Branch: "main", Commit: "c1"}
		},
		Config: &config.Resolved{GlobalDir: w.global[host], DBPath: w.db},
	}
	code = Run(env, append(args, "--db", w.db))
	return code, out.String(), errb.String()
}

// ok runs a command that must succeed, and returns its stdout.
func (w *machinesWorld) ok(host string, args ...string) string {
	w.t.Helper()
	code, out, errb := w.gad(host, "", args...)
	if code != ExitOK {
		w.t.Fatalf("gad %v on %s: exit %d: %s", args, host, code, errb)
	}
	return out
}

// TestMachinesCommands: list, get and update, and changes list --machine.
func TestMachinesCommands(t *testing.T) {
	w := newMachinesWorld(t)
	if got := strings.Join(strings.Fields(w.ok("mac.local", "machines", "list")), ""); got != `{"machines":[]}` {
		t.Errorf("with no database: %s", got)
	}
	w.ok("mac.local", "plans", "create", `{"title": "Search", "slug": "search"}`)
	w.ok("mac.local", "phases", "create", `{"plan_id": "search", "title": "One", "slug": "1"}`)
	w.ok("mac.local", "tasks", "create", `{"plan_id": "search", "phase_id": "1", "title": "Endpoint", "priority": "high"}`)
	w.ok("Build Box", "tasks", "update", "search:1.1", `{"status": "in_progress"}`)

	out := w.ok("mac.local", "machines", "list")
	checkSchema(t, "machines.v1.json", out)
	list := decode[struct{ Machines []machineOut }](t, out).Machines
	if len(list) != 2 {
		t.Fatalf("%d machines: %s", len(list), out)
	}
	box, mac := list[0], list[1]
	if box.Slug != "build-box" || box.Title != "Build Box" || box.ThisMachine || strings.Join(box.InProgress, " ") != "search:1.1" ||
		strings.Join(box.Workspaces, " ") != "build-box_shop_main" {
		t.Errorf("build box: %+v", box)
	}
	if mac.Slug != "mac" || mac.Title != "mac" || mac.Host != "mac.local" || !mac.ThisMachine || len(mac.InProgress) != 0 ||
		strings.Join(mac.Workspaces, " ") != "mac_shop_main" {
		t.Errorf("mac: %+v", mac)
	}

	out = w.ok("Build Box", "machines", "get", "mac")
	checkSchema(t, "machine.v1.json", out)
	if got := decode[struct{ Machine machineOut }](t, out).Machine; got.ID != mac.ID || got.ThisMachine {
		t.Errorf("get mac from the build box: %+v", got)
	}
	out = w.ok("mac.local", "machines", "get", box.ID, "mac")
	checkSchema(t, "machines.v1.json", out)
	if got := decode[struct{ Machines []machineOut }](t, out).Machines; len(got) != 2 || got[0].ID != box.ID || got[1].ID != mac.ID {
		t.Errorf("get two: %s", out)
	}

	// A new title gives a new slug; one given wins, as when get's output goes back with a change.
	out = w.ok("mac.local", "machines", "update", "mac", `{"title": "Sam's Laptop"}`)
	checkSchema(t, "machine.v1.json", out)
	if got := decode[struct{ Machine machineOut }](t, out).Machine; got.Slug != "sam-s-laptop" || got.Title != "Sam's Laptop" {
		t.Errorf("rename: %+v", got)
	}
	w.ok("mac.local", "machines", "update", "sam-s-laptop", `{"title": "Laptop", "slug": "lappy"}`)
	sent := strings.Replace(w.ok("mac.local", "machines", "get", "lappy"), `"title": "Laptop"`, `"title": "Lappy"`, 1)
	if code, out, errb := w.gad("mac.local", sent, "machines", "update", "lappy"); code != ExitOK ||
		decode[struct{ Machine machineOut }](t, out).Machine.Title != "Lappy" {
		t.Errorf("round trip: exit %d: %s%s", code, out, errb)
	}
	if code, _, errb := w.gad("mac.local", "", "machines", "update", "lappy", `{"title": "X"}`, "--dry-run"); code != ExitOK ||
		!strings.Contains(errb, "dry run") || !strings.Contains(w.ok("mac.local", "machines", "get", "lappy"), `"Lappy"`) {
		t.Errorf("dry run: exit %d: %s", code, errb)
	}

	// Changes name the machine, by its slug now, and --machine keeps one machine's.
	changes := decode[ChangeList](t, w.ok("mac.local", "changes", "list", "--machine", "build-box"))
	if len(changes.Changes) != 1 || changes.Changes[0].MachineRef == nil || *changes.Changes[0].MachineRef != "build-box" {
		t.Errorf("changes list --machine build-box: %+v", changes.Changes)
	}
	out = w.ok("mac.local", "changes", "list", "search", "--machine", "lappy")
	checkSchema(t, "changes.v1.json", out)
	if got := decode[ChangeList](t, out).Changes; len(got) != 3 || *got[0].MachineRef != "lappy" {
		t.Errorf("changes list search --machine lappy: %d changes", len(got))
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"machines", "get", "nope"}, ExitError, "machine not found: nope"},
		{[]string{"machines", "get", "lappy", "lappy"}, ExitError, "given more than once"},
		{[]string{"machines", "get"}, ExitUsage, "want one or more <machine>"},
		{[]string{"machines", "list", "x"}, ExitUsage, "takes no arguments"},
		{[]string{"machines", "update", "lappy"}, ExitUsage, "want the fields to change"},
		{[]string{"machines", "update", "lappy", `{"slug": "build-box"}`}, ExitError, "slug build-box is machine"},
		{[]string{"machines", "update", "lappy", `{"slug": "Bad Slug"}`}, ExitError, `slug "Bad Slug": want a-z`},
		{[]string{"machines", "update", "lappy", `{"title": " "}`}, ExitError, "title is empty"},
		{[]string{"machines", "update", "lappy", `{"host": "x"}`}, ExitError, "host can't change (want slug, title)"},
		{[]string{"machines", "update", "lappy", `{"tittle": "x"}`}, ExitError, `unknown field "tittle"`},
		{[]string{"machines", "update", "lappy", `{"updated_at": "2026-01-01T00:00:00Z"}`}, ExitError, "it changed since it was read"},
		{[]string{"changes", "list", "--machine", "nope"}, ExitError, "machine not found: nope"},
	} {
		if code, _, errb := w.gad("mac.local", "", c.args...); code != c.code || !strings.Contains(errb, c.want) {
			t.Errorf("gad %v: exit %d, want %d: %s (want %q)", c.args, code, c.code, errb, c.want)
		}
	}
}

// TestMachinesMerge: merge refuses two machines with a workspace for the same checkout, the machine it runs on as the
// one to delete, and a dry run changes nothing.
func TestMachinesMerge(t *testing.T) {
	w := newMachinesWorld(t)
	w.ok("mac.local", "plans", "create", `{"title": "Search", "slug": "search"}`)
	w.ok("Build Box", "plans", "update", "search", `{"title": "Search 2"}`)

	// Both worlds use one checkout path, so their workspaces clash.
	if code, _, errb := w.gad("mac.local", "", "machines", "merge", "build-box", "mac"); code == ExitOK || !strings.Contains(errb, "both machines have a workspace") {
		t.Errorf("clashing workspaces: exit %d: %s", code, errb)
	}
	if code, _, errb := w.gad("mac.local", "", "machines", "merge", "mac", "build-box"); code == ExitOK || !strings.Contains(errb, "the one this runs on") {
		t.Errorf("merging this machine away: exit %d: %s", code, errb)
	}
	if code, _, errb := w.gad("mac.local", "", "machines", "merge", "mac"); code != ExitUsage {
		t.Errorf("one argument: exit %d: %s", code, errb)
	}
	if got := len(decode[struct{ Machines []machineOut }](t, w.ok("mac.local", "machines", "list")).Machines); got != 2 {
		t.Errorf("%d machines after refused merges, want 2", got)
	}
}

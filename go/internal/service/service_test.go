package service

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var spec = Spec{Exe: `/Users/a b/R&D 100%/"gad"`, Port: 8989, APIPort: 8990, Home: "/Users/a b/.config/gad", ErrLog: "/Users/a b/.config/gad/logs/daemon.log"}

// fake is launchctl and systemctl, with at most one service.
type fake struct {
	t      *testing.T
	file   string
	from   string // where the loaded service came from, when that isn't file
	loaded bool
	fails  string // the command that fails
	none   string // why there's no service manager
	calls  []string
}

func (f *fake) run(_ context.Context, name string, args ...string) (string, int, error) {
	if f.none == "missing" {
		return "", 0, &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	if f.none != "" {
		return f.none, 1, nil
	}
	from := f.file
	if f.from != "" {
		from = f.from
	}
	verb := args[0]
	if name == "systemctl" {
		if verb != "--user" {
			f.t.Errorf("systemctl %v isn't for the user", args)
		}
		verb = args[1]
	}
	if verb == f.fails {
		return "no luck\n", 5, nil
	}
	_, err := os.Stat(f.file)
	there := err == nil
	switch verb {
	case "print":
		if !f.loaded {
			return "Bad request.\nCould not find service", 113, nil
		}
		return "gui/501/dev.gad.daemon = {\n\tpath = " + from + "\n\tstate = running\n\tpid = 42\n\tsub = {\n\t\tpid = 7\n\t}\n}\n", 0, nil
	case "show":
		if !f.loaded {
			return "MainPID=0\nLoadState=not-found\n", 0, nil
		}
		return "MainPID=42\nLoadState=loaded\nFragmentPath=" + from + "\n", 0, nil
	case "bootstrap", "enable":
		if f.loaded || !there {
			f.t.Errorf("%s with loaded %v, file %v", verb, f.loaded, there)
		}
		f.loaded = true
	case "bootout", "disable", "stop":
		if verb == "disable" && !there {
			return "Failed to disable unit: Unit file gad.service does not exist.\n", 1, nil
		}
		f.loaded = false
	case "daemon-reload":
	default:
		f.t.Errorf("unknown: %s %v", name, args)
	}
	f.calls = append(f.calls, verb)
	return "", 0, nil
}

func manager(t *testing.T, goos string) (*Manager, *fake) {
	t.Helper()
	f := &fake{t: t}
	m, err := New(goos, t.TempDir(), 501, func(string) string { return "" }, f.run)
	if err != nil {
		t.Fatal(err)
	}
	f.file, m.wait = m.file, 0
	return m, f
}

func each(t *testing.T, test func(t *testing.T, m *Manager, f *fake)) {
	for _, goos := range []string{"darwin", "linux"} {
		t.Run(goos, func(t *testing.T) {
			m, f := manager(t, goos)
			test(t, m, f)
		})
	}
}

func TestInstallAndRemove(t *testing.T) {
	ctx := context.Background()
	each(t, func(t *testing.T, m *Manager, f *fake) {
		if s, err := m.State(ctx); err != nil || s != (State{File: m.file}) {
			t.Errorf("before: %+v, %v", s, err)
		}
		if was, err := m.Remove(ctx); was || err != nil || len(f.calls) != 0 {
			t.Errorf("removing none: %v, %v, ran %v", was, err, f.calls)
		}
		if err := m.Install(ctx, spec); err != nil {
			t.Fatal(err)
		}
		if s, err := m.State(ctx); err != nil || s != (State{m.file, true, 8989, 8990, 42}) {
			t.Errorf("installed: %+v, %v", s, err)
		}
		again := spec
		again.Port, again.APIPort = 5000, 5001
		if err := m.Install(ctx, again); err != nil { // the fake refuses to load a second one
			t.Fatal(err)
		}
		if s, err := m.State(ctx); err != nil || s.Port != 5000 || s.APIPort != 5001 || s.PID != 42 {
			t.Errorf("installed again: %+v, %v", s, err)
		}
		if was, err := m.Remove(ctx); !was || err != nil || f.loaded {
			t.Errorf("remove: %v, %v, loaded %v", was, err, f.loaded)
		}
		if _, err := os.Stat(m.file); !os.IsNotExist(err) {
			t.Errorf("the file is still there: %v", err)
		}
	})
}

// TestInstallFails: a service that can't be started isn't left for the manager to try at the next login.
func TestInstallFails(t *testing.T) {
	each(t, func(t *testing.T, m *Manager, f *fake) {
		for _, f.fails = range []string{"bootstrap", "enable"} {
			err := m.Install(context.Background(), spec)
			if _, launchd := m.sys.(launchd); launchd != (f.fails == "bootstrap") {
				continue
			}
			if err == nil || !strings.Contains(err.Error(), "exit 5: no luck") {
				t.Errorf("%s: %v", f.fails, err)
			}
			if _, err := os.Stat(m.file); !os.IsNotExist(err) {
				t.Errorf("%s: the file is still there: %v", f.fails, err)
			}
		}
	})
}

// TestNotGads: a file that gad didn't write is never replaced or deleted.
func TestNotGads(t *testing.T) {
	ctx := context.Background()
	each(t, func(t *testing.T, m *Manager, f *fake) {
		if err := os.MkdirAll(filepath.Dir(m.file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(m.file, []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, stateErr := m.State(ctx)
		_, removeErr := m.Remove(ctx)
		for _, err := range []error{stateErr, removeErr, m.Install(ctx, spec)} {
			if err == nil || !strings.Contains(err.Error(), "gad didn't write") {
				t.Errorf("%v", err)
			}
		}
		if b, _ := os.ReadFile(m.file); string(b) != "mine" || len(f.calls) != 0 {
			t.Errorf("now %q, ran %v", b, f.calls)
		}
	})
}

// TestLoadedElsewhere: nor is a loaded service with the same name stopped when it comes from another file.
func TestLoadedElsewhere(t *testing.T) {
	ctx := context.Background()
	each(t, func(t *testing.T, m *Manager, f *fake) {
		f.loaded, f.from = true, "/etc/elsewhere/gad.service"
		_, stateErr := m.State(ctx)
		_, removeErr := m.Remove(ctx)
		for _, err := range []error{stateErr, removeErr, m.Install(ctx, spec)} {
			if err == nil || !strings.Contains(err.Error(), "is loaded from /etc/elsewhere/gad.service") {
				t.Errorf("%v", err)
			}
		}
		if !f.loaded || len(f.calls) != 0 {
			t.Errorf("loaded %v, ran %v", f.loaded, f.calls)
		}
	})
}

// TestFileDeleted: gad's own service can be stopped and replaced after someone deleted its file.
func TestFileDeleted(t *testing.T) {
	ctx := context.Background()
	each(t, func(t *testing.T, m *Manager, f *fake) {
		for _, then := range []func() error{
			func() error { _, err := m.Remove(ctx); return err },
			func() error { return m.Install(ctx, spec) },
		} {
			if err := m.Install(ctx, spec); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(m.file); err != nil {
				t.Fatal(err)
			}
			if err := then(); err != nil {
				t.Error(err)
			}
		}
	})
}

func TestLock(t *testing.T) {
	m, _ := manager(t, "linux")
	unlock, err := m.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Lock(); err == nil || !strings.Contains(err.Error(), "another gad") {
		t.Errorf("locked twice: %v", err)
	}
	unlock()
	if unlock, err = m.Lock(); err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestUnavailable(t *testing.T) {
	for none, want := range map[string]string{
		"missing": "has no systemd",
		"Failed to connect to bus: No medium found": "In WSL",
	} {
		m, f := manager(t, "linux")
		f.none = none
		if err := m.Install(context.Background(), spec); !errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", none, err)
		}
		if _, err := os.Stat(m.file); !os.IsNotExist(err) {
			t.Errorf("%s: left a file: %v", none, err)
		}
	}
	if _, err := New("windows", "/home", 1, os.Getenv, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("windows: %v", err)
	}
}

func TestRender(t *testing.T) {
	plist := launchd{}.render(spec)
	var got []string
	for d := xml.NewDecoder(strings.NewReader(plist)); ; {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%v in\n%s", err, plist)
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Local == "string" {
			var v string
			if err := d.DecodeElement(&v, &s); err != nil {
				t.Fatal(err)
			}
			got = append(got, v)
		}
	}
	if want := []string{label, spec.Exe, "serve", "--port=8989", "--api-port=8990", "/", spec.Home, "", "1", spec.ErrLog}; strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("plist has %q, want %q", got, want)
	}
	if _, err := exec.LookPath("plutil"); err == nil {
		cmd := exec.Command("plutil", "-lint", "-")
		cmd.Stdin = strings.NewReader(plist)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("plutil: %v: %s", err, out)
		}
	}

	text := systemd{}.render(spec)
	for _, want := range []string{
		`ExecStart="/Users/a b/R&D 100%%/\"gad\"" serve --port=8989 --api-port=8990` + "\n",
		`Environment="GAD_HOME=/Users/a b/.config/gad" GAD_DB= GAD_DAEMON=1` + "\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	bad := spec
	bad.Home = "/a\nExecStartPre=/bin/evil"
	m, _ := manager(t, "linux")
	if err := m.Install(context.Background(), bad); err == nil {
		t.Error("a path with a line break was written")
	}
}

// A client machine's service runs the poller, with the PATH of the shell that installed it.
func TestRenderPoller(t *testing.T) {
	s := Spec{Exe: "/usr/local/bin/gad", Home: "/h/.config/gad", ErrLog: "/h/err", Poll: true, Path: "/h/.local/bin:/usr/bin"}
	for name, got := range map[string]string{"launchd": launchd{}.render(s), "systemd": systemd{}.render(s)} {
		if !strings.Contains(got, "poll") || strings.Contains(got, "serve --port") || strings.Contains(got, "--port=") || !strings.Contains(got, "/h/.local/bin:/usr/bin") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}

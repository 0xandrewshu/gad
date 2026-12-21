package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gad/internal/release"
	"gad/internal/release/releasetest"
)

// TestPresented: the commands about gad itself print text by default, and the same struct as JSON with --json.
func TestPresented(t *testing.T) {
	global := t.TempDir()
	writeCfg(t, filepath.Join(global, "logs", "gad.log"),
		`{"time":"2026-12-05T11:01:08.716508-08:00","level":"INFO","msg":"command done","cmd":"plans list","exit":0}`+"\n"+"not json\n")
	for _, tc := range []struct {
		args []string
		text []string // lines the text has
	}{
		{[]string{"config", "show"}, []string{"Settings:", "  db.path", "Runtime:", "  global dir:"}},
		{[]string{"config", "logs"}, []string{"2026-12-05 11:01:08 INFO  command done cmd=\"plans list\" exit=0", "not json"}},
	} {
		env, out, errb := configEnv(t, global, t.TempDir(), nil)
		if code := Run(env, tc.args); code != ExitOK {
			t.Fatalf("%v: exit %d: %s", tc.args, code, errb)
		}
		for _, want := range tc.text {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%v: no %q in\n%s", tc.args, want, out)
			}
		}
	}
	env, out, errb := configEnv(t, global, t.TempDir(), nil)
	if code := Run(env, []string{"config", "show", "--json"}); code != ExitOK || !json.Valid(out.Bytes()) {
		t.Errorf("config show --json: exit %d, %s%s", code, out, errb)
	}
}

func TestConfigInitText(t *testing.T) {
	global := t.TempDir()
	env, out, errb := configEnv(t, global, t.TempDir(), nil)
	if code := Run(env, []string{"config", "init"}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errb)
	}
	want := "Wrote " + filepath.Join(global, "config.example.toml") + "\nWrote " + filepath.Join(global, "config.toml") + "\n"
	if out.String() != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestVersionJSON(t *testing.T) {
	old := version
	t.Cleanup(func() { version = old })
	version = "v0.1.0"
	gh := releasetest.New(t)
	gh.Publish(t, "v0.2.0", []byte("#!/bin/sh\n"))
	gh.Private("acme/gad-dev")
	gh.PublishIn(t, "acme/gad-dev", "v0.3.0-rc.1", []byte("#!/bin/sh\n"))
	for _, tc := range []struct {
		name, config, token string
		want                versionInfo
	}{
		{"release channel", "", releasetest.Token, versionInfo{Channel: "release", Upgrade: &upgradeCheck{Global: "0.1.0", Latest: "0.2.0", Repo: releasetest.Repo, Available: true}}},
		{
			"rc channel", "[update]\nchannel = \"rc\"\nrc_repo = \"acme/gad-dev\"\n", releasetest.Token,
			versionInfo{Channel: "rc", From: "acme/gad-dev", Upgrade: &upgradeCheck{Global: "0.1.0", Latest: "0.3.0-rc.1", Repo: "acme/gad-dev", Available: true}},
		},
		{
			"rc channel without a token", "[update]\nchannel = \"rc\"\nrc_repo = \"acme/gad-dev\"\n", "",
			versionInfo{Channel: "rc", From: "acme/gad-dev", Upgrade: &upgradeCheck{
				Global: "0.1.0", Latest: "0.2.0", Repo: releasetest.Repo, Available: true,
				ChannelProblem: "can't list the releases of acme/gad-dev: " + release.ErrNoToken.Error(),
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir()) // no gh, whose login would be a token
			home := t.TempDir()
			if tc.config != "" {
				if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(tc.config), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			env, out, errb := configEnv(t, home, t.TempDir(), map[string]string{"GAD_GITHUB_API_URL": gh.URL, "GH_TOKEN": tc.token})
			env.Executable = func() (string, error) { return "/opt/gad", nil }
			if code := Run(env, []string{"version", "--json"}); code != ExitOK {
				t.Fatalf("exit %d: %s", code, errb)
			}
			var got versionInfo
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			want := tc.want
			want.Exe, want.Version = "/opt/gad", "0.1.0"
			if got.Exe != want.Exe || got.Version != want.Version || got.Channel != want.Channel || got.From != want.From || got.Upgrade == nil || *got.Upgrade != *want.Upgrade {
				t.Errorf("got %+v %+v, want %+v %+v", got, got.Upgrade, want, want.Upgrade)
			}
		})
	}
}

func TestWriteDaemon(t *testing.T) {
	for _, tc := range []struct {
		d    daemonStatus
		want string
	}{
		{daemonStatus{Status: daemonDown, DB: "/g/gad.db"}, "Status:        down\nDaemon:        not installed\nAPI:           -\nStarted:       -\nDatabase:      /g/gad.db\nLog:           -\nService file:  -\n"},
		{
			daemonStatus{Status: daemonUp, Installed: true, Running: true, URL: "http://127.0.0.1:8989", APIURL: "http://127.0.0.1:8990", Version: "v0.4.0", PID: 42, StartedAt: "2026-12-07T09:30:00Z"},
			"Status:        up\nDaemon:        running at http://127.0.0.1:8989 (gad v0.4.0, pid 42)\nAPI:           http://127.0.0.1:8990\nStarted:       " + time.Date(2026, 12, 7, 9, 30, 0, 0, time.UTC).Local().Format("2006-01-02 15:04:05 MST") + " (",
		},
		{daemonStatus{Status: daemonError, Installed: true, URL: "http://127.0.0.1:8989"}, "Status:        error: its page doesn't answer. See the log\nDaemon:        installed, not running, at http://127.0.0.1:8989\n"},
		{
			daemonStatus{Status: daemonError, Installed: true, URL: "http://127.0.0.1:8989", Problem: "serve: … gad db migrate. Then start it again: gad daemon restart"},
			"Status:        error: it stopped. serve: … gad db migrate. Then start it again: gad daemon restart\n",
		},
	} {
		var b strings.Builder
		if err := writeDaemon(&b, tc.d); err != nil || !strings.HasPrefix(b.String(), tc.want) {
			t.Errorf("got %q, want it to start with %q", b.String(), tc.want)
		}
	}
}

func TestLogLineEscapes(t *testing.T) {
	for _, tc := range []struct{ line, want string }{
		{`{"msg":"a\nb","cwd":"/x\ny"}`, `"a\nb" cwd="/x\ny"`},
		{`{"msg":"ok","esc":"\u001b[31mred"}`, `ok esc="\x1b[31mred"`},
	} {
		if got := logLine(tc.line); got != tc.want {
			t.Errorf("logLine(%s) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

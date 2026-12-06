package cli

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestLogged(t *testing.T) {
	t.Parallel()
	var logBuf, stderr bytes.Buffer
	env := Env{Stderr: &stderr, Logger: slog.New(slog.NewJSONHandler(&logBuf, nil))}
	args := []string{"tasks", "create", `{"title": "secret plan text"}`, "--db=x.db", "--actor", "-private-user", "--dry-run"}
	code := logged(env, args, func(e Env, a []string) int {
		fs := newFlagSet(e, "t")
		fs.String("db", "", "")
		fs.String("actor", "", "")
		fs.Bool("dry-run", false, "")
		if _, _, done := parseFlags(fs, a[2:]); done {
			t.Fatal("flags didn't parse")
		}
		_, _ = e.Stderr.Write([]byte("gad: warning: a warn"))
		_, _ = e.Stderr.Write([]byte("ing\ngad: tasks[0]: bad\nusage text\n"))
		return 1
	})
	if code != 1 || stderr.String() != "gad: warning: a warning\ngad: tasks[0]: bad\nusage text\n" {
		t.Fatalf("code %d, stderr %q", code, stderr.String())
	}
	if strings.Contains(logBuf.String(), "secret") || strings.Contains(logBuf.String(), "x.db") || strings.Contains(logBuf.String(), "private-user") {
		t.Fatalf("log holds an argument or flag value:\n%s", logBuf.String())
	}
	var lines []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, m)
	}
	want := [][2]string{{"INFO", "start"}, {"WARN", "a warning"}, {"ERROR", "tasks[0]: bad"}, {"INFO", "end"}}
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want), logBuf.String())
	}
	for i, w := range want {
		if lines[i]["level"] != w[0] || lines[i]["msg"] != w[1] {
			t.Errorf("line %d = %v, want %v", i, lines[i], w)
		}
	}
	if lines[0]["cmd"] != "tasks create" || lines[3]["exit"] != float64(1) {
		t.Errorf("start %v, end %v", lines[0], lines[3])
	}
	if f, _ := json.Marshal(lines[3]["flags"]); string(f) != `["actor","db","dry-run"]` {
		t.Errorf("flags = %s", f)
	}
}

func TestCommandNameNeverEchoesUnknownWords(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"tasks create": "tasks create", "help": "help", "": "help", "s3cret": "unknown", "tasks s3cret": "unknown", "s3cret list": "unknown",
	} {
		if got := commandName(strings.Fields(args)); got != want {
			t.Errorf("commandName(%q) = %q, want %q", args, got, want)
		}
	}
}

func TestLoggedTruncatesByCharacter(t *testing.T) {
	t.Parallel()
	var logBuf bytes.Buffer
	env := Env{Stderr: &bytes.Buffer{}, Logger: slog.New(slog.NewJSONHandler(&logBuf, nil))}
	short := strings.Repeat("é", 300) // 600 bytes, 300 characters: kept whole
	long := strings.Repeat("é", 600)  // the line, with its "gad: ", is cut at 500 characters
	logged(env, []string{"plans", "list"}, func(e Env, _ []string) int {
		_, _ = e.Stderr.Write([]byte("gad: " + short + "\ngad: " + long + "\n"))
		return 1
	})
	var msgs []string
	for _, l := range strings.Split(strings.TrimSpace(logBuf.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		if m["level"] == "ERROR" {
			msgs = append(msgs, m["msg"].(string))
		}
	}
	if len(msgs) != 2 || msgs[0] != short || msgs[1] != strings.Repeat("é", maxLogged-len("gad: "))+"…" {
		t.Fatalf("logged %q", msgs)
	}
}

func TestLoggedSkipsUnknownCommandStderr(t *testing.T) {
	t.Parallel()
	var logBuf, stderr bytes.Buffer
	env := Env{Stderr: &stderr, Logger: slog.New(slog.NewJSONHandler(&logBuf, nil))}
	logged(env, []string{"sk-s3cret", "x"}, func(e Env, a []string) int { return usageError(e, "unknown command %q", a[0]) })
	if !strings.Contains(stderr.String(), "sk-s3cret") {
		t.Fatalf("stderr lost the message: %q", stderr.String())
	}
	if strings.Contains(logBuf.String(), "s3cret") {
		t.Fatalf("log holds the typed word:\n%s", logBuf.String())
	}
}

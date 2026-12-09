package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// logLine decodes the one line in buf, and empties it.
func logLine(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var line map[string]any
	if err := json.Unmarshal(buf.Bytes(), &line); err != nil {
		t.Fatalf("want one JSON line, got %q: %v", buf, err)
	}
	buf.Reset()
	return line
}

func TestLogRequests(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	ok := New(Config{Store: newStore(t), UI: builtUI, Log: log})
	broken := New(Config{Store: brokenStore{}, UI: builtUI, Log: log})
	for _, tc := range []struct {
		name         string
		h            http.Handler
		method, url  string
		host, level  string
		status       int
		sentBodyText string
	}{
		{name: "page", h: ok, method: "GET", url: "/", host: "localhost", level: "INFO", status: 200},
		{name: "query", h: ok, method: "GET", url: "/api/plans?a=b%20c", host: "localhost", level: "INFO", status: 200},
		{name: "not found", h: ok, method: "GET", url: "/api/nope", host: "localhost", level: "INFO", status: 404},
		{name: "refused host", h: ok, method: "GET", url: "/", host: "evil.example", level: "INFO", status: 403},
		{name: "failed", h: broken, method: "GET", url: "/api/plans", host: "localhost", level: "ERROR", status: 500},
		{name: "body", h: ok, method: "POST", url: "/api/plans/p/questions/D1/answer", host: "localhost", level: "INFO", status: 400, sentBodyText: "hunter2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.url, strings.NewReader(`{"answer": "`+tc.sentBodyText+`"}`))
			r.Host = tc.host
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("User-Agent", "test-agent")
			r.Header.Set("Referer", "http://localhost/from")
			r.Header.Set("Cookie", "session=sekrit")
			w := httptest.NewRecorder()
			tc.h.ServeHTTP(w, r)
			if s := buf.String(); strings.Contains(s, "sekrit") || strings.Contains(s, "hunter2") {
				t.Errorf("logged a body or a cookie: %s", s)
			}
			line := logLine(t, &buf)
			if w.Code != tc.status {
				t.Errorf("sent %d, want %d", w.Code, tc.status)
			}
			for k, want := range map[string]any{
				"msg": "Request received", "level": tc.level, "method": tc.method, "url": tc.url, "host": tc.host,
				"remote_addr": r.RemoteAddr, "proto": "HTTP/1.1", "status": float64(w.Code),
				"bytes": float64(w.Body.Len()), "user_agent": "test-agent", "referer": "http://localhost/from",
			} {
				if line[k] != want {
					t.Errorf("%s: %v, want %v", k, line[k], want)
				}
			}
			if id, _ := line["request_id"].(string); id == "" || id != w.Header().Get("X-Request-Id") {
				t.Errorf("request_id %q, but the header has %q", id, w.Header().Get("X-Request-Id"))
			}
			if _, ok := line["duration_ms"].(float64); !ok {
				t.Errorf("duration_ms: %v", line["duration_ms"])
			}
		})
	}
}

// TestLogRequestsVersion: the checks an open page makes every 2 seconds are logged only when they fail.
func TestLogRequestsVersion(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	if w := request(New(Config{Store: newStore(t), UI: builtUI, Log: log}), "GET", "/api/version", "localhost"); w.Code != http.StatusOK || buf.Len() > 0 {
		t.Errorf("%d, logged %q", w.Code, &buf)
	}
	request(New(Config{Store: brokenStore{}, UI: builtUI, Log: log}), "GET", "/api/version", "localhost")
	if line := logLine(t, &buf); line["status"] != float64(http.StatusInternalServerError) {
		t.Errorf("a failed check: %v", line)
	}
}

// TestLogRequestsAgents: an open page's checks on a plan's agents are logged at debug, unless they fail.
func TestLogRequestsAgents(t *testing.T) {
	f := newAgentFixture(t)
	var buf bytes.Buffer
	h := New(Config{Store: f.st, UI: builtUI, Agents: f.agents, Log: slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))})
	for _, tc := range []struct{ method, plan, level string }{
		{"GET", "demo", "DEBUG"}, {"GET", "nope", "INFO"}, {"DELETE", "demo", "INFO"},
	} {
		request(h, tc.method, "/api/plans/"+tc.plan+"/agent", "localhost")
		if line := logLine(t, &buf); line["level"] != tc.level {
			t.Errorf("%s %s: %v, want %s", tc.method, tc.plan, line["level"], tc.level)
		}
	}
}

// TestLogRequestsPanic: a handler that panics is logged as an error, and the panic goes on to net/http.
func TestLogRequestsPanic(t *testing.T) {
	var buf bytes.Buffer
	h := logRequests(slog.New(slog.NewJSONHandler(&buf, nil)), nil, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		request(h, "GET", "/", "localhost")
	}()
	if line := logLine(t, &buf); line["level"] != "ERROR" || line["status"] != float64(0) {
		t.Errorf("got %v", line)
	}
}

func TestLogRequestsClips(t *testing.T) {
	var buf bytes.Buffer
	h := New(Config{Store: newStore(t), UI: builtUI, Log: slog.New(slog.NewJSONHandler(&buf, nil))})
	request(h, "GET", "/?"+strings.Repeat("x", 10*maxLogged), "localhost")
	if url, _ := logLine(t, &buf)["url"].(string); len(url) != maxLogged+len("…") {
		t.Errorf("logged a URL of %d bytes", len(url))
	}
}

// TestLogRequestsPoll: a daemon's poll that works goes to the poll log when there is one, and at debug in the main log
// when there isn't. One that fails is in the main log either way.
func TestLogRequestsPoll(t *testing.T) {
	f := newAgentFixture(t)
	for _, withPoll := range []bool{true, false} {
		var main, polls bytes.Buffer
		c := Config{Store: f.st, UI: builtUI, Agents: f.agents, Log: slog.New(slog.NewJSONHandler(&main, &slog.HandlerOptions{Level: slog.LevelDebug}))}
		if withPoll {
			c.PollLog = slog.New(slog.NewJSONHandler(&polls, nil))
		}
		h := New(c)
		token := join(t, f.st, "01a24ead-0000-7000-8000-00000000000a"+map[bool]string{true: "", false: ""}[withPoll], "laptop")
		r := httptest.NewRequest(http.MethodPost, "http://localhost"+PollPath, strings.NewReader(`{"running": [], "free": 2}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(ProtocolHeader, "1")
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(httptest.NewRecorder(), r)
		switch {
		case withPoll && (main.Len() != 0 || !strings.Contains(polls.String(), PollPath)):
			t.Errorf("with a poll log: main %q, polls %q", main.String(), polls.String())
		case !withPoll && !strings.Contains(main.String(), `"level":"DEBUG"`):
			t.Errorf("without one: %q", main.String())
		}
	}
}

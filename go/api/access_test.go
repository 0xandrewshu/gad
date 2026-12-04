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
		{name: "body", h: ok, method: "POST", url: "/api/plans/p/tasks/D1/answer", host: "localhost", level: "INFO", status: 400, sentBodyText: "hunter2"},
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
				"msg": "request", "level": tc.level, "method": tc.method, "url": tc.url, "host": tc.host,
				"remote_addr": r.RemoteAddr, "proto": "HTTP/1.1", "status": float64(w.Code),
				"bytes": float64(w.Body.Len()), "user_agent": "test-agent", "referer": "http://localhost/from",
			} {
				if line[k] != want {
					t.Errorf("%s: %v, want %v", k, line[k], want)
				}
			}
			if _, ok := line["duration_ms"].(float64); !ok {
				t.Errorf("duration_ms: %v", line["duration_ms"])
			}
		})
	}
}

// TestLogRequestsPanic: a handler that panics is logged as an error, and the panic goes on to net/http.
func TestLogRequestsPanic(t *testing.T) {
	var buf bytes.Buffer
	h := logRequests(slog.New(slog.NewJSONHandler(&buf, nil)), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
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

package api

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// maxLogged caps, in bytes, each value a client chose: a header can be up to 1 MB.
const maxLogged = 2048

// logRequests writes a "Request received" line to log for each request, with what a load balancer's access
// log holds. It never logs a request or response body, cookies or other headers. A 5xx, or a handler
// that panicked, is logged at error, and everything else at info. An open page's checks for changes
// (versionPath) are logged only when they fail, and those on its agents, and each daemon's poll (every 5 seconds),
// only at debug, or in pollLog when there is one: they would fill the log.
//
// Each request gets an ID, which is also in its X-Request-Id response header and in the lines of the
// agents it starts (requestID).
func logRequests(log, pollLog *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		id := strings.ToLower(rand.Text()[:10]) // short, to read and search for: it only has to differ within a log
		w.Header().Set("X-Request-Id", id)
		r = r.WithContext(context.WithValue(r.Context(), requestKey{}, id))
		finished := false
		// Deferred, so a handler that panics is logged too; net/http recovers the panic.
		defer func() {
			if finished && rec.status == 0 {
				rec.status = http.StatusOK // what net/http sends when a handler writes nothing
			}
			if r.URL.Path == versionPath && rec.status == http.StatusOK {
				return
			}
			level := slog.LevelInfo
			if !finished || rec.status >= http.StatusInternalServerError {
				level = slog.LevelError
			} else if rec.status == http.StatusOK && (r.Pattern == agentsPattern || r.Pattern == requestAgentPattern || r.Pattern == blockersWorkPattern || r.Pattern == logsPattern || isPoll(r)) {
				level = slog.LevelDebug
			}
			out := log
			if finished && rec.status == http.StatusOK && isPoll(r) && pollLog != nil { // a poll that panicked stays an error in the main log
				out, level = pollLog, slog.LevelInfo // its own file, which rotates every few hours (logx.OpenWindow)
			}
			out.Log(r.Context(), level, "Request received",
				"request_id", id,
				"method", clip(r.Method),
				"url", clip(r.RequestURI),
				"proto", r.Proto,
				"host", clip(r.Host),
				"remote_addr", r.RemoteAddr,
				"status", rec.status, // 0: it panicked before sending a response
				"bytes", rec.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
				"user_agent", clip(r.UserAgent()),
				"referer", clip(r.Referer()),
			)
		}()
		next.ServeHTTP(rec, r)
		finished = true
	})
}

// LogRequests logs each request to next as the API does its own, for the page's port.
func LogRequests(log *slog.Logger, next http.Handler) http.Handler {
	return logRequests(log, nil, next)
}

type requestKey struct{}

// requestID is the ID that logRequests gave the request; "" when requests aren't logged.
func requestID(ctx context.Context) string {
	id, _ := ctx.Value(requestKey{}).(string)
	return id
}

func clip(s string) string {
	if len(s) > maxLogged {
		return s[:maxLogged] + "…"
	}
	return s
}

// recorder notes the status and the size of the body a handler sends.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(status int) {
	if r.status == 0 && status >= http.StatusOK { // a 1xx comes before the real status
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

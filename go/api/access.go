package api

import (
	"log/slog"
	"net/http"
	"time"
)

// maxLogged caps, in bytes, each value a client chose: a header can be up to 1 MB.
const maxLogged = 2048

// logRequests writes a "request" line to log for each request, with what a load balancer's access
// log holds. It never logs a request or response body, cookies or other headers. A 5xx, or a handler
// that panicked, is logged at error, and everything else at info.
func logRequests(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		finished := false
		// Deferred, so a handler that panics is logged too; net/http recovers the panic.
		defer func() {
			if finished && rec.status == 0 {
				rec.status = http.StatusOK // what net/http sends when a handler writes nothing
			}
			level := slog.LevelInfo
			if !finished || rec.status >= http.StatusInternalServerError {
				level = slog.LevelError
			}
			log.Log(r.Context(), level, "request",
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

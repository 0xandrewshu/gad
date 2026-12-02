// Package api is the HTTP server behind `gad serve`: a JSON API over the plan database, and the
// web page that uses it. It never imports cli.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"gad/internal/plan"
)

// Store is what the API reads. *store.Store is one.
type Store interface {
	List(ctx context.Context) ([]plan.StoredPlan, error)
}

// Config is what a server needs.
type Config struct {
	Store     Store
	StaleDays int              // a plan unchanged for this many days is stale, as in `gad plans list`
	Now       func() time.Time // the clock for that; nil means time.Now
	UI        fs.FS            // the built web page; nil means the one embedded in this binary
}

// New returns the handler for the API and the web page.
func New(c Config) http.Handler {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.UI == nil {
		c.UI = embeddedUI()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/plans", c.listPlans)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such API route")
	})
	mux.Handle("/", uiHandler(c.UI))
	return localOnly(mux)
}

// localOnly refuses a request whose Host isn't this machine. Listening on 127.0.0.1 isn't enough:
// a website can point its own domain name there (DNS rebinding) and read plans from the browser.
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && !strings.EqualFold(host, "localhost") {
			writeError(w, http.StatusForbidden, "gad serve only answers on localhost and 127.0.0.1")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// listPlans is GET /api/plans: the document `gad plans list` prints.
func (c Config) listPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := c.Store.List(r.Context())
	if err == nil {
		err = plan.MarkStale(plans, c.Now(), c.StaleDays)
	}
	var body bytes.Buffer
	if err == nil {
		err = plan.EncodeList(&body, plan.List{Plans: plans})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, &body)
}

// writeError sends {"error": msg}.
func writeError(w http.ResponseWriter, status int, msg string) {
	var body bytes.Buffer
	_ = json.NewEncoder(&body).Encode(map[string]string{"error": msg}) // a map of strings always encodes
	writeJSON(w, status, &body)
}

func writeJSON(w http.ResponseWriter, status int, body io.Reader) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.Copy(w, body) // the client went away: nobody is left to tell
}

// Package api is the HTTP server behind `gad serve`: a JSON API over the plan database, and the
// web page that uses it. It never imports cli.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Store is what the API reads and writes. *store.Store is one.
type Store interface {
	List(ctx context.Context) ([]plan.StoredPlan, error)
	LoadUpdated(ctx context.Context, slug string) (plan.Document, map[string]string, error)
	View(ctx context.Context, fn func(*store.Tx) error) error
	Update(ctx context.Context, fn func(*store.Tx) error) error
}

// Config is what a server needs.
type Config struct {
	Store     Store
	StaleDays int              // a plan unchanged for this many days is stale, as in `gad plans list`
	Now       func() time.Time // the clock for that; nil means time.Now
	UI        fs.FS            // the built web page; nil means the one embedded in this binary
	Files     Files            // the checkout to read plans' files from
	Agents    *Agents          // the agents the page can start; nil starts none
	User      plan.Comment     // who the page's comments are from, and where: only the fields that say that
	Version   string           // this gad's, so that an open page can tell when it's another one
	Log       *slog.Logger     // gets a line for each request; nil logs none
}

// New returns the handler for the API and the web page.
func New(c Config) http.Handler {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.UI == nil {
		c.UI = embeddedUI()
	}
	if c.User.Actor == "" {
		c.User.Actor = "user"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+versionPath, func(w http.ResponseWriter, _ *http.Request) {
		writeValue(w, http.StatusOK, map[string]any{"version": c.Version, "pid": os.Getpid()}) // pid: gad daemon checks that it's the service's
	})
	mux.HandleFunc("GET /api/plans", c.listPlans)
	mux.HandleFunc("GET /api/plans/{slug}", c.getPlan)
	mux.HandleFunc("GET /api/plans/{slug}/artifacts/{artifact}", c.getArtifact)
	mux.HandleFunc("GET /api/plans/{slug}/artifacts/{artifact}/raw", c.rawArtifact)
	mux.HandleFunc("POST /api/plans/{slug}/tasks/{number}/answer", c.answerDecision)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/outcome", c.clearBlocker)
	mux.HandleFunc("POST /api/plans/{slug}/blockers/{id}/request", c.requestAgent)
	mux.HandleFunc("GET /api/plans/{slug}/agent", c.getAgents)
	mux.HandleFunc("POST /api/plans/{slug}/agent", c.startAgents)
	mux.HandleFunc("DELETE /api/plans/{slug}/agent", c.stopAgents)
	mux.HandleFunc("DELETE /api/plans/{slug}/agent/{number}", c.stopAgents)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "no such API route")
	})
	mux.Handle("/", uiHandler(c.UI))
	h := localOnly(sameSite(mux))
	if c.Log != nil {
		quiet, logs := h, logRequests(c.Log, h) // outermost, so refused requests are logged too
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == versionPath {
				quiet.ServeHTTP(w, r)
				return
			}
			logs.ServeHTTP(w, r)
		})
	}
	return h
}

// versionPath is asked every few seconds by each open page, so it isn't logged.
const versionPath = "/api/version"

// sameSite refuses a write that another website's page sends. The server has no login, and a browser
// lets any site post to localhost. A browser says where a request is from; a program such as curl
// doesn't, and is let through.
func sameSite(next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "gad serve only takes changes from its own page")
	}))
	return p.Handler(next)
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

// getPlan is GET /api/plans/{slug}: the plan rendered for the web page (mdplan.Page).
func (c Config) getPlan(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	origin, err := c.origin(r.Context(), slug)
	var page Page
	if err == nil {
		err = c.Store.View(r.Context(), func(tx *store.Tx) error {
			var doc plan.Document
			var p mdplan.Page
			doc, p, err = c.loadPage(r.Context(), tx, slug, origin)
			page = Page{p, c.Agents.page(doc, origin)}
			return err
		})
	}
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("no plan %q", slug))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeValue(w, http.StatusOK, page)
}

// Page is a plan as the web page gets it: the plan, and the agents the page has started on it.
type Page struct {
	mdplan.Page
	Agent PageAgent `json:"agent"`
}

// origin is a stored plan's header, which has the repo, branch and checkout it was first stored from. It's
// empty when there's no such plan.
func (c Config) origin(ctx context.Context, slug string) (plan.StoredPlan, error) {
	plans, err := c.Store.List(ctx)
	if err != nil {
		return plan.StoredPlan{}, err
	}
	if i := slices.IndexFunc(plans, func(p plan.StoredPlan) bool { return p.Slug == slug }); i >= 0 {
		return plans[i], nil
	}
	return plan.StoredPlan{}, nil
}

// loadPage loads a plan and renders it for the web page, as both are at one moment.
func (c Config) loadPage(ctx context.Context, tx *store.Tx, slug string, origin plan.StoredPlan) (plan.Document, mdplan.Page, error) {
	doc, updated, err := tx.LoadUpdated(ctx, slug)
	if err != nil {
		return doc, mdplan.Page{}, err
	}
	comments, err := tx.Comments(ctx, doc.Plan.ID)
	if err != nil {
		return doc, mdplan.Page{}, err
	}
	page, err := mdplan.NewPage(doc, updated, comments, func(a plan.Artifact) bool { return c.Files.has(origin, a) })
	return doc, page, err
}

// writeError sends {"error": msg}.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeValue(w, status, map[string]string{"error": msg})
}

// writeValue sends v, which is made of strings, slices and structs, so it always encodes.
func writeValue(w http.ResponseWriter, status int, v any) {
	var body bytes.Buffer
	_ = json.NewEncoder(&body).Encode(v)
	writeJSON(w, status, &body)
}

func writeJSON(w http.ResponseWriter, status int, body io.Reader) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.Copy(w, body) // the client went away: nobody is left to tell
}

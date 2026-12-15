// Package web is gad serve's page port: the built web page (ui/), and /config.json, which tells it where the API is. It
// has none of the API, and imports neither the API (gad/api) nor the database.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"

	"gad/internal/hostcheck"
	"gad/internal/plan"
)

// dist is ui/'s build output (`make ui`). Only .gitkeep is committed, so that gad builds without
// Node; "all:" embeds that dotfile, since an embed pattern must match something.
//
//go:embed all:dist
var dist embed.FS

func embedded() fs.FS {
	ui, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // only for an invalid path, and "dist" is valid
	}
	return ui
}

// Config is what the page port needs.
type Config struct {
	UI      fs.FS    // the built web page; nil means the one embedded in this binary
	APIPort int      // the API's port, at the page's host name
	Hosts   []string // the names it answers to besides localhost and 127.0.0.1 (serve.hosts), lowercase
}

// New returns the handler for the page's port.
func New(c Config) http.Handler {
	if c.UI == nil {
		c.UI = embedded()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /config.json", c.config)
	noAPI := func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("this port has only the page: the API is on port %d (serve.api_port)", c.APIPort)})
	}
	mux.HandleFunc("/api", noAPI)
	mux.HandleFunc("/api/", noAPI)
	// A machine, or a proxy for one, that still points here: its poller drops a reply that's refused, and keeps one the
	// server can't take now, to send once it reaches the API.
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": fmt.Sprintf("this port has only the page: point this machine at the API, on port %d (serve.api_port)", c.APIPort)})
	})
	mux.Handle("/", c.page())
	return hostcheck.Only(c.Hosts, undotted(mux))
}

// undotted sends a page opened at "localhost." to "localhost": the API names only the undotted address as the page's, so a
// dotted one couldn't read its answers.
func undotted(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil {
			host, port = r.Host, ""
		}
		if !strings.HasSuffix(host, ".") {
			next.ServeHTTP(w, r)
			return
		}
		to := *r.URL
		to.Host = hostcheck.Name(r) // one that hostcheck.Only let through
		if port != "" {
			to.Host = net.JoinHostPort(to.Host, port)
		}
		http.Redirect(w, r, to.String(), http.StatusFound) //nolint:gosec // its host is one hostcheck.Only allows, without the dot
	})
}

// config is GET /config.json, which the page reads before it calls gad: {"api_port": …}.
func (c Config) config(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // another gad serve here may have another port
	writeJSON(w, http.StatusOK, struct {
		APIPort int `json:"api_port"`
	}{c.APIPort})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // strings and numbers encode, and a client that went away can't be told
}

const noUI = `This gad was built without its web page. The API works, on port %d: /api/plans

To build both, in a checkout of the gad repo (this needs Node):

  make ui gad
`

// policy lets the page load only what gad sends: from the address it's on, and from the API's port at the same host
// name. A plan's text can't run scripts as it is (mdplan.NewPage); this is the backstop, and it keeps a plan's images
// from calling other sites.
func policy(host string, apiPort int) string {
	api := "http://" + net.JoinHostPort(host, strconv.Itoa(apiPort))
	return "default-src 'self'; connect-src 'self' " + api + "; img-src 'self' data: " + api + "; frame-src 'self' " + api +
		"; base-uri 'none'; frame-ancestors 'none'"
}

// page serves the built web page, or says how to build it when c.UI has none. A plan's own address,
// /plans/{slug}, a file's, /plans/{slug}/{artifact}, /blockers and the Admin page's tabs are the same page: its script
// reads the address. /inbox, /activity, /machines and /server are where pages were, and the script sends them on.
// cached serves the built page's files and says how long a browser may keep them. Embedded files have no modification
// time, so without this every page load downloads them again.
func cached(ui fs.FS) http.Handler {
	files := http.FileServerFS(ui)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/")
		if _, err := fs.Stat(ui, name); err == nil {
			switch {
			case strings.HasPrefix(name, "assets/"): // Vite names each after its contents
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			case strings.HasPrefix(name, "fonts/"): // names that stay: a day
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
		}
		files.ServeHTTP(w, r)
	})
}

func (c Config) page() http.Handler {
	if _, err := fs.Stat(c.UI, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprintf(w, noUI, c.APIPort) // the client went away: nobody is left to tell
		})
	}
	index := func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, c.UI, "index.html")
	}
	mux := http.NewServeMux()
	mux.Handle("/", cached(c.UI))
	for _, p := range []string{"/blockers", "/inbox", "/admin", "/admin/activity", "/admin/machines", "/admin/runtime", "/admin/configs", "/admin/logs", "/activity", "/machines", "/server", "/requests", "/requests/{number}", "/requests/{number}/blockers", "/plans/{slug}"} {
		mux.HandleFunc(p, index)
	}
	mux.HandleFunc("/plans/{slug}/{artifact}", func(w http.ResponseWriter, r *http.Request) {
		if !plan.ValidArtifactSlug(r.PathValue("artifact")) {
			http.NotFound(w, r)
			return
		}
		index(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy(hostcheck.Name(r), c.APIPort))
		mux.ServeHTTP(w, r)
	})
}

package api

import (
	"embed"
	"io"
	"io/fs"
	"net/http"

	"gad/internal/plan"
)

// dist is ui/'s build output (`make ui`). Only .gitkeep is committed, so that gad builds without
// Node; "all:" embeds that dotfile, since an embed pattern must match something.
//
//go:embed all:dist
var dist embed.FS

func embeddedUI() fs.FS {
	ui, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // only for an invalid path, and "dist" is valid
	}
	return ui
}

const noUI = `This gad was built without its web page. The API works: /api/plans

To build both, in a checkout of the gad repo (this needs Node):

  make ui gad
`

// pagePolicy lets the page load only what this server sends. A plan's text can't run scripts as it
// is (mdplan.NewPage); this is the backstop, and it keeps a plan's images from calling other sites.
const pagePolicy = "default-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'"

// uiHandler serves the built web page, or says how to build it when ui has none. A plan's own
// address, /plans/{slug}, a file's, /plans/{slug}/{artifact}, /activity, /inbox and /server are the same page: its script
// reads the address.
func uiHandler(ui fs.FS) http.Handler {
	if _, err := fs.Stat(ui, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, noUI) // the client went away: nobody is left to tell
		})
	}
	mux := http.NewServeMux()
	mux.Handle("/", http.FileServerFS(ui))
	for _, page := range []string{"/activity", "/inbox", "/machines", "/server", "/requests", "/requests/{number}", "/requests/{number}/blockers"} {
		mux.HandleFunc(page, func(w http.ResponseWriter, r *http.Request) {
			http.ServeFileFS(w, r, ui, "index.html")
		})
	}
	mux.HandleFunc("/plans/{slug}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, ui, "index.html")
	})
	mux.HandleFunc("/plans/{slug}/{artifact}", func(w http.ResponseWriter, r *http.Request) {
		if !plan.ValidArtifactSlug(r.PathValue("artifact")) {
			http.NotFound(w, r)
			return
		}
		http.ServeFileFS(w, r, ui, "index.html")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", pagePolicy)
		mux.ServeHTTP(w, r)
	})
}

package api

import (
	"embed"
	"io"
	"io/fs"
	"net/http"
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

// uiHandler serves the built web page, or says how to build it when ui has none.
func uiHandler(ui fs.FS) http.Handler {
	if _, err := fs.Stat(ui, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, noUI) // the client went away: nobody is left to tell
		})
	}
	return http.FileServerFS(ui)
}

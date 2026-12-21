package api

import (
	"net/http"
	"time"

	"gad/internal/store"
)

// Listeners is GET /api/listeners: the sessions that wait for what the page queues (gad inbox wait), for the page's
// indicator. ?repo= (repeatable) limits it to those repos; with none it is every repo's.
type Listeners struct {
	Now       string           `json:"now"` // the server's clock, so the page needn't trust its own
	FreshSecs int              `json:"fresh_seconds"`
	Listeners []store.Listener `json:"listeners"`
}

func (c Config) getListeners(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	var out []store.Listener
	err := c.Store.View(r.Context(), func(tx *store.Tx) (err error) {
		out, err = tx.Listeners(r.Context(), r.Form["repo"], c.now())
		return err
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if out == nil {
		out = []store.Listener{}
	}
	writeValue(w, http.StatusOK, Listeners{Now: c.now().UTC().Format(time.RFC3339Nano), FreshSecs: int(store.ListenerFresh.Seconds()), Listeners: out})
}

func (c Config) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

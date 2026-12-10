package api

import (
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// The page is on a port of its own (gad/web), so a browser makes its calls to this one across origins. They need no
// token, unlike those of gad on another machine, so whoever reaches this port can act as the user.

// machinePrefix starts the routes that gad on another machine calls.
const machinePrefix = "/api/v1/"

// PageOrigins are the addresses a browser has the page at, when it's on port: this machine's names and hosts
// (serve.hosts). A browser leaves port 80 out of an origin.
func PageOrigins(port int, hosts []string) []string {
	var origins []string
	for _, h := range append([]string{"127.0.0.1", "localhost"}, hosts...) {
		if port != 80 {
			h = net.JoinHostPort(h, strconv.Itoa(port))
		}
		origins = append(origins, "http://"+h)
	}
	return origins
}

// pageCORS lets the page, at one of origins, call this port from its own: a browser hides an answer from another port,
// and asks before it sends a change, unless the answer names the page's address. No other address is named, so another
// website, another server on this machine and a plan's sandboxed file ("null") can't read anything. /api/v1 is gad's,
// not the page's.
func pageCORS(origins []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		if !slices.Contains(origins, origin) || strings.HasPrefix(r.URL.Path, machinePrefix) {
			next.ServeHTTP(w, r)
			return
		}
		h.Set("Access-Control-Allow-Origin", origin)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

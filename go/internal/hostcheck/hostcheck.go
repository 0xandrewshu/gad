// Package hostcheck refuses a request that wasn't made to this machine's name. Both of gad serve's ports use it.
package hostcheck

import (
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
)

// Only refuses a request whose Host isn't this machine, or one of hosts (serve.hosts). Listening on 127.0.0.1 isn't
// enough: a website can point its own domain name there (DNS rebinding) and read plans from the browser. A listed name
// is one the user gave a proxy in front of gad, such as a TLS reverse proxy, which passes it on.
func Only(hosts []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := Name(r)
		if host != "127.0.0.1" && host != "localhost" && !slices.Contains(hosts, host) {
			msg := "gad serve only answers on localhost and 127.0.0.1"
			if len(hosts) > 0 {
				msg += ", and " + strings.Join(hosts, ", ")
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			// A map of strings always encodes, and a client that went away can't be told.
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg + " (serve.hosts in the global config)"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Name is the request's Host, lowercase, without a port or a trailing dot.
func Name(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

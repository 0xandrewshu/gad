package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// TestMachineRoutesNeedTokens: gad's routes need a machine's token, also by a path that isn't clean, which the mux sends
// on to the clean one rather than answering.
func TestMachineRoutesNeedTokens(t *testing.T) {
	h := New(Config{Store: newStore(t)})
	for path, want := range map[string]int{
		"/api/v1/plans/demo":      http.StatusUnauthorized,
		"/api/v1/../plans":        http.StatusUnauthorized,
		"//api/v1/plans/demo":     http.StatusTemporaryRedirect,
		"/api/x/../v1/plans/demo": http.StatusTemporaryRedirect,
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil)
		r.URL.Path = path
		r.Header.Set(ProtocolHeader, "1") // without it a call is refused before its token is looked at
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d, want %d", path, w.Code, want)
		}
	}
}

// TestPageCallsAPIPort: the API port takes the page's calls from the page's addresses, and from no other.
func TestPageCallsAPIPort(t *testing.T) {
	origins := PageOrigins(8989, []string{"box.example"})
	h := New(Config{Store: newStore(t), PageOrigins: origins})
	call := func(method, path, origin string, header ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "http://127.0.0.1:8990"+path, strings.NewReader("{}"))
		if origin != "" {
			r.Header.Set("Origin", origin)
			r.Header.Set("Sec-Fetch-Site", "same-site") // what a browser says of another port
		}
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		h.ServeHTTP(w, r)
		return w
	}
	refused := func(w *httptest.ResponseRecorder) bool {
		return w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "from its own page")
	}
	for _, o := range []string{"http://127.0.0.1:8989", "http://localhost:8989", "http://box.example:8989"} {
		if w := call(http.MethodPost, "/api/undo", o); refused(w) || w.Header().Get("Access-Control-Allow-Origin") != o {
			t.Errorf("change from %s: %d %s, headers %v", o, w.Code, w.Body, w.Header())
		}
		w := call(http.MethodOptions, "/api/plans/demo/agent/1", o, "Access-Control-Request-Method", "DELETE")
		if w.Code != http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != o || !strings.Contains(w.Header().Get("Access-Control-Allow-Methods"), "DELETE") {
			t.Errorf("preflight from %s: %d, headers %v", o, w.Code, w.Header())
		}
	}
	for _, o := range []string{"https://evil.example", "http://127.0.0.1:3000", "http://127.0.0.1", "https://127.0.0.1:8989", "http://box.example", "null"} {
		if w := call(http.MethodPost, "/api/undo", o); !refused(w) || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("change from %s: %d %s, headers %v", o, w.Code, w.Body, w.Header())
		}
		if w := call(http.MethodGet, "/api/plans", o); w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("read from %s is let through to the browser: %v", o, w.Header())
		}
		w := call(http.MethodOptions, "/api/undo", o, "Access-Control-Request-Method", "POST")
		if w.Code == http.StatusNoContent || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("preflight from %s: %d, headers %v", o, w.Code, w.Header())
		}
	}
	// gad's own calls still need a machine's token, from the page's address too.
	for _, o := range []string{"", "http://127.0.0.1:8989"} {
		w := call(http.MethodGet, "/api/v1/plans/demo", o, ProtocolHeader, "1")
		if w.Code != http.StatusUnauthorized || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("/api/v1 from %q: %d, headers %v", o, w.Code, w.Header())
		}
	}
}

func TestPageOrigins(t *testing.T) {
	want := []string{"http://127.0.0.1", "http://localhost"}
	if got := PageOrigins(80, nil); !slices.Equal(got, want) {
		t.Errorf("on port 80: %v, want %v", got, want)
	}
}

// TestRawPolicyFraming: the page frames a plan's file from the API port, and no other address may.
func TestRawPolicyFraming(t *testing.T) {
	for want, origins := range map[string][]string{
		"frame-ancestors 'self'": nil,
		"frame-ancestors 'self' http://127.0.0.1:8989 http://localhost:8989": PageOrigins(8989, nil),
	} {
		if got := rawPolicyFor(origins); !strings.HasSuffix(got, "; "+want) {
			t.Errorf("%v: %q, want it to end %q", origins, got, want)
		}
	}
}

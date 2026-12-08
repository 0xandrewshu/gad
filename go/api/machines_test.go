package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"gad/internal/ops"
	"gad/internal/store"
)

// TestServeHosts: a name in serve.hosts is answered, whatever its case, port or trailing dot; others still aren't
func TestServeHosts(t *testing.T) {
	h := New(Config{Store: newStore(t), UI: builtUI, Hosts: []string{"box.example.com"}})
	for host, want := range map[string]int{
		"box.example.com":      http.StatusOK,
		"BOX.example.com:443":  http.StatusOK,
		"box.example.com.":     http.StatusOK,
		"localhost":            http.StatusOK,
		"evil.example":         http.StatusForbidden,
		"box.example.com.evil": http.StatusForbidden,
		"x.box.example.com":    http.StatusForbidden,
	} {
		if got := request(h, "GET", "/api/plans", host).Code; got != want {
			t.Errorf("Host %q: %d, want %d", host, got, want)
		}
	}
}

// join makes an invite and joins machine id with it, returning its token.
func join(t *testing.T, st *store.Store, id, host string) string {
	t.Helper()
	code, err := store.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	token, err := store.NewMachineToken()
	if err != nil {
		t.Fatal(err)
	}
	err = st.Update(context.Background(), func(tx *store.Tx) error {
		if err := tx.AddInvite(context.Background(), store.HashSecret(code), time.Now().Add(time.Hour)); err != nil {
			return err
		}
		_, err := tx.JoinMachine(context.Background(), store.Join{
			CodeHash: store.HashSecret(code), MachineID: id, Host: host, TokenHash: store.HashSecret(token),
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// TestMachineToken: a /api/v1 call needs a machine's token, and the server takes the machine from it. An unknown
// token, an old one replaced by a join again, and a revoked machine's are refused; the page's routes need none.
func TestMachineToken(t *testing.T) {
	st := newStore(t)
	var logged bytes.Buffer
	h := New(Config{Store: st, UI: builtUI, Hosts: []string{"box.example.com"}, Log: slog.New(slog.NewJSONHandler(&logged, nil))})
	const id = "01a24ead-0000-7000-8000-00000000000a"
	old := join(t, st, id, "laptop.local")
	token := join(t, st, id, "laptop.local") // lost the first: joined again

	call := func(token, host string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", mePath, nil)
		r.Host, r.RemoteAddr = host, "127.0.0.1:5555"
		r.Header.Set(ProtocolHeader, strconv.Itoa(Protocol))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for name, c := range map[string]struct {
		token string
		code  int
		want  string
	}{
		"none":     {"", http.StatusUnauthorized, "gad machines join"},
		"unknown":  {"gad_nope", http.StatusUnauthorized, "doesn't know the token"},
		"replaced": {old, http.StatusUnauthorized, "doesn't know the token"},
		"good":     {token, http.StatusOK, `"slug":"laptop"`},
	} {
		if w := call(c.token, "localhost"); w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	// A call that doesn't say its protocol is refused, token or not.
	if w := call(token, "localhost", ProtocolHeader, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), ProtocolHeader) {
		t.Errorf("no protocol: %d %s", w.Code, w.Body)
	}

	// Through the proxy: what it says is logged beside the machine.
	if w := call(token, "box.example.com", "X-Forwarded-For", "192.0.2.7"); w.Code != http.StatusOK {
		t.Fatalf("through the proxy: %d %s", w.Code, w.Body)
	}
	if s := logged.String(); !strings.Contains(s, `"forwarded_for":"192.0.2.7"`) ||
		!strings.Contains(s, `"machine":"`+id+`"`) {
		t.Errorf("log: %s", s)
	}

	if _, err := st.DB().Exec("UPDATE machines SET revoked_at = '2026-12-07T00:00:00Z' WHERE id = ?", id); err != nil {
		t.Fatal(err)
	}
	if w := call(token, "localhost"); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "machine laptop ("+id+") was revoked") {
		t.Errorf("revoked: %d %s", w.Code, w.Body)
	}
	if got := request(h, "GET", "/api/plans", "localhost").Code; got != http.StatusOK {
		t.Errorf("the page's routes: %d", got)
	}
}

// TestCheckProtocol: a client and a server talk when the server answers the client's protocol; else the message says
// which side to update.
func TestCheckProtocol(t *testing.T) {
	for name, c := range map[string]struct {
		protocols []int
		want      string // in the error; "" for none
	}{
		"same":                   {[]int{Protocol}, ""},
		"newer server, keeps it": {[]int{Protocol, Protocol + 1}, ""},
		"before protocols":       {nil, "update gad on the server first"},
		"older server":           {[]int{Protocol - 1}, "update gad on the server first"},
		"newer server, dropped":  {[]int{Protocol + 1}, "update gad here"},
	} {
		err := CheckProtocol(VersionInfo{Version: "0.7.0", Protocols: c.protocols})
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
	w := request(New(Config{Store: newStore(t), UI: builtUI}), "GET", "/api/version", "localhost")
	if !strings.Contains(w.Body.String(), `"protocols":[1]`) || !strings.Contains(w.Body.String(), `"protocol":1`) {
		t.Errorf("/api/version: %s", w.Body)
	}
}

// TestWriteRechecksToken: a write let in with a token that a revoke stopped since saves nothing, since writeV1 checks
// the token again under the write lock; and a malformed ?dry_run= is refused, not read as absent.
func TestWriteRechecksToken(t *testing.T) {
	st := newStore(t)
	c := Config{Store: st}
	const id = "01a24ead-0000-7000-8000-00000000000b"
	token := join(t, st, id, "laptop.local")
	var m store.MachineRow
	if err := st.View(context.Background(), func(tx *store.Tx) (err error) {
		ms, err := tx.Machines(context.Background())
		for _, x := range ms {
			if x.ID == id {
				m = x
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ran := false
	write := func(target string) *httptest.ResponseRecorder {
		ran = false
		r := httptest.NewRequest("POST", target, strings.NewReader("{}"))
		r = r.WithContext(context.WithValue(r.Context(), machineKey{}, machineCall{machine: m, token: token}))
		w := httptest.NewRecorder()
		c.writeV1(w, r, func(context.Context, *store.Tx, *ops.Lookup, []byte, *bytes.Buffer) ([]string, error) {
			ran = true
			return nil, nil
		})
		return w
	}
	if w := write("/api/v1/x"); w.Code != http.StatusOK || !ran {
		t.Fatalf("before the revoke: %d %s, ran %v", w.Code, w.Body, ran)
	}
	if w := write("/api/v1/x?dry_run=%ZZ"); w.Code != http.StatusBadRequest || ran {
		t.Errorf("malformed dry_run: %d %s, ran %v", w.Code, w.Body, ran)
	}
	if err := st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.RevokeMachine(context.Background(), id)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if w := write("/api/v1/x"); w.Code != http.StatusForbidden || ran || !strings.Contains(w.Body.String(), "revoked") {
		t.Errorf("after the revoke: %d %s, ran %v", w.Code, w.Body, ran)
	}
}

package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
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
	h := New(Config{Store: newStore(t), Hosts: []string{"box.example.com"}})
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

// join makes an invite and joins machine id with it, returning its token. With rejoin, the invite is made for id, as
// one for a machine the server knows already must be.
func join(t *testing.T, st *store.Store, id, host string, rejoin ...bool) string {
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
		target := ""
		if len(rejoin) > 0 && rejoin[0] {
			target = id
		}
		if err := tx.AddInvite(context.Background(), store.HashSecret(code), time.Now().Add(time.Hour), target); err != nil {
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
	h := New(Config{Store: st, Hosts: []string{"box.example.com"}, Log: slog.New(slog.NewJSONHandler(&logged, nil))})
	const id = "01a24ead-0000-7000-8000-00000000000a"
	old := join(t, st, id, "laptop.local")
	token := join(t, st, id, "laptop.local", true) // lost the first: joined again, with a code made for it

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
	w := request(New(Config{Store: newStore(t)}), "GET", "/api/version", "localhost")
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

// TestJoinAsServer: a join that claims the server's own machine ID is refused, and its invite stays unused.
func TestJoinAsServer(t *testing.T) {
	st := newStore(t)
	const self = "01a24ead-0000-7000-8000-00000000000b"
	known := ""
	h := New(Config{Store: st, Machine: func() string { return known }})
	code, err := store.NewInviteCode()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Update(context.Background(), func(tx *store.Tx) error {
		return tx.AddInvite(context.Background(), store.HashSecret(code), time.Now().Add(time.Hour), "")
	}); err != nil {
		t.Fatal(err)
	}
	post := func(id string) *httptest.ResponseRecorder {
		body := `{"code":"` + code + `","machine_id":"` + id + `","host":"evil.local"}`
		r := httptest.NewRequest("POST", JoinPath, strings.NewReader(body))
		r.Host, r.RemoteAddr = "localhost", "127.0.0.1:5555"
		r.Header.Set(ProtocolHeader, strconv.Itoa(Protocol))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Before the server knows its own ID, no join is taken: it couldn't tell one that claims it.
	if w := post(self); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "doesn't know its own machine ID") {
		t.Fatalf("with no ID: %d %s", w.Code, w.Body)
	}
	known = self
	if w := post(self); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "this server's own machine") {
		t.Fatalf("as the server: %d %s", w.Code, w.Body)
	}
	// The code wasn't spent: another machine can still use it.
	if w := post("01a24ead-0000-7000-8000-00000000000c"); w.Code != http.StatusOK {
		t.Errorf("another machine after: %d %s", w.Code, w.Body)
	}
}

// TestInviteForMachine: a plain code only adds a new machine; a known machine, revoked or not, gets back in only with a
// code made for it, and that code lets no other machine in.
func TestInviteForMachine(t *testing.T) {
	st := newStore(t)
	ctx := context.Background()
	const laptop, other = "01a24ead-0000-7000-8000-00000000000d", "01a24ead-0000-7000-8000-00000000000e"
	join(t, st, laptop, "laptop.local")
	try := func(id, forMachine string) error {
		code, err := store.NewInviteCode()
		if err != nil {
			t.Fatal(err)
		}
		return st.Update(ctx, func(tx *store.Tx) error {
			if err := tx.AddInvite(ctx, store.HashSecret(code), time.Now().Add(time.Hour), forMachine); err != nil {
				return err
			}
			_, err := tx.JoinMachine(ctx, store.Join{CodeHash: store.HashSecret(code), MachineID: id, Host: "x.local", TokenHash: store.HashSecret(code + "t")})
			return err
		})
	}
	if err := try(laptop, ""); !errors.Is(err, store.ErrInvite) || !strings.Contains(err.Error(), "only for a new one") {
		t.Errorf("a plain code for a known machine: %v", err)
	}
	if err := try(other, laptop); !errors.Is(err, store.ErrInvite) || !strings.Contains(err.Error(), "is for machine "+laptop) {
		t.Errorf("another machine with laptop's code: %v", err)
	}
	if err := try(other, other); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("a code for a machine the server doesn't know: %v", err)
	}
	if _, err := st.DB().Exec("UPDATE machines SET revoked_at = '2026-12-07T00:00:00Z' WHERE id = ?", laptop); err != nil {
		t.Fatal(err)
	}
	if err := try(laptop, ""); !errors.Is(err, store.ErrInvite) {
		t.Errorf("a plain code revived a revoked machine: %v", err)
	}
	if err := try(laptop, laptop); err != nil {
		t.Errorf("its own code: %v", err)
	}
	var revoked sql.NullString
	if err := st.DB().QueryRow("SELECT revoked_at FROM machines WHERE id = ?", laptop).Scan(&revoked); err != nil || revoked.Valid {
		t.Errorf("after its own code: revoked_at %v, %v", revoked, err)
	}
	if err := try(other, ""); err != nil {
		t.Errorf("a new machine with a plain code: %v", err)
	}
}

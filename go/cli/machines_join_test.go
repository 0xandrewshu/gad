package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gad/api"
	"gad/internal/config"
	"gad/internal/store"
)

// TestMachinesJoin: a machine joins a server with a code from machines invite, and keeps its token in servers.toml,
// mode 0600. An expired or used code is refused. A machine that joins again after losing its token keeps its ID and
// name there, and gets a new token.
func TestMachinesJoin(t *testing.T) {
	dir := t.TempDir()
	serverDB := filepath.Join(dir, "server.db")
	st, err := store.Open(context.Background(), serverDB)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // test cleanup
	srv := httptest.NewServer(api.New(api.Config{Store: st}))
	defer srv.Close()

	gad := func(global, host string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		env := Env{
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb,
			Getenv:   func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] },
			Hostname: func() (string, error) { return host, nil },
			Config:   &config.Resolved{GlobalDir: global, DBPath: serverDB, Servers: map[string]string{"box": srv.URL}},
		}
		code := Run(env, args)
		return code, out.String(), errb.String()
	}
	server := filepath.Join(dir, "server")
	invite := func(args ...string) string {
		t.Helper()
		code, out, errb := gad(server, "box.local", append([]string{"machines", "invite", "--db", serverDB, "--expires", "10m"}, args...)...)
		if code != ExitOK || !strings.Contains(errb, "gad machines join") {
			t.Fatalf("invite: exit %d: %s", code, errb)
		}
		checkSchema(t, "machine-invite.v1.json", out)
		return decode[inviteOut](t, out).Code
	}
	tokenHash := func(id string) string {
		t.Helper()
		var h string
		if err := st.DB().QueryRow("SELECT COALESCE(token_hash, '') FROM machines WHERE id = ?", id).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}

	laptop := filepath.Join(dir, "laptop")
	first := invite()
	code, out, errb := gad(laptop, "Laptop.local", "machines", "join", srv.URL, strings.ToUpper(first))
	if code != ExitOK {
		t.Fatalf("join: exit %d: %s", code, errb)
	}
	checkSchema(t, "machine-join.v1.json", out)
	joined := decode[joinOut](t, out)
	m, _ := config.ReadMachine(laptop)
	if joined.Server != srv.URL || joined.Machine.ID != m.ID || joined.Machine.Slug != "laptop" || joined.Machine.JoinedAt == nil {
		t.Errorf("joined: %+v, machine.toml %+v", joined, m)
	}
	info, err := os.Stat(filepath.Join(laptop, config.ServersFileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("servers.toml: %v, %v", info, err)
	}
	tokens, _ := config.ReadTokens(laptop)
	tok := tokens[srv.URL]
	if !strings.HasPrefix(tok.Token, "gad_") || tok.MachineID != m.ID || tokenHash(m.ID) != store.HashSecret(tok.Token) {
		t.Errorf("token %+v; the server keeps %s", tok, tokenHash(m.ID))
	}
	if strings.Contains(out, tok.Token) || strings.Contains(errb, tok.Token) {
		t.Error("the token was printed")
	}

	// The same code again is refused; so is one that expired, and one that never was.
	if code, _, errb := gad(filepath.Join(dir, "other"), "other", "machines", "join", "box", first); code != ExitError || !strings.Contains(errb, "was used at") {
		t.Errorf("a used code: exit %d: %s", code, errb)
	}
	expired, _ := store.NewInviteCode()
	if err := st.Update(context.Background(), func(tx *store.Tx) error {
		return tx.AddInvite(context.Background(), store.HashSecret(expired), time.Now().Add(-time.Minute), "")
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := gad(filepath.Join(dir, "other"), "other", "machines", "join", "box", expired); code != ExitError || !strings.Contains(errb, "expired at") {
		t.Errorf("an expired code: exit %d: %s", code, errb)
	}
	if code, _, errb := gad(filepath.Join(dir, "other"), "other", "machines", "join", "box", "aaaa-bbbb-cccc-dddd"); code != ExitError || !strings.Contains(errb, "no such code") {
		t.Errorf("an unknown code: exit %d: %s", code, errb)
	}

	// The token is lost; a rename on the server meanwhile stays. A new code gives the same machine a new token.
	if err := os.Remove(filepath.Join(laptop, config.ServersFileName)); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := gad(server, "box.local", "machines", "update", m.ID, `{"title": "Work laptop"}`, "--db", serverDB); code != ExitOK {
		t.Fatalf("rename: %s", errb)
	}
	old := tokenHash(m.ID)
	// A plain code is only for a new machine, and one made for this machine lets no other in.
	if code, _, errb := gad(laptop, "Laptop.home", "machines", "join", "box", invite()); code != ExitError || !strings.Contains(errb, "--machine "+m.ID) {
		t.Errorf("join again with a plain code: exit %d: %s", code, errb)
	}
	if code, _, errb := gad(server, "box.local", "machines", "invite", "--db", serverDB, "--machine", "nope"); code == ExitOK {
		t.Errorf("a code for an unknown machine: exit %d: %s", code, errb)
	}
	code, out, errb = gad(laptop, "Laptop.home", "machines", "join", "box", invite("--machine", m.ID))
	if code != ExitOK {
		t.Fatalf("join again: exit %d: %s", code, errb)
	}
	again := decode[joinOut](t, out).Machine
	tokens, _ = config.ReadTokens(laptop)
	if again.ID != m.ID || again.Title != "Work laptop" || again.Host != "Laptop.local" || tokenHash(m.ID) == old ||
		tokenHash(m.ID) != store.HashSecret(tokens[srv.URL].Token) {
		t.Errorf("join again: %+v", again)
	}

	// Revoked on the server: a call with its token is refused at once, naming the machine. A second revoke warns.
	me := func() (int, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // a stalled server fails here, not at the run's timeout
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/machines/me", nil)
		req.Header.Set("Authorization", "Bearer "+tokens[srv.URL].Token)
		req.Header.Set(api.ProtocolHeader, strconv.Itoa(api.Protocol))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close() //nolint:errcheck // test cleanup after reads
		var b bytes.Buffer
		_, _ = b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String()
	}
	if code, body := me(); code != http.StatusOK {
		t.Fatalf("before the revoke: %d %s", code, body)
	}
	code, out, errb = gad(server, "box.local", "machines", "revoke", "work-laptop", "--db", serverDB)
	if code != ExitOK || decode[struct{ Machine machineOut }](t, out).Machine.RevokedAt == nil {
		t.Fatalf("revoke: exit %d: %s%s", code, out, errb)
	}
	checkSchema(t, "machine.v1.json", out)
	if code, body := me(); code != http.StatusForbidden || !strings.Contains(body, "machine work-laptop ("+m.ID+") was revoked") {
		t.Errorf("after the revoke: %d %s", code, body)
	}
	if code, _, errb := gad(server, "box.local", "machines", "revoke", "work-laptop", "--db", serverDB); code != ExitOK || !strings.Contains(errb, "revoked already") {
		t.Errorf("revoke again: exit %d: %s", code, errb)
	}
	if code, _, errb := gad(laptop, "Laptop.local", "machines", "revoke", m.ID, "--db", serverDB); code != ExitError || !strings.Contains(errb, "the one this runs on") {
		t.Errorf("revoke itself: exit %d: %s", code, errb)
	}

	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"machines", "join", "box"}, ExitUsage, "want <server> <code>"},
		{[]string{"machines", "revoke"}, ExitUsage, "want one <machine>"},
		{[]string{"machines", "join", "http://example.com", "x"}, ExitError, "plain http only to this machine"},
		{[]string{"machines", "invite", "--expires", "10s", "--db", serverDB}, ExitUsage, "want from 1m to 168h"},
	} {
		if code, _, errb := gad(laptop, "Laptop.local", c.args...); code != c.code || !strings.Contains(errb, c.want) {
			t.Errorf("gad %v: exit %d, want %d: %s", c.args, code, c.code, errb)
		}
	}
}

// TestJoinChecksProtocol: join asks the server's protocols first, and stops with which side to update.
func TestJoinChecksProtocol(t *testing.T) {
	for protocols, want := range map[string]string{
		`[]`:   "update gad on the server first",
		`[99]`: "update gad here",
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/version" {
				t.Errorf("called %s before the protocol check passed", r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"version": "9.9.9", "changes": "1", "protocols": ` + protocols + `}`))
		}))
		var errb bytes.Buffer
		env := Env{
			Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &errb, Getenv: func(string) string { return "" },
			Hostname: func() (string, error) { return "laptop", nil }, Config: &config.Resolved{GlobalDir: t.TempDir()},
		}
		if code := Run(env, []string{"machines", "join", srv.URL, "aaaa-bbbb-cccc-dddd"}); code != ExitError || !strings.Contains(errb.String(), want) {
			t.Errorf("protocols %s: exit %d: %s", protocols, code, errb.String())
		}
		srv.Close()
	}
}

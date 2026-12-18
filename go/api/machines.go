package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"gad/internal/hostcheck"
	"gad/internal/plan"
	"gad/internal/store"
)

// JoinPath is where a machine joins this server with an invite code. It's the
// one command endpoint that takes no token: the code stands in for one.
const JoinPath = "/api/v1/machines/join"

// JoinRequest is what `gad machines join` sends.
type JoinRequest struct {
	Code      string `json:"code"`
	MachineID string `json:"machine_id"` // the ID in the client's ~/.config/gad/machine.toml
	Title     string `json:"title"`      // its name, for a machine the server doesn't know yet
	Host      string `json:"host"`       // its hostname
}

// JoinResponse is what the server answers a join with. The token is in this answer only: the server keeps its hash.
type JoinResponse struct {
	Machine store.MachineRow `json:"machine"`
	Token   string           `json:"token"`
}

// joinMachine is POST /api/v1/machines/join.
func (c Config) joinMachine(w http.ResponseWriter, r *http.Request) {
	var in JoinRequest
	if err := readBody(w, r, &in); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	switch {
	case !plan.ValidID(in.MachineID):
		writeValue(w, http.StatusBadRequest, V1Error{Error: fmt.Sprintf("machine_id %q isn't a gad ID", in.MachineID), Exit: 1})
		return
	case strings.TrimSpace(in.Host) == "" || strings.TrimSpace(in.Code) == "":
		writeValue(w, http.StatusBadRequest, V1Error{Error: "a join needs code, machine_id and host", Exit: 1})
		return
	case c.Machine != nil && c.Machine() == "":
		// Until it knows its own ID it can't refuse a join that claims it.
		writeValue(w, http.StatusServiceUnavailable, V1Error{Error: "this server doesn't know its own machine ID yet: " +
			"run any gad command on its machine, then join again", Exit: 1})
		return
	case c.Machine != nil && in.MachineID == c.Machine():
		// The server's own machine needs no token, and a token for its ID would let another computer act as it.
		writeValue(w, http.StatusForbidden, V1Error{Error: fmt.Sprintf("machine_id %s is this server's own machine, "+
			"which doesn't join it", in.MachineID), Exit: 1})
		return
	}
	token, err := store.NewMachineToken()
	if err != nil {
		writeValue(w, http.StatusInternalServerError, V1Error{Error: err.Error(), Exit: 1})
		return
	}
	var out JoinResponse
	err = c.Store.Update(r.Context(), func(tx *store.Tx) error {
		m, err := tx.JoinMachine(r.Context(), store.Join{
			CodeHash: store.HashSecret(in.Code), MachineID: in.MachineID, Title: in.Title, Host: in.Host,
			TokenHash: store.HashSecret(token),
		})
		out = JoinResponse{Machine: m, Token: token}
		return err
	})
	switch {
	case errors.Is(err, store.ErrInvite):
		writeValue(w, http.StatusForbidden, V1Error{Error: err.Error(), Exit: 1})
	case errors.Is(err, store.ErrUpgraded):
		writeValue(w, http.StatusServiceUnavailable, V1Error{Error: err.Error(), Exit: 1})
	case err != nil:
		writeValue(w, http.StatusInternalServerError, V1Error{Error: err.Error(), Exit: 1})
	default:
		if c.Log != nil {
			c.Log.Info("machine joined", "machine", out.Machine.ID, "slug", out.Machine.Slug, "host", in.Host,
				"forwarded_for", r.Header.Get("X-Forwarded-For"))
		}
		writeValue(w, http.StatusOK, out)
	}
}

// mePath answers with the machine a token names, so a client can check that it's joined.
const mePath = "/api/v1/machines/me"

type machineKey struct{}

// machineCall is what machineToken puts in a call's context: the machine, and the token it was let in with, which
// writeV1 checks again under the write lock.
type machineCall struct {
	machine store.MachineRow
	token   string
}

// MachineOf is the machine that a /api/v1 call's token names; ok is false outside one.
func MachineOf(ctx context.Context) (m store.MachineRow, ok bool) {
	c, ok := ctx.Value(machineKey{}).(machineCall)
	return c.machine, ok
}

// tokenOf is the token a /api/v1 call was let in with; ok is false outside one.
func tokenOf(ctx context.Context) (string, bool) {
	c, ok := ctx.Value(machineKey{}).(machineCall)
	return c.token, ok
}

// stillMachine checks the call's token again in tx, under the write lock a revoke or a new join also takes: a token that
// was revoked since the call was let in saves nothing. A call outside /api/v1 has none.
func stillMachine(ctx context.Context, tx *store.Tx) error {
	if token, ok := tokenOf(ctx); ok {
		_, err := tx.MachineByToken(ctx, token)
		return err
	}
	return nil
}

// machineToken lets a /api/v1 call through only with a machine's token, as Authorization: Bearer <token>, and puts
// the machine in the request's context: the server takes the machine from the token, never from what the client
// says. The join is the exception: its code stands in for a token. The page's routes are left as they are.
func (c Config) machineToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path == JoinPath {
			next.ServeHTTP(w, r)
			return
		}
		{
			h := r.Header.Get(ProtocolHeader)
			p, err := strconv.Atoi(h)
			if h == "" {
				err = fmt.Errorf("a /api/v1 call says which protocol it speaks, in %s; gad does", ProtocolHeader)
			} else if err == nil {
				err = checkProtocol(p, VersionInfo{Version: c.Version, Protocols: Protocols})
			}
			if err != nil {
				c.logMachine(r, "call refused: protocol", "protocol", clip(h))
				writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 1})
				return
			}
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || strings.TrimSpace(token) == "" {
			writeValue(w, http.StatusUnauthorized, V1Error{Error: "this needs a machine's token: join this server with gad machines join", Exit: 1})
			return
		}
		var m store.MachineRow
		err := c.Store.Update(r.Context(), func(tx *store.Tx) (err error) {
			m, err = tx.MachineByToken(r.Context(), strings.TrimSpace(token))
			return err
		})
		via := []any{"host", hostcheck.Name(r)}
		if proxied(r) { // what the proxy in front says, after it removed any copy the client sent
			via = append(via, "forwarded_for", clip(r.Header.Get("X-Forwarded-For")))
		}
		switch {
		case errors.Is(err, store.ErrRevoked):
			c.logMachine(r, "machine refused: revoked", append(via, "error", err.Error())...)
			writeValue(w, http.StatusForbidden, V1Error{Error: err.Error(), Exit: 1})
			return
		case errors.Is(err, store.ErrToken):
			c.logMachine(r, "machine refused: unknown token", via...)
			writeValue(w, http.StatusUnauthorized, V1Error{Error: err.Error(), Exit: 1})
			return
		case err != nil:
			writeValue(w, http.StatusInternalServerError, V1Error{Error: err.Error(), Exit: 1})
			return
		}
		where, _ := WhereOf(r)
		c.logMachine(r, "machine call", append(via, "machine", m.ID, "slug", m.Slug, "cmd", clip(where.Command))...)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), machineKey{}, machineCall{machine: m, token: strings.TrimSpace(token)})))
	})
}

// proxied reports whether r came through a proxy on this machine under one of serve.hosts' names: then its
// X-Forwarded-For is the proxy's, and worth logging. Never trusted for anything else.
func proxied(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	h := hostcheck.Name(r)
	return net.ParseIP(host).IsLoopback() && h != "localhost" && h != "127.0.0.1"
}

func (c Config) logMachine(r *http.Request, msg string, args ...any) {
	args = append([]any{"request_id", requestID(r.Context())}, args...)
	switch {
	case msg == "machine call" && isPoll(r) && c.PollLog != nil:
		c.PollLog.Info(msg, args...)
	case msg == "machine call" && isPoll(r) && c.Log != nil:
		c.Log.Debug(msg, args...)
	case c.Log != nil:
		c.Log.Info(msg, args...)
	}
}

// isPoll reports whether r is a client daemon's poll, which comes every few seconds.
func isPoll(r *http.Request) bool { return r.Method == http.MethodPost && r.URL.Path == PollPath }

// getMe is GET /api/v1/machines/me: the machine the token names.
func (c Config) getMe(w http.ResponseWriter, r *http.Request) {
	m, _ := MachineOf(r.Context())
	writeValue(w, http.StatusOK, map[string]store.MachineRow{"machine": m})
}

// Protocol is the version of the /api/v1 calls this gad makes and answers. It goes up when a call changes
// in a way an older gad on the other side would get wrong. Protocols are the ones this server answers: the server
// updates first, and keeps answering the protocol before it while clients catch up.
const Protocol = 1

// Protocols are the protocol versions a server of this gad answers, oldest first.
var Protocols = []int{1}

// VersionInfo is what GET /api/version answers. An open page reads version and changes; a client, protocols.
type VersionInfo struct {
	Version   string `json:"version"`
	PID       int    `json:"pid"`
	Changes   string `json:"changes"`
	Protocol  int    `json:"protocol"`  // the newest this server answers
	Protocols []int  `json:"protocols"` // every one it answers, oldest first
}

// CheckProtocol says whether a client that speaks Protocol can talk to a server that answered info, and if not, which
// side to update. A server from before protocols has none.
func CheckProtocol(info VersionInfo) error { return checkProtocol(Protocol, info) }

// checkProtocol says which side to update when a server described by info doesn't answer a client's protocol p.
func checkProtocol(p int, info VersionInfo) error {
	if slices.Contains(info.Protocols, p) {
		return nil
	}
	server := "a gad from before servers took commands"
	if info.Version != "" {
		server = "gad " + info.Version
	}
	if len(info.Protocols) == 0 || p > info.Protocols[len(info.Protocols)-1] {
		return fmt.Errorf("the server runs %s, which is older than this one (protocol %d; it answers %v): update gad on the server first",
			server, p, info.Protocols)
	}
	return fmt.Errorf("the server runs %s, which no longer answers this gad's protocol %d (it answers %v): update gad here (gad update)",
		server, p, info.Protocols)
}

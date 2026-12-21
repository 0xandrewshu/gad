package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The commands a client sends to a server: one endpoint per operation under /api/v1, each running the same internal/ops function the CLI runs on a
// database of its own. A call's answer is the command's stdout, byte for byte, so the client copies it.

// WhereHeader carries, as compact JSON, where a client runs the command (Where). Never the machine: the server takes
// that from the token.
const WhereHeader = "Gad-Where"

// StderrHeader is text the command prints on stderr besides its warnings, quoted as a Go string (strconv.Quote), since
// it may have several lines and indents. Such as what each task sent as markdown
// did; a call may have several.
const StderrHeader = "Gad-Stderr"

// WarningHeader is one warning, the text after `gad: warning: `; a call may have several.
const WarningHeader = "Gad-Warning"

// WarningAfterHeader is a warning the command prints after its output, once its saves are done, as WarningHeader: a
// plan that has grown too big to read whole.
const WarningAfterHeader = "Gad-Warning-After"

// AsOfHeader is the change a read was made as of, when the call asked for one (as_of): a server from before it
// ignored as_of and answered with the plan as it is now, so a client checks that the answer carries it.
const AsOfHeader = "Gad-As-Of"

// ProtocolHeader is the protocol a client's call speaks (Protocol). A server that doesn't answer it refuses the call,
// saying which side to update.
const ProtocolHeader = "Gad-Protocol"

// Where is what a client says about where it runs a command, as its provenance has it. The server records it on
// what the command writes, as a label: it trusts it as the store trusts changes.actor.
type Where struct {
	Command   string `json:"command,omitempty"` // "tasks start"
	Session   string `json:"session,omitempty"`
	Actor     string `json:"actor,omitempty"`
	Agent     string `json:"agent,omitempty"`
	User      string `json:"user,omitempty"`
	Host      string `json:"host,omitempty"` // the client's hostname, as it says
	Cwd       string `json:"cwd,omitempty"`  // with ~ for the home directory
	Repo      string `json:"repo,omitempty"`
	Directory string `json:"directory,omitempty"` // the checkout, with ~ for the home directory
	Branch    string `json:"branch,omitempty"`
	Commit    string `json:"commit,omitempty"`
	UserAsked string `json:"user_asked,omitempty"` // --user-asked (store.Change.UserAsked)
}

// WhereOf reads a call's Where; the zero Where when it sent none.
func WhereOf(r *http.Request) (Where, error) {
	var w Where
	h := r.Header.Get(WhereHeader)
	if h == "" {
		return w, nil
	}
	if err := json.Unmarshal([]byte(h), &w); err != nil {
		return w, fmt.Errorf("%s: %w", WhereHeader, err)
	}
	return w, nil
}

// V1Error is the body of a failed /api/v1 call: the message, the exit code the client exits with, and a hint for its
// see line.
type V1Error struct {
	Error string `json:"error"`
	Exit  int    `json:"exit"`
	Hint  string `json:"hint,omitempty"`
}

// opError answers a call whose operation failed, with the status and exit code its kind calls for (ops.ErrUsage...).
func opError(w http.ResponseWriter, err error) {
	status, exit := http.StatusInternalServerError, 1
	switch {
	case errors.Is(err, ops.ErrUsage):
		status, exit = http.StatusBadRequest, 2
	case errors.Is(err, ops.ErrNeedsFix):
		status, exit = http.StatusUnprocessableEntity, 4
	case errors.Is(err, ops.ErrStale) || errors.Is(err, store.ErrStale):
		status = http.StatusConflict
	case errors.Is(err, store.ErrRevoked):
		status = http.StatusForbidden
	case errors.Is(err, store.ErrToken):
		status = http.StatusUnauthorized
	case errors.Is(err, ops.ErrNotFound) || errors.Is(err, store.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, store.ErrUpgraded):
		status = http.StatusServiceUnavailable
	}
	writeValue(w, status, V1Error{Error: err.Error(), Exit: exit})
}

// deps is what an operation takes from the server.
func (c Config) deps() ops.Deps { return ops.Deps{Now: c.Now} }

// viewV1 runs op on what in makes, in a read transaction, and answers with what encode writes of its output, and its
// warnings as headers. in reads the call in the same transaction, so the references it resolves are those op sees.
func viewV1[I, O any](c Config, w http.ResponseWriter, r *http.Request,
	in func(*ops.Lookup) (I, error), op func(context.Context, *store.Tx, ops.Deps, I) (O, error), encode func(io.Writer, O) error,
) {
	ctx := r.Context()
	var out O
	var warns []string
	err := c.Store.View(ctx, func(tx *store.Tx) error {
		input, err := in(ops.InTx(ctx, tx))
		if err != nil {
			return err
		}
		if out, err = op(ctx, tx, c.deps(), input); err != nil {
			return err
		}
		warns = tx.Warnings()
		return nil
	})
	if err != nil {
		opError(w, err)
		return
	}
	var b bytes.Buffer
	if err := encode(&b, out); err != nil {
		opError(w, fmt.Errorf("encode: %w", err))
		return
	}
	for _, msg := range warns {
		w.Header().Add(WarningHeader, oneLine(msg))
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}

// oneLine keeps a header value on one line.
func oneLine(s string) string { return strings.ReplaceAll(s, "\n", " ") }

// GET /api/v1/plans/{plan}?as_of=<change>: gad plans get.
func (c Config) v1GetPlan(w http.ResponseWriter, r *http.Request) {
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.PlanGetInput, error) {
		id, err := lk.Ref("plan", r.PathValue("plan"))
		return ops.PlanGetInput{ID: id, AsOf: r.FormValue("as_of")}, err
	}, ops.GetPlan, plan.Encode)
}

// MaxAnswer is the most of an answer a client reads: a plan, with room to spare. A write whose answer would be bigger
// saves nothing, since the client couldn't read what it saved.
const MaxAnswer = 64 << 20

// MaxCallBody is the most of a call's body a server reads: the CLI's 1 MB limit on text, with room for a plan. A client
// refuses to send more.
const MaxCallBody = 32 << 20

// v1Write is what a write endpoint does in its transaction: resolve what the call names, run the operation, and write
// the command's stdout to out. It returns the lines for stderr besides warnings.
type v1Write func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) (stderr []string, err error)

// writeV1 runs fn in one write transaction, or a dry run with ?dry_run=1, recorded as a change by the token's machine
// from where the call says it runs, with ?force=1 as --force. It answers with what fn wrote, the transaction's
// warnings and fn's stderr lines as headers.
func (c Config) writeV1(w http.ResponseWriter, r *http.Request, fn v1Write) {
	where, err := WhereOf(r)
	if err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxCallBody+1))
	if err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 1})
		return
	}
	if len(body) > MaxCallBody {
		writeValue(w, http.StatusRequestEntityTooLarge, V1Error{Error: fmt.Sprintf("the input is over %d MB", MaxCallBody>>20), Exit: 1})
		return
	}
	if err := r.ParseForm(); err != nil { // a malformed ?dry_run= mustn't read as absent, and commit
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	dryRun := r.FormValue("dry_run") == "1"
	ctx := r.Context()
	change := c.remoteChange(ctx, where)
	run := func(ctx context.Context, fn func(*store.Tx) error) error { return c.Store.UpdateAs(ctx, change, fn) }
	if dryRun {
		run = c.Store.DryRun
	}
	var out bytes.Buffer
	var stderr, after, touched []string
	var txn *store.Tx
	err = run(ctx, func(tx *store.Tx) error {
		out.Reset()
		txn = tx
		tx.As(change)
		tx.SetForce(r.FormValue("force") == "1")
		// The token again, under the write lock a revoke or a new join also takes: one that changed since the call
		// was let in saves nothing.
		if err := stillMachine(ctx, tx); err != nil {
			return err
		}
		var err error
		if stderr, err = fn(ctx, tx, ops.InTx(ctx, tx), body, &out); err != nil {
			return err
		}
		if out.Len() > MaxAnswer {
			return ops.Usage(fmt.Sprintf("the answer would be %d MB, over the %d MB a client reads; nothing was saved: send fewer at a time", out.Len()>>20, MaxAnswer>>20))
		}
		tx.OnSaved(func(ids []string) { touched = ids })
		return nil
	})
	if err != nil {
		opError(w, err)
		return
	}
	warns := txn.Warnings() // after the store's own, such as what other sessions changed
	if len(touched) > 0 {   // as a command on a machine of its own warns, once its saves are done
		_ = c.Store.View(ctx, func(tx *store.Tx) error {
			after = ops.BigPlans(ctx, tx, touched)
			return nil
		})
	}
	for _, msg := range warns {
		w.Header().Add(WarningHeader, oneLine(msg))
	}
	for _, line := range stderr {
		w.Header().Add(StderrHeader, strconv.Quote(line))
	}
	for _, msg := range after {
		w.Header().Add(WarningAfterHeader, oneLine(msg))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out.Bytes())
}

// remoteChange is who a call's change is by: the machine its token names, and the rest as the client says.
func (c Config) remoteChange(ctx context.Context, where Where) store.Change {
	m, _ := MachineOf(ctx)
	host := where.Host
	if host == "" {
		host = m.Host
	}
	place := store.Place{Repo: where.Repo, Directory: where.Directory, Branch: where.Branch, Commit: where.Commit, Host: host}
	return store.Change{
		Actor: where.Actor, Command: where.Command, Agent: where.Agent, Host: host, User: where.User, Cwd: where.Cwd,
		Session: where.Session, UserAsked: where.UserAsked, Machine: &store.Machine{ID: m.ID, Host: host},
		Place: func() store.Place { return place },
	}
}

// inputName is how a write's errors name its input: as the client read it (?input=argument), or <stdin>.
func inputName(r *http.Request) string {
	if r.FormValue("input") == "argument" {
		return "<argument>"
	}
	return "<stdin>"
}

// isMarkdown reports whether a call's body is markdown (gad help markdown), not JSON.
func isMarkdown(r *http.Request) bool {
	return strings.HasPrefix(r.Header.Get("Content-Type"), "text/markdown")
}

// encodeJSON writes v as the CLI's encodeIndented does.
func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

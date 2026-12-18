package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gad/api"
	"gad/internal/config"
	"gad/internal/ops"
	"gad/internal/store"
)

// The machines commands show the computers gad was run on, and rename one.
// gad adds a machine itself, at its first write, and never deletes one, so there's no create or delete.

// machineOut is a machine as printed: its row, with where it works.
type machineOut struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Host        string   `json:"host"`
	ThisMachine bool     `json:"this_machine"`
	JoinedAt    *string  `json:"joined_at"`
	LastSeenAt  *string  `json:"last_seen_at"`
	RevokedAt   *string  `json:"revoked_at"`
	Workspaces  []string `json:"workspaces"`  // its workspaces' slugs
	InProgress  []string `json:"in_progress"` // the tasks started in them, still in progress, as "<plan>:<task>"
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
}

// machinesIn reads every machine, as printed, in tx.
func (env Env) machinesIn(ctx context.Context, tx *store.Tx) ([]machineOut, error) {
	rows, err := tx.Machines(ctx)
	if err != nil {
		return nil, err
	}
	ws, err := tx.Workspaces(ctx)
	if err != nil {
		return nil, err
	}
	var this string
	if m, err := env.machine(); err == nil {
		this = m.Known()
	}
	out := make([]machineOut, 0, len(rows))
	for _, r := range rows {
		m := machineOut{
			ID: r.ID, Slug: r.Slug, Title: r.Title, Host: r.Host, ThisMachine: r.ID == this, JoinedAt: r.JoinedAt,
			LastSeenAt: r.LastSeenAt, RevokedAt: r.RevokedAt, Workspaces: []string{}, InProgress: []string{},
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		}
		for _, w := range ws {
			if w.MachineID != nil && *w.MachineID == r.ID {
				m.Workspaces = append(m.Workspaces, w.Slug)
				m.InProgress = append(m.InProgress, w.InProgress...)
			}
		}
		sort.Strings(m.InProgress)
		out = append(out, m)
	}
	return out, nil
}

// findMachine finds a machine by its ID, else its slug: a slug can be another machine's ID.
func findMachine(all []machineOut, ref string) (machineOut, error) {
	for _, m := range all {
		if m.ID == ref {
			return m, nil
		}
	}
	for _, m := range all {
		if m.Slug == ref {
			return m, nil
		}
	}
	return machineOut{}, fmt.Errorf("machine not found: %s (gad machines list shows them)", ref)
}

// encodeMachines writes {"machines": […]}, or {"machine": {…}} for a single one.
func encodeMachines(ms []machineOut, list bool) func(io.Writer) error {
	var doc any = map[string]any{"machines": ms}
	if !list {
		doc = map[string]any{"machine": ms[0]}
	}
	return func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(doc)
	}
}

// runListMachines prints every machine, by slug.
func runListMachines(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines list")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "machines list: takes no arguments")
	}
	all, err := env.allMachines(*dbPath)
	if err != nil && !errors.Is(err, errNoDB) { // no database yet means no machines
		return fail(env, "%v", err)
	}
	if all == nil {
		all = []machineOut{}
	}
	return output(env, encodeMachines(all, true))
}

// runGetMachine prints one machine, or several as a list, in argument order.
func runGetMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines get")
	dbPath := dbFlag(env, fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "machines get: want one or more <machine>, an ID or slug of gad machines list")
	}
	all, err := env.allMachines(*dbPath)
	if errors.Is(err, errNoDB) {
		return fail(env, "machine not found: %s (no database at %s)", pos[0], *dbPath)
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	var out []machineOut
	for _, ref := range pos {
		m, err := findMachine(all, ref)
		if err != nil {
			return fail(env, "%v", err)
		}
		if slices.ContainsFunc(out, func(o machineOut) bool { return o.ID == m.ID }) {
			return fail(env, "machine %s is given more than once", ref)
		}
		out = append(out, m)
	}
	return output(env, encodeMachines(out, len(pos) > 1))
}

// allMachines reads every machine from the database at path. It's errNoDB when there's none.
func (env Env) allMachines(path string) (all []machineOut, err error) {
	st, err := openExisting(env, path)
	if err != nil {
		return nil, err
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	err = st.View(ctx, func(tx *store.Tx) error {
		all, err = env.machinesIn(ctx, tx)
		return err
	})
	return all, err
}

// machineFields are the fields `machines update` takes. The others of `machines get` may be sent back unchanged, and
// machineMoving, which gad changes by itself, with any value.
var (
	machineFields = []string{"slug", "title"}
	machineMoving = []string{"last_seen_at", "this_machine", "workspaces", "in_progress"}
)

// runUpdateMachine renames a machine: a new title, and a slug that follows it unless one is given.
func runUpdateMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 || len(pos) > 2 {
		return usageError(env, `machines update: want <machine> [json], such as '{"title": "Mini"}'`)
	}
	ref := pos[0]
	data, name, err := readInput(env, argAt(pos, 1))
	if err != nil {
		return fail(env, "%v", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return usageError(env, `machines update: want the fields to change, such as '{"title": "Mini"}', inline or on stdin`)
	}
	in, err := ops.DecodeObject(data)
	if err != nil {
		return fail(env, "%s: %v", name, err)
	}
	if inner, ok := in["machine"]; ok && len(in) == 1 { // `machines get` output, sent back
		if in, err = ops.DecodeObject(inner); err != nil {
			return fail(env, "%s: machine: %v", name, err)
		}
	}
	hint := "to see the result: gad machines get " + ref
	return refsCommandHint(env, *dbPath, *dryRun, "machine", ref, &hint,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			all, err := env.machinesIn(ctx, tx)
			if err != nil {
				return nil, err
			}
			m, err := findMachine(all, ref)
			if err == nil {
				hint = "to see the result: gad machines get " + m.ID // a rename makes ref name nothing
			}
			if err != nil {
				return nil, err
			}
			slug, title, err := machineUpdate(m, in)
			if err != nil {
				return nil, fmt.Errorf("%s: machines[0] (%s): %w", name, m.ID, err)
			}
			if err := tx.RenameMachine(ctx, m.ID, slug, title); err != nil {
				return nil, fmt.Errorf("%s: machines[0] (%s): %w", name, m.ID, err)
			}
			if all, err = env.machinesIn(ctx, tx); err != nil {
				return nil, err
			}
			m, err = findMachine(all, m.ID)
			if err != nil {
				return nil, err
			}
			return encodeMachines([]machineOut{m}, false), nil
		})
}

// machineUpdate works out a machine's new slug and title from an update's fields. A field of `machines get` other than
// slug and title may be sent only as it is, except machineMoving; updated_at, when sent, must be the stored one (the
// stale-write check).
func machineUpdate(m machineOut, in ops.Object) (slug, title string, err error) {
	stored, err := json.Marshal(m)
	if err != nil {
		return "", "", err
	}
	var current ops.Object
	if err := json.Unmarshal(stored, &current); err != nil {
		return "", "", err
	}
	slug, title = m.Slug, m.Title
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var slugGiven bool
	for _, k := range keys {
		v := in[k]
		switch {
		case k == "slug" || k == "title":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return "", "", fmt.Errorf("%s: want a string", k)
			}
			if k == "slug" {
				slug, slugGiven = s, true
			} else {
				title = strings.TrimSpace(s)
			}
		case slices.Contains(machineMoving, k) && current[k] != nil:
		case current[k] == nil:
			return "", "", fmt.Errorf("unknown field %q (want %s)", k, strings.Join(machineFields, ", "))
		case !jsonEqual(v, current[k]) && k == "updated_at":
			return "", "", errors.New("it changed since it was read (updated_at differs): read it again with gad machines get")
		case !jsonEqual(v, current[k]):
			return "", "", fmt.Errorf("%s can't change (want %s)", k, strings.Join(machineFields, ", "))
		}
	}
	if !slugGiven && title != m.Title {
		slug = store.NewMachineSlug(title)
	}
	return slug, title, nil
}

// jsonEqual reports whether two JSON values are the same value.
func jsonEqual(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xb, _ := json.Marshal(x) //nolint:errcheck // decoded JSON encodes
	yb, _ := json.Marshal(y) //nolint:errcheck // decoded JSON encodes
	return bytes.Equal(xb, yb)
}

// inviteOut is what `machines invite` prints: the code, shown this once.
type inviteOut struct {
	Code      string `json:"code"`
	ExpiresAt string `json:"expires_at"`
}

// runInviteMachine makes a one-time code that lets one machine join this server: run on the server's machine, with
// its database. The code isn't stored, only its hash.
func runInviteMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines invite")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	expires := fs.Duration("expires", time.Hour, "how long the code works, from 1m to 168h")
	forMachine := fs.String("machine", "", "a machine this server knows, by ID or slug: the code lets only it back in")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "machines invite: takes no arguments")
	}
	if *expires < time.Minute || *expires > 7*24*time.Hour {
		return usageError(env, "machines invite: --expires %s: want from 1m to 168h", *expires)
	}
	invite, err := store.NewInviteCode()
	if err != nil {
		return fail(env, "make a code: %v", err)
	}
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "%v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	at := time.Now().Add(*expires).UTC()
	if env.Now != nil {
		at = env.Now().Add(*expires).UTC()
	}
	var out *bytes.Buffer
	err = transact(context.Background(), st, *dryRun, func(tx *store.Tx) error {
		target := ""
		if *forMachine != "" {
			all, err := env.machinesIn(context.Background(), tx)
			if err != nil {
				return err
			}
			m, err := findMachine(all, *forMachine)
			if err != nil {
				return err
			}
			if m.ThisMachine {
				return fmt.Errorf("machine %s is the one this runs on, which doesn't join its own server", m.Slug)
			}
			target = m.ID
		}
		if err := tx.AddInvite(context.Background(), store.HashSecret(invite), at, target); err != nil {
			return err
		}
		out, err = encoded(func(w io.Writer) error {
			enc := json.NewEncoder(w)
			enc.SetIndent("", "  ")
			return enc.Encode(inviteOut{Code: invite, ExpiresAt: at.Format(time.RFC3339)})
		})
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	if code := writeSaved(env, out, !*dryRun, "the code is lost: make another with gad machines invite"); code != ExitOK {
		return code
	}
	if *dryRun {
		return dryRunNote(env, true)
	}
	fmt.Fprintf(env.Stderr, "on the machine to join, within %s: gad machines join <this server's url> %s\n", *expires, invite) //nolint:errcheck // stderr: nowhere left to report a failed write
	return ExitOK
}

// joinOut is what `machines join` prints. The token isn't in it: it's in servers.toml.
type joinOut struct {
	Server  string           `json:"server"`
	Machine store.MachineRow `json:"machine"`
}

// runJoinMachine joins this machine to a server with a code from `gad machines invite` there, and keeps the token it
// gets in ~/.config/gad/servers.toml. A machine that joins again (a lost token) keeps its ID, name and history there.
func runJoinMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines join")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		return usageError(env, "machines join: want <server> <code>: a server's url or its name in [servers], and a code from gad machines invite there")
	}
	if env.Config == nil || env.Config.GlobalDir == "" {
		return fail(env, "machines join: no global config dir to keep the token in: set HOME or GAD_HOME")
	}
	url, ok := env.Config.Servers[pos[0]]
	if !ok {
		var err error
		if url, err = config.CheckServerURL(pos[0]); err != nil {
			return fail(env, "machines join: server %v; or name one of [servers] in %s", err, filepath.Join(env.Config.GlobalDir, config.FileName))
		}
	}
	host := ""
	if env.Hostname != nil {
		host, _ = env.Hostname() //nolint:errcheck // checked just below
	}
	if host == "" {
		return fail(env, "machines join: can't tell this machine's hostname")
	}
	dir := env.Config.GlobalDir
	m, err := config.ReadMachine(dir)
	if err != nil {
		return fail(env, "machines join: %v", err)
	}
	if m.ID == "" { // this machine's first gad write: it gets its ID now
		m = config.Machine{ID: env.newID(), Name: store.MachineTitle(host)}
		if err := config.WriteMachine(dir, m); err != nil {
			return fail(env, "machines join: %v", err)
		}
	}
	body, err := json.Marshal(api.JoinRequest{Code: pos[1], MachineID: m.ID, Title: m.Name, Host: host})
	if err != nil {
		return fail(env, "%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := checkServer(ctx, url); err != nil {
		return fail(env, "machines join: %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+api.JoinPath, bytes.NewReader(body))
	if err != nil {
		return fail(env, "%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := serverClient.Do(req) // never a redirect: one could send the code over plain http, or elsewhere
	if err != nil {
		return fail(env, "machines join: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read in full below
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fail(env, "machines join: %s: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
			Exit  int    `json:"exit"`
		}
		if json.Unmarshal(raw, &e) != nil || e.Error == "" {
			return fail(env, "machines join: %s answered %s; is it a gad server?", url, resp.Status)
		}
		code := fail(env, "machines join: %s", e.Error)
		if e.Exit == ExitUsage {
			return ExitUsage
		}
		return code
	}
	var joined api.JoinResponse
	if err := json.Unmarshal(raw, &joined); err != nil || joined.Token == "" || joined.Machine.ID != m.ID {
		return fail(env, "machines join: %s answered something that isn't a join (%v)", url, err)
	}
	t := config.ServerToken{Token: joined.Token, MachineID: m.ID, JoinedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := config.SaveToken(dir, url, t); err != nil {
		return fail(env, "machines join: joined %s, but couldn't keep the token: %v; join again with a new code", url, err)
	}
	out, err := encoded(func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(joinOut{Server: url, Machine: joined.Machine})
	})
	if err != nil {
		return fail(env, "machines join: joined %s, and the token is saved, but: %v", url, err)
	}
	// The invite is used up and the token saved: a failed write is exit 3, not a failed join to retry.
	if code := writeSaved(env, out, true, "the token is in "+filepath.Join(dir, config.ServersFileName)+"; gad machines list on the server shows the machine"); code != ExitOK {
		return code
	}
	fmt.Fprintf(env.Stderr, "joined %s as %s; the token is in %s\n", url, joined.Machine.Slug, filepath.Join(dir, config.ServersFileName)) //nolint:errcheck // stderr: nowhere left to report a failed write
	return ExitOK
}

// runRevokeMachine stops a machine's token on this server, at once: run on the server's machine. Its
// history stays, and a join with a new code from gad machines invite lets it back in.
func runRevokeMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines revoke")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "machines revoke: want one <machine>, an ID or slug of gad machines list")
	}
	ref := pos[0]
	var again bool
	code = refsCommand(env, *dbPath, *dryRun, "machine", ref, "to see the result: gad machines get "+ref,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			all, err := env.machinesIn(ctx, tx)
			if err != nil {
				return nil, err
			}
			m, err := findMachine(all, ref)
			if err != nil {
				return nil, err
			}
			if m.ThisMachine {
				return nil, fmt.Errorf("machine %s is the one this runs on: revoke another machine's token, from here", m.Slug)
			}
			revoked, err := tx.RevokeMachine(ctx, m.ID)
			if err != nil {
				return nil, err
			}
			again = !revoked
			if all, err = env.machinesIn(ctx, tx); err != nil {
				return nil, err
			}
			if m, err = findMachine(all, m.ID); err != nil {
				return nil, err
			}
			return encodeMachines([]machineOut{m}, false), nil
		})
	if code == ExitOK && again {
		fmt.Fprintf(env.Stderr, "gad: warning: machine %s was revoked already; left as it was\n", ref) //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	return code
}

// runMergeMachine moves one machine's workspaces and history onto another and deletes its row: for one computer that
// got several rows, as when its hostname changed. It prints the machine that remains.
func runMergeMachine(env Env, args []string) int {
	fs := newFlagSet(env, "gad machines merge")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 2 {
		return usageError(env, "machines merge: want <from> <into>, two machines of gad machines list; <from> is deleted")
	}
	from, into := pos[0], pos[1]
	hint := "to see the result: gad machines get " + into
	return refsCommandHint(env, *dbPath, *dryRun, "machine", from, &hint,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			all, err := env.machinesIn(ctx, tx)
			if err != nil {
				return nil, err
			}
			src, err := findMachine(all, from)
			if err != nil {
				return nil, err
			}
			dst, err := findMachine(all, into)
			if err != nil {
				return nil, err
			}
			if src.ThisMachine {
				return nil, fmt.Errorf("machine %s is the one this runs on: merge the others into it, not it into another", src.Slug)
			}
			if err := tx.MergeMachines(ctx, src.ID, dst.ID); err != nil {
				return nil, fmt.Errorf("machines merge %s %s: %w", src.Slug, dst.Slug, err)
			}
			hint = "to see the result: gad machines get " + dst.ID
			if all, err = env.machinesIn(ctx, tx); err != nil {
				return nil, err
			}
			if dst, err = findMachine(all, dst.ID); err != nil {
				return nil, err
			}
			return encodeMachines([]machineOut{dst}, false), nil
		})
}

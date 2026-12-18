package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"gad/internal/plan"
	"gad/internal/store/db"
)

// Machines: every computer gad writes from has an ID, kept in its
// ~/.config/gad/machine.toml, and a machines row in each database it writes to. A hostname changes with the
// network, so it names the machine only at first.

// Machine is the computer a command runs on. Its first change in a database makes its machines row there.
type Machine struct {
	// ID is the ID in machine.toml; empty before the file exists. The first change then takes the row that the
	// upgrade to machines made for Host, or makes a new one, calls Save with its ID and title, and sets ID.
	ID   string
	Host string // the hostname now, as os.Hostname gives it; never empty
	// Save writes machine.toml, once. An error from it fails the change, so no row is made that no file names.
	Save func(id, title string) error
	// Load reads the ID in machine.toml again, "" while there's none: another gad (a command, a join) may have written
	// it since this Machine was made, as gad serve's lives for its whole run. nil to read nothing.
	Load func() (string, error)

	mu sync.Mutex // gad serve writes from several goroutines
}

// Known returns m's ID, or "" before its first change has given it one, or when machine.toml can't be read.
func (m *Machine) Known() string {
	id, _ := m.Current() //nolint:errcheck // "" for not known
	return id
}

// Current returns m's ID, from machine.toml again (Load) while it has none: "" while the file doesn't exist, and an
// error when it can't be read, so that nothing takes the hostname for this machine then.
func (m *Machine) Current() (string, error) {
	if m == nil {
		return "", nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current()
}

// current is Current with m.mu held.
func (m *Machine) current() (string, error) {
	if m.ID == "" && m.Load != nil {
		id, err := m.Load()
		if err != nil {
			return "", err
		}
		m.ID = id
	}
	return m.ID, nil
}

// machineRef is the machine a transaction writes from, as its rows name it.
type machineRef struct {
	id   sql.NullString // NULL for no machine
	slug string         // its slug, for a new workspace's; "" for no machine
}

// machine makes sure m has a row, marks it seen now, and returns it: the zero machineRef for a nil m (the store's own
// changes, and tests that record nothing about the machine they run on). Once per transaction and machine.
func (t *Tx) machine(ctx context.Context, m *Machine) (machineRef, error) {
	if m == nil {
		return machineRef{}, nil
	}
	if t.machineOf == m {
		return t.machineRef, nil
	}
	id, err := t.machineID(ctx, m, t.newID)
	if err != nil {
		return machineRef{}, err
	}
	slug, err := t.q.GetMachineSlug(ctx, id)
	if err != nil {
		return machineRef{}, err
	}
	t.machineOf, t.machineRef = m, machineRef{id: sql.NullString{String: id, Valid: true}, slug: slug}
	return t.machineRef, nil
}

// machineID makes sure m has a row, and marks it seen now.
func (t *Tx) machineID(ctx context.Context, m *Machine, newID plan.IDGen) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.current(); err != nil {
		return "", fmt.Errorf("this machine's ID: %w", err)
	}
	if m.ID == "" {
		if err := t.claimMachine(ctx, m, newID); err != nil {
			return "", err
		}
	} else if found, err := t.q.MachineExists(ctx, m.ID); err != nil {
		return "", err
	} else if !found {
		// Its first change in this database: another database (a checkout's own, or a copy) may know it already.
		if _, err := t.insertMachine(ctx, m.ID, m.Host); err != nil {
			return "", err
		}
	}
	if err := t.q.SeeMachine(ctx, db.SeeMachineParams{LastSeenAt: sql.NullString{String: t.now, Valid: true}, ID: m.ID}); err != nil {
		return "", err
	}
	return m.ID, nil
}

// claimMachine gives a machine without a machine.toml its ID: the row of its hostname, if there is one, else a new row.
func (t *Tx) claimMachine(ctx context.Context, m *Machine, newID plan.IDGen) error {
	var id, title string
	switch row, err := t.q.FindMachineByHost(ctx, m.Host); {
	case err == nil:
		id, title = row.ID, row.Title
	case errors.Is(err, sql.ErrNoRows):
		id = newID()
		if title, err = t.insertMachine(ctx, id, m.Host); err != nil {
			return err
		}
	default:
		return err
	}
	if m.Save != nil {
		if err := m.Save(id, title); err != nil {
			return fmt.Errorf("save this machine's ID: %w", err)
		}
	}
	m.ID = id
	return nil
}

// insertMachine adds a machine named after its hostname, and returns its title.
func (t *Tx) insertMachine(ctx context.Context, id, host string) (string, error) {
	title := MachineTitle(host)
	return title, t.insertMachineNamed(ctx, id, host, title)
}

// insertMachineNamed adds a machine called title, with a slug made from it.
func (t *Tx) insertMachineNamed(ctx context.Context, id, host, title string) error {
	base := NewMachineSlug(title)
	slug := base
	for n := 2; ; n++ {
		taken, err := t.q.MachineSlugTaken(ctx, slug)
		if err != nil {
			return err
		}
		if !taken {
			break
		}
		slug = fmt.Sprintf("%s-%d", base, n)
	}
	return t.q.InsertMachine(ctx, db.InsertMachineParams{
		ID: id, Slug: slug, Title: title, Host: host,
		LastSeenAt: sql.NullString{String: t.now, Valid: true}, CreatedAt: t.now, UpdatedAt: t.now,
	})
}

// MachineTitle is a machine's first name for people: its hostname without ".local" (Sams-MacBook-Pro), as the
// upgrade to machines made it.
func MachineTitle(host string) string {
	if strings.HasSuffix(strings.ToLower(host), ".local") {
		return host[:len(host)-len(".local")]
	}
	return host
}

var notMachineSlug = regexp.MustCompile(`[^a-z0-9-]`)

// MachineSlug is a machine's first name in commands: the title in lowercase, with each character other than a-z, 0-9
// and "-" as "-" (sams-macbook-pro). For the letters, digits, "." and "-" of a hostname it's what that upgrade made.
// A clash gets "-2", "-3"... where the row is made.
func MachineSlug(title string) string {
	return notMachineSlug.ReplaceAllString(strings.ToLower(title), "-")
}

// NewMachineSlug is MachineSlug as a slug can be: no "-" at either end, since one starts with a letter or digit, and
// "machine" when nothing is left ("Émile" is "mile", "Ω" is "machine").
func NewMachineSlug(title string) string {
	if s := strings.Trim(MachineSlug(title), "-"); s != "" {
		return s
	}
	return "machine"
}

// MachineRow is a machines row as `gad machines list` and `get` print it, without the token's hash.
type MachineRow struct {
	ID         string  `json:"id"`
	Slug       string  `json:"slug"`
	Title      string  `json:"title"`
	Host       string  `json:"host"`         // the hostname it was first seen with
	JoinedAt   *string `json:"joined_at"`    // when it last joined this server; nil if never
	LastSeenAt *string `json:"last_seen_at"` // when it last wrote here
	RevokedAt  *string `json:"revoked_at"`   // when its token was stopped; nil while it may run commands
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
	PolledAt   *string `json:"-"` // when its client daemon last asked for work; null if it never did
}

// Machines returns every machine, by slug.
func (t *Tx) Machines(ctx context.Context) ([]MachineRow, error) {
	rows, err := t.q.ListMachines(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]MachineRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, MachineRow{
			ID: r.ID, Slug: r.Slug, Title: r.Title, Host: r.Host, JoinedAt: strPtr(r.JoinedAt),
			LastSeenAt: strPtr(r.LastSeenAt), RevokedAt: strPtr(r.RevokedAt), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			PolledAt: strPtr(r.PolledAt),
		})
	}
	return out, nil
}

// machineSlugRe is what a machine's slug may be: a-z, 0-9 and "-", starting with a letter or digit.
var machineSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// RenameMachine gives a machine a new slug and title (`gad machines update`). Rows name a machine by its ID, so the new
// name shows everywhere, history included; machines have no history of their own. Workspace slugs keep the old name.
func (t *Tx) RenameMachine(ctx context.Context, id, slug, title string) error {
	if strings.TrimSpace(title) == "" {
		return errors.New("title is empty")
	}
	if !machineSlugRe.MatchString(slug) {
		return fmt.Errorf("slug %q: want a-z, 0-9 and -, starting with a letter or digit", slug)
	}
	all, err := t.Machines(ctx)
	if err != nil {
		return err
	}
	for _, m := range all {
		if m.Slug == slug && m.ID != id {
			return fmt.Errorf("slug %s is machine %s's; pick another", slug, m.ID)
		}
	}
	return t.q.SetMachineName(ctx, db.SetMachineNameParams{Slug: slug, Title: title, UpdatedAt: t.now, ID: id})
}

// MachineChanges returns every change made on one machine, in any plan, and their items, oldest first
// (`gad changes list --machine`).
func (t *Tx) MachineChanges(ctx context.Context, id string) ([]ChangeRow, []ChangeItem, error) {
	cs, err := t.q.ListChangesByMachine(ctx, nullStr(&id))
	if err != nil {
		return nil, nil, err
	}
	is, err := t.q.ListChangeItemsByMachine(ctx, nullStr(&id))
	if err != nil {
		return nil, nil, err
	}
	changes, err := t.changeRows(ctx, cs)
	if err != nil {
		return nil, nil, err
	}
	return changes, changeItems(is), nil
}

// Joining a server. On the server, `gad machines invite` stores a one-time code's hash; on the client, `gad
// machines join` sends the code with its machine's ID and name, and gets a token, whose hash the server keeps. Neither
// the code nor the token is stored: the code is shown once, and the token stays on the client.

// ErrInvite is a join refused for its code: unknown, expired or used. Its message says which.
var ErrInvite = errors.New("invite refused")

// NewInviteCode makes a one-time code to paste on another machine: 80 random bits, as four groups of four letters and
// digits ("k3mz-q7xa-…").
func NewInviteCode() (string, error) {
	b := make([]byte, 10)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := strings.ToLower(base32.StdEncoding.EncodeToString(b))
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16], nil
}

// NewMachineToken makes a machine's token: 256 random bits.
func NewMachineToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "gad_" + base64.RawURLEncoding.EncodeToString(b), nil
}

// HashSecret is what the server keeps of a code or a token: its hex SHA-256. Both are random and long, so a slow hash
// adds nothing. A code is read as typed: case, spaces and "-" don't count.
func HashSecret(s string) string {
	if !strings.HasPrefix(s, "gad_") {
		s = strings.Map(func(r rune) rune {
			if r == '-' || r == ' ' {
				return -1
			}
			return unicode.ToLower(r)
		}, s)
	}
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// AddInvite stores an invite whose code has hash codeHash, good until expires.
func (t *Tx) AddInvite(ctx context.Context, codeHash string, expires time.Time, forMachine string) error {
	var target sql.NullString
	if forMachine != "" {
		found, err := t.q.MachineExists(ctx, forMachine)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("machine %s: not found", forMachine)
		}
		target = sql.NullString{String: forMachine, Valid: true}
	}
	return t.q.InsertInvite(ctx, db.InsertInviteParams{
		ID: t.newID(), ForMachineID: target, CodeHash: codeHash, ExpiresAt: expires.UTC().Format(timeFormat),
		CreatedAt: t.now, UpdatedAt: t.now,
	})
}

// Join is what a machine sends to join a server, with the hash of the token the server made for it.
type Join struct {
	CodeHash  string
	MachineID string // the ID in its machine.toml
	Title     string // its name; a machine the server knows keeps the one it has
	Host      string // its hostname
	TokenHash string
}

// JoinMachine uses an invite to give a machine a token. A plain invite only adds a machine the server doesn't know. One
// made for a machine it knows (gad machines invite --machine: a join again after a lost token, or after a revoke) lets
// only that machine back in: it keeps its name and history, gets the new token, its old one stops working, and a revoke
// is undone. Either way the invite can't be used again.
func (t *Tx) JoinMachine(ctx context.Context, j Join) (MachineRow, error) {
	if !plan.ValidID(j.MachineID) {
		return MachineRow{}, fmt.Errorf("machine_id %q isn't a gad ID", j.MachineID)
	}
	if strings.TrimSpace(j.Host) == "" {
		return MachineRow{}, errors.New("host is empty")
	}
	inv, err := t.q.FindInvite(ctx, j.CodeHash)
	if errors.Is(err, sql.ErrNoRows) {
		return MachineRow{}, fmt.Errorf("%w: no such code; check it, or make another with gad machines invite on the server", ErrInvite)
	}
	if err != nil {
		return MachineRow{}, err
	}
	if inv.UsedAt.Valid {
		return MachineRow{}, fmt.Errorf("%w: this code was used at %s; make another with gad machines invite on the server", ErrInvite, inv.UsedAt.String)
	}
	if inv.ExpiresAt <= t.now { // both are timeFormat, in UTC, so they sort as times
		return MachineRow{}, fmt.Errorf("%w: this code expired at %s; make another with gad machines invite on the server", ErrInvite, inv.ExpiresAt)
	}
	found, err := t.q.MachineExists(ctx, j.MachineID)
	if err != nil {
		return MachineRow{}, err
	}
	switch {
	case inv.ForMachineID.Valid && inv.ForMachineID.String != j.MachineID:
		return MachineRow{}, fmt.Errorf("%w: this code is for machine %s, not %s; make a code for this one with gad machines invite on the server",
			ErrInvite, inv.ForMachineID.String, j.MachineID)
	case !inv.ForMachineID.Valid && found:
		return MachineRow{}, fmt.Errorf("%w: this server knows machine %s already, and this code is only for a new one. "+
			"To let it back in, make a code for it on the server: gad machines invite --machine %s", ErrInvite, j.MachineID, j.MachineID)
	}
	if !found {
		title := strings.TrimSpace(j.Title)
		if title == "" {
			title = MachineTitle(j.Host)
		}
		if err := t.insertMachineNamed(ctx, j.MachineID, j.Host, title); err != nil {
			return MachineRow{}, err
		}
	}
	if err := t.q.SetMachineToken(ctx, db.SetMachineTokenParams{
		TokenHash: sql.NullString{String: j.TokenHash, Valid: true}, JoinedAt: sql.NullString{String: t.now, Valid: true},
		UpdatedAt: t.now, ID: j.MachineID,
	}); err != nil {
		return MachineRow{}, err
	}
	if err := t.q.UseInvite(ctx, db.UseInviteParams{
		MachineID: sql.NullString{String: j.MachineID, Valid: true}, UsedAt: sql.NullString{String: t.now, Valid: true},
		UpdatedAt: t.now, ID: inv.ID,
	}); err != nil {
		return MachineRow{}, err
	}
	all, err := t.Machines(ctx)
	if err != nil {
		return MachineRow{}, err
	}
	for _, m := range all {
		if m.ID == j.MachineID {
			return m, nil
		}
	}
	return MachineRow{}, fmt.Errorf("machine %s: not found after its join", j.MachineID)
}

// ErrToken is a command refused for its token: unknown, or (ErrRevoked) of a revoked machine. Its message says which.
var (
	ErrToken   = errors.New("token refused")
	ErrRevoked = fmt.Errorf("%w: machine revoked", ErrToken)
)

// MachineByToken finds the machine a token names, and marks it seen now. A revoked machine is refused with
// its name, so the person at it knows to join again.
func (t *Tx) MachineByToken(ctx context.Context, token string) (MachineRow, error) {
	id, err := t.q.FindMachineByToken(ctx, sql.NullString{String: HashSecret(token), Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		return MachineRow{}, fmt.Errorf("%w: this server doesn't know the token; join it again with a code from gad machines invite there", ErrToken)
	}
	if err != nil {
		return MachineRow{}, err
	}
	all, err := t.Machines(ctx)
	if err != nil {
		return MachineRow{}, err
	}
	for _, m := range all {
		if m.ID != id {
			continue
		}
		if m.RevokedAt != nil {
			return MachineRow{}, fmt.Errorf("%w: machine %s (%s) was revoked at %s; join again with a code from gad machines invite on the server",
				ErrRevoked, m.Slug, m.ID, *m.RevokedAt)
		}
		if err := t.q.SeeMachine(ctx, db.SeeMachineParams{LastSeenAt: sql.NullString{String: t.now, Valid: true}, ID: id}); err != nil {
			return MachineRow{}, err
		}
		now := t.now
		m.LastSeenAt = &now
		return m, nil
	}
	return MachineRow{}, fmt.Errorf("machine %s: not found", id)
}

// RevokeMachine stops a machine's token at once (`gad machines revoke`). The machine and its history stay; a
// join with a new code undoes it. It reports false when the machine was revoked already, and leaves it as it was.
func (t *Tx) RevokeMachine(ctx context.Context, id string) (bool, error) {
	all, err := t.Machines(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range all {
		if m.ID == id {
			if m.RevokedAt != nil {
				return false, nil
			}
			return true, t.q.RevokeMachine(ctx, db.RevokeMachineParams{RevokedAt: sql.NullString{String: t.now, Valid: true}, UpdatedAt: t.now, ID: id})
		}
	}
	return false, fmt.Errorf("machine %s: not found", id)
}

// MergeMachines moves everything recorded for machine from (workspaces, changes, runs and their stages, comments, jobs, invites) onto
// machine into, and deletes from's row (`gad machines merge`). It's for one computer that got several rows, such as
// after its hostname changed. It refuses when from still has a working token, since the row would take it along, and
// when both machines have a workspace for the same repo, directory and branch. Workspace slugs keep the old name.
func (t *Tx) MergeMachines(ctx context.Context, from, into string) error {
	if from == into {
		return errors.New("a machine can't be merged into itself")
	}
	for _, id := range []string{from, into} {
		found, err := t.q.MachineExists(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("machine %s: not found", id)
		}
	}
	live, err := t.q.MachineHasToken(ctx, from)
	if err != nil {
		return err
	}
	if live {
		return errors.New("its token still works: run gad machines revoke on it first")
	}
	clash, err := t.q.MergeClashingWorkspaces(ctx, db.MergeClashingWorkspacesParams{MachineID: nullStr(&into), MachineID_2: nullStr(&from)})
	if err != nil {
		return err
	}
	if len(clash) > 0 {
		return fmt.Errorf("both machines have a workspace for %s: nothing was changed", strings.Join(clash, ", "))
	}
	to, was := nullStr(&into), nullStr(&from)
	steps := []func() error{
		func() error {
			return t.q.MergeMachineWorkspaces(ctx, db.MergeMachineWorkspacesParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineChanges(ctx, db.MergeMachineChangesParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineRuns(ctx, db.MergeMachineRunsParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineRunStages(ctx, db.MergeMachineRunStagesParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineComments(ctx, db.MergeMachineCommentsParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineJobs(ctx, db.MergeMachineJobsParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineInvites(ctx, db.MergeMachineInvitesParams{MachineID: to, MachineID_2: was})
		},
		func() error {
			return t.q.MergeMachineInviteTargets(ctx, db.MergeMachineInviteTargetsParams{ForMachineID: to, ForMachineID_2: was})
		},
		func() error { return t.q.DeleteMachine(ctx, from) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

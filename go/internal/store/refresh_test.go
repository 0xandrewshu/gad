package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gad/internal/plan"
)

// savePlan stores a plan in the database at path.
func savePlan(t *testing.T, path, slug string) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test
	doc := plan.Document{Plan: plan.Plan{ID: plan.NewID(), Slug: slug, Title: slug, Status: "active"}}
	if _, err := s.Save(ctx, doc); err != nil {
		t.Fatal(err)
	}
}

func planCountAt(t *testing.T, path string) int {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close() //nolint:errcheck // test
	n, err := s.planCount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRefresh: a copy takes what the original has got since, with a backup, unless that would lose something.
func TestRefresh(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	from, path := filepath.Join(dir, "shared.db"), filepath.Join(dir, "own", "gad.db")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	savePlan(t, from, "one")
	if err := CopyFile(ctx, from, path); err != nil {
		t.Fatal(err)
	}
	refresh := func(state string, plans int) Refreshed {
		t.Helper()
		r, err := Refresh(ctx, from, path, BackupOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if r.State != state {
			t.Errorf("%+v, want %s", r, state)
		}
		if n := planCountAt(t, path); n != plans {
			t.Errorf("%d plans, want %d", n, plans)
		}
		return r
	}
	refresh(RefreshCurrent, 1)

	savePlan(t, from, "two")
	// One that only has it open, and reads nothing, counts too.
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if r := refresh(RefreshInUse, 1); r.Behind == 0 {
		t.Errorf("in use: %+v", r)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r := refresh(RefreshDone, 2)
	if r.Behind == 0 || r.Own != 0 {
		t.Errorf("%+v", r)
	}
	if n := planCountAt(t, r.Backup); n != 1 {
		t.Errorf("the backup has %d plans", n)
	}
	// It's of the kind that never pushes out the ones from before an upgrade.
	if kind, _, _ := parseBackupName(backupName(path, r.Backup)); kind != kindPrerestore {
		t.Errorf("the backup %s is of kind %q", r.Backup, kind)
	}
	refresh(RefreshCurrent, 2)

	savePlan(t, path, "mine")
	refresh(RefreshCurrent, 3) // not behind, so there's nothing to say about its own
	savePlan(t, from, "three")
	if r := refresh(RefreshOwn, 3); r.Own == 0 || r.Behind == 0 {
		t.Errorf("%+v", r)
	}
}

// TestRefreshKeepsAConversation: what's written on a request moves neither the history nor the request, and is a write
// all the same.
func TestRefreshKeepsAConversation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	from, path := filepath.Join(dir, "shared.db"), filepath.Join(dir, "own.db")
	savePlan(t, from, "one")
	write := func(path string, fn func(*Tx) error) {
		t.Helper()
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.Update(ctx, fn), s.Close()); err != nil {
			t.Fatal(err)
		}
	}
	var slug string
	write(from, func(tx *Tx) error {
		body := "Why?"
		r, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: &body})
		slug = r.Slug
		return err
	})
	if err := CopyFile(ctx, from, path); err != nil {
		t.Fatal(err)
	}
	write(path, func(tx *Tx) error { _, err := tx.AddRequestComment(ctx, slug, "And this?"); return err })
	savePlan(t, from, "two")
	if r, err := Refresh(ctx, from, path, BackupOptions{}); err != nil || r.State != RefreshOwn || r.Own != 1 {
		t.Errorf("%+v, %v: the message would be lost", r, err)
	}
}

// TestRefreshCountsWhatNoChangeHas: what an agent started, and a request, aren't in a change, but are writes.
func TestRefreshCountsWhatNoChangeHas(t *testing.T) {
	t.Parallel()
	w := func(logged []string, requests map[string]string) writes {
		m := map[string]bool{}
		for _, id := range logged {
			m[id] = true
		}
		return writes{logged: m, stamped: requests}
	}
	open := func(w writes, ids ...string) writes {
		w.invites = map[string]bool{}
		for _, id := range ids {
			w.invites[id] = true
		}
		return w
	}
	for _, c := range []struct {
		name         string
		theirs, ours writes
		want         Refreshed
	}{
		{"a new request there", w([]string{"a"}, map[string]string{"r": "2026-12-01"}), w([]string{"a"}, nil), Refreshed{State: RefreshDone, Behind: 1}},
		{"a later update of one here", w([]string{"a", "b"}, map[string]string{"r": "2026-12-01"}), w([]string{"a"}, map[string]string{"r": "2026-12-02"}), Refreshed{State: RefreshOwn, Behind: 1, Own: 1}},
		{"a later update of one there", w([]string{"a"}, map[string]string{"r": "2026-12-02"}), w([]string{"a"}, map[string]string{"r": "2026-12-01"}), Refreshed{State: RefreshDone, Behind: 1}},
		{"only here", w(nil, nil), w([]string{"a"}, nil), Refreshed{State: RefreshCurrent, Own: 1}},
		{"an open invite there", open(w([]string{"a", "b"}, nil), "i"), w([]string{"a"}, nil), Refreshed{State: RefreshDone, Behind: 1}},
		{"an open invite here", w([]string{"a", "b"}, nil), open(w([]string{"a"}, nil), "i"), Refreshed{State: RefreshOwn, Behind: 1, Own: 1}},
	} {
		if got := compareWrites(c.theirs, c.ours); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestRefreshVersions: an older original is copied at this gad's version and stays as it was, and a newer one is refused.
func TestRefreshVersions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	from, path := filepath.Join(dir, "shared.db"), filepath.Join(dir, "gad.db")
	savePlan(t, from, "one")
	if err := CopyFile(ctx, from, path); err != nil {
		t.Fatal(err)
	}
	savePlan(t, from, "two")
	step := func(do string) {
		t.Helper()
		s, err := Open(ctx, from)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close() //nolint:errcheck // test
		if do == "down" {
			p, err := NewProvider(s.DB())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Down(ctx); err != nil {
				t.Fatal(err)
			}
			return
		}
		if _, err := s.DB().ExecContext(ctx, "INSERT INTO goose_db_version (version_id, is_applied) VALUES (9999, 1)"); err != nil {
			t.Fatal(err)
		}
	}
	step("down")
	before, known, err := Version(ctx, from)
	if err != nil || before >= known {
		t.Fatalf("version %d of %d, %v", before, known, err)
	}
	if r, err := Refresh(ctx, from, path, BackupOptions{}); err != nil || r.State != RefreshDone {
		t.Fatalf("%+v, %v", r, err)
	}
	if v, _, err := Version(ctx, from); err != nil || v != before {
		t.Errorf("the original went from version %d to %d, %v", before, v, err)
	}
	if v, _, err := Version(ctx, path); err != nil || v != known {
		t.Errorf("the copy is at version %d, not %d, %v", v, known, err)
	}
	if n := planCountAt(t, path); n != 2 {
		t.Errorf("%d plans", n)
	}

	step("newer")
	var newer *NewerError
	if _, err := Refresh(ctx, from, path, BackupOptions{}); !errors.As(err, &newer) || newer.Path != from {
		t.Errorf("a newer original: %v", err)
	}
}

// TestRefreshMachines: a copy lets in no machine that joined the original, nor one with an invite from there, also after a
// refresh that a later change of the machine there brings. One that joined the copy itself stays.
func TestRefreshMachines(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	from, path := filepath.Join(dir, "shared.db"), filepath.Join(dir, "own.db")
	at := func(path string, fn func(*Tx) error) {
		t.Helper()
		s, err := Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.Update(ctx, fn), s.Close()); err != nil {
			t.Fatal(err)
		}
	}
	join := func(tx *Tx, code, id, host, token string) error {
		_, err := tx.JoinMachine(ctx, Join{CodeHash: HashSecret(code), MachineID: id, Host: host, TokenHash: HashSecret(token)})
		return err
	}
	invite := func(tx *Tx, code string) error {
		return tx.AddInvite(ctx, HashSecret(code), time.Now().Add(time.Hour), "")
	}
	refresh := func(want string) {
		t.Helper()
		if r, err := Refresh(ctx, from, path, BackupOptions{}); err != nil || r.State != want {
			t.Errorf("refresh: %+v, %v, want %s", r, err, want)
		}
	}
	laptop := plan.NewID()
	nobodyIn := func(when string) {
		t.Helper()
		at(path, func(tx *Tx) error {
			if _, err := tx.MachineByToken(ctx, "gad_laptop"); !errors.Is(err, ErrToken) {
				t.Errorf("%s: the original's token gives %v in the copy", when, err)
			}
			if err := join(tx, "unused", plan.NewID(), "other", "gad_other"); !errors.Is(err, ErrInvite) {
				t.Errorf("%s: the original's invite gives %v in the copy", when, err)
			}
			return nil
		})
	}

	savePlan(t, from, "one")
	at(from, func(tx *Tx) error {
		return errors.Join(invite(tx, "used"), join(tx, "used", laptop, "laptop", "gad_laptop"), invite(tx, "unused"))
	})
	if err := CopyFile(ctx, from, path); err != nil {
		t.Fatal(err)
	}
	refresh(RefreshCurrent) // what the copy leaves out isn't a write
	nobodyIn("a new copy")

	// Revoked in the copy, then changed in the original: the later change wins, and must not let it in.
	at(path, func(tx *Tx) error { _, err := tx.RevokeMachine(ctx, laptop); return err })
	at(from, func(tx *Tx) error { return tx.RenameMachine(ctx, laptop, "laptop-2", "Laptop 2") })
	s, err := Open(ctx, from)
	if err != nil {
		t.Fatal(err)
	}
	// Later than the revoke, whatever the computer's clock did in between.
	_, err = s.DB().ExecContext(ctx, "UPDATE machines SET updated_at = '2099-01-01T00:00:00.000000Z' WHERE id = ?", laptop)
	if err = errors.Join(err, s.Close()); err != nil {
		t.Fatal(err)
	}
	refresh(RefreshDone)
	nobodyIn("after a refresh")
	at(from, func(tx *Tx) error {
		_, err := tx.MachineByToken(ctx, "gad_laptop")
		return err // the original is only read
	})

	// An invite made in the copy that nobody has used yet keeps the copy as it is: its machine hasn't joined yet.
	at(path, func(tx *Tx) error { return invite(tx, "pending") })
	savePlan(t, from, "half")
	refresh(RefreshOwn)
	at(path, func(tx *Tx) error { return join(tx, "pending", plan.NewID(), "phone", "gad_phone") })

	tablet := plan.NewID()
	at(path, func(tx *Tx) error {
		return errors.Join(invite(tx, "own"), join(tx, "own", tablet, "tablet", "gad_tablet"))
	})
	savePlan(t, from, "two") // what there is to bring over
	refresh(RefreshOwn)
	at(path, func(tx *Tx) error { _, err := tx.MachineByToken(ctx, "gad_tablet"); return err })
}

// TestRefreshUpgrade: a refresh that also upgrades the copy keeps the way back to an older gad, as any upgrade does.
func TestRefreshUpgrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	from, path := filepath.Join(dir, "shared.db"), filepath.Join(dir, "own.db")
	savePlan(t, from, "one")
	if err := CopyFile(ctx, from, path); err != nil {
		t.Fatal(err)
	}
	savePlan(t, from, "two")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Down(ctx)
	if err = errors.Join(err, s.Close()); err != nil {
		t.Fatal(err)
	}
	old, _, err := Version(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Refresh(ctx, from, path, BackupOptions{})
	if err != nil || r.State != RefreshDone {
		t.Fatalf("%+v, %v", r, err)
	}
	if kind, _, _ := parseBackupName(backupName(path, r.Backup)); kind != kindMigration {
		t.Errorf("the backup %s is of kind %q", r.Backup, kind)
	}
	if v, _, err := Version(ctx, r.Backup); err != nil || v != old {
		t.Errorf("the backup is at version %d, not %d: %v", v, old, err)
	}
}

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"gad/internal/plan"
)

// machineRow reads the machine with id, failing when there's none.
func machineRow(t *testing.T, s *Store, id string) (slug, title, host, lastSeen string) {
	t.Helper()
	if err := s.DB().QueryRow("SELECT slug, title, host, COALESCE(last_seen_at, '') FROM machines WHERE id = ?", id).
		Scan(&slug, &title, &host, &lastSeen); err != nil {
		t.Fatalf("machine %s: %v", id, err)
	}
	return slug, title, host, lastSeen
}

// write saves one change made on m.
func write(t *testing.T, s *Store, m *Machine, title string) error {
	t.Helper()
	s.SetChange(Change{Actor: "me", Command: "plans update", Machine: m})
	d := basic(t)
	d.Plan.Title = title
	_, err := s.Save(context.Background(), d)
	return err
}

// The first change of a machine without a machine.toml makes its row and saves its ID; the next reuses it, and a new
// hostname keeps the machine.
func TestMachineFirstWrite(t *testing.T) {
	s, _ := openTemp(t)
	var saved []string
	m := &Machine{Host: "Sams-MacBook-Pro.local", Save: func(id, title string) error {
		saved = append(saved, id, title)
		return nil
	}}
	if err := write(t, s, m, "one"); err != nil {
		t.Fatal(err)
	}
	if m.ID == "" || len(saved) != 2 || saved[0] != m.ID || saved[1] != "Sams-MacBook-Pro" {
		t.Fatalf("ID %q, saved %q", m.ID, saved)
	}
	slug, title, host, seen := machineRow(t, s, m.ID)
	if slug != "sams-macbook-pro" || title != "Sams-MacBook-Pro" || host != "Sams-MacBook-Pro.local" || seen == "" {
		t.Errorf("row: %q %q %q %q", slug, title, host, seen)
	}

	m.Host = "Sams-MBP.home" // another network
	if err := write(t, s, m, "two"); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 2 || count(t, s, "machines") != 1 {
		t.Errorf("a second change saved %q, and there are %d machines", saved, count(t, s, "machines"))
	}
	if _, _, host, _ := machineRow(t, s, m.ID); host != "Sams-MacBook-Pro.local" {
		t.Errorf("host changed to %q: it's the one first seen", host)
	}
}

// A machine without a machine.toml takes the row its hostname already has (the backfill's); one whose ID this database
// doesn't know gets a row, with "-2" when its slug is taken.
func TestMachineClaimAndClash(t *testing.T) {
	s, _ := openTemp(t)
	const backfilled = "01a24ead-0000-7000-8000-000000000001"
	if _, err := s.DB().Exec(`INSERT INTO machines (id, slug, title, host, created_at, updated_at)
		VALUES (?, 'mini', 'mini', 'mini.local', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z')`, backfilled); err != nil {
		t.Fatal(err)
	}
	var title string
	m := &Machine{Host: "mini.local", Save: func(_, t string) error { title = t; return nil }}
	if err := write(t, s, m, "one"); err != nil {
		t.Fatal(err)
	}
	if m.ID != backfilled || title != "mini" || count(t, s, "machines") != 1 {
		t.Errorf("took %q (title %q), %d machines; want the backfilled row", m.ID, title, count(t, s, "machines"))
	}

	other := &Machine{ID: "01a24ead-0000-7000-8000-000000000002", Host: "MINI.local"}
	if err := write(t, s, other, "two"); err != nil {
		t.Fatal(err)
	}
	if slug, title, _, _ := machineRow(t, s, other.ID); slug != "mini-2" || title != "MINI" {
		t.Errorf("clash: slug %q, title %q", slug, title)
	}
}

// When machine.toml can't be written, nothing is saved: no row names a machine that no file does.
func TestMachineSaveFails(t *testing.T) {
	s, _ := openTemp(t)
	m := &Machine{Host: "box", Save: func(string, string) error { return errors.New("disk full") }}
	if err := write(t, s, m, "one"); err == nil {
		t.Fatal("the write went through")
	}
	if m.ID != "" || count(t, s, "machines") != 0 {
		t.Errorf("ID %q, %d machines", m.ID, count(t, s, "machines"))
	}
}

func TestMachineSlug(t *testing.T) {
	for host, want := range map[string]string{
		"Sams-MacBook-Pro.local": "sams-macbook-pro",
		"build.example.com":      "build-example-com",
		"box_1":                  "box-1",
	} {
		if got := MachineSlug(MachineTitle(host)); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
}

// A comment names the machine it was written on, and so does its history.
func TestCommentMachine(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, withAction(t)).Doc
	m := &Machine{ID: "01a24ead-0000-7000-8000-00000000000c", Host: "box"}
	s.SetChange(Change{Actor: "me", Command: "comments create", Machine: m})
	if err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(d.Blockers[0].ID), Kind: plan.CommentPlain, Body: "x"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var onRow, inHistory string
	if err := s.DB().QueryRow(`SELECT c.machine_id, json_extract(i.row, '$.machine_id') FROM comments c
		JOIN change_items i ON i.entity = 'comments' AND i.row_id = c.id`).Scan(&onRow, &inHistory); err != nil {
		t.Fatal(err)
	}
	if onRow != m.ID || inHistory != m.ID {
		t.Errorf("comment's machine %q, in its history %q; want %s", onRow, inHistory, m.ID)
	}
}

// Undoing the delete of a comment recorded before machines, whose snapshots have no machine_id, gives it the machine of
// its host, as the backfill gave the comments that were live then, not NULL.
func TestUndoLegacyCommentMachine(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := save(t, s, withAction(t)).Doc
	m := &Machine{ID: "01a24ead-0000-7000-8000-00000000000d", Host: "box"}
	s.SetChange(Change{Actor: "me", Command: "comments create", Machine: m})
	var id string
	host := "box"
	if err := s.Update(ctx, func(tx *Tx) error {
		c, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(d.Blockers[0].ID), Kind: plan.CommentPlain, Body: "x", Host: &host})
		id = c.ID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.DeleteComments(ctx, []string{id}); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE change_items SET row = json_remove(row, '$.machine_id') WHERE entity = 'comments'`); err != nil {
		t.Fatal(err)
	}
	var del string
	if err := s.DB().QueryRow(`SELECT max(id) FROM changes`).Scan(&del); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Undo(ctx, []string{del}, UndoStop); return err }); err != nil {
		t.Fatal(err)
	}
	var machine string
	if err := s.DB().QueryRow(`SELECT COALESCE(machine_id, 'NULL') FROM comments WHERE id = ?`, id).Scan(&machine); err != nil {
		t.Fatal(err)
	}
	if machine != m.ID {
		t.Errorf("the comment came back with machine %s; want %s", machine, m.ID)
	}
}

// A new slug starts with a letter or digit, from any title ("Émile" made "-mile", refused).
func TestNewMachineSlug(t *testing.T) {
	for title, want := range map[string]string{"Émile": "mile", "Ω": "machine", "Mac Mini": "mac-mini", "-x-": "x"} {
		if got := NewMachineSlug(title); got != want {
			t.Errorf("NewMachineSlug(%q) = %q, want %q", title, got, want)
		}
	}
}

// A Machine made before machine.toml existed takes the ID another gad wrote to the file since, not the row of its
// hostname, which may be another machine's.
func TestMachineReloadsID(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.DB().Exec(`INSERT INTO machines (id, slug, title, host, created_at, updated_at)
		VALUES ('01a24ead-0000-7000-8000-000000000001', 'mini', 'mini', 'mini.local', 't', 't')`); err != nil {
		t.Fatal(err)
	}
	const onDisk = "01a24ead-0000-7000-8000-000000000009"
	saved := false
	m := &Machine{
		Host: "mini.local", Load: func() (string, error) { return onDisk, nil },
		Save: func(string, string) error { saved = true; return nil },
	}
	if err := write(t, s, m, "one"); err != nil {
		t.Fatal(err)
	}
	if m.ID != onDisk || saved {
		t.Errorf("ID %s, saved %v; want %s from the file, and no save", m.ID, saved, onDisk)
	}
	m = &Machine{Host: "mini.local", Load: func() (string, error) { return "", errors.New("permission denied") }}
	if err := write(t, s, m, "two"); err == nil {
		t.Error("an unreadable machine.toml: the write was saved")
	}
}

// MergeMachines moves one machine's changes onto another and deletes its row; it refuses itself, a live token and a
// machine that doesn't exist.
func TestMergeMachines(t *testing.T) {
	s, _ := openTemp(t)
	old := &Machine{Host: "old.local", Save: func(string, string) error { return nil }}
	cur := &Machine{Host: "new.local", Save: func(string, string) error { return nil }}
	if err := write(t, s, old, "one"); err != nil {
		t.Fatal(err)
	}
	if err := write(t, s, cur, "two"); err != nil {
		t.Fatal(err)
	}
	merge := func(from, into string) error {
		return s.Update(context.Background(), func(tx *Tx) error { return tx.MergeMachines(context.Background(), from, into) })
	}
	if err := merge(old.ID, old.ID); err == nil {
		t.Error("merged into itself")
	}
	if err := merge(old.ID, "nope"); err == nil {
		t.Error("merged into a machine that doesn't exist")
	}
	if _, err := s.DB().Exec("UPDATE machines SET token_hash = 'x' WHERE id = ?", old.ID); err != nil {
		t.Fatal(err)
	}
	if err := merge(old.ID, cur.ID); err == nil {
		t.Error("merged a machine with a live token")
	}
	if _, err := s.DB().Exec("UPDATE machines SET revoked_at = '2026-12-09T00:00:00Z' WHERE id = ?", old.ID); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Update(ctx, func(tx *Tx) error {
		return tx.ClaimRun(ctx, RunStage{Entity: RunRequest, RowID: "r", Session: "serve-x", Kind: "check", Stage: StageQueued, MachineID: old.ID}, time.Minute)
	}); err != nil {
		t.Fatal(err)
	}
	if err := merge(old.ID, cur.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.View(ctx, func(tx *Tx) error {
		st, err := tx.LastRunStage(ctx, RunRequest, "r", "check")
		if err == nil && (st == nil || st.MachineID != cur.ID) {
			t.Errorf("the stage of a run on it: %+v, want it on the remaining machine", st)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var n, left int
	if err := s.DB().QueryRow("SELECT count(*) FROM changes WHERE machine_id = ?", cur.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := s.DB().QueryRow("SELECT count(*) FROM machines WHERE id = ?", old.ID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if n != 2 || left != 0 {
		t.Errorf("changes on the remaining machine: %d (want 2), rows left for the merged one: %d", n, left)
	}
}

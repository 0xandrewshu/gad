package store

import (
	"context"
	"testing"
)

// TestMachinesMigration takes rows made before machines through 00017: each
// hostname becomes a machine, every row keeps where it came from, and down then up again makes the same machines.
func TestMachinesMigration(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	exec := func(q string) error { _, err := s.DB().ExecContext(ctx, q); return err }
	must := func(q string) {
		t.Helper()
		if err := exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	str := func(q string) (v string) {
		t.Helper()
		var ns *string
		if err := s.DB().QueryRowContext(ctx, q).Scan(&ns); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if ns == nil {
			return "NULL"
		}
		return *ns
	}

	// Two hostnames that differ only in case, and one seen only in a change. The IDs are UUIDv7s in the order
	// the rows were made, so each machine's ID is its oldest row's with the last digit moved on by one.
	const (
		w1, w2, w3 = "01a00000-0000-7000-8000-000000000001", "01a00000-0000-7000-8000-000000000003", "01a00000-0000-7000-8000-00000000000a"
		c1         = "01a00000-0000-7000-8000-000000000005"
		m1, m2, m3 = "01a00000-0000-7000-8000-000000000002", "01a00000-0000-7000-8000-000000000004", "01a00000-0000-7000-8000-000000000006"
	)
	must(`INSERT INTO workspaces (id, slug, host, repo, directory, branch, created_at, updated_at) VALUES
		('` + w1 + `', 'a', 'Mac.local', 'r', '~/r', 'main', 't1', 't1'),
		('` + w2 + `', 'b', 'mac.local', 'r', '~/r', 'main', 't2', 't2'),
		('` + w3 + `', 'c', 'Mac.local', 'r', '~/r', 'feat', 't4', 't4')`)
	must(`INSERT INTO changes (id, actor, command, host, created_at) VALUES ('` + c1 + `', 'user', 'plans get', 'Other_Box', 't3')`)
	must(`INSERT INTO runs (id, workspace_id, entity, row_id, action, session, created_at) VALUES
		('run1', '` + w2 + `', 'tasks', 'k', 'started', 's', 't5'),
		('run2', NULL, 'tasks', 'k', 'started', 's', 't6')`)
	must(`INSERT INTO requests (id, slug, title, kind, status, actor, created_at, updated_at) VALUES ('r', '1', 'R', 'general', 'queued', 'user', 't', 't')`)
	must(`INSERT INTO comments (id, request_id, kind, body, actor, host, created_at, updated_at) VALUES
		('cm1', 'r', 'comment', 'b', 'user', 'mac.local', 't7', 't7'), ('cm2', 'r', 'comment', 'b', 'user', NULL, 't8', 't8')`)

	for round := range 2 {
		if _, err := p.UpTo(ctx, 17); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for _, c := range []struct{ q, want string }{
			{
				`SELECT group_concat(id || ' ' || slug || ' ' || title || ' ' || host || ' ' || created_at || ' ' || last_seen_at, '; ') FROM (SELECT * FROM machines ORDER BY id)`,
				m1 + " mac Mac Mac.local t1 t4; " + m2 + " mac-2 mac mac.local t2 t7; " + m3 + " other-box Other_Box Other_Box t3 t3",
			},
			{`SELECT group_concat(machine_id, ' ') FROM (SELECT machine_id FROM workspaces ORDER BY id)`, m1 + " " + m2 + " " + m1},
			{`SELECT machine_id FROM changes`, m3},
			{`SELECT group_concat(COALESCE(machine_id, 'NULL'), ' ') FROM (SELECT machine_id FROM comments ORDER BY id)`, m2 + " NULL"},
			{`SELECT group_concat(COALESCE(machine_id, 'NULL'), ' ') FROM (SELECT machine_id FROM runs ORDER BY id)`, m2 + " NULL"},
		} {
			if got := str(c.q); got != c.want {
				t.Errorf("round %d: %s\n got %s\nwant %s", round, c.q, got, c.want)
			}
		}
		if _, err := p.DownTo(ctx, 16); err != nil {
			t.Fatalf("round %d: down: %v", round, err)
		}
		if got := str(`SELECT count(*) FROM workspaces`) + str(`SELECT count(*) FROM runs`) + str(`SELECT count(*) FROM changes`) + str(`SELECT count(*) FROM comments`); got != "3212" {
			t.Errorf("round %d: down kept %s workspaces, runs, changes and comments; want 3212", round, got)
		}
	}

	// One place on two machines is two workspaces, which the index before machines can't hold: down refuses.
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	must(`INSERT INTO workspaces (id, slug, host, repo, directory, branch, machine_id, created_at, updated_at) VALUES
		('w4', 'd', 'Mac.local', 'r', '~/r', 'main', '` + m3 + `', 't7', 't7')`)
	if err := exec(`INSERT INTO workspaces (id, slug, host, repo, directory, branch, machine_id, created_at, updated_at) VALUES
		('w5', 'e', 'x', 'r', '~/r', 'main', '` + m1 + `', 't8', 't8')`); err == nil {
		t.Error("two workspaces for one place on one machine were stored")
	}
	if _, err := p.DownTo(ctx, 16); err == nil {
		t.Error("down with one place on two machines: no error")
	}
}

// TestMachinesMigrationSlugs: a numbered slug that is another hostname's own doesn't stop the upgrade on the UNIQUE
// slug: mini-2.local keeps mini-2, and MINI.local, numbered after mini.local, takes its ID's end.
func TestMachinesMigrationSlugs(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	p, err := NewProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 16); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO workspaces (id, slug, host, repo, directory, branch, created_at, updated_at) VALUES
		('01a00000-0000-7000-8000-000000000001', 'a', 'mini.local', 'r', '~/r', 'main', 't1', 't1'),
		('01a00000-0000-7000-8000-000000000003', 'b', 'MINI.local', 'r', '~/r', 'main', 't2', 't2'),
		('01a00000-0000-7000-8000-000000000005', 'c', 'mini-2.local', 'r', '~/r', 'main', 't3', 't3')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 17); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.DB().QueryRowContext(ctx, `SELECT group_concat(host || ' ' || slug, '; ') FROM (SELECT * FROM machines ORDER BY id)`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "mini.local mini; MINI.local mini-2-000000000004; mini-2.local mini-2"; got != want {
		t.Errorf("machines\n got %s\nwant %s", got, want)
	}
}

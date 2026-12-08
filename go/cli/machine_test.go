package cli

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gad/internal/config"
)

// The first write makes machine.toml and the machine's row; a second command reuses them; a new hostname keeps the
// machine. A read makes neither.
func TestMachineIdentity(t *testing.T) {
	dir := t.TempDir()
	global, db := filepath.Join(dir, "global"), filepath.Join(dir, "gad.db")
	host := "Sams-MacBook-Pro.local"
	gad := func(args ...string) {
		t.Helper()
		var out, errb bytes.Buffer
		env := Env{
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errb,
			Getenv:   func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] },
			Hostname: func() (string, error) { return host, nil },
			Config:   &config.Resolved{GlobalDir: global, DBPath: db},
		}
		if code := Run(env, append(args, "--db", db)); code != ExitOK {
			t.Fatalf("gad %v: exit %d: %s", args, code, errb.String())
		}
	}
	machines := func() (ids []string) {
		t.Helper()
		conn, err := sql.Open("sqlite", db)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close() //nolint:errcheck // test cleanup after reads
		rows, err := conn.Query("SELECT id || ' ' || slug || ' ' || host FROM machines ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close() //nolint:errcheck // test cleanup after reads
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return ids
	}

	gad("plans", "create", `{"title":"Q","slug":"q"}`)
	m, err := config.ReadMachine(global)
	if err != nil || m.ID == "" || m.Name != "Sams-MacBook-Pro" {
		t.Fatalf("machine.toml: %+v, %v", m, err)
	}
	want := []string{m.ID + " sams-macbook-pro " + host}
	if got := machines(); !slices.Equal(got, want) {
		t.Fatalf("machines %q, want %q", got, want)
	}

	conn, err := sql.Open("sqlite", db)
	if err != nil {
		t.Fatal(err)
	}
	var unnamed int
	if err := conn.QueryRow("SELECT count(*) FROM changes WHERE machine_id IS NOT ?", m.ID).Scan(&unnamed); err != nil || unnamed != 0 {
		t.Errorf("%d changes don't name the machine (%v)", unnamed, err)
	}
	_ = conn.Close()

	host = "Sams-MBP.home"
	gad("plans", "update", "q", `{"title":"R"}`)
	gad("plans", "list")
	if again, _ := config.ReadMachine(global); again != m {
		t.Errorf("machine.toml changed: %+v", again)
	}
	if got := machines(); !slices.Equal(got, want) {
		t.Errorf("after a new hostname: machines %q, want %q", got, want)
	}

	// A machine.toml that isn't one stops a write before it saves anything.
	if err := os.WriteFile(filepath.Join(global, config.MachineFileName), []byte(`id = "nope"`), 0o600); err != nil {
		t.Fatal(err)
	}
	var errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &errb,
		Getenv:   func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] },
		Hostname: func() (string, error) { return host, nil }, Config: &config.Resolved{GlobalDir: global, DBPath: db},
	}
	if code := Run(env, []string{"plans", "update", "q", `{"title":"S"}`, "--db", db}); code != ExitError ||
		!strings.Contains(errb.String(), "isn't a gad ID") {
		t.Errorf("a bad machine.toml: exit %d, %s", code, errb.String())
	}
	// Nothing of it was saved: the title is as before.
	var title string
	if err := func() error {
		d, err := sql.Open("sqlite", db)
		if err != nil {
			return err
		}
		defer d.Close() //nolint:errcheck // test read
		return d.QueryRow(`SELECT title FROM plans WHERE slug = 'q'`).Scan(&title)
	}(); err != nil || title == "S" {
		t.Errorf("after the refused write: title %q, %v", title, err)
	}
}

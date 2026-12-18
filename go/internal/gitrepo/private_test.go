package gitrepo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckNeverCommitted(t *testing.T) {
	t.Parallel()
	const db = ".config/gad/gad.db"
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // test
		cmd.Env = environ()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(t *testing.T, dir, name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(t *testing.T, dir, name string) {
		t.Helper()
		write(t, dir, name, "x")
		git(t, dir, "add", "-f", "--", name)
	}
	for _, tc := range []struct {
		name, ignore string
		set          func(t *testing.T, dir string)
		want         string // in the error; "" for none
	}{
		{name: "ignored, not made yet", ignore: db},
		{name: "ignored, there", ignore: db, set: func(t *testing.T, d string) { write(t, d, db, "x") }},
		{name: "not ignored", want: "doesn't ignore"},
		{name: "ignored and committed", ignore: db, set: func(t *testing.T, d string) { commit(t, d, db) }, want: "git tracks"},
		{name: "committed, then deleted", ignore: db, set: func(t *testing.T, d string) {
			commit(t, d, db)
			if err := os.Remove(filepath.Join(d, db)); err != nil {
				t.Fatal(err)
			}
		}, want: "git tracks"},
		{name: "committed in another case", ignore: db, set: func(t *testing.T, d string) { commit(t, d, ".config/gad/GAD.db") }, want: "git tracks"},
		{name: "committed WAL", ignore: db, set: func(t *testing.T, d string) { commit(t, d, db+"-wal") }, want: "git tracks"},
		{name: "link to a committed file", ignore: db, set: func(t *testing.T, d string) {
			commit(t, d, "data.bin")
			write(t, d, ".config/gad/config.toml", "")
			if err := os.Symlink("../../data.bin", filepath.Join(d, db)); err != nil {
				t.Fatal(err)
			}
		}, want: "git tracks data.bin"},
		{name: "link to nowhere", ignore: db, set: func(t *testing.T, d string) {
			write(t, d, ".config/gad/config.toml", "")
			if err := os.Symlink("../../nowhere", filepath.Join(d, db)); err != nil {
				t.Fatal(err)
			}
		}, want: "no such file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			git(t, dir, "init", "-q")
			write(t, dir, ".gitignore", tc.ignore+"\n")
			if tc.set != nil {
				tc.set(t, dir)
			}
			err := CheckNeverCommitted(context.Background(), filepath.Join(dir, db))
			if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CheckNeverCommitted = %v; want %q", err, tc.want)
			}
		})
	}
	t.Run("no checkout", func(t *testing.T) {
		t.Parallel()
		if err := CheckNeverCommitted(context.Background(), filepath.Join(t.TempDir(), db)); err != ErrNotInRepo { //nolint:errorlint // returned as it is
			t.Errorf("CheckNeverCommitted = %v; want ErrNotInRepo", err)
		}
	})
}

// TestCheckChosenBy: a database a repo's config chose has to be in that repo, not in a copy of it that sits in a folder
// another repo ignores.
func TestCheckChosenBy(t *testing.T) {
	t.Parallel()
	git := func(t *testing.T, dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // test
		cmd.Env = environ()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(t *testing.T, p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const cfg, db = ".config/gad/config.toml", ".config/gad/gad.db"
	outer := t.TempDir()
	git(t, outer, "init", "-q")
	if err := os.WriteFile(filepath.Join(outer, ".gitignore"), []byte("tmp/\n*.db\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Its own layer, at its root.
	write(t, filepath.Join(outer, cfg))
	// A layer in a subfolder that the repo tracks.
	write(t, filepath.Join(outer, "svc", cfg))
	git(t, outer, "add", "--", ".gitignore", cfg, "svc/"+cfg)
	// A layer in a subfolder that isn't tracked.
	write(t, filepath.Join(outer, "loose", cfg))
	// A downloaded copy of a repo, without its .git, in an ignored folder.
	copied := filepath.Join(outer, "tmp", "copy")
	write(t, filepath.Join(copied, cfg))
	write(t, filepath.Join(copied, db))
	// A copy whose config.toml is a symlink to the outer repo's: it's judged where it was found.
	linked := filepath.Join(outer, "tmp", "linked")
	write(t, filepath.Join(linked, db))
	if err := os.Symlink(filepath.Join(outer, cfg), filepath.Join(linked, cfg)); err != nil {
		t.Fatal(err)
	}
	// A real clone in that ignored folder, with its own .git.
	clone := filepath.Join(outer, "tmp", "clone")
	git(t, t.TempDir(), "init", "-q", clone)

	for _, tc := range []struct {
		name, layer, want string
	}{
		{name: "its own repo", layer: outer},
		{name: "tracked subfolder", layer: filepath.Join(outer, "svc")},
		{name: "a clone with its own .git", layer: clone},
		{name: "copy in an ignored folder", layer: copied, want: "copy of a repo"},
		{name: "copy with a symlinked config", layer: linked, want: "copy of a repo"},
		{name: "untracked subfolder", layer: filepath.Join(outer, "loose"), want: "isn't part of the git repo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := CheckNeverCommitted(context.Background(), filepath.Join(tc.layer, db)); err != nil && tc.layer != clone {
				t.Fatalf("CheckNeverCommitted = %v; the case is meant to pass it", err)
			}
			err := CheckChosenBy(context.Background(), filepath.Join(tc.layer, db), filepath.Join(tc.layer, cfg))
			if (tc.want == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CheckChosenBy = %v; want %q", err, tc.want)
			}
		})
	}
	t.Run("config outside the repo", func(t *testing.T) {
		t.Parallel()
		err := CheckChosenBy(context.Background(), filepath.Join(outer, db), filepath.Join(t.TempDir(), cfg))
		if err == nil || !strings.Contains(err.Error(), "outside the git repo") {
			t.Errorf("CheckChosenBy = %v; want outside the git repo", err)
		}
	})
}

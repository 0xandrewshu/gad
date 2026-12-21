package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gad/internal/config"
	"gad/internal/store"
)

// gad db clear-repo, copy-global and set-config manage a checkout's own database, .config/gad/gad.db,
// which a gad built there uses by default (docs/local_gad.md, "The databases").
// The backup verbs are in backups.go.

// repoDBRel is db.path for the checkout's own database, as set-config writes it.
const repoDBRel = config.RepoDir + "/" + config.DBName

// repoPaths returns the checkout's root and its own database's path.
func repoPaths(env Env, cmd string) (root, db string, err error) {
	if env.Config == nil || env.Config.LocalRoot() == "" {
		return "", "", fmt.Errorf("%s: no %s/%s in this directory or above, so no checkout's database", cmd, config.RepoDir, config.FileName)
	}
	return env.Config.LocalRoot(), env.Config.LocalDB(), nil
}

// dbFiles are the database at path and SQLite's files beside it.
func dbFiles(path string) []string { return []string{path, path + "-wal", path + "-shm"} }

// removeDB deletes the database at path and SQLite's files beside it, and returns the ones it deleted.
func removeDB(path string) ([]string, error) {
	removed := []string{}
	for _, f := range dbFiles(path) {
		err := os.Remove(f)
		switch {
		case err == nil:
			removed = append(removed, f)
		case !errors.Is(err, os.ErrNotExist):
			return removed, err
		}
	}
	return removed, nil
}

// runRepoDBClear deletes the checkout's own database. Its backups stay.
func runRepoDBClear(env Env, args []string) int {
	fs := newFlagSet(env, "gad db clear-repo")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "db clear-repo: takes no arguments")
	}
	_, db, err := repoPaths(env, "db clear-repo")
	if err != nil {
		return fail(env, "%v", err)
	}
	if sameFile(db, env.Config.SharedDB) {
		return fail(env, "db clear-repo: %s is the shared database (db.path in the global config), not this checkout's own", db)
	}
	removed, err := removeDB(db)
	if err != nil {
		return fail(env, "db clear-repo: %v", err)
	}
	return output(env, encodeIndented(map[string]any{"db": db, "removed": removed}))
}

// runRepoDBCopyGlobal copies the shared database to the checkout's own. It doesn't migrate the copy:
// the next bin/gad that opens it does, which the shared one's may not.
func runRepoDBCopyGlobal(env Env, args []string) int {
	fs := newFlagSet(env, "gad db copy-global")
	force := fs.Bool("force", false, "replace the checkout's database if it has one")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "db copy-global: takes no arguments")
	}
	_, db, err := repoPaths(env, "db copy-global")
	if err != nil {
		return fail(env, "%v", err)
	}
	shared := env.Config.SharedDB
	if _, err := os.Stat(shared); err != nil {
		return fail(env, "db copy-global: no shared database to copy: %v", err)
	}
	if sameFile(db, shared) {
		return fail(env, "db copy-global: %s is the shared database (db.path in the global config), so there's nothing to copy", db)
	}
	ctx := context.Background()
	if have, known, err := store.Version(ctx, shared); err != nil {
		return fail(env, "db copy-global: %v", err)
	} else if have > known { // the copy would be one that this gad can't open
		return fail(env, "db copy-global: %v", env.tooNew(&store.NewerError{Path: shared, Have: have, Known: known}))
	}
	_, statErr := os.Stat(db)
	if statErr == nil && !*force {
		return fail(env, "db copy-global: %s exists; to replace it: gad db copy-global --force", db)
	}
	if err := os.MkdirAll(filepath.Dir(db), 0o755); err != nil { //nolint:gosec // the repo's .config/gad, which holds its committed config
		return fail(env, "db copy-global: %v", err)
	}
	if statErr != nil { // nothing to replace
		if err := store.CopyFile(ctx, shared, db); err != nil {
			return fail(env, "db copy-global: %v", err)
		}
		return output(env, encodeIndented(map[string]any{"copied": shared, "db": db}))
	}
	// --force: the old database stays until the copy is whole. Its -wal and -shm go before the swap, since
	// they belong to the old file and SQLite would read them with the new one.
	staged := db + ".new"
	if _, err := removeDB(staged); err != nil {
		return fail(env, "db copy-global: %v", err)
	}
	if err := store.CopyFile(ctx, shared, staged); err != nil {
		return fail(env, "db copy-global: %v (%s is as it was)", err, db)
	}
	if _, err := removeDB(db + "-wal"); err != nil {
		return fail(env, "db copy-global: %v", err)
	}
	if _, err := removeDB(db + "-shm"); err != nil {
		return fail(env, "db copy-global: %v", err)
	}
	if err := os.Rename(staged, db); err != nil {
		return fail(env, "db copy-global: %v", err)
	}
	return output(env, encodeIndented(map[string]any{"copied": shared, "db": db}))
}

// tableRe matches a TOML table header line, such as [db]; dbPickRe a key in [db] that picks the database.
var (
	tableRe  = regexp.MustCompile(`^\s*\[([^\]]+)\]\s*(#.*)?$`)
	dbPickRe = regexp.MustCompile(`^\s*(path|use|"path"|"use"|'path'|'use')\s*=`)
)

// dbPicks are what set-config writes under [db] for each choice. repo is a path, which gads from before db.use know
// too; global isn't, since they'd read it as a file of that name. default is neither: the gad that runs decides.
var dbPicks = map[string]string{
	config.UseRepo:   fmt.Sprintf("path = %q\n", repoDBRel),
	config.UseGlobal: fmt.Sprintf("use = %q\n", config.UseGlobal),
	"default":        "",
}

// runRepoDBSetConfig points the checkout's .config/gad/config.toml at its own database (repo) or at
// the shared one (global), or takes the choice out (default). Comments and other keys stay as they are.
func runRepoDBSetConfig(env Env, args []string) int {
	fs := newFlagSet(env, "gad db set-config")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "db set-config: want repo, global or default")
	}
	want, ok := dbPicks[pos[0]]
	if !ok {
		return usageError(env, "db set-config: want repo, global or default")
	}
	root, _, err := repoPaths(env, "db set-config")
	if err != nil {
		return fail(env, "%v", err)
	}
	path := filepath.Join(root, config.RepoDir, config.FileName)
	old, err := os.ReadFile(path) //nolint:gosec // the repo layer's config, which gad already read
	if err != nil {
		return fail(env, "db set-config: %v", err)
	}
	text := setDBPick(string(old), want)
	changed := text != string(old)
	if changed {
		if err := writeReplacing(path, []byte(text)); err != nil {
			return fail(env, "db set-config: %v", err)
		}
	}
	// Read the layers again, so a file this broke is put back, and to say what's in effect now.
	cfg, _, err := LoadConfig(env, root)
	if err != nil {
		if changed {
			err = errors.Join(err, writeReplacing(path, old))
		}
		return fail(env, "db set-config: the edited %s didn't load, so it's put back: %v", path, err)
	}
	return output(env, encodeIndented(map[string]any{
		"config": path, "changed": changed, "db_path": cfg.DBPath, "source": cfg.Sources[config.KeyDBPath],
	}))
}

// setDBPick returns the config text with want, a line, as the one key under [db] that picks the database. An empty want
// takes them out, along with a [db] header that has nothing left.
func setDBPick(text, want string) string {
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	header, end := -1, len(lines)
	for i, l := range lines {
		m := tableRe.FindStringSubmatch(strings.TrimRight(l, "\r\n"))
		if m == nil {
			continue
		}
		if header >= 0 {
			end = i
			break
		}
		switch strings.TrimSpace(m[1]) {
		case "db", `"db"`, `'db'`:
			header = i
		}
	}
	if header < 0 {
		if want == "" {
			return text
		}
		if n := len(lines); n > 0 && !strings.HasSuffix(lines[n-1], "\n") {
			lines[n-1] += "\n"
		}
		if n := len(lines); n > 0 && strings.TrimSpace(lines[n-1]) != "" {
			lines = append(lines, "\n")
		}
		return strings.Join(append(lines, "[db]\n", want), "")
	}
	// The first key there is replaced, so that a comment above it stays with it, and any other goes.
	var body []string
	placed, dropped := want == "", false
	for _, l := range lines[header+1 : end] {
		if !dbPickRe.MatchString(l) {
			body = append(body, l)
			continue
		}
		dropped = true
		if !placed {
			body, placed = append(body, want), true
		}
	}
	if !placed {
		if !strings.HasSuffix(lines[header], "\n") { // the last line: what follows a comment would join it
			lines[header] += "\n"
		}
		body = append([]string{want}, body...)
	}
	top := header + 1
	if want == "" && dropped && strings.TrimSpace(strings.Join(body, "")) == "" {
		top, body = header, nil // a [db] with nothing but blank lines left goes too
	}
	return strings.Join(lines[:top], "") + strings.Join(body, "") + strings.Join(lines[end:], "")
}

// writeReplacing writes data to a file beside path and renames it over path, so a failed write leaves path as it was.
func writeReplacing(path string, data []byte) (err error) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // a committed config file
		return errors.Join(err, os.Remove(tmp))
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}

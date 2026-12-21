package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gad/internal/config"
	"gad/internal/release"
	"gad/internal/service"
)

// IsUninstall reports whether args run `gad uninstall`. Like gad update, it's about the installed gad, whatever repo
// it's run in. main opens no log for it, which would put the global directory back.
func IsUninstall(args []string) bool { return len(args) > 0 && args[0] == "uninstall" }

// uninstallResult is what `gad uninstall` prints.
type uninstallResult struct {
	Exe           string   `json:"exe"`            // the gad that's removed
	Daemon        bool     `json:"daemon"`         // there was a daemon, which is stopped and removed
	ConfigDir     string   `json:"config_dir"`     // the global directory; "" when there's none
	ConfigRemoved bool     `json:"config_removed"` // false: it's still there
	DB            string   `json:"db"`             // the shared database that's still there; "" when none is
	Backups       string   `json:"backups"`        // db.backup_folder, when it's there and stays; "" otherwise
	DryRun        bool     `json:"dry_run"`
	Outcome       []string `json:"-"` // the text
}

// runUninstall is `gad uninstall`: it stops the daemon and removes the installed gad, and with --all also the global
// directory, which has the plans. Everything that could stop it halfway is checked first.
func runUninstall(env Env, args []string) int {
	env.cmd = "uninstall"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("uninstall"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad uninstall")
	all := fs.Bool("all", false, "also delete the config folder, with the plans and their backups")
	yes := fs.Bool("yes", false, "with --all: delete the plans too, if there are any")
	dryRun := fs.Bool("dry-run", false, "only say what it would remove")
	asJSON := jsonFlag(fs)
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "uninstall: takes no arguments")
	}
	if *yes && !*all {
		return usageError(env, "uninstall: --yes is for --all, which deletes the plans")
	}
	if cfg, code := loadedConfig(env, "uninstall"); cfg == nil {
		return code
	}
	_, exe, err := env.installed()
	if err != nil { // its own words are about updating
		return fail(env, "uninstall: this gad (%s, %s) isn't an installed release, so it isn't removed. Use the gad on your PATH, "+
			"or delete the file yourself", env.exe(), buildVersion())
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return fail(env, "uninstall: %v", err)
	}
	if bin := filepath.Dir(real); !writable(bin) {
		return fail(env, "uninstall: can't write to %s, where gad is. Nothing is removed", bin)
	}

	dir := env.Config.GlobalDir
	there, err := anythingAt(dir)
	if err != nil {
		return fail(env, "uninstall: %v", err)
	}
	if *all && there {
		if _, warning, _ := DaemonConfig(env.Getenv, []string{"uninstall"}); warning != "" { //nolint:errcheck // main has loaded it
			return fail(env, "uninstall: --all needs a config it can read, to know which database and ports gad uses. Nothing is removed. "+
				"Correct %s, or run gad uninstall without --all", filepath.Join(dir, config.FileName))
		}
		if err := env.deletable(dir, real); err != nil {
			return fail(env, "uninstall: --all won't delete the config folder %s: %v. Nothing is removed. "+
				"Without --all, gad uninstall leaves the folder, and you can delete it yourself", dir, err)
		}
		lose, err := irreplaceable(dir)
		if err != nil {
			return fail(env, "uninstall: %v", err)
		}
		if len(lose) > 0 && !*yes && !*dryRun {
			return fail(env, "uninstall: --all deletes your plans and their backups for good: %s has %s. Nothing is removed. "+
				"To go on: gad uninstall --all --yes. To see what it removes: --dry-run. To keep them: gad uninstall", dir, strings.Join(lose, ", "))
		}
	}

	ctx := context.Background()
	m, was, unlock, err := env.daemonThere(ctx)
	if err != nil {
		return fail(env, "uninstall: %v. Nothing is removed", err)
	}
	defer unlock()
	if *all && there {
		ports := []int{env.Config.ServeAPIPort, env.Config.ServePort}
		for _, name := range []string{"GAD_API_PORT", "GAD_UI_PORT"} { // a gad serve started in this shell uses these
			if p, err := strconv.Atoi(env.Getenv(name)); err == nil {
				ports = append(ports, p)
			}
		}
		for _, port := range ports {
			if v, pid := served(ctx, port); v != "" && (pid != was.PID || m == nil) {
				return fail(env, "uninstall: a gad serve is running on port %d (pid %d), and --all would delete its database. Stop it first. Nothing is removed", port, pid)
			}
		}
	}

	r := uninstallResult{Exe: real, Daemon: m != nil, DryRun: *dryRun, ConfigRemoved: *all && there}
	if there {
		r.ConfigDir = dir
	}
	if db := env.Config.SharedDB; !r.ConfigRemoved || !within(dir, db) {
		if ok, err := anythingAt(db); err == nil && ok {
			r.DB = db
		}
	}
	if b := env.Config.Backups.Folder; b != "" && (!r.ConfigRemoved || !within(dir, b)) {
		if ok, err := anythingAt(b); err == nil && ok {
			r.Backups = b
		}
	}
	if !*dryRun {
		if code := env.uninstall(ctx, m, exe, real, r); code != ExitOK {
			return code
		}
	}
	r.Outcome = r.lines()
	return output(env, presented(*asJSON, r, func(w io.Writer, r uninstallResult) error { return writeLines(w, r.Outcome) }))
}

// uninstall removes what r says. The gad itself goes last, so that after a failure the command can be run again. The
// caller holds the service manager's lock.
func (env Env) uninstall(ctx context.Context, m *service.Manager, exe, real string, r uninstallResult) int {
	// An update that's at work would put gad back.
	unlock, err := release.Lock(env.Config.GlobalDir, exe)
	if err != nil {
		return fail(env, "uninstall: %v. Nothing is removed", err)
	}
	defer unlock()
	if m != nil {
		if _, err := m.Remove(ctx); err != nil {
			return fail(env, "uninstall: can't stop the daemon: %v. Nothing else is removed", err)
		}
	}
	if r.ConfigRemoved {
		if err := os.RemoveAll(r.ConfigDir); err != nil {
			return fail(env, "uninstall: can't delete all of %s: %v. Some of it may be gone. gad is still at %s", r.ConfigDir, err, real)
		}
	} else if r.ConfigDir == "" {
		// The lock just made the folder. Another gad may have put a database in it since: then it stays.
		_ = os.Remove(filepath.Join(env.Config.GlobalDir, "update.lock"))
		_ = os.Remove(env.Config.GlobalDir)
	}
	for _, p := range slices.Compact([]string{real, exe}) { // exe may be a link to it
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(env, "uninstall: can't remove %s: %v", p, err)
		}
	}
	return ExitOK
}

// daemonThere is the daemon's service, or a nil manager when there's none. Until unlock, no other gad starts one.
func (env Env) daemonThere(ctx context.Context) (m *service.Manager, s service.State, unlock func(), err error) {
	m, err = env.services()
	if errors.Is(err, service.ErrUnavailable) {
		return nil, s, func() {}, nil
	}
	if err != nil {
		return nil, s, nil, err
	}
	if unlock, err = m.Lock(); err != nil {
		return nil, s, nil, err
	}
	s, err = m.State(ctx)
	none := !s.Installed && s.PID == 0
	if err != nil && (!none || !errors.Is(err, service.ErrUnavailable)) {
		unlock()
		return nil, s, nil, err
	}
	if none {
		return nil, s, unlock, nil
	}
	return m, s, unlock, nil
}

// replaceable are the files in the global directory that gad makes again, or that config init does. Anything else may
// be a database, whose name db.path can choose, a backup, or the user's own.
var replaceable = []string{config.FileName, "config.example.toml", "machine.toml", "update.json", "update.lock", "update.notice", "logs"}

// irreplaceable are the names in the global directory of what can't be got back once it's deleted.
func irreplaceable(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		if !slices.Contains(replaceable, e.Name()) {
			names = append(names, e.Name())
		}
	}
	return names, err
}

// deletable refuses to delete a global directory that could hold more than gad's files: $GAD_HOME can name any.
func (env Env) deletable(dir, exe string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return errors.New("it's a link to another folder")
	}
	if !info.IsDir() {
		return errors.New("it isn't a folder")
	}
	if name := filepath.Base(dir); name != "gad" && name != ".gad" {
		return errors.New("it isn't named gad, so it may hold other things ($GAD_HOME sets it)")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	home := env.Getenv("HOME")
	if h, err := filepath.EvalSymlinks(home); home != "" && err == nil {
		if within(real, h) {
			return errors.New("your home directory is in it")
		}
		home = h
	}
	// $GAD_HOME can name a checkout's own folder. A home directory that's in git is no checkout of a project.
	if root := filepath.Dir(filepath.Dir(real)); filepath.Join(root, config.RepoDir) == real && root != home {
		if git, err := anythingAt(filepath.Join(root, ".git")); err != nil || git {
			return fmt.Errorf("it belongs to the checkout %s", root)
		}
	}
	if within(real, exe) {
		return errors.New("the gad program is in it")
	}
	if git, err := anythingAt(filepath.Join(dir, ".git")); err != nil || git {
		return errors.New("it's a git checkout")
	}
	return nil
}

// within reports whether path is dir or something in it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// anythingAt reports whether there's anything at path, also a link to nothing.
func anythingAt(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// lines is the text for r.
func (r uninstallResult) lines() []string {
	removed, deleted, left := "removed", "deleted", "left"
	if r.DryRun {
		removed, deleted, left = "would remove", "would delete", "would leave"
	}
	var out []string
	if r.Daemon {
		out = append(out, removed+" the daemon")
	}
	out = append(out, removed+" "+r.Exe)
	switch {
	case r.ConfigRemoved:
		out = append(out, deleted+" "+r.ConfigDir+", with the config, logs and backups in it")
		if r.DB == "" {
			out[len(out)-1] += ", and the database with your plans"
		}
	case r.ConfigDir != "":
		// The command, as there's no gad left to run with --all.
		out = append(out, left+" "+r.ConfigDir+", with the config, logs, and the database with your plans. To delete it for good: rm -rf "+shellQuoted(r.ConfigDir))
	}
	if r.DB != "" && !within(r.ConfigDir, r.DB) {
		out = append(out, left+" the database with your plans, "+r.DB)
	}
	if r.Backups != "" && !within(r.ConfigDir, r.Backups) {
		out = append(out, left+" the backups in "+r.Backups)
	}
	if r.DryRun {
		out = append(out, "dry run: nothing removed")
	}
	return out
}

// shellQuoted is s as one word of a shell command.
func shellQuoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

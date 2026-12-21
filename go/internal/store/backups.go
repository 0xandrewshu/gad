package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A backup of a database is a copy called "<database>.bak-<name>", beside it or in BackupOptions.Folder. Its name
// says its kind and when it was made:
//
//	day-20261204                             daily (daily.go)
//	migration-20261204-v6                    migration: before an upgrade from version 6 (backup.go); a second one
//	                                         that day is migration-20261204-v6-2
//	prerestore-20261204T195931.009464Z-v6    prerestore: before a restore (daily.go), with the database at version 6
//	manual-20261204T195931.009464Z-<suffix>  manual (ManualBackup); the suffix is optional
//	v6-20261204T195931.009464Z               version: by an older gad, before an upgrade or a restore

const (
	bak        = ".bak-"
	backupTime = "20060102T150405.000000Z"
	backupDay  = "20060102"
)

// What BackupOptions has when a limit is 0.
const (
	DefaultMaxAuto   = 20
	DefaultMaxManual = 10
)

// keepMigrations is how many backups from before an upgrade stay, however old they are: they're the way back to an
// older gad. They're apart from MaxAuto so that the daily ones don't push them out, nor they the daily ones, as when
// a migration fails and each command tries it again.
const keepMigrations = 5

// BackupOptions says where a database's backups go, and how many stay.
type BackupOptions struct {
	// Folder is where new backups go; empty for beside the database. It must be for this database alone: another one
	// with the same filename would take the backups for its own. It's never created: while it isn't there, as on a
	// disk that isn't connected, backups go beside the database.
	Folder    string
	MaxAuto   int          // how many daily and prerestore ones stay, together
	MaxManual int          // how many manual ones stay
	Restoring string       // the file CheckBackup found: it's never deleted to make room, and Restore takes no other
	Warn      func(string) // is told when a backup didn't go in Folder; may be nil

	clock func() time.Time // when a manual backup is made; nil means time.Now, and tests set it
}

func (o BackupOptions) maxAuto() int   { return cmp.Or(o.MaxAuto, DefaultMaxAuto) }
func (o BackupOptions) maxManual() int { return cmp.Or(o.MaxManual, DefaultMaxManual) }

// BackupFile is a backup of a database.
type BackupFile struct {
	Name      string `json:"name"` // what names it in `gad db backup-restore`: its filename after "<database>.bak-"
	Kind      string `json:"kind"` // daily, migration, prerestore, manual or version
	Path      string `json:"path"`
	Size      int64  `json:"size"`       // in bytes
	CreatedAt string `json:"created_at"` // when it was finished (RFC 3339, UTC)

	at time.Time // from the name, which a copy of the file keeps; a daily or migration one's is the start of its day
}

// Kinds of backups.
const (
	kindDaily      = "daily"
	kindMigration  = "migration"
	kindPrerestore = "prerestore"
	kindManual     = "manual"
	kindVersion    = "version" // only older gads make these
)

var (
	dayNameRe    = regexp.MustCompile(`^(?:day-([0-9]{8})|migration-([0-9]{8})-v[0-9]+(?:-[0-9]+)?)$`)
	backupNameRe = regexp.MustCompile(`^(v[0-9]+|manual|prerestore)-([0-9]{8}T[0-9]{6}\.[0-9]{6}Z)(?:-(.+))?$`)
	versionRe    = regexp.MustCompile(`^v[0-9]+$`)
	suffixRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	// SQLite's own files beside a database that's open, which would otherwise look like backups with a suffix.
	sqliteFileRe = regexp.MustCompile(`(?:^|-)(?:wal|shm|journal)$`)
)

// checkSuffix says what's wrong with a manual backup's suffix.
func checkSuffix(suffix string) error {
	if !suffixRe.MatchString(suffix) {
		return fmt.Errorf("suffix %q: want 1 to 64 letters, digits, - and _, starting with a letter or digit", suffix)
	}
	if sqliteFileRe.MatchString(suffix) {
		return fmt.Errorf("suffix %q: it can't be or end in -wal, -shm or -journal, which SQLite's own files do", suffix)
	}
	return nil
}

// parseBackupName returns a backup's kind and time from its name; ok is false when it isn't one.
func parseBackupName(name string) (kind string, at time.Time, ok bool) {
	var err error
	if m := dayNameRe.FindStringSubmatch(name); m != nil {
		kind = kindDaily
		if m[2] != "" {
			kind = kindMigration
		}
		at, err = time.ParseInLocation(backupDay, m[1]+m[2], time.Local)
		if err != nil {
			return "", at, false
		}
		return kind, at, true
	}
	m := backupNameRe.FindStringSubmatch(name)
	if m == nil {
		return "", at, false
	}
	end := m[3]
	switch m[1] {
	case kindManual:
		kind, ok = kindManual, end == "" || checkSuffix(end) == nil
	case kindPrerestore:
		kind, ok = kindPrerestore, versionRe.MatchString(end)
	default:
		kind, ok = kindVersion, end == ""
	}
	at, err = time.Parse(backupTime, m[2])
	if err != nil || !ok {
		return "", at, false
	}
	return kind, at, true
}

func dayName(now time.Time) string { return "day-" + now.Local().Format(backupDay) }

func prerestoreName(version int64, now time.Time) string {
	return fmt.Sprintf("%s-%s-v%d", kindPrerestore, now.UTC().Format(backupTime), version)
}

// migrationName is the name for a backup of the database at path before an upgrade from version: one that no backup
// has yet, since the day can have another, as after a migration that failed. The caller has the lock (lockDir).
func (o BackupOptions) migrationName(path string, version int64, now time.Time) string {
	first := fmt.Sprintf("%s-%s-v%d", kindMigration, now.Local().Format(backupDay), version)
	name := first
	for n := 2; o.has(path, name); n++ {
		name = fmt.Sprintf("%s-%d", first, n)
	}
	return name
}

// BackupName is the name of the backup of the database at path that's in file, as gad db backup-restore takes it.
func BackupName(path, file string) string { return backupName(path, file) }

// backupName is the name of the backup of the database at path that's in file.
func backupName(path, file string) string {
	return strings.TrimPrefix(filepath.Base(file), filepath.Base(path)+bak)
}

// folder returns Folder when it's there and isn't the folder of the database at path, else "".
func (o BackupOptions) folder(path string) (string, error) {
	if o.Folder == "" {
		return "", nil
	}
	fi, err := os.Stat(o.Folder)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s isn't a folder", o.Folder)
	}
	if beside, err := os.Stat(filepath.Dir(path)); err == nil && os.SameFile(fi, beside) {
		return "", nil
	}
	return o.Folder, nil
}

// places are the folders that may have backups of the database at path. The one beside it is always one: backups
// from before Folder was set are there, and those made while it was away.
func (o BackupOptions) places(path string) []string {
	if f, err := o.folder(path); err == nil && f != "" {
		return []string{f, filepath.Dir(path)}
	}
	return []string{filepath.Dir(path)}
}

// files returns the files with the named backup of the database at path. There can be two: while Folder is away, gad
// can't see the names in it, and uses one again beside the database. err is why it couldn't look everywhere.
func (o BackupOptions) files(path, name string) (found []string, err error) {
	for _, dir := range o.places(path) {
		file := filepath.Join(dir, filepath.Base(path)+bak+name)
		if _, e := os.Stat(file); e == nil {
			found = append(found, file)
		} else if !errors.Is(e, os.ErrNotExist) {
			err = errors.Join(err, e)
		}
	}
	return found, err
}

// has reports whether there's a backup with that name, as far as gad can look. Where it can't, it can't put one
// either, so a new one with the name replaces none.
func (o BackupOptions) has(path, name string) bool {
	found, _ := o.files(path, name) //nolint:errcheck // see above
	return len(found) > 0
}

// find returns the file of the named backup of the database at path, and refuses to choose between two.
func (o BackupOptions) find(path, name string) (string, error) {
	if _, _, ok := parseBackupName(name); !ok {
		return "", notFound{"backup", name}
	}
	found, err := o.files(path, name)
	switch {
	case err != nil:
		return "", err
	case len(found) == 0:
		return "", notFound{"backup", name}
	case len(found) > 1:
		return "", fmt.Errorf("two backups are named %s, so move the one you don't want to another folder: %s", name, strings.Join(found, " and "))
	}
	return found[0], nil
}

// Backups lists the backups of the database at path, newest first. The database itself may be gone.
func Backups(path string, o BackupOptions) ([]BackupFile, error) {
	out := []BackupFile{}
	for _, dir := range o.places(path) {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			name, ok := strings.CutPrefix(e.Name(), filepath.Base(path)+bak)
			if !ok || !e.Type().IsRegular() {
				continue
			}
			kind, at, ok := parseBackupName(name)
			if !ok {
				continue
			}
			fi, err := e.Info()
			if errors.Is(err, os.ErrNotExist) {
				continue // just pruned
			}
			if err != nil {
				return nil, err
			}
			created := at
			if kind == kindDaily || kind == kindMigration { // its name has only the day
				created = fi.ModTime()
			}
			out = append(out, BackupFile{
				Name: name, Kind: kind, Path: filepath.Join(dir, e.Name()), Size: fi.Size(),
				CreatedAt: created.UTC().Format(timeFormat), at: at,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b BackupFile) int { return strings.Compare(b.CreatedAt, a.CreatedAt) })
	return out, nil
}

// save backs up the open database db, which is at path, and returns the backup's file. SQLite makes the copy beside
// the database, and the finished file is then moved to Folder: SQLite's locks and shared memory don't work on every
// network or Windows disk. When it can't go there, it stays beside the database. The caller has the lock (lockDir).
func (o BackupOptions) save(ctx context.Context, db *sql.DB, path, name string) (string, error) {
	file := path + bak + name
	// What a gad that was stopped halfway left. Nobody else is writing it, with the lock held.
	if err := os.Remove(file + ".part"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := copyDB(ctx, db, file); err != nil {
		return "", err
	}
	folder, err := o.folder(path)
	if err == nil && folder == "" {
		return file, nil
	}
	if err == nil {
		to := filepath.Join(folder, filepath.Base(file))
		if _, e := os.Lstat(to); e == nil {
			err = fmt.Errorf("%s: %w", to, os.ErrExist) // the folder came back since the name was chosen
		} else if err = copyFile(file, to); err == nil {
			os.Remove(file) //nolint:errcheck // it only leaves a second copy, which pruning deletes in time
			return to, nil
		}
	}
	if o.Warn != nil {
		o.Warn(fmt.Sprintf("this backup is beside the database, at %s, since it can't go in db.backup_folder: %v", file, err))
	}
	return file, nil
}

// copyFile copies the file at from to to, which appears only once it's whole.
func copyFile(from, to string) (err error) {
	src, err := os.Open(from) //nolint:gosec // a backup's file
	if err != nil {
		return err
	}
	defer src.Close() //nolint:errcheck // only read from
	// A new file, never one that's there: that could be a link that someone else put in a shared folder.
	part := to + ".part"
	if err := os.Remove(part); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dst, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) //nolint:gosec // in the folder the user named
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err == nil {
		err = dst.Sync() // before the first copy is deleted
	}
	if err = errors.Join(err, dst.Close()); err == nil {
		err = os.Rename(part, to)
	}
	if err != nil {
		os.Remove(part) //nolint:errcheck // already returning the real error
	}
	return err
}

// excess returns those of all that are past the newest limit. The ones in keep always stay, and count.
func excess(all []BackupFile, limit int, keep ...string) []BackupFile {
	all = slices.Clone(all)
	slices.SortStableFunc(all, func(a, b BackupFile) int {
		if x, y := slices.Contains(keep, a.Name), slices.Contains(keep, b.Name); x != y {
			if x {
				return -1
			}
			return 1
		}
		return b.at.Compare(a.at)
	})
	for limit < len(all) && slices.Contains(keep, all[limit].Name) {
		limit++
	}
	return all[min(limit, len(all)):]
}

// remove deletes backups, and returns those it deleted. One that's missing isn't: its disk may have just gone away.
func remove(files []BackupFile) []BackupFile {
	var gone []BackupFile
	for _, b := range files {
		if err := os.Remove(b.Path); err != nil {
			continue
		}
		for _, ext := range []string{"-wal", "-shm"} { // left when someone had it open
			os.Remove(b.Path + ext) //nolint:errcheck // usually there is none
		}
		gone = append(gone, b)
	}
	return gone
}

// pruneAuto deletes the oldest backups of the same group as made, the name of the one just made: past keepMigrations
// of those from before an upgrade, or past MaxAuto of the daily and prerestore ones. An older gad's version ones are
// from an upgrade or a restore, so they count as the first. made stays, and so does today's daily one, which the next
// write would make again. A failure only leaves an extra file, so it isn't reported.
func (o BackupOptions) pruneAuto(path, made string, now time.Time) {
	all, err := Backups(path, o)
	if err != nil {
		return
	}
	group, limit := []string{kindDaily, kindPrerestore}, o.maxAuto()
	if kind, _, _ := parseBackupName(made); kind == kindMigration {
		group, limit = []string{kindMigration, kindVersion}, keepMigrations
	}
	all = slices.DeleteFunc(all, func(b BackupFile) bool { return !slices.Contains(group, b.Kind) })
	remove(excess(all, limit, made, dayName(now), backupName(path, o.Restoring)))
}

// ManualBackupResult is what ManualBackup did.
type ManualBackupResult struct {
	Backup  BackupFile
	Count   int      // how many manual backups there are now
	Limit   int      // how many stay
	Deleted []string // the older ones that this one took the place of
	Oldest  string   // the one that's deleted next, once Count is Limit
}

// ManualBackup backs up the database at path, which it neither creates nor upgrades, and deletes the oldest manual
// backups past MaxManual. suffix, when it isn't empty, ends the backup's name. With dryRun it only says what it
// would do, with the size of the database's file for the backup's.
func ManualBackup(ctx context.Context, path, suffix string, o BackupOptions, dryRun bool) (r ManualBackupResult, err error) {
	if suffix != "" {
		if err := checkSuffix(suffix); err != nil {
			return r, err
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return r, fmt.Errorf("no database to back up: %w", err)
	}
	if !fi.Mode().IsRegular() || fi.Size() == 0 {
		return r, fmt.Errorf("no database to back up: %s is empty, or isn't a file", path)
	}
	release, err := lockDir(path)
	if err != nil {
		return r, err
	}
	defer release()
	// Before the backup is made: after that, an error would say that there's none.
	all, err := Backups(path, o)
	if err != nil {
		return r, err
	}

	now := time.Now().UTC()
	if o.clock != nil {
		now = o.clock().UTC()
	}
	name := kindManual + "-" + now.Format(backupTime)
	if suffix != "" {
		name += "-" + suffix
	}
	if dryRun {
		file := filepath.Join(o.places(path)[0], filepath.Base(path)+bak+name)
		r.Backup = BackupFile{Name: name, Kind: kindManual, Path: file, Size: fi.Size(), CreatedAt: now.Format(timeFormat), at: now}
	} else {
		db, err := sql.Open("sqlite", DSN(path)+"&mode=rw") // an error, not a new database, if it's gone by now
		if err != nil {
			return r, err
		}
		file, err := o.save(ctx, db, path, name)
		if err = errors.Join(err, db.Close()); err != nil {
			return r, fmt.Errorf("back up %s: %w", path, err)
		}
		if fi, err = os.Stat(file); err != nil {
			return r, err
		}
		r.Backup = BackupFile{Name: name, Kind: kindManual, Path: file, Size: fi.Size(), CreatedAt: now.Format(timeFormat), at: now}
	}

	all = append(slices.DeleteFunc(all, func(b BackupFile) bool { return b.Kind != kindManual }), r.Backup)
	r.Limit = o.maxManual()
	old := excess(all, r.Limit, name)
	if !dryRun {
		old = remove(old)
	}
	r.Deleted = make([]string, 0, len(old))
	for _, b := range old {
		r.Deleted = append(r.Deleted, b.Name)
	}
	all = slices.DeleteFunc(all, func(b BackupFile) bool { return slices.Contains(old, b) })
	r.Count = len(all)
	if r.Count >= r.Limit {
		r.Oldest = slices.MinFunc(all, func(a, b BackupFile) int { return a.at.Compare(b.at) }).Name
	}
	return r, nil
}

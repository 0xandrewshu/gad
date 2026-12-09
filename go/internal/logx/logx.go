// Package logx opens gad's log: JSON lines (log/slog) in gad.log, rotated by size.
//
// Where the log goes depends on where the running binary lives, not on any config
// . A binary inside a repo that has a .config/gad/
// directory logs to <repo>/.config/gad/logs; any other binary logs to <global config dir>/logs.
package logx

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FileName is the current log; rotated ones are FileName + ".1" (newest), ".2" and so on.
const FileName = "gad.log"

// Dir returns the log directory for the binary at exe: <repo>/.config/gad/logs for the nearest
// directory above exe that holds a .config/gad/ directory (stopping before home), else global/logs.
// exe has its symlinks resolved first, so ~/bin/gad -> ~/code/gad/gad logs to ~/code/gad/.config/gad/logs.
func Dir(exe, home, global string) string {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if home != "" {
		if real, err := filepath.EvalSymlinks(home); err == nil {
			home = real
		}
	}
	dir := filepath.Dir(filepath.Clean(exe))
	for home == "" || dir != filepath.Clean(home) {
		if fi, err := os.Stat(filepath.Join(dir, ".config", "gad")); err == nil && fi.IsDir() {
			return filepath.Join(dir, ".config", "gad", "logs")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return filepath.Join(global, "logs")
}

// Open opens dir/gad.log for appending, creating dir (0700) and the file (0600). When the log is over
// maxBytes, now or at a later write, it rotates: gad.log.<backups> is deleted, each gad.log.N moves to
// gad.log.N+1, and gad.log becomes gad.log.1. With backups 0 the full log is just deleted.
// Close the returned closer when done.
func Open(dir string, maxBytes int64, backups int, level string) (*slog.Logger, io.Closer, error) {
	return open(dir, FileName, maxBytes, backups, 0, level)
}

// PollFileName is the log of the client daemons' polls, which would fill gad.log.
const PollFileName = "poll.log"

// OpenWindow opens dir/name like Open, and also rotates it when its first line is older than window, whichever gad wrote
// it: with backups, the log holds between backups*window and (backups+1)*window. A rotated file older than
// (backups+1)*window is deleted, so an idle log doesn't keep old lines for ever. Window 0 is Open.
func OpenWindow(dir, name string, maxBytes int64, backups int, window time.Duration, level string) (*slog.Logger, io.Closer, error) {
	return open(dir, name, maxBytes, backups, window, level)
}

func open(dir, name string, maxBytes int64, backups int, window time.Duration, level string) (*slog.Logger, io.Closer, error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return nil, nil, fmt.Errorf("log level %q: %w", level, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	l := &file{path: filepath.Join(dir, name), maxBytes: maxBytes, backups: backups, window: window, started: time.Now()}
	if err := l.follow(); err != nil {
		return nil, nil, err
	}
	l.prune()
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: lvl})), l, nil
}

// file is gad.log, for as long as gad runs: a server can outlast many rotations, its own and other gads'.
type file struct {
	path     string
	maxBytes int64
	backups  int
	window   time.Duration // 0 for no rotation by age
	started  time.Time     // when the file began: its first line's time

	mu sync.Mutex
	f  *os.File
}

// Write appends a line. One that can't go in a new file goes in the old one: a log never stops gad.
func (l *file) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_ = l.follow()
	return l.f.Write(b)
}

func (l *file) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// follow rotates the log if it's full, and opens the file that's at path if that isn't the open one. On an
// error the open one stays.
func (l *file) follow() error {
	at, err := os.Stat(l.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && l.window > 0 && !l.opened(at) { // a file that is new to this process, or another gad's rotation
		l.started = began(l.path, at.ModTime())
	}
	old := err == nil && l.window > 0 && time.Since(l.started) > l.window
	if err == nil && (at.Size() > l.maxBytes || old) {
		if err := rotate(l.path, l.backups); err != nil {
			return fmt.Errorf("rotate %s: %w", l.path, err)
		}
		l.started = time.Now()
		l.prune()
	} else if err == nil && l.f != nil {
		if open, err := l.f.Stat(); err == nil && os.SameFile(open, at) {
			return nil
		}
	}
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // path is gad's own log dir
	if err != nil {
		return err
	}
	if l.f != nil {
		_ = l.f.Close()
	}
	l.f = f
	return nil
}

// opened reports whether the open file is the one at path, which at is the Stat of.
func (l *file) opened(at os.FileInfo) bool {
	if l.f == nil {
		return false
	}
	open, err := l.f.Stat()
	return err == nil && os.SameFile(open, at)
}

// began is when the log at path started: the time of its first line, else fallback (an empty or foreign file).
func began(path string, fallback time.Time) time.Time {
	f, err := os.Open(path) //nolint:gosec // path is gad's own log
	if err != nil {
		return fallback
	}
	defer f.Close() //nolint:errcheck // only read
	var first struct {
		Time time.Time `json:"time"`
	}
	line, _ := bufio.NewReaderSize(f, 1<<16).ReadBytes('\n') //nolint:errcheck // a short or empty file has no first line
	if json.Unmarshal(line, &first) != nil || first.Time.IsZero() {
		return fallback
	}
	return first.Time
}

// prune deletes the rotated files that are older than the log can hold: (backups+1) windows. Errors are ignored: a log
// is a debugging aid.
func (l *file) prune() {
	if l.window <= 0 {
		return
	}
	// Every numbered file, so those past a lowered max_backups go too. A file is as old as its first line.
	found, _ := filepath.Glob(l.path + ".*") //nolint:errcheck // only a bad pattern, and this one is fixed
	for _, p := range found {
		n, err := strconv.Atoi(strings.TrimPrefix(p, l.path+"."))
		if err != nil {
			continue // not one of ours
		}
		if fi, err := os.Stat(p); err == nil && (n > l.backups || time.Since(began(p, fi.ModTime())) > time.Duration(l.backups+1)*l.window) {
			_ = os.Remove(p)
		}
	}
}

// rotate shifts path to path.1, path.1 to path.2 and so on, keeping backups rotated files.
// A file it would shift past the last one is deleted. Two gads rotating at once can lose a
// rotated file, which is accepted: logs are a debugging aid, not a record.
func rotate(path string, backups int) error {
	name := func(n int) string {
		if n == 0 {
			return path
		}
		return fmt.Sprintf("%s.%d", path, n)
	}
	if err := os.Remove(name(backups)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for n := backups - 1; n >= 0; n-- {
		if err := os.Rename(name(n), name(n+1)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Discard is a logger that writes nothing: the default for an Env with no Logger.
var Discard = slog.New(slog.DiscardHandler)

// Package logx opens gad's log: JSON lines (log/slog) in gad.log, rotated by size at startup.
//
// Where the log goes depends on where the running binary lives, not on any config
// . A binary inside a repo that has a .config/gad/
// directory logs to <repo>/.config/gad/logs; any other binary logs to <global config dir>/logs.
package logx

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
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

// Open opens dir/gad.log for appending, creating dir (0700) and the file (0600). First, if the
// log is over maxBytes, it rotates: gad.log.<backups> is deleted, each gad.log.N moves to
// gad.log.N+1, and gad.log becomes gad.log.1. With backups 0 the full log is just deleted.
// Close the returned closer when done.
func Open(dir string, maxBytes int64, backups int, level string) (*slog.Logger, io.Closer, error) {
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(level)); err != nil {
		return nil, nil, fmt.Errorf("log level %q: %w", level, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, FileName)
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxBytes {
		if err := rotate(path, backups); err != nil {
			return nil, nil, fmt.Errorf("rotate %s: %w", path, err)
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // path is gad's own log dir
	if err != nil {
		return nil, nil, err
	}
	return slog.New(slog.NewJSONHandler(f, &slog.HandlerOptions{Level: lvl})), f, nil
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

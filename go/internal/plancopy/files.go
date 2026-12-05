package plancopy

import (
	"context"
	"crypto/sha1" //nolint:gosec // git's own name for a file's text, not for security
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
)

// A plan's notes, research and task documents are written in the plans repo, which every checkout shares, and
// committed there. A write names the version it changes, so that it never goes over one it hasn't seen.

// FileVersion names a file's text: git's name for it, so `git log --find-object` finds it. It's "" for a file that isn't there.
func FileVersion(text []byte) string {
	if text == nil {
		return ""
	}
	h := sha1.New() //nolint:gosec // as above
	h.Write([]byte("blob " + strconv.Itoa(len(text)) + "\x00"))
	h.Write(text)
	return hex.EncodeToString(h.Sum(nil))
}

// ErrStale is a write over a version of a file that the writer hadn't seen.
var ErrStale = errors.New("the file changed since it was read")

// ReadFile reads one of a plan's files in the plans repo: nil when it isn't there.
func (c *Copier) ReadFile(target string) ([]byte, error) {
	if msg := checkTarget(target); msg != "" {
		return nil, errors.New(msg)
	}
	w := &work{Copier: c}
	root, err := openRoot(c.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // opened for reading
	w.root = root
	return w.read(target)
}

// WriteFile writes one of a plan's files in the plans repo, from the database dbID, and commits it. base is the version
// that the text changes, "" for a new file. A file that's the same already is no error.
func (c *Copier) WriteFile(ctx context.Context, dbID, target string, text []byte, base string) error {
	if msg := checkTarget(target); msg != "" {
		return fmt.Errorf("%s: %s", target, msg)
	}
	ctx, cancel := context.WithTimeout(ctx, lockWait+gitWait)
	defer cancel()
	gitDir, err := c.check(ctx)
	if err != nil {
		return err
	}
	release, err := lock(ctx, filepath.Join(gitDir, lockName))
	if err != nil {
		return err
	}
	defer release()
	m, err := ReadManifest(c.Dir)
	if err != nil {
		return err
	}
	db := c.DB
	db.ID = dbID
	if err := c.mayWrite(m, db, Options{}); err != nil {
		return err
	}
	statePath := filepath.Join(gitDir, stateName)
	w := &work{Copier: c, ctx: ctx}
	if w.st, err = readState(statePath); err != nil {
		return err
	}
	if w.root, err = openRoot(c.Dir); err != nil {
		return err
	}
	defer w.root.Close() //nolint:errcheck // each write is already closed
	now, err := w.read(target)
	if err != nil {
		return err
	}
	if v := FileVersion(now); v != base && FileVersion(text) != v {
		if now == nil {
			return fmt.Errorf("%w: %s isn't there any more", ErrStale, target)
		}
		return fmt.Errorf("%w: %s is at version %s, and the text was written for %s", ErrStale, target, v, or(base, "a new file"))
	}
	if err := w.put(target, text, ""); err != nil {
		return err
	}
	if err := writeState(statePath, w.st); err != nil {
		return err
	}
	return w.commit("docs(plans): write " + target)
}

func or(s, instead string) string {
	if s == "" {
		return instead
	}
	return s
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"gad/internal/plan"
	"gad/internal/plancopy"
	"gad/internal/store"
)

// A plan's files can be written and read with gad:
// in the plans repo, which every checkout shares, when the repo has one, else in the checkout's plans directory.

// noteFiles is where a plan's files are written and read.
type noteFiles struct {
	env    Env
	copier *plancopy.Copier // nil without a plans repo
	dir    string           // the checkout's plans directory
}

func (env Env) noteFiles(dbPath, dir string) *noteFiles {
	return &noteFiles{env: env, copier: env.copier(nil, dbPath), dir: dir}
}

// fileWrite is the text an item gives an artifact's file.
type fileWrite struct {
	target string
	text   []byte
	base   string // the version it changes, "" for a new file
}

// takeText takes text and file_version off an item. base is required with text on an update: there's a file to change.
func takeText(obj object, update bool) (text []byte, base string, ok bool, err error) {
	t, hasText, err := obj.str("text")
	if err != nil {
		return nil, "", false, err
	}
	base, hasBase, err := obj.str("file_version")
	if err != nil {
		return nil, "", false, err
	}
	delete(obj, "text")
	delete(obj, "file_version")
	switch {
	case hasBase && !hasText:
		return nil, "", false, errors.New("file_version goes with text")
	case hasText && update && !hasBase:
		return nil, "", false, errors.New(`text needs file_version: the version it changes, from gad artifacts get <artifact> --text ("" when there's no file yet)`)
	}
	return []byte(t), base, hasText, nil
}

// read reads an artifact's file: from the plans repo, else from the checkout. where is the file's path; text is nil when
// it isn't in either.
func (f *noteFiles) read(target string) (text []byte, where string, err error) {
	if f.copier != nil {
		if text, err = f.copier.ReadFile(target); err != nil || text != nil {
			return text, filepath.Join(f.copier.Dir, filepath.FromSlash(target)), err
		}
	}
	where = filepath.Join(f.dir, filepath.FromSlash(target))
	root, err := os.OpenRoot(f.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, where, nil
	}
	if err != nil {
		return nil, where, err
	}
	defer root.Close() //nolint:errcheck // opened for reading
	text, err = root.ReadFile(target)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, where, nil
	}
	if text == nil && err == nil {
		text = []byte{}
	}
	return text, where, err
}

// write writes the texts. In the plans repo each is committed, and pushed later.
func (f *noteFiles) write(ctx context.Context, tx *store.Tx, ws []fileWrite) error {
	if len(ws) == 0 {
		return nil
	}
	if f.copier != nil {
		dbID, err := tx.DatabaseID(ctx)
		if err != nil {
			return err
		}
		for _, w := range ws {
			if err := f.copier.WriteFile(ctx, dbID, w.target, w.text, w.base); err != nil {
				return stale(w.target, err)
			}
		}
		f.env.pushLater()
		return nil
	}
	for _, w := range ws {
		if err := f.writeHere(w); err != nil {
			return stale(w.target, err)
		}
	}
	return nil
}

// writeHere writes in the checkout's plans directory, for a repo without a plans repo.
func (f *noteFiles) writeHere(w fileWrite) error {
	if err := os.MkdirAll(f.dir, 0o755); err != nil { //nolint:gosec // plan files the user edits: normal permissions
		return err
	}
	root, err := os.OpenRoot(f.dir)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // each write is closed
	now, err := root.ReadFile(w.target)
	if errors.Is(err, fs.ErrNotExist) {
		now, err = nil, nil
	} else if now == nil && err == nil {
		now = []byte{}
	}
	if err != nil {
		return err
	}
	if v := plancopy.FileVersion(now); v != w.base && !bytes.Equal(now, w.text) {
		return fmt.Errorf("%w: it's at version %s, and the text was written for %s", plancopy.ErrStale, v, orNew(w.base))
	}
	if err := root.MkdirAll(path.Dir(w.target), 0o755); err != nil { //nolint:gosec // as above
		return err
	}
	tmp := w.target + ".gad-new"
	if err := root.WriteFile(tmp, w.text, 0o644); err != nil { //nolint:gosec // as above
		return err
	}
	return root.Rename(tmp, w.target)
}

func orNew(v string) string {
	if v == "" {
		return "a new file"
	}
	return v
}

func stale(target string, err error) error {
	if errors.Is(err, plancopy.ErrStale) {
		return fmt.Errorf("%s: %w. Nothing is saved. Read it again (gad artifacts get <artifact> --text), and make your change in that", target, err)
	}
	return fmt.Errorf("%s: %w", target, err)
}

// artifactText is an artifact with its file's text, as `artifacts get --text` prints it.
type artifactText struct {
	plan.StoredArtifact
	Text        *string `json:"text"`         // null when the file isn't there, or for a web page
	FileVersion string  `json:"file_version"` // to give with a new text; "" when the file isn't there
	File        string  `json:"file"`         // where it was read, or would be
}

func (f *noteFiles) withText(a plan.StoredArtifact) (artifactText, error) {
	out := artifactText{StoredArtifact: a}
	if plan.IsURL(a.Target) {
		return out, nil
	}
	text, where, err := f.read(a.Target)
	if err != nil {
		return out, err
	}
	out.File, out.FileVersion = where, plancopy.FileVersion(text)
	if text != nil {
		s := string(text)
		out.Text = &s
	}
	return out, nil
}

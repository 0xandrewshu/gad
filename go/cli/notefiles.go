package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gad/internal/plan"
	"gad/internal/store"
)

// A plan's files can be written and read with gad: their text is in the database,
// on the artifact. A file gad has no text of is read from the checkout's plans directory, for a repo that still has its
// plan files there.

// noteFiles is where a plan's files are read from.
type noteFiles struct {
	dir string // the checkout's plans directory
}

func (env Env) noteFiles(dir string) *noteFiles {
	return &noteFiles{dir: dir}
}

// fileWrite is the text an item gives an artifact's file.
type fileWrite struct {
	id     string // the artifact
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

// read reads an artifact's file: its text in the database, else the file in the checkout. where is the checkout's path
// when it's read there, else ""; text is nil when it's in neither.
func (f *noteFiles) read(ctx context.Context, tx *store.Tx, id, target string) (text []byte, where string, err error) {
	t, err := tx.ArtifactText(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, "", err
	}
	if t != nil {
		return []byte(*t), "", nil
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

// write gives the artifacts their files' texts, in the database. Each was written for a version: the one it has now.
func (f *noteFiles) write(ctx context.Context, tx *store.Tx, ws []fileWrite) error {
	for _, w := range ws {
		now, _, err := f.read(ctx, tx, w.id, w.target)
		if err != nil {
			return stale(w.target, err)
		}
		if v := plan.FileVersion(now); v != w.base && !bytes.Equal(now, w.text) {
			return stale(w.target, fmt.Errorf("%w: it's at version %s, and the text was written for %s", plan.ErrStale, v, orNew(w.base)))
		}
		if err := tx.SetArtifactText(ctx, w.id, string(w.text)); err != nil {
			return stale(w.target, err)
		}
	}
	return nil
}

func orNew(v string) string {
	if v == "" {
		return "a new file"
	}
	return v
}

func stale(target string, err error) error {
	if errors.Is(err, plan.ErrStale) {
		return fmt.Errorf("%s: %w. Nothing is saved. Read it again (gad artifacts get <artifact> --text), and make your change in that", target, err)
	}
	return fmt.Errorf("%s: %w", target, err)
}

// artifactText is an artifact with its file's text, as `artifacts get --text` prints it.
type artifactText struct {
	plan.StoredArtifact
	Text        *string `json:"text"`         // null when the file isn't there, or for a web page
	FileVersion string  `json:"file_version"` // to give with a new text; "" when the file isn't there
	File        string  `json:"file"`         // the checkout's file it was read from; "" when it's from the database
}

func (f *noteFiles) withText(ctx context.Context, tx *store.Tx, a plan.StoredArtifact) (artifactText, error) {
	out := artifactText{StoredArtifact: a}
	if plan.IsURL(a.Target) {
		return out, nil
	}
	text, where, err := f.read(ctx, tx, a.ID, a.Target)
	if err != nil {
		return out, err
	}
	out.File, out.FileVersion = where, plan.FileVersion(text)
	if text != nil {
		s := string(text)
		out.Text = &s
	}
	return out, nil
}

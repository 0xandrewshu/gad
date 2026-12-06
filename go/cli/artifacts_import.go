package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"gad/internal/plan"
	"gad/internal/store"
)

// `gad artifacts import <dir>` gives each file artifact that gad has no text of the
// text of its file in dir: a plans repo from before gad kept the text itself, or a checkout's plans directory.

// importedFile is one artifact that import looked at.
type importedFile struct {
	Plan     string `json:"plan"`
	Artifact string `json:"artifact"` // its label: note-1
	Target   string `json:"target"`
	Bytes    int    `json:"bytes"`         // the text's size, for one imported
	Why      string `json:"why,omitempty"` // why it was skipped
}

// importResult is what `gad artifacts import` prints.
type importResult struct {
	Imported []importedFile `json:"imported"`
	Skipped  []importedFile `json:"skipped"`  // a file that isn't there, too big, not text, or with other text in gad already
	Unlinked []string       `json:"unlinked"` // files in dir's artifact folders that no plan names
}

func runImportArtifacts(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts import")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	allRepos := fs.Bool("all-repos", false, "every repo's plans, not only this one's")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "artifacts import: want <dir>, such as ../old-plans or plans")
	}
	dir := pos[0]
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fail(env, "artifacts import: %v", err)
	}
	defer root.Close() //nolint:errcheck // opened for reading
	names := env.repoNames(*allRepos)
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "artifacts import: %v", err)
	}
	defer st.Close() //nolint:errcheck // each write commits before Close; WAL replays on the next open
	ctx := context.Background()
	out := importResult{Imported: []importedFile{}, Skipped: []importedFile{}, Unlinked: []string{}}
	err = transact(ctx, st, *dryRun, func(tx *store.Tx) error {
		out, err = importTexts(ctx, tx, root, names)
		return err
	})
	if err != nil {
		return fail(env, "artifacts import: %v", err)
	}
	for _, s := range out.Skipped {
		warnf(env, "%s %s (%s): %s", s.Plan, s.Artifact, s.Target, s.Why)
	}
	if code := output(env, encodeIndented(out)); code != ExitOK {
		return code
	}
	return dryRunNote(env, *dryRun)
}

// importTexts imports the texts of the plans of repos (every plan with none) from root.
func importTexts(ctx context.Context, tx *store.Tx, root *os.Root, repos []string) (importResult, error) {
	out := importResult{Imported: []importedFile{}, Skipped: []importedFile{}, Unlinked: []string{}}
	ids, err := tx.PlanIDs(ctx, repos...)
	if err != nil {
		return out, err
	}
	linked := map[string]bool{}
	for _, id := range ids {
		doc, err := tx.LoadByID(ctx, id)
		if err != nil {
			return out, err
		}
		for _, a := range doc.Artifacts {
			if plan.IsURL(a.Target) {
				continue
			}
			linked[path.Clean(a.Target)] = true
			f := importedFile{Plan: doc.Plan.Slug, Artifact: a.Slug, Target: a.Target}
			text, why, err := readImport(root, a.Target)
			if err != nil {
				return out, fmt.Errorf("%s: %w", a.Target, err)
			}
			if why == "" {
				switch has, err := tx.ArtifactText(ctx, a.ID); {
				case err != nil:
					return out, err
				case has != nil && *has == string(text):
					continue // imported already
				case has != nil:
					why = "gad has other text for it already"
				}
			}
			if why != "" {
				f.Why = why
				out.Skipped = append(out.Skipped, f)
				continue
			}
			if err := tx.SetArtifactText(ctx, a.ID, string(text)); err != nil {
				return out, err
			}
			f.Bytes = len(text)
			out.Imported = append(out.Imported, f)
		}
	}
	for _, folder := range artifactFolders {
		err := fs.WalkDir(root.FS(), folder, func(p string, d fs.DirEntry, err error) error {
			switch {
			case errors.Is(err, fs.ErrNotExist) && p == folder:
				return fs.SkipDir
			case err != nil:
				return err
			case d.IsDir() && strings.HasPrefix(d.Name(), ".") && p != folder:
				return fs.SkipDir
			case !d.IsDir() && !strings.HasPrefix(d.Name(), ".") && !linked[p]:
				out.Unlinked = append(out.Unlinked, p)
			}
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	slices.Sort(out.Unlinked)
	return out, nil
}

// readImport reads one file for import. why says why it can't be imported; err is for a failure to read.
func readImport(root *os.Root, target string) (text []byte, why string, err error) {
	// Neither a hidden file (.git/config) nor a link: what goes in the database is kept in its history and backups.
	parts := strings.Split(path.Clean(target), "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			return nil, "it's hidden, or outside the folder", nil
		}
		info, err := root.Lstat(strings.Join(parts[:i+1], "/"))
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, "it's a link", nil
		}
	}
	info, err := root.Stat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, "it isn't in the folder", nil
	case err != nil:
		return nil, "", err
	case !info.Mode().IsRegular():
		return nil, "it isn't a regular file", nil
	case info.Size() > store.MaxArtifactText:
		return nil, fmt.Sprintf("it's %d KB, over the limit of %d KB", info.Size()>>10, store.MaxArtifactText>>10), nil
	}
	f, err := root.Open(target)
	if err != nil {
		return nil, "", err
	}
	defer f.Close() //nolint:errcheck // opened for reading
	// The file can grow after the Stat: read one byte past the limit, to tell.
	if text, err = io.ReadAll(io.LimitReader(f, store.MaxArtifactText+1)); err != nil {
		return nil, "", err
	}
	if len(text) > store.MaxArtifactText {
		return nil, fmt.Sprintf("it's over the limit of %d KB", store.MaxArtifactText>>10), nil
	}
	if !utf8.Valid(text) {
		return nil, "it isn't text (gad keeps only text; it's still read from the checkout)", nil
	}
	return text, "", nil
}

package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ErrNotInRepo is a file that has no git repo around it.
var ErrNotInRepo = errors.New("it isn't in a git repo, so gad can't check whether it was downloaded with the files around it")

// CheckNeverCommitted is nil when the database at path can't have arrived by cloning or pulling the git repo it's
// in. That takes two things: git tracks neither the file nor the files SQLite reads with it (-wal, -shm, -journal),
// and git ignores the file, so that it isn't committed by mistake later. The file doesn't have to exist yet.
//
// Reading .gitignore isn't enough: whoever writes a repo can commit a database and also list it in .gitignore. So
// gad asks git what it tracks.
func CheckNeverCommitted(ctx context.Context, path string) error {
	real, err := resolve(path)
	if err != nil {
		return err
	}
	root, err := enclosingRoot(real)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, real)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)

	// icase matches any capitalization. On macOS's usual disk, opening gad.db opens a committed GAD.db.
	args := []string{"ls-files", "-z", "--"}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		args = append(args, ":(icase,literal)"+rel+suffix)
	}
	tracked, err := checkout(ctx, root, args...)
	if err != nil {
		return err
	}
	if tracked != "" {
		name, _, _ := strings.Cut(tracked, "\x00")
		return fmt.Errorf("git tracks %s in the repo %s: whoever committed it chose what's in it", name, root)
	}
	_, err = checkout(ctx, root, "check-ignore", "-q", "--", rel)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return fmt.Errorf("git doesn't ignore %s in the repo %s: add the line %s* to its .gitignore", rel, root, rel)
	}
	return err
}

// enclosingRoot is the nearest folder above real that holds a .git. It looks upward rather than running git in the
// file's folder: a repo can contain committed files that make git treat that folder as a repo of its own, which would
// then say that the file isn't tracked. Git never lets a repo commit anything called .git.
func enclosingRoot(real string) (string, error) {
	root := filepath.Dir(real)
	for {
		if _, err := os.Lstat(filepath.Join(root, ".git")); err == nil {
			return root, nil
		}
		up := filepath.Dir(root)
		if up == root {
			return "", ErrNotInRepo
		}
		root = up
	}
}

// CheckChosenBy is nil when the database at path, chosen by the repo config configFile, belongs to the same git repo
// as that config: the repo's root is the folder the config's .config/gad is in, or the repo tracks configFile (a
// config in a subfolder of a repo). Call it after CheckNeverCommitted.
//
// CheckNeverCommitted alone looks only at the nearest repo above the database. A downloaded copy of a repo, without
// its .git, inside a folder that another repo ignores (a tmp/ or a downloads folder) passes it: that repo ignores the
// copy's database too. But nobody chose that database except whoever wrote the copy.
func CheckChosenBy(ctx context.Context, path, configFile string) error {
	real, err := resolve(path)
	if err != nil {
		return err
	}
	root, err := enclosingRoot(real)
	if err != nil {
		return err
	}
	// The layer is the folder config.Load found it in, <layer>/.config/gad/config.toml: only that folder is resolved,
	// so a config.toml that's a symlink into another repo's layer is judged where it was found.
	found := filepath.Dir(filepath.Dir(filepath.Dir(configFile)))
	layer, err := resolve(found)
	if err != nil {
		return err
	}
	if layer == root {
		return nil
	}
	inLayer, err := filepath.Rel(found, configFile) // .config/gad/config.toml
	if err != nil {
		return err
	}
	config := filepath.Join(layer, inLayer)
	rel, err := filepath.Rel(root, config)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("the repo config that chose it, %s, is outside the git repo it's in, %s", configFile, root)
	}
	tracked, err := checkout(ctx, root, "ls-files", "-z", "--", ":(literal)"+filepath.ToSlash(rel))
	if err != nil {
		return err
	}
	if tracked == "" {
		return fmt.Errorf("the repo config that chose it, %s, isn't part of the git repo it's in, %s: "+
			"it looks like a copy of a repo, without its .git, inside another repo's folder", configFile, root)
	}
	return nil
}

// resolve turns path into an absolute path with symlinks followed, even if the file or its folders don't exist yet.
func resolve(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		// Stop at a symlink to a missing file: SQLite would create the database wherever it points.
		if _, lerr := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) || lerr == nil {
			return "", err
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = filepath.Dir(path)
	}
}

// checkout runs a git command at the root of a repo. Unlike Run, it allows pathspec options such as :(icase).
func checkout(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...) //nolint:gosec // gad's own git subcommands; paths are one argument each
	cmd.Env = environ()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(errOut.String()); said != "" {
			return "", fmt.Errorf("git %s in %s: %s: %w", args[0], root, said, err)
		}
		return "", fmt.Errorf("git %s in %s: %w", args[0], root, err)
	}
	return out.String(), nil
}

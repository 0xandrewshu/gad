package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// MaxRepos is how many repos Repos finds in a folder: each costs an agent run a few git commands.
const MaxRepos = 50

// repoDepth is how far below a folder Repos looks: ~/code/gad is 2.
const repoDepth = 3

// Repos are the git checkouts an agent may read in a folder the user opened to agents: the folder
// itself when it's one, else those inside it, up to repoDepth levels down, without going into
// hidden folders, node_modules, links or a checkout's own folders. A file outside a checkout is
// never opened this way: git can't say which of them are secrets. more is true when it stopped at
// MaxRepos. A folder that doesn't exist has none.
func Repos(folder string) (repos []string, more bool) {
	if isCheckout(folder) {
		return []string{folder}, false
	}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if more || !e.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" {
				continue
			}
			path := filepath.Join(dir, e.Name())
			switch {
			case isCheckout(path):
				if len(repos) == MaxRepos {
					more = true
					return
				}
				repos = append(repos, path)
			case depth < repoDepth:
				walk(path, depth+1)
			}
		}
	}
	walk(folder, 1)
	return repos, more
}

// isCheckout says if dir is the root of a git checkout: a repo has a .git folder, a worktree a .git file.
func isCheckout(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// maxFolderRepos is how many git repos a folder read whole may hold: gad asks git about each, before every run.
const maxFolderRepos = 500

// folderClosed is what's closed in a folder read whole: in each git repo in it, at any depth, .git and what git
// ignores, as ignored says for a checkout. Links aren't followed. The walk stops at each checkout, so node_modules is
// gone into only outside one. A folder that's a checkout is one. It stops when ctx ends: a big folder with no
// checkout in it isn't bounded by the repo cap.
func folderClosed(ctx context.Context, folder string) ([]string, error) {
	if isCheckout(folder) {
		return ignored(ctx, folder)
	}
	var closed []string
	repos := 0
	var walk func(rel string) error
	walk = func(rel string) error {
		if err := ctx.Err(); err != nil {
			return context.Cause(ctx)
		}
		entries, err := os.ReadDir(filepath.Join(folder, rel))
		if err != nil {
			return nil //nolint:nilerr // one it can't list, the agent can't either
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			// node_modules is walked too, unlike in Repos: a checkout inside it has ignored files to close. The repo cap bounds the walk.
			if !e.IsDir() {
				continue
			}
			name := filepath.Join(rel, e.Name())
			if !isCheckout(filepath.Join(folder, name)) {
				if err := walk(name); err != nil {
					return err
				}
				continue
			}
			if repos++; repos > maxFolderRepos {
				return fmt.Errorf("%s holds more than %d git repos: name the ones to read in agents.read_dirs (formerly delegation.read_dirs)", folder, maxFolderRepos)
			}
			names, err := ignored(ctx, filepath.Join(folder, name))
			if err != nil {
				return err
			}
			for _, n := range names {
				closed = append(closed, filepath.ToSlash(name)+"/"+n)
			}
		}
		return nil
	}
	err := walk("") // before closed is read: walk appends to it
	return closed, err
}

// enclosing is the checkout around folder, a folder that isn't one: the nearest folder above it with a .git. The
// search stops at home, so a dotfiles repo in the home folder doesn't count. "" when there's none.
func enclosing(folder, home string) string {
	if folder == home {
		return ""
	}
	for dir := filepath.Dir(folder); dir != home; dir = filepath.Dir(dir) {
		if isCheckout(dir) {
			return dir
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
	return ""
}

// enclosingClosed is what the checkout around each folder read whole ignores in it, relative to it:
// folderClosed sees only the repos inside a folder. It asks git once for each checkout, and fails when git ignores a
// folder itself: an agent would read what git ignores.
func enclosingClosed(ctx context.Context, folders []string, home string) ([][]string, error) {
	closed := make([][]string, len(folders))
	byRepo := map[string][]int{}
	var repos []string
	for i, f := range folders {
		if isCheckout(f) {
			continue // folderClosed asks git about it
		}
		if repo := enclosing(f, home); repo != "" {
			if byRepo[repo] == nil {
				repos = append(repos, repo)
			}
			byRepo[repo] = append(byRepo[repo], i)
		}
	}
	for _, repo := range repos {
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		flags := []string{"--others", "--ignored", "--exclude-standard", "--directory", "--"}
		for _, i := range byRepo[repo] {
			rel, err := filepath.Rel(repo, folders[i])
			if err != nil {
				return nil, err
			}
			flags = append(flags, ":(literal)"+filepath.ToSlash(rel))
		}
		names, err := lsFiles(ctx, repo, flags...)
		if err != nil {
			return nil, fmt.Errorf("list the files that git ignores in %s: %w", repo, err)
		}
		for _, i := range byRepo[repo] {
			rel, _ := filepath.Rel(repo, folders[i])
			prefix := filepath.ToSlash(rel) + "/"
			for _, n := range names {
				all := n == prefix // git ignores the folder, or only all in it
				if all {
					ignores, err := checkIgnore(ctx, repo, prefix)
					if err != nil {
						return nil, fmt.Errorf("ask git if it ignores %s: %w", folders[i], err)
					}
					if !ignores {
						if closed[i], err = everything(folders[i]); err != nil {
							return nil, err
						}
						break // all of it is closed
					}
				}
				if all || strings.HasSuffix(n, "/") && strings.HasPrefix(prefix, n) { // n is the folder, or one around it
					return nil, fmt.Errorf("git ignores %s in the repo %s: take it out of agents.read_dirs (formerly delegation.read_dirs)", folders[i], repo)
				}
				if rest, ok := strings.CutPrefix(n, prefix); ok {
					closed[i] = append(closed[i], rest)
				}
			}
		}
	}
	return closed, nil
}

// checkIgnore says if git ignores name, a path in the checkout dir, as it is or because a folder around it is.
func checkIgnore(ctx context.Context, dir, name string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "check-ignore", "-q", "--no-index", "--", name) //nolint:gosec // a fixed git subcommand; dir and name are one argument each
	cmd.Env = append(environ(os.Environ(), dir), "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	case strings.TrimSpace(stderr.String()) != "":
		return false, errors.New(strings.TrimSpace(stderr.String()))
	}
	return false, err
}

// everything is all in folder, as names to close: git ignores each of them.
func everything(folder string) ([]string, error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			n += "/"
		}
		names = append(names, n)
	}
	return names, nil
}

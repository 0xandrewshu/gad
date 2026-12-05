// Package gitrepo says which git repo, branch and checkout a directory is in, so a database that several
// repos share can tell their plans apart.
package gitrepo

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Repo is where a directory is. The zero Repo is a directory outside any git repo.
type Repo struct {
	// Name is the same in every worktree and clone: the origin remote as host/owner/name
	// ("github.com/acme/shop"), or Folder when there's no such remote.
	Name string
	// Folder is the main checkout's folder name, the Name a repo had before it got a remote.
	Folder   string
	Branch   string // the branch checked out, during a rebase the one being rebased; "" on a detached HEAD
	Worktree string // the checkout's root, an absolute path
	Commit   string // the commit checked out, in full; "" before the first one
}

// Find asks git about dir. A directory outside a repo, or a machine without git, gives the zero Repo.
func Find(dir string) Repo {
	// The checkout's root, the main checkout's .git (from any worktree), and the checkout's own git directory.
	paths := strings.Split(git(dir, "rev-parse", "--show-toplevel", "--git-common-dir", "--git-dir"), "\n")
	if len(paths) != 3 {
		return Repo{}
	}
	root, common, own := paths[0], absIn(dir, paths[1]), absIn(dir, paths[2])
	folder := strings.TrimSuffix(filepath.Base(common), ".git") // a bare repo, shop.git
	if folder == "" {
		folder = filepath.Base(filepath.Dir(common))
	}
	r := Repo{
		Name: remoteName(git(dir, "config", "--get", "remote.origin.url")), Folder: folder, Worktree: root,
		Commit: git(dir, "rev-parse", "--verify", "-q", "HEAD"),
	}
	if r.Name == "" {
		r.Name = folder
	}
	if r.Branch = git(dir, "symbolic-ref", "--short", "-q", "HEAD"); r.Branch == "" {
		r.Branch = rebasing(own)
	}
	return r
}

// HasBranch reports whether the repo that dir is in has a local branch of this name.
func HasBranch(dir, branch string) bool {
	return git(dir, "rev-parse", "--verify", "-q", "refs/heads/"+branch) != ""
}

// absIn makes a path that git printed relative to dir absolute.
func absIn(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return filepath.Join(abs, path)
	}
	return path
}

// rebasing is the branch being rebased in the checkout with this git directory, whose HEAD is detached
// until the rebase is done. It's "" when there's no rebase, or it began on a detached HEAD.
func rebasing(gitDir string) string {
	for _, d := range []string{"rebase-merge", "rebase-apply"} {
		b, err := os.ReadFile(filepath.Join(gitDir, d, "head-name")) //nolint:gosec // a fixed file in git's own directory
		if err != nil {
			continue
		}
		if branch, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "refs/heads/"); ok {
			return branch
		}
	}
	return ""
}

// environ is the environment for a git command in a directory of gad's choice. In a git hook, some variables point at the
// hook's repo, whatever the directory.
func environ() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"}, k)
	})
}

// Run runs a git command in dir, with stdin, and returns its output without the last newline. Its error has what git said.
// Paths among args are taken as they are, and not as patterns, and git never asks for anything.
func Run(ctx context.Context, dir string, stdin []byte, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...) //nolint:gosec // gad's own git subcommands; dir is one argument
	cmd.Env = append(environ(), "GIT_LITERAL_PATHSPECS=1", "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true")
	cmd.Stdin = bytes.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		what := slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "-") || strings.Contains(a, "=") })
		if len(what) == 0 {
			what = args
		}
		if said := strings.TrimSpace(errOut.String()); said != "" {
			return "", fmt.Errorf("git %s in %s: %s", what[0], dir, said)
		}
		return "", fmt.Errorf("git %s in %s: %w", what[0], dir, err)
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

// git runs a git command in dir and returns its output, "" if it fails.
func git(dir string, args ...string) string {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // fixed git subcommands; dir is one argument
	cmd.Env = environ()
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(out), "\r\n")
}

// scpRe is git's short form for ssh, user@host:path. A single letter before the colon is a Windows drive.
var scpRe = regexp.MustCompile(`^(?:[^@/]+@)?([^/:@]{2,}):([^/].*|/.+)$`)

// remoteName is a remote's URL as host/owner/name, without the scheme, port, .git, or any user name or
// password. It's "" for a path on this machine, which names nothing elsewhere.
// RemoteName is a remote's URL as host/owner/name ("github.com/acme/shop"), "" for a path or a file: URL.
func RemoteName(remote string) string { return remoteName(remote) }

func remoteName(remote string) string {
	var host, path string
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme == "file" {
			return ""
		}
		host, path = u.Hostname(), u.Path
	} else if m := scpRe.FindStringSubmatch(remote); m != nil {
		host, path = m[1], m[2]
	}
	path = strings.Trim(strings.TrimSuffix(strings.TrimRight(path, "/"), ".git"), "/")
	if host == "" || path == "" {
		return ""
	}
	return strings.ToLower(host) + "/" + path
}

// Commit is the hash, in full, of the commit that rev names in the repo of dir ("HEAD", a branch, the start of a hash). It's
// "" when there's none.
func Commit(dir, rev string) string {
	return git(dir, "rev-parse", "--verify", "-q", "--end-of-options", rev+"^{commit}")
}

// Uncommitted is the files of the checkout at dir that differ from its commit or aren't in git, without the ignored ones.
// Its paths are relative to the root, and a new folder is one entry.
func Uncommitted(dir string) []string {
	var out []string
	entries := strings.Split(git(dir, "--no-optional-locks", "status", "--porcelain", "-z", "--no-renames"), "\x00")
	for _, e := range entries {
		if len(e) > 3 { // "XY path"
			out = append(out, e[3:])
		}
	}
	return out
}

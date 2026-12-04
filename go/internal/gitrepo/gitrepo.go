// Package gitrepo says which git repo, branch and checkout a directory is in, so a database that several
// repos share can tell their plans apart.
package gitrepo

import (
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
	Branch   string // the branch checked out; "" on a detached HEAD
	Worktree string // the checkout's root, an absolute path
}

// Find asks git about dir. A directory outside a repo, or a machine without git, gives the zero Repo.
func Find(dir string) Repo {
	root := git(dir, "rev-parse", "--show-toplevel")
	if root == "" {
		return Repo{}
	}
	common := git(dir, "rev-parse", "--git-common-dir") // the main checkout's .git, from any worktree
	if !filepath.IsAbs(common) {
		if abs, err := filepath.Abs(dir); err == nil {
			common = filepath.Join(abs, common)
		}
	}
	folder := strings.TrimSuffix(filepath.Base(common), ".git") // a bare repo, shop.git
	if folder == "" {
		folder = filepath.Base(filepath.Dir(common))
	}
	r := Repo{Name: remoteName(git(dir, "config", "--get", "remote.origin.url")), Folder: folder, Worktree: root}
	if r.Name == "" {
		r.Name = folder
	}
	r.Branch = git(dir, "symbolic-ref", "--short", "-q", "HEAD")
	return r
}

// git runs a git command in dir and returns its output, "" if it fails.
func git(dir string, args ...string) string {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...) //nolint:gosec // fixed git subcommands; dir is one argument
	// In a git hook these point at the hook's repo, whatever the directory.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX"}, k)
	})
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

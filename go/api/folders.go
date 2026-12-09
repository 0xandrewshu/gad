package api

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gad/internal/agent"
)

// Opened is what a client daemon's run may read besides its checkout: its own agents.read_dirs.
func Opened(readDirs []string) (dirs, folders []string, prompt string) {
	return (&Agents{AgentConfig: AgentConfig{ReadDirs: readDirs}}).opened(nil)
}

// opened is what an agent may read in the folders the user opened to agents: those of agents.read_dirs whole (folders), and those a request names as the git repos in them (dirs);
// and what to tell it about them, a section of its prompt, empty when there are none.
func (a *Agents) opened(asked []string) (dirs, folders []string, prompt string) {
	var b strings.Builder
	seen := map[string]bool{}
	for _, f := range a.ReadDirs {
		if f = untilde(f); seen[f] {
			continue
		}
		seen[f] = true
		folders = append(folders, f)
		repos, more := agent.Repos(f)
		switch {
		case len(repos) == 1 && repos[0] == f:
			fmt.Fprintf(&b, "- %s, a git repo: all of it\n", tilde(f))
		case len(repos) == 0:
			fmt.Fprintf(&b, "- %s: all of it. No git repos found in it\n", tilde(f))
		default:
			fmt.Fprintf(&b, "- %s: all of it. The git repos in it, up to %d levels down: %s%s\n", tilde(f), 3, names(repos), andMore(more))
		}
	}
	for _, f := range asked {
		if f = untilde(f); seen[f] {
			continue
		}
		seen[f] = true
		repos, more := agent.Repos(f)
		for _, r := range repos {
			if !slices.Contains(dirs, r) {
				dirs = append(dirs, r)
			}
		}
		switch {
		case len(repos) == 0:
			fmt.Fprintf(&b, "- %s: only its git repos, and none was found in it\n", tilde(f))
		default:
			fmt.Fprintf(&b, "- %s: only its git repos: %s%s\n", tilde(f), names(repos), andMore(more))
		}
	}
	if b.Len() == 0 {
		return nil, nil, ""
	}
	return dirs, folders, "\n# More folders you can read\n\nThe user opened these folders to you, to read with Read, Grep and Glob " +
		"(Glob lists a folder). In each, Read, Grep and Glob refuse .git, .env files and what git ignores in a repo.\n\n" + b.String()
}

// names are folders as gad shows them, joined.
func names(dirs []string) string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = tilde(d)
	}
	return strings.Join(out, ", ")
}

func andMore(more bool) string {
	if more {
		return fmt.Sprintf(", and more (only the first %d are listed)", agent.MaxRepos)
	}
	return ""
}

// Folder is a folder the user names for a request's agent to read, as gad stores it: absolute, cleaned, with the
// home directory as ~. It has to be a folder on this machine.
func Folder(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p = untilde(p); !filepath.IsAbs(p) {
		return "", fmt.Errorf("folder %q: want an absolute path, or one under ~/", path)
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	switch {
	case err != nil:
		return "", fmt.Errorf("folder %s: no such folder on this machine", tilde(p))
	case !fi.IsDir():
		return "", fmt.Errorf("folder %s: a file, not a folder", tilde(p))
	}
	return tilde(p), nil
}

// tilde writes the home directory at the start of path as ~, as gad shows folders.
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~/" + rest
	}
	return path
}

// untilde is tilde's reverse: ~ at the start of path is the home directory.
func untilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return path
}

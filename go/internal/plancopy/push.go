package plancopy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gad/internal/gitrepo"
)

// gad pushes the plans repo by itself, shortly after a save: only that repo, only to a private repo on GitHub,
// and only after gitleaks finds no secret in what's pushed. When one of these fails or can't be checked, the commits wait,
// and Problem says why.

const (
	pushStateName = "gad-push.json" // in the plans repo's git directory
	pushLockName  = "gad-push.lock" // held while one gad pushes
	waitLockName  = "gad-push-wait.lock"
	pushWait      = 2 * time.Minute // for one push's checks and push together
	remote        = "origin"
)

// Pusher pushes a plans repo.
type Pusher struct {
	Dir string
	// Config is the gitleaks config to use, the code repo's .gitleaks.toml: "" for the plans repo's own, else gitleaks' rules.
	Config string
	// Visibility says whether a GitHub repo (host/owner/name) is PRIVATE, PUBLIC or INTERNAL. Nil asks gh.
	Visibility func(ctx context.Context, repo string) (string, error)

	nameOf func(url string) string // tests point a GitHub name at a local repo; nil is gitrepo.RemoteName
}

// Pushed is what a push did.
type Pushed struct {
	Commit  string `json:"commit"`  // what the remote has now; "" when nothing was pushed
	Problem string `json:"problem"` // why the commits wait; "" when there's nothing to push, or no remote
}

type pushState struct {
	Problem string `json:"problem"`
}

// Later waits a while for more saves, then pushes. Of the gads that call it meanwhile, one does: the one that waits has
// the others' commits too.
func (p *Pusher) Later(ctx context.Context, wait time.Duration) (Pushed, error) {
	gitDir, err := p.gitDir(ctx)
	if err != nil {
		return Pushed{}, err
	}
	f, err := os.OpenFile(filepath.Join(gitDir, waitLockName), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // a fixed name in the plans repo's git directory
	if err != nil {
		return Pushed{}, err
	}
	if err := flock(f); err != nil {
		f.Close()            //nolint:errcheck // another one waits, and pushes this one's commits
		return Pushed{}, nil //nolint:nilerr // as above
	}
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
	f.Close() //nolint:errcheck // the next save may wait now: this push has what's committed so far
	return p.Push(ctx)
}

// Push pushes the commits that the remote doesn't have, after the checks.
func (p *Pusher) Push(ctx context.Context) (out Pushed, err error) {
	ctx, cancel := context.WithTimeout(ctx, lockWait+pushWait)
	defer cancel()
	gitDir, err := p.gitDir(ctx)
	if err != nil {
		return Pushed{}, err
	}
	release, err := lock(ctx, filepath.Join(gitDir, pushLockName))
	if err != nil {
		return Pushed{}, err
	}
	defer release()
	defer func() {
		if err == nil {
			err = writePushState(filepath.Join(gitDir, pushStateName), pushState{out.Problem})
		}
	}()
	urls, err := p.git(ctx, "remote")
	if err != nil || !strings.Contains("\n"+urls+"\n", "\n"+remote+"\n") {
		return Pushed{}, err // a plans repo of this machine alone
	}
	branch, err := p.git(ctx, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil || branch == "" {
		return Pushed{Problem: "its HEAD isn't on a branch, so gad doesn't know where to push"}, nil
	}
	// The commit is resolved once: a copy may commit while the checks run, and only what was checked is pushed. Later
	// commits wait for the next push.
	head, err := p.git(ctx, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Pushed{}, err
	}
	ahead, err := p.git(ctx, "rev-list", "--count", head, "--not", "--remotes="+remote)
	if err != nil {
		return Pushed{}, err
	}
	if ahead == "0" {
		return Pushed{}, nil
	}
	url, problem := p.check(ctx, head)
	if out.Problem = problem; problem != "" {
		return out, nil
	}
	// To the URL that was checked, not the remote by name, which could change meanwhile; and no tags, which aren't scanned.
	if _, err := p.git(ctx, "push", "-q", "--no-follow-tags", url, head+":refs/heads/"+branch); err != nil {
		return Pushed{Problem: err.Error()}, nil
	}
	// A push by URL doesn't move the remote-tracking branch, which says what the remote has: the next push starts there.
	if _, err := p.git(ctx, "update-ref", "refs/remotes/"+remote+"/"+branch, head); err != nil {
		return Pushed{}, err
	}
	out.Commit = head
	return out, nil
}

// check says why the commits up to head may not be pushed, or "" and the URL to push them to when they may.
func (p *Pusher) check(ctx context.Context, head string) (string, string) {
	urls, err := p.git(ctx, "remote", "get-url", "--push", "--all", remote)
	if err != nil {
		return "", err.Error()
	}
	if strings.Contains(urls, "\n") {
		return "", remote + " has several push URLs, and gad pushes to one repo only"
	}
	// What's scanned is what the remote-tracking branches don't have, so they have to be of the repo pushed to.
	if fetch, err := p.git(ctx, "remote", "get-url", "--all", remote); err != nil {
		return "", err.Error()
	} else if fetch != urls {
		return "", fmt.Sprintf("%s fetches from %s but pushes to %s, so gad can't tell what that repo has", remote, fetch, urls)
	}
	if strings.HasPrefix(strings.ToLower(urls), "http://") || strings.HasPrefix(strings.ToLower(urls), "git://") {
		return "", fmt.Sprintf("its remote, %s, isn't encrypted: use an https or ssh URL", urls)
	}
	nameOf := p.nameOf
	if nameOf == nil {
		nameOf = gitrepo.RemoteName
	}
	name := nameOf(urls)
	owner, ok := strings.CutPrefix(name, "github.com/")
	if !ok || strings.Count(owner, "/") != 1 {
		return "", fmt.Sprintf("its remote, %s, isn't a repo on github.com, so gad can't check that it's private", urls)
	}
	see := p.Visibility
	if see == nil {
		see = ghVisibility
	}
	v, err := see(ctx, name)
	if err == nil && v == "" {
		err = errors.New("GitHub didn't say")
	}
	if err != nil {
		return "", fmt.Sprintf("gad can't check that %s is private: %v", name, err)
	}
	if v != "PRIVATE" {
		return "", fmt.Sprintf("%s is %s on GitHub, and gad pushes plans only to a private repo", name, strings.ToLower(v))
	}
	if problem := p.secrets(ctx, head); problem != "" {
		return "", problem
	}
	return urls, ""
}

// leakCode is gitleaks' exit code for a leak, set apart from its own failures.
const leakCode = 77

// secrets runs gitleaks over the commits to push, up to head.
func (p *Pusher) secrets(ctx context.Context, head string) string {
	bin, err := exec.LookPath("gitleaks")
	if err != nil {
		return "gitleaks isn't installed, and gad pushes only what it has checked for secrets"
	}
	args := []string{
		"git", "--no-banner", "--redact", "--no-color", "--log-level", "error", "--exit-code", fmt.Sprint(leakCode),
		"--report-format", "json", "--report-path", "-",
		// Merges' own changes too: a secret can be added while a conflict is settled.
		"--log-opts", "--diff-merges=separate " + head + " --not --remotes=" + remote,
	}
	if p.Config != "" {
		args = append(args, "--config", p.Config)
	}
	cmd := exec.CommandContext(ctx, bin, append(args, ".")...) //nolint:gosec // gitleaks, with gad's own arguments
	cmd.Dir, cmd.Env = p.Dir, os.Environ()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == leakCode:
		var found []struct {
			RuleID, File, Commit string
			StartLine            int
		}
		if err := json.Unmarshal(stdout.Bytes(), &found); err != nil || len(found) == 0 {
			return "gitleaks found what looks like a secret, and gad can't read where"
		}
		f := found[0]
		return fmt.Sprintf("gitleaks found what looks like a secret (%s) in %s, line %d, of commit %.12s, and %d in all. "+
			"Take it out of those commits, which aren't pushed. If it isn't one, add a gitleaks:allow comment on the line",
			f.RuleID, f.File, f.StartLine, f.Commit, len(found))
	case err != nil:
		return fmt.Sprintf("gitleaks failed: %v %s", err, strings.TrimSpace(stderr.String()))
	case strings.TrimSpace(stderr.String()) != "":
		// It says nothing was found when git fails, and only tells it here.
		return "gitleaks failed: " + strings.TrimSpace(stderr.String())
	}
	return ""
}

// ghVisibility asks GitHub, with gh, whether a repo is private.
func ghVisibility(ctx context.Context, repo string) (string, error) {
	bin, err := exec.LookPath("gh")
	if err != nil {
		return "", errors.New("gh, GitHub's CLI, isn't installed")
	}
	cmd := exec.CommandContext(ctx, bin, "repo", "view", repo, "--json", "visibility", "--jq", ".visibility") //nolint:gosec // gh, with gad's own arguments
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if said := strings.TrimSpace(stderr.String()); said != "" {
			return "", errors.New(said)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

// PushProblem is why the last push didn't happen: "" when it did, or there was nothing to push.
func (p *Pusher) PushProblem(ctx context.Context) string {
	gitDir, err := p.gitDir(ctx)
	if err != nil {
		return err.Error()
	}
	b, err := os.ReadFile(filepath.Join(gitDir, pushStateName)) //nolint:gosec // a fixed name in the plans repo's git directory
	if err != nil {
		return ""
	}
	var st pushState
	if json.Unmarshal(b, &st) != nil {
		return ""
	}
	return st.Problem
}

func (p *Pusher) gitDir(ctx context.Context) (string, error) {
	return repoGitDir(ctx, p.Dir)
}

func (p *Pusher) git(ctx context.Context, args ...string) (string, error) {
	return gitrepo.Run(ctx, p.Dir, nil, args...)
}

func writePushState(name string, st pushState) error {
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.WriteFile(name+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(name+".tmp", name)
}

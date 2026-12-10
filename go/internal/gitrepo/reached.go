package gitrepo

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Whether a commit's work reached main. PRs here are squashed, so the commit itself never gets
// there: git is asked first whether main has a commit with the same changes as the branch up to it, then GitHub for a
// merged PR of the branch.

// Where a commit's work is.
const (
	OnMain        = "main"         // main has it, or a commit with its changes
	OnThisBranch  = "this_branch"  // the branch checked out has it, and main doesn't
	OnOtherBranch = "other_branch" // only other branches have it
	Unknown       = "unknown"      // gad can't tell: no commit, or one that no branch has
)

// PR is a merged pull request of a branch.
type PR struct {
	Number   int    `json:"number"`
	URL      string `json:"url"`
	MergedAt string `json:"merged_at"` // RFC 3339
	Head     string `json:"head"`      // its last commit
}

// Reach is what Reached found.
type Reach struct {
	Where    string   // one of the constants above
	Main     string   // the ref of main that was looked at ("origin/main"); "" when there's none
	Branches []string // OnThisBranch and OnOtherBranch: the branches that have it
	PR       *PR      // the PR that merged it, when GitHub said so
	Looked   []string // what was looked at, and what it said
}

// maxCandidates is how many later commits of the branch are tried as the one that was squashed.
const maxCandidates = 100

// Reached says where the work of commit, finished on branch at since (RFC 3339), is, as the repo of dir sees it. prs lists a
// branch's merged PRs; nil asks no one. Nothing is fetched: an origin/main from before the merge
// says no, and then GitHub.
func Reached(ctx context.Context, dir, commit, branch, since string, prs func(ctx context.Context, branch string) ([]PR, error)) Reach {
	r := Reach{Main: mainRef(dir)}
	have := commit != "" && Commit(dir, commit) != ""
	switch {
	case commit == "":
		r.Looked = append(r.Looked, "the task has no commit")
	case !have:
		r.Looked = append(r.Looked, fmt.Sprintf("commit %s isn't in this repo", short(commit)))
	case r.Main == "":
		r.Looked = append(r.Looked, "this repo has no main branch (origin/main, origin/master, main or master)")
	default:
		if r.onMain(ctx, dir, commit) {
			r.Where = OnMain
			return r
		}
	}
	if branch != "" && prs != nil {
		if r.byPR(ctx, dir, commit, branch, since, have, prs) {
			r.Where = OnMain
			return r
		}
	}
	if !have {
		r.Where = Unknown
		return r
	}
	head := git(dir, "symbolic-ref", "-q", "--short", "HEAD")
	refs := containing(dir, commit)
	r.Branches = refs
	switch {
	case isAncestor(dir, commit, "HEAD"):
		r.Where = OnThisBranch
		r.Looked = append(r.Looked, fmt.Sprintf("the branch checked out (%s) has %s", cmp(head, "a detached HEAD"), short(commit)))
	case len(refs) > 0:
		r.Where = OnOtherBranch
		r.Looked = append(r.Looked, fmt.Sprintf("%s has %s, and the branch checked out doesn't", strings.Join(refs, ", "), short(commit)))
	default:
		r.Where = Unknown
		r.Looked = append(r.Looked, fmt.Sprintf("no branch has %s: it was deleted or rebased", short(commit)))
	}
	return r
}

// onMain looks for the commit on main, then for a commit there with the changes of the branch up to it, or of a later commit
// of a branch that has it, or of the commit alone (a rebase merge).
func (r *Reach) onMain(ctx context.Context, dir, commit string) bool {
	if isAncestor(dir, commit, r.Main) {
		r.Looked = append(r.Looked, fmt.Sprintf("%s has %s", r.Main, short(commit)))
		return true
	}
	mainIDs := map[string]map[string]bool{} // the patch IDs of main's commits since a base, by base
	onMainSince := func(base string) map[string]bool {
		if ids, ok := mainIDs[base]; ok {
			return ids
		}
		log, err := Run(ctx, dir, nil, "log", "-p", "--no-merges", "--no-color", base+".."+r.Main)
		ids := map[string]bool{}
		if err == nil {
			for id := range patchIDs(ctx, dir, log) {
				ids[id] = true
			}
		}
		mainIDs[base] = ids
		return ids
	}
	for _, c := range candidates(dir, commit) {
		base := git(dir, "merge-base", r.Main, c)
		if base == "" || base == c {
			continue
		}
		if r.sameChanges(ctx, dir, base, c, onMainSince(base)) {
			r.Looked = append(r.Looked, fmt.Sprintf("%s has a commit with the changes of %s since %s, as a squashed PR has", r.Main, short(c), short(base)))
			return true
		}
	}
	if parent := git(dir, "rev-parse", "-q", "--verify", commit+"^"); parent != "" {
		base := git(dir, "merge-base", r.Main, commit)
		if base != "" && r.sameChanges(ctx, dir, parent, commit, onMainSince(base)) {
			r.Looked = append(r.Looked, fmt.Sprintf("%s has a commit with the changes of %s alone, as a rebase merge has", r.Main, short(commit)))
			return true
		}
	}
	if base := git(dir, "merge-base", r.Main, commit); base != "" && hasChanges(ctx, dir, r.Main, base, commit) {
		r.Looked = append(r.Looked, fmt.Sprintf("%s's files have the changes of %s since %s, as when it was squashed with more", r.Main, short(commit), short(base)))
		return true
	}
	r.Looked = append(r.Looked, fmt.Sprintf("%s doesn't have %s, nor its changes", r.Main, short(commit)))
	return false
}

// hasChanges says whether the files of ref have the changes from base to c: undoing them there would work. It finds a
// squashed branch that went on after c, once the branch is gone. It misses them when ref changed those lines since.
func hasChanges(ctx context.Context, dir, ref, base, c string) bool {
	diff, err := Run(ctx, dir, nil, "diff", "--binary", "--no-color", base, c)
	if err != nil || diff == "" {
		return false
	}
	index, err := os.CreateTemp("", "gad-index-*")
	if err != nil {
		return false
	}
	_ = index.Close()
	defer os.Remove(index.Name()) //nolint:errcheck // a temporary file
	env := append(environ(), "GIT_INDEX_FILE="+index.Name())
	read := exec.CommandContext(ctx, "git", "-C", dir, "read-tree", ref) //nolint:gosec // fixed git subcommand; dir is one argument
	read.Env = env
	if read.Run() != nil {
		return false
	}
	undo := exec.CommandContext(ctx, "git", "-C", dir, "apply", "--cached", "--check", "-R", "-") //nolint:gosec // as above
	undo.Env, undo.Stdin = env, strings.NewReader(diff+"\n")
	return undo.Run() == nil
}

// sameChanges says whether ids has the patch ID of the changes from base to c.
func (r *Reach) sameChanges(ctx context.Context, dir, base, c string, ids map[string]bool) bool {
	diff, err := Run(ctx, dir, nil, "diff", "--no-color", base, c)
	if err != nil || diff == "" {
		return false
	}
	for id := range patchIDs(ctx, dir, "commit "+c+"\n"+diff+"\n") {
		return ids[id]
	}
	return false
}

// patchIDs are the stable patch IDs of each commit in text, which is `git log -p` output.
func patchIDs(ctx context.Context, dir, text string) map[string]struct{} {
	out, err := Run(ctx, dir, []byte(text+"\n"), "patch-id", "--stable")
	ids := map[string]struct{}{}
	if err != nil {
		return ids
	}
	for _, l := range strings.Split(out, "\n") {
		if id, _, ok := strings.Cut(l, " "); ok {
			ids[id] = struct{}{}
		}
	}
	return ids
}

// candidates are the commit, then the later commits of the branches that have it, newest first: the branch may have gone on
// before it was squashed.
func candidates(dir, commit string) []string {
	out := []string{commit}
	for _, ref := range containing(dir, commit) {
		for _, c := range strings.Fields(git(dir, "rev-list", "--ancestry-path", "--max-count="+fmt.Sprint(maxCandidates), commit+".."+ref)) {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out[:min(len(out), maxCandidates)]
}

// containing are the local and remote branches that have the commit, as git names them, without origin/HEAD.
func containing(dir, commit string) []string {
	var out []string
	for _, ref := range strings.Fields(git(dir, "for-each-ref", "--format=%(refname:short)", "--contains", commit, "refs/heads", "refs/remotes")) {
		if !strings.HasSuffix(ref, "/HEAD") && ref != "origin" {
			out = append(out, ref)
		}
	}
	return out
}

// byPR asks GitHub for a merged PR of the branch that counts: the first merged after the task was finished, whose last commit
// has the task's, when this repo has that commit. A branch name that was used before has older PRs.
func (r *Reach) byPR(ctx context.Context, dir, commit, branch, since string, have bool, prs func(context.Context, string) ([]PR, error)) bool {
	list, err := prs(ctx, branch)
	if err != nil {
		r.Looked = append(r.Looked, fmt.Sprintf("GitHub, for a merged PR of %s: %v", branch, err))
		return false
	}
	slices.SortFunc(list, func(a, b PR) int { return strings.Compare(a.MergedAt, b.MergedAt) })
	for _, p := range list {
		if p.MergedAt < since {
			continue
		}
		if have && p.Head != "" && Commit(dir, p.Head) != "" && !isAncestor(dir, commit, p.Head) {
			continue
		}
		r.PR = &p
		r.Looked = append(r.Looked, fmt.Sprintf("GitHub: PR #%d of %s merged at %s, after the task was finished", p.Number, branch, p.MergedAt))
		return true
	}
	r.Looked = append(r.Looked, fmt.Sprintf("GitHub has no PR of %s merged after the task was finished", branch))
	return false
}

// mainRef is the branch that main is, as origin has it where there's an origin: what origin/HEAD names, else origin/main,
// origin/master, main or master.
func mainRef(dir string) string {
	if ref := git(dir, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); ref != "" {
		return ref
	}
	for _, ref := range []string{"origin/main", "origin/master", "main", "master"} {
		if Commit(dir, ref) != "" {
			return ref
		}
	}
	return ""
}

// isAncestor says whether a is b or comes before it.
func isAncestor(dir, a, b string) bool {
	cmd := exec.Command("git", "-C", dir, "merge-base", "--is-ancestor", a, b) //nolint:gosec // fixed git subcommand; dir is one argument
	cmd.Env = environ()
	return cmd.Run() == nil
}

func short(commit string) string { return commit[:min(len(commit), 7)] }

func cmp(s, otherwise string) string {
	if s == "" {
		return otherwise
	}
	return s
}

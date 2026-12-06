package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
)

// runInRepo runs gad as if its working directory, and every file it's given, were in r.
func runInRepo(t *testing.T, r gitrepo.Repo, stdin string, args ...string) (stdout, stderr string) {
	t.Helper()
	var out, errb bytes.Buffer
	env := Env{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb, NewID: plan.NewID,
		Getenv: func(k string) string { return map[string]string{"GAD_SESSION": "human", "HOME": "/home/me"}[k] },
		Repo:   func(string) gitrepo.Repo { return r },
	}
	if code := Run(env, args); code != ExitOK {
		t.Fatalf("gad %s: exit %d: %s", strings.Join(args, " "), code, errb.String())
	}
	return out.String(), errb.String()
}

// TestRepos: two repos keep their plans in one database. Each sees its own, and
// --all-repos shows both.
func TestRepos(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	shop := gitrepo.Repo{Name: "github.com/acme/shop", Folder: "shop", Branch: "search", Worktree: "/home/me/code/shop-search"}
	blog := gitrepo.Repo{Name: "blog", Folder: "blog", Worktree: "/srv/blog"}
	runInRepo(t, shop, "", "sync", "push", md, "--db", db)
	runInRepo(t, blog, "", "plans", "create", `{"title": "Posts", "slug": "posts"}`, "--db", db)
	runInRepo(t, blog, "", "phases", "create", `{"plan_id": "posts", "title": "Write"}`, "--db", db)
	runInRepo(t, blog, "", "tasks", "create", `{"phase_id": "posts:1", "title": "Draft"}`, "--db", db)
	runInRepo(t, blog, "", "blockers", "create", `{"holds": ["posts:1.1"], "kind": "user_action", "title": "Which topic?"}`, "--db", db)

	plans := func(r gitrepo.Repo, args ...string) map[string]plan.StoredPlan {
		t.Helper()
		out, _ := runInRepo(t, r, "", append([]string{"plans", "list", "--db", db}, args...)...)
		checkSchema(t, "plans.v1.json", out)
		var l plan.List
		if err := json.Unmarshal([]byte(out), &l); err != nil {
			t.Fatal(err)
		}
		m := map[string]plan.StoredPlan{}
		for _, p := range l.Plans {
			m[p.Slug] = p
		}
		return m
	}
	if got := plans(shop); len(got) != 1 || got[demoSlug].Repo == nil || *got[demoSlug].Repo != shop.Name || *got[demoSlug].Branch != "search" || *got[demoSlug].Worktree != "~/code/shop-search" {
		t.Errorf("in shop: %+v", got)
	}
	if got := plans(blog); len(got) != 1 || got["posts"].Repo == nil || *got["posts"].Repo != "blog" || got["posts"].Branch != nil {
		t.Errorf("in blog: %+v", got)
	}
	if got := plans(blog, "--all-repos"); len(got) != 2 {
		t.Errorf("--all-repos: %+v", got)
	}
	if got := plans(gitrepo.Repo{}); len(got) != 2 {
		t.Errorf("outside a repo: %+v", got)
	}

	// The other commands that cover every plan. Each names the plans by their tasks.
	for _, c := range []struct {
		args       []string
		shop, blog string // what only that repo's plan has
	}{
		{[]string{"tasks", "list"}, `"First"`, `"Draft"`},
		{[]string{"tasks", "next"}, `"First"`, `"Draft"`},
		{[]string{"blockers", "list"}, "", `"Which topic?"`},
	} {
		args := append(c.args, "--db", db)
		inShop, _ := runInRepo(t, shop, "", args...)
		inBlog, _ := runInRepo(t, blog, "", args...)
		all, _ := runInRepo(t, shop, "", append(args, "--all-repos")...)
		if !strings.Contains(inShop, c.shop) || strings.Contains(inShop, c.blog) {
			t.Errorf("%v in shop: %s", c.args, inShop)
		}
		if !strings.Contains(inBlog, c.blog) || (c.shop != "" && strings.Contains(inBlog, c.shop)) {
			t.Errorf("%v in blog: %s", c.args, inBlog)
		}
		if !strings.Contains(all, c.shop) || !strings.Contains(all, c.blog) {
			t.Errorf("%v --all-repos: %s", c.args, all)
		}
		if code, _, stderr := runWith("", append(args, demoSlug, "--all-repos")...); code != ExitUsage || !strings.Contains(stderr, "--all-repos is for") {
			t.Errorf("%v <plan> --all-repos: exit %d, %s", c.args, code, stderr)
		}
	}
	// A plan named outright is found from any repo.
	if out, _ := runInRepo(t, blog, "", "tasks", "list", demoSlug, "--db", db); !strings.Contains(out, `"First"`) {
		t.Errorf("shop's plan by name, in blog: %s", out)
	}

	// The first repo stays: a push from elsewhere doesn't move the plan.
	runInRepo(t, blog, "", "sync", "push", md, "--db", db)
	if got := plans(shop); len(got) != 1 {
		t.Errorf("after a push from blog: %+v", got)
	}
	// A repo that has got a remote since still sees the plans stored under its folder's name.
	if got := plans(gitrepo.Repo{Name: "github.com/me/blog", Folder: "blog"}); len(got) != 1 || got["posts"].Slug == "" {
		t.Errorf("blog with a remote: %+v", got)
	}
	// Nothing here, but plans elsewhere: say so.
	if out, stderr := runInRepo(t, gitrepo.Repo{Name: "new", Folder: "new"}, "", "plans", "list", "--db", db); !strings.Contains(out, `"plans": []`) ||
		!strings.Contains(stderr, "no plans of new; 2 of other repos: gad plans list --all-repos") {
		t.Errorf("a repo with none: %s %s", out, stderr)
	}
}

// TestRepoFilledIn: a plan stored with no repo is in every repo's list, and gets the repo it's next pushed from.
func TestRepoFilledIn(t *testing.T) {
	t.Parallel()
	md, db := syncDir(t)
	shop, blog := gitrepo.Repo{Name: "shop", Folder: "shop", Worktree: "/code/shop"}, gitrepo.Repo{Name: "blog", Folder: "blog", Worktree: "/code/blog"}
	pushOK(t, md, db)
	list := func(r gitrepo.Repo) string { out, _ := runInRepo(t, r, "", "plans", "list", "--db", db); return out }
	if !strings.Contains(list(shop), `"repo": null`) || !strings.Contains(list(blog), `"repo": null`) {
		t.Errorf("no repo: %s", list(shop))
	}
	before := readFile(t, md)
	runInRepo(t, shop, "", "sync", "push", filepath.Clean(md), "--db", db)
	if readFile(t, md) != before {
		t.Error("recording the repo changed the file")
	}
	if !strings.Contains(list(shop), `"repo": "shop"`) || strings.Contains(list(blog), demoSlug) {
		t.Errorf("after a push in shop: %s\nin blog: %s", list(shop), list(blog))
	}
}

const demoSlug = "2026-12-01-demo"

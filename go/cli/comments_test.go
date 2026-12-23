package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gad/internal/gitrepo"
	"gad/internal/plan"
)

func commentsOf(t *testing.T, out string) []plan.Comment {
	t.Helper()
	var d struct {
		Comment  *plan.Comment  `json:"comment"`
		Comments []plan.Comment `json:"comments"`
	}
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if d.Comment != nil {
		return []plan.Comment{*d.Comment}
	}
	return d.Comments
}

func TestCommentsCommands(t *testing.T) {
	t.Parallel()
	db, _ := twoPlans(t)
	mustRun(t, "blockers", "create", `{"holds": ["basic:1.2"], "kind": "user_action", "title": "say yes"}`, "--db", db)
	mustRun(t, "blockers", "create", `{"holds": ["basic:1.1"], "kind": "user_action", "title": "say no"}`, "--db", db)

	// create: on a blocker, a reply, a reply to that, and on another blocker.
	out := mustRun(t, "comments", "create", `{"blocker_id": "basic:B2", "body": "One"}`, "--db", db)
	checkSchema(t, "comment.v1.json", out)
	one := commentsOf(t, out)[0]
	if one.Kind != plan.CommentPlain || one.Body != "One" || one.BlockerID == "" || one.ParentID != "" || one.PlanID == "" {
		t.Errorf("create: %+v", one)
	}
	two := commentsOf(t, mustRun(t, "comments", "create", `{"parent_id": "`+one.ID+`", "body": "Two"}`, "--db", db))[0]
	if two.BlockerID != one.BlockerID || string(two.ParentID) != one.ID {
		t.Errorf("a reply is on what its parent is on: %+v", two)
	}
	out = mustRun(t, "comments", "create", `{"comments": [
		{"parent_id": "`+two.ID+`", "body": "Three"},
		{"plan_id": "basic", "blocker_id": "basic:B1", "body": "Four"},
		{"blocker_id": "basic:B1", "body": "Five"}]}`, "--db", db)
	checkSchema(t, "comments.v1.json", out)
	more := commentsOf(t, out)
	if len(more) != 3 || more[2].BlockerID == "" {
		t.Fatalf("bulk create: %+v", more)
	}

	// list and get.
	bodies := func(args ...string) string {
		t.Helper()
		out := mustRun(t, append(args, "--db", db)...)
		checkSchema(t, "comments.v1.json", out)
		var b []string
		for _, c := range commentsOf(t, out) {
			b = append(b, c.Body)
		}
		return strings.Join(b, " ")
	}
	if got := bodies("comments", "list", "basic"); got != "One Two Three Four Five" {
		t.Errorf("list: %s", got)
	}
	if got := bodies("comments", "list", "other"); got != "" {
		t.Errorf("another plan's: %s", got)
	}
	// One thread: what is on that blocker, replies included, oldest first, and nothing of the other one.
	if got := bodies("comments", "list", "--blocker", "basic:B2"); got != "One Two Three" {
		t.Errorf("list --blocker basic:B2: %s", got)
	}
	if got := bodies("comments", "list", "--blocker", string(more[1].BlockerID)); got != "Four Five" {
		t.Errorf("list --blocker by ID: %s", got)
	}
	if got := bodies("comments", "get", two.ID, one.ID); got != "Two One" {
		t.Errorf("get: %s", got)
	}

	// update: get output goes back unchanged, and only the body changes.
	got := mustRun(t, "comments", "get", one.ID, "--db", db)
	if up := mustRun(t, "comments", "update", one.ID, strings.TrimSpace(got), "--db", db); up != got {
		t.Errorf("update with get output:\n got %s\nwant %s", up, got)
	}
	up := commentsOf(t, mustRun(t, "comments", "update", one.ID, `{"body": "Uno"}`, "--db", db))[0]
	if up.Body != "Uno" || up.CreatedAt != one.CreatedAt || up.UpdatedAt == one.UpdatedAt {
		t.Errorf("update: %+v", up)
	}

	// delete takes the replies along and prints them, also when one is named too, and create restores them.
	before := mustRun(t, "comments", "get", one.ID, two.ID, more[0].ID, "--db", db)
	deleted := mustRun(t, "comments", "delete", two.ID, one.ID, "--db", db)
	checkSchema(t, "comments.v1.json", deleted)
	if deleted != before {
		t.Errorf("deleted:\n%s\nwant:\n%s", deleted, before)
	}
	if got := bodies("comments", "list", "basic"); got != "Four Five" {
		t.Errorf("after delete: %s", got)
	}
	mustRun(t, "comments", "create", deleted, "--db", db)
	back := commentsOf(t, mustRun(t, "comments", "get", one.ID, two.ID, more[0].ID, "--db", db))
	if len(back) != 3 || back[0].ID != one.ID || string(back[2].ParentID) != two.ID || back[0].Actor != one.Actor {
		t.Errorf("restored: %+v", back)
	}
	mustRunIn(t, mustRun(t, "comments", "list", "basic", "--db", db), "comments", "delete", "--db", db) // list output is a body
	if got := bodies("comments", "list", "basic"); got != "" {
		t.Errorf("after deleting all: %s", got)
	}
}

// TestCommentPostedBy: gad says who posted a comment and where, and a restored one keeps its own.
func TestCommentPostedBy(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	var out, errs strings.Builder
	env := Env{
		Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errs, NewID: plan.NewID,
		Getenv: func(k string) string {
			return map[string]string{"AI_AGENT": "robot", "GAD_SESSION": "s-1", "HOME": "/home/me"}[k]
		},
		Hostname: func() (string, error) { return "box", nil },
		Getwd:    func() (string, error) { return "/home/me/shop", nil },
		Repo:     func(string) gitrepo.Repo { return gitrepo.Repo{Name: "github.com/acme/shop"} },
	}
	mustRun(t, "blockers", "create", `{"holds": ["basic:1.2"], "kind": "user_action", "title": "say yes"}`, "--db", db)
	if code := Run(env, []string{"comments", "create", `{"blocker_id": "basic:B1", "body": "Hi"}`, "--db", db}); code != ExitOK {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	who := func(c plan.Comment) string {
		s := []string{c.Actor}
		for _, p := range []*string{c.Agent, c.Session, c.Host, c.Repo, c.Cwd} {
			if p == nil {
				p = new(string)
			}
			s = append(s, *p)
		}
		return strings.Join(s, "|")
	}
	c := commentsOf(t, out.String())[0]
	const want = "agent|robot|s-1|box|github.com/acme/shop|~/shop"
	if got := who(c); got != want {
		t.Errorf("posted by %s, want %s", got, want)
	}
	deleted := mustRun(t, "comments", "delete", c.ID, "--db", db)
	if got := who(commentsOf(t, mustRun(t, "comments", "create", deleted, "--db", db))[0]); got != want {
		t.Errorf("restored: posted by %s, want %s", got, want)
	}
}

func TestCommentsErrors(t *testing.T) {
	t.Parallel()
	db, _ := twoPlans(t)
	mustRun(t, "blockers", "create", `{"holds": ["basic:1.2"], "kind": "user_action", "title": "say yes"}`, "--db", db)
	mustRun(t, "blockers", "create", `{"task_id": "basic:1.2", "kind": "task", "blocking_task_id": "other:1.1"}`, "--db", db)
	mustRun(t, "blockers", "create", `{"holds": ["other:1.1"], "kind": "user_action", "title": "say so"}`, "--db", db)
	c := commentsOf(t, mustRun(t, "comments", "create", `{"blocker_id": "basic:B1", "body": "One"}`, "--db", db))[0]
	before := mustRun(t, "comments", "list", "basic", "--db", db)
	missing := plan.NewID()
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"no body":         {[]string{"create", `{"blocker_id": "basic:B1"}`}, "body is required"},
		"empty body":      {[]string{"create", `{"blocker_id": "basic:B1", "body": " "}`}, "body"},
		"on nothing":      {[]string{"create", `{"body": "x"}`}, "a comment is on a blocker"},
		"on a task":       {[]string{"create", `{"task_id": "basic:1.1", "body": "x"}`}, `unknown field "task_id"`},
		"no such blocker": {[]string{"create", `{"blocker_id": "` + missing + `", "body": "x"}`}, "blocker not found: " + missing},
		"no such parent":  {[]string{"create", `{"parent_id": "` + missing + `", "body": "x"}`}, "comment not found: " + missing},
		"other plan":      {[]string{"create", `{"parent_id": "` + c.ID + `", "blocker_id": "other:B1", "body": "x"}`}, "a comment in another plan"},
		"wrong plan_id":   {[]string{"create", `{"plan_id": "other", "blocker_id": "basic:B1", "body": "x"}`}, "not in plan_id"},
		"a task blocker":  {[]string{"create", `{"blocker_id": "basic:task_1.2_other:1.1", "body": "x"}`}, "waits on a task, and has no comments"},
		"says who":        {[]string{"create", `{"blocker_id": "basic:B1", "body": "x", "actor": "user"}`}, "leave actor out"},
		"says what kind":  {[]string{"create", `{"blocker_id": "basic:B1", "body": "x", "kind": "review"}`}, "leave kind out"},
		"bad verdict":     {[]string{"create", `{"id": "` + missing + `", "blocker_id": "basic:B1", "body": "x", "kind": "review"}`}, "a review has the verdict"},
		"bad kind":        {[]string{"create", `{"id": "` + missing + `", "blocker_id": "basic:B1", "body": "x", "kind": "joke"}`}, `unknown kind "joke"`},
		"already there":   {[]string{"create", `{"id": "` + c.ID + `", "blocker_id": "basic:B1", "body": "x"}`}, "already exists"},
		"unknown field":   {[]string{"create", `{"blocker_id": "basic:B1", "text": "x"}`}, `unknown field "text"`},
		"all or none":     {[]string{"create", `{"comments": [{"blocker_id": "basic:B1", "body": "x"}, {"body": "y"}]}`}, "comments[1] (null): a comment is on a blocker"},
		"moved":           {[]string{"update", c.ID, `{"blocker_id": "other:B1"}`}, "blocker_id can't be updated"},
		"emptied":         {[]string{"update", c.ID, `{"body": ""}`}, "body"},
		"stale":           {[]string{"update", c.ID, `{"body": "x", "updated_at": "2020-01-01T00:00:00.000000Z"}`}, "changed since you read it"},
		"get unknown":     {[]string{"get", missing}, "comment not found: " + missing},
		"delete unknown":  {[]string{"delete", c.ID, missing}, "comment not found: " + missing},
		"list no plan":    {[]string{"list", "nope"}, "plan not found: nope"},
		"thread unknown":  {[]string{"list", "--blocker", "basic:B9"}, "no blocker B9 in plan basic"},
		"thread no plan":  {[]string{"list", "--blocker", "B1"}, "want an ID or <plan-slug>:B1"},
		"thread missing":  {[]string{"list", "--blocker", missing}, "blocker not found: " + missing},
		"thread of wait":  {[]string{"list", "--blocker", "basic:task_1.2_other:1.1"}, "waits on a task, and has no comments"},
		"get a reference": {[]string{"get", "basic:1.1"}, "comment not found: basic:1.1"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := runErr(t, "", append(append([]string{"comments"}, tc.args...), "--db", db)...); !strings.Contains(got, tc.want) {
				t.Errorf("%s; want %q", got, tc.want)
			}
		})
	}
	for _, args := range [][]string{{"basic", "--blocker", "basic:B1"}, {"--blocker", "basic:B1", "--request", "1"}} {
		code, _, stderr := runWith("", append(append([]string{"comments", "list"}, args...), "--db", db)...)
		if code != ExitUsage || !strings.Contains(stderr, "takes no <plan-id> or --request") {
			t.Errorf("comments list %v: exit %d: %s", args, code, stderr)
		}
	}
	mustRun(t, "comments", "create", `{"blocker_id": "basic:B1", "body": "x"}`, "--dry-run", "--db", db)
	mustRun(t, "comments", "delete", c.ID, "--dry-run", "--db", db)
	if after := mustRun(t, "comments", "list", "basic", "--db", db); after != before {
		t.Errorf("a refused command or a dry run changed something:\n%s", after)
	}
}

// TestCommentsSync: a pull doesn't write comments to the plan's file, and a push doesn't lose them.
func TestCommentsSync(t *testing.T) {
	t.Parallel()
	db, dir := filepath.Join(t.TempDir(), "gad.db"), t.TempDir()
	src, err := os.ReadFile("../testdata/plans/basic.md")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "basic.md")
	if err := os.WriteFile(file, src, 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "sync", "push", file, "--db", db)
	read := func() string {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	mustRun(t, "blockers", "create", `{"holds": ["basic:1.2"], "kind": "user_action", "title": "say yes"}`, "--db", db)
	mustRun(t, "sync", "pull", "basic", "--dir", dir, "--db", db)
	was := read()
	mustRun(t, "comments", "create", `{"blocker_id": "basic:B1", "body": "only in the database"}`, "--db", db)
	list := mustRun(t, "comments", "list", "basic", "--db", db)
	mustRun(t, "sync", "pull", "basic", "--dir", dir, "--db", db)
	if got := read(); got != was {
		t.Errorf("a comment changed the plan's file:\n%s", got)
	}
	if err := os.WriteFile(file, []byte(was+"\nOne more line.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "sync", "push", file, "--db", db)
	if got := mustRun(t, "comments", "list", "basic", "--db", db); got != list {
		t.Errorf("after a push:\n%s\nwant:\n%s", got, list)
	}
}

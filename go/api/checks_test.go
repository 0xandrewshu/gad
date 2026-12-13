package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/gitrepo"
	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// request makes a request about a plan, as gad requests create does.
func (f agentFixture) newRequest(in store.NewRequest, slug string) store.Request {
	f.t.Helper()
	var r store.Request
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(context.Background(), slug)
		if err != nil {
			return err
		}
		in.Plans = []string{id}
		r, err = tx.CreateRequest(context.Background(), in)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// requestNow reads a request, with its comments as "kind verdict: first line".
func (f agentFixture) requestNow(slug string) (store.Request, []string) {
	f.t.Helper()
	var r store.Request
	var said []string
	err := f.st.View(context.Background(), func(tx *store.Tx) (err error) {
		if r, err = tx.Request(context.Background(), slug); err != nil {
			return err
		}
		cs, err := tx.RequestComments(context.Background(), r.ID)
		for _, c := range cs {
			v := ""
			if c.Verdict != nil {
				v = " " + *c.Verdict
			}
			line, _, _ := strings.Cut(c.Body, "\n")
			said = append(said, string(c.Kind)+v+": "+line)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return r, said
}

// status waits for a request to have a status.
// state is a request's status and step: "review/queued".
func state(r store.Request) string {
	if r.Step == nil {
		return r.Status
	}
	return r.Status + "/" + *r.Step
}

func (f agentFixture) status(slug, want string) store.Request {
	f.t.Helper()
	var r store.Request
	for range 300 {
		if r, _ = f.requestNow(slug); state(r) == want || r.Status == want {
			return r
		}
		time.Sleep(10 * time.Millisecond)
	}
	why := ""
	if r.Error != nil {
		why = *r.Error
	}
	f.t.Fatalf("request %s is %s (%s), want %s", slug, state(r), why, want)
	return r
}

func (f agentFixture) addPlan(slug string) {
	f.t.Helper()
	doc, _, err := mdplan.Parse([]byte(demo), slug, plan.NewID)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.st.Save(context.Background(), doc); err != nil {
		f.t.Fatal(err)
	}
}

// runFor waits for the check of a request to start, and returns its latest. Two start at once, in either order.
func (f agentFixture) runFor(slug string) *fakeRun {
	f.t.Helper()
	for range 300 {
		f.runner.mu.Lock()
		for i := len(f.runner.runs) - 1; i >= 0; i-- {
			if r := f.runner.runs[i]; strings.Contains(r.req.Prompt, "request "+slug+":") {
				f.runner.mu.Unlock()
				return r
			}
		}
		f.runner.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatalf("no check of request %s", slug)
	return nil
}

func (f agentFixture) checkQueued() {
	f.t.Helper()
	if err := f.agents.checkQueued(context.Background(), f.st); err != nil {
		f.t.Fatal(err)
	}
}

var fine = map[string]any{"title": "Tasks", "verdict": "fine", "evidence": "All done."}

// TestRequestChecks: two checks at a time; each result is saved as comments, with the proposal; a reply that asks without
// options fails the check; a check that only checks ends checked; and the agent gets the plan and what gad knows.
func TestRequestChecks(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestArchive, CheckOnly: true}, "two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "three")
	f.checkQueued()
	first, second := f.runFor("1"), f.runFor("2")
	f.status("1", "review/checking")
	if r, _ := f.requestNow("3"); state(r) != "review/queued" {
		t.Errorf("a third check started: %s", r.Status)
	}
	f.checkQueued() // nothing new: the queued one waits for room
	if !strings.Contains(first.req.Prompt, "request 1: Close: Demo (kind close)") || !strings.Contains(first.req.Prompt, "### 1.1 — Keep it?") ||
		!strings.Contains(first.req.Prompt, "- Other plans that point at it: none") || first.req.Schema != checkSchema {
		t.Errorf("prompt:\n%s", first.req.Prompt)
	}

	first.reply(map[string]any{"summary": "Nearly done.", "checks": []any{
		fine,
		map[string]any{"title": "1.2 is done", "verdict": "fix", "evidence": "abc123 has it."},
		map[string]any{"title": "Dependabot", "verdict": "ask", "evidence": "3 alerts.", "question": map[string]any{
			"why": "They're open.", "options": []any{map[string]any{"key": "A", "text": "Close anyway"}, map[string]any{"key": "B", "text": "Wait"}}, "recommendation": "B",
		}},
	}, "changes": []any{map[string]any{"op": "task_status", "task": "demo:1.2", "status": "completed"}}})
	r := f.status("1", "open/questions")
	_, said := f.requestNow("1")
	if strings.Join(said, "\n") != "check fine: **Summary**\ncheck fine: **Tasks**\ncheck fix: **1.2 is done**" || len(f.requestPage("1").Issues) != 1 ||
		!strings.Contains(string(r.Proposal), `"op":"task_status"`) || r.CheckSession == nil || *r.CheckSession != "run-session" || r.Plans[0].PlanVersion == nil {
		t.Errorf("after the check: %+v\n%s", r, said)
	}

	third := f.runFor("3") // room again
	second.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	if r := f.status("2", "done/unchanged"); r.FinishedAt == nil {
		t.Errorf("check only: %+v", r)
	}
	third.reply(map[string]any{"summary": "", "checks": []any{
		map[string]any{"title": "Which?", "verdict": "ask", "evidence": "x"},
		map[string]any{"title": "Keep?", "verdict": "ask", "evidence": "y", "question": map[string]any{
			"why": "W.", "options": []any{map[string]any{"key": "A", "text": "Keep"}, map[string]any{"key": "B", "text": "Drop"}}, "recommendation": "b: Drop",
		}},
	}, "changes": []any{}})
	f.status("3", "open/questions") // an ask without options is answered in words
	if p := f.requestPage("3"); len(p.Issues) != 2 || p.Issues[0].Body != "**Which?**\n\nEvidence: x" {
		t.Errorf("asks: %+v", p.Issues)
	}
	if p := f.requestPage("3"); !strings.HasSuffix(p.Issues[0].Body, "Evidence: x") || !strings.HasSuffix(p.Issues[1].Body, "- B: Drop\n\nRecommendation: B.") {
		t.Errorf("issues: %q", []string{p.Issues[0].Body, p.Issues[1].Body})
	}
}

// TestRequestCheckEnds: an agent that fails fails the request, a cancelled request stops its check, and a check that a gad
// which stopped had started starts again.
func TestRequestCheckEnds(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	f.runFor("1").fail(agent.UsageLimit)
	two := f.runFor("2")
	if r := f.status("1", "open/failed"); !strings.Contains(*r.Error, "usage_limit") {
		t.Errorf("failed: %v", *r.Error)
	}

	// The user cancels 2 while it's checked.
	f.status("2", "review/checking")
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.CancelRequest(context.Background(), "2")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	select {
	case <-two.ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the check of a cancelled request goes on")
	}
	if r, said := f.requestNow("2"); r.Status != store.StatusDropped || len(said) != 0 {
		t.Errorf("after the stop: %s %v", r.Status, said)
	}

	// gad stops while 3 is checked, and starts again.
	f.newRequest(store.NewRequest{Kind: store.RequestClose}, "two")
	f.checkQueued()
	cut := f.runFor("3")
	f.status("3", "review/checking")
	f.agents.Close()
	again := NewAgents(f.agents.AgentConfig)
	t.Cleanup(again.Close)
	if err := again.checkQueued(context.Background(), f.st); err != nil {
		t.Fatal(err)
	}
	for f.runFor("3") == cut {
		time.Sleep(10 * time.Millisecond)
	}
	f.runFor("3").reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	f.status("3", store.StatusDone) // checked, and with nothing in the way carried out
	if _, said := f.requestNow("3"); len(said) != 2 {
		t.Errorf("after a restart: %v", said)
	}
}

// TestCheckAcrossRepos: a check over plans of two repos reads this server's checkout and the other repo's. One about a
// plan whose repo has no checkout here is left to another machine's gad, unless it's in words.
func TestCheckAcrossRepos(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("api")
	f.addPlan("web")
	other := t.TempDir()
	f.agents.Checkout = func(_ context.Context, _ *store.Tx, origin plan.StoredPlan) string {
		if origin.Repo != nil && *origin.Repo == "github.com/acme/api" {
			return other
		}
		return ""
	}
	var ids []string
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		for slug, repo := range map[string]string{"demo": "github.com/acme/shop", "api": "github.com/acme/api", "web": "github.com/acme/web"} {
			id, err := tx.PlanIDBySlug(context.Background(), slug)
			if err != nil {
				return err
			}
			if err := tx.SetPlanOrigin(context.Background(), id, repo, "main", ""); err != nil {
				return err
			}
			if slug == "web" {
				_, err = tx.CreateRequest(context.Background(), store.NewRequest{Kind: store.RequestArchive, CheckOnly: true, Plans: []string{id}})
				if err != nil {
					return err
				}
				continue
			}
			ids = append(ids, id)
		}
		_, err := tx.CreateRequest(context.Background(), store.NewRequest{Kind: store.RequestArchive, CheckOnly: true, Plans: ids})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	run := f.runFor("2")
	if run.req.Dir != f.agents.Dir || len(run.req.AddDirs) != 1 || run.req.AddDirs[0] != other {
		t.Errorf("ran in %s with %q, want %s with %s", run.req.Dir, run.req.AddDirs, f.agents.Dir, other)
	}
	for _, want := range []string{"- Its code: the checkout in " + other, "- Its code: the checkout in " + f.agents.Dir} {
		if !strings.Contains(run.req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, run.req.Prompt)
		}
	}
	run.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	f.status("2", "done/unchanged")
	if r, _ := f.requestNow("1"); state(r) != "review/queued" {
		t.Errorf("the request about web: %s", r.Status)
	}
	// One in words about web is checked here, as the page promised when it took it.
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		if _, err := tx.CancelRequest(context.Background(), "1"); err != nil {
			return err
		}
		id, err := tx.PlanIDBySlug(context.Background(), "web")
		if err != nil {
			return err
		}
		_, err = tx.CreateRequest(context.Background(), store.NewRequest{Kind: store.RequestGeneral, Body: new("Is web done?"), Plans: []string{id}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	if p := f.runFor("3").req.Prompt; !strings.Contains(p, "- Its code: in github.com/acme/web, which has no checkout on this machine.") {
		t.Errorf("prompt:\n%s", p)
	}
}

// TestLinkFails: a check that names a plan whose code isn't here fails, and so does its stage.
func TestLinkFails(t *testing.T) {
	ctx := context.Background()
	f := newAgentFixture(t)
	f.addPlan("far")
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(ctx, "far")
		if err != nil {
			return err
		}
		return tx.SetPlanOrigin(ctx, id, "github.com/acme/far", "main", "")
	}); err != nil {
		t.Fatal(err)
	}
	f.agents.Checkout = func(_ context.Context, _ *store.Tx, p plan.StoredPlan) string {
		if p.Slug == "far" {
			return ""
		}
		return f.agents.Dir
	}
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		demo, err := tx.PlanIDBySlug(ctx, "demo")
		if err != nil {
			return err
		}
		_, err = tx.CreateRequest(ctx, store.NewRequest{Kind: store.RequestUpdate, Body: new("Tidy up far, too."), Plans: []string{demo}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	f.runFor("1").reply(map[string]any{"summary": "", "checks": []any{}, "changes": []any{}, "plans": []string{"far"}})
	if r := f.status("1", "open/failed"); !strings.Contains(*r.Error, "whose repo has no checkout") {
		t.Errorf("failed with %q", *r.Error)
	}
	f.agents.wg.Wait()
	if s := f.stages(); !strings.HasPrefix(s[len(s)-1], "check drafting failed: failed: it's about plan far") {
		t.Errorf("stages %q", s)
	}
}

// TestRequestsWithoutACheckout: the background server checks requests in the checkouts of the plans' repos, and one
// about no plan in whichever it finds; with none anywhere, the check fails and says so.
func TestRequestsWithoutACheckout(t *testing.T) {
	ctx := context.Background()
	f := newAgentFixture(t)
	shop := t.TempDir()
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		return tx.SetPlanOrigin(ctx, doc.Plan.ID, "github.com/acme/shop", "main", "")
	}); err != nil {
		t.Fatal(err)
	}
	f.agents.Dir, f.agents.Anywhere = "", true
	f.agents.Checkout = func(_ context.Context, _ *store.Tx, p plan.StoredPlan) string {
		if p.Repo != nil {
			return shop
		}
		return ""
	}
	words := func() {
		t.Helper()
		if err := f.st.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.CreateRequest(ctx, store.NewRequest{Kind: store.RequestGeneral, Body: new("What's open?")})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		f.checkQueued()
	}
	f.newRequest(store.NewRequest{Kind: store.RequestUpdate, Body: new("Add a task.")}, "demo")
	f.checkQueued()
	if run := f.runFor("1"); run.req.Dir != shop || len(run.req.AddDirs) != 0 {
		t.Errorf("about a plan: %q %q", run.req.Dir, run.req.AddDirs)
	}
	words()
	if run := f.runFor("2"); run.req.Dir != shop || !strings.Contains(run.req.Prompt, "# The code") {
		t.Errorf("about no plan: %q\n%s", run.req.Dir, run.req.Prompt)
	}
	f.runFor("1").fail(agent.UsageLimit) // room for the next
	f.status("1", "open/failed")
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string { return "" }
	words()
	if r := f.status("3", "open/failed"); !strings.Contains(*r.Error, errNoCheckout) {
		t.Errorf("with no checkout: %v", *r.Error)
	}
}

// TestRequestsInWordsChecked: a request in words is checked with the steps for words and the open plans; its agent's
// notes and links are kept on it, and it can explain, make a plan with tasks, change a plan (as drafts) or archive one.
func TestRequestsInWordsChecked(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	words := func(in store.NewRequest) string {
		t.Helper()
		var r store.Request
		if err := f.st.Update(context.Background(), func(tx *store.Tx) (err error) { r, err = tx.CreateRequest(context.Background(), in); return err }); err != nil {
			t.Fatal(err)
		}
		f.checkQueued()
		return r.Slug
	}

	explain := words(store.NewRequest{Body: new("Why does 1.5 wait on 1.4?")})
	run := f.runFor(explain)
	if !strings.Contains(run.req.Prompt, "To explain something: answer in a note") || !strings.Contains(run.req.Prompt, "# The open plans gad keeps") ||
		!strings.Contains(run.req.Prompt, "- two: ") {
		t.Errorf("prompt:\n%s", run.req.Prompt)
	}
	run.reply(map[string]any{
		"title": "Why 1.5 waits on 1.4", "summary": "It needs the approval.", "checks": []any{fine}, "changes": []any{},
		"notes": []any{map[string]any{"title": "Why 1.5 waits", "text": "Because 1.4 approves it."}, map[string]any{"title": "", "text": "dropped"}},
		"links": []any{map[string]any{"title": "The PR", "url": "https://github.com/x/y/pull/1"}, map[string]any{"title": "Bad", "url": "notes/x.md"}},
	})
	r := f.status(explain, store.StatusDone)
	if r.Title != "Why 1.5 waits on 1.4" || len(r.Artifacts) != 2 || r.Artifacts[0].Label != "Note 1" || r.Artifacts[1].Label != "Link 1" {
		t.Errorf("explained: %q %+v", r.Title, r.Artifacts)
	}

	made := words(store.NewRequest{Action: new("New plan"), Body: new("A plan for the CLI's follow-ups: docs, then tests.")})
	f.runFor(made).reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{
		map[string]any{"op": "new_plan", "slug": "2026-12-06-cli-follow-ups", "title": "CLI follow-ups", "body": "Finish the CLI."},
		map[string]any{"op": "task", "plan": "2026-12-06-cli-follow-ups", "title": "Write the docs", "body": "In docs/cli.md."},
		map[string]any{"op": "task", "plan": "2026-12-06-cli-follow-ups", "title": "Test it"},
		map[string]any{"op": "task", "plan": "2026-12-06-cli-follow-ups", "slug": "2.1", "title": "Ship it"},
	}})
	r = f.status(made, store.StatusDone)
	d := f.load("2026-12-06-cli-follow-ups")
	var tasks []string
	for _, x := range d.Tasks {
		tasks = append(tasks, x.Slug+" "+x.Title)
	}
	if strings.Join(tasks, ", ") != "1.1 Write the docs, 1.2 Test it, 2.1 Ship it" || len(d.Phases) != 2 || d.Tasks[0].Design == nil ||
		len(r.Plans) != 1 || r.Plans[0].Role != "new" {
		t.Errorf("new plan: %v %+v %+v", tasks, d.Phases, r.Plans)
	}

	update := f.newRequest(store.NewRequest{Kind: store.RequestUpdate, CheckOnly: true, Body: new("1.3 is done.")}, "demo").Slug
	f.checkQueued()
	f.runFor(update).reply(map[string]any{
		"summary": "", "checks": []any{fine}, "changes": []any{change("task_status", "task", "demo:1.3", "status", "completed")},
		"notes": []any{map[string]any{"title": "What changes, plan by plan", "text": "## demo\n\n```diff\n-| 1.3 | Build it | 🚫 Blocked |\n+| 1.3 | Build it | ✅ Done |\n```"}},
	})
	if r := f.status(update, "open/draft"); !r.Drafted() || len(r.Artifacts) != 1 || r.Artifacts[0].Title != "What changes, plan by plan" {
		t.Errorf("update: %+v", r)
	}

	archive := f.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: new("Stop two: it's superseded.")}, "two").Slug
	f.checkQueued()
	f.runFor(archive).reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{change("plan_status", "plan", "two", "status", "archived")}})
	f.status(archive, store.StatusDone)
	if s := f.load("two").Plan.Status; s != plan.PlanArchived {
		t.Errorf("two is %s", s)
	}
}

// TestReadDirs: the folders of agents.read_dirs are read whole, and a request's own folders as the repos in them;
// the prompt lists both.
func TestReadDirs(t *testing.T) {
	f := newAgentFixture(t)
	co := t.TempDir()
	for _, d := range []string{"a/.git", "b/c/.git", "loose"} {
		if err := os.MkdirAll(filepath.Join(co, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	empty := t.TempDir()
	f.agents.ReadDirs = []string{co, empty, co}
	var r store.Request
	if err := f.st.Update(context.Background(), func(tx *store.Tx) (err error) {
		r, err = tx.CreateRequest(context.Background(), store.NewRequest{Body: new("What repos are in it?")})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	run := f.runFor(r.Slug)
	if !slices.Equal(run.req.Folders, []string{co, empty}) || len(run.req.ReadDirs) != 0 {
		t.Errorf("Folders %v, ReadDirs %v: want the config's folders whole", run.req.Folders, run.req.ReadDirs)
	}
	for _, want := range []string{
		"# More folders you can read", "- " + co + ": all of it. The git repos in it, up to 3 levels down: " + filepath.Join(co, "a") + ", " + filepath.Join(co, "b", "c") + "\n",
		"- " + empty + ": all of it. No git repos found in it\n",
	} {
		if !strings.Contains(run.req.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, run.req.Prompt)
		}
	}
	if strings.Count(run.req.Prompt, "- "+co+":") != 1 {
		t.Errorf("a folder listed twice:\n%s", run.req.Prompt)
	}
	run.reply(map[string]any{"summary": "Two.", "checks": []any{fine}, "changes": []any{}})
	f.status(r.Slug, store.StatusDone)

	// A request's own folders, from the page, besides those of the config; one that isn't there is refused.
	f.agents.ReadDirs = nil
	other := t.TempDir()
	if err := os.MkdirAll(filepath.Join(other, "d", ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if w := f.post("/api/requests", `{"body": "And here?", "folders": ["`+filepath.Join(other, "nope")+`"]}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no such folder") {
		t.Errorf("a folder that isn't there: %d %s", w.Code, w.Body)
	}
	w := f.post("/api/requests", `{"body": "And here?", "folders": ["`+other+`"]}`)
	var made struct{ Request store.Request }
	if err := json.Unmarshal(w.Body.Bytes(), &made); err != nil || w.Code != http.StatusCreated || !slices.Equal(made.Request.Folders, []string{other}) {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	f.checkQueued()
	if run := f.runFor(made.Request.Slug); !slices.Equal(run.req.ReadDirs, []string{filepath.Join(other, "d")}) || len(run.req.Folders) != 0 ||
		!strings.Contains(run.req.Prompt, "- "+other+": only its git repos: "+filepath.Join(other, "d")+"\n") {
		t.Errorf("a request's folder: ReadDirs %v, Folders %v, prompt:\n%s", run.req.ReadDirs, run.req.Folders, run.req.Prompt)
	}
}

// TestRequestAgent: a request's page can see its check run, wait behind others, and be gone once it's done.
func TestRequestAgent(t *testing.T) {
	f := newAgentFixture(t)
	f.addPlan("two")
	f.addPlan("three")
	var slugs []string
	for _, p := range []string{"demo", "two", "three"} {
		slugs = append(slugs, f.newRequest(store.NewRequest{Kind: store.RequestClose}, p).Slug)
	}
	f.checkQueued()
	get := func(n string) RequestAgent {
		t.Helper()
		var a RequestAgent
		w := request(f.h, "GET", "/api/requests/"+n+"/agent", "localhost")
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return a
	}
	first := f.runFor(slugs[0])
	if a := get(slugs[0]); len(a.Runs) != 1 || a.Runs[0].Task != "check" || a.Runs[0].State != "running" || a.Runs[0].StartedAt == "" || a.Off != "" {
		t.Errorf("running: %+v", a)
	}
	if a := get(slugs[2]); len(a.Runs) != 1 || a.Runs[0].State != "waiting" || a.Runs[0].Ahead != 0 || a.Running != 2 || a.Max != 2 {
		t.Errorf("waiting: %+v", a)
	}
	first.reply(proposing(change("plan_status", "plan", "demo", "status", "completed")))
	f.status(slugs[0], store.StatusDone)
	if a := get(slugs[0]); len(a.Runs) != 0 {
		t.Errorf("done: %+v", a)
	}
	if w := request(f.h, "GET", "/api/requests/99/agent", "localhost"); w.Code != http.StatusNotFound {
		t.Errorf("no request: %d", w.Code)
	}
}

// TestCheckPromptHasActionAndTalk: the check gets the user's whole action, not only the title's first
// line, and what the user said on the request since it was made.
func TestCheckPromptHasActionAndTalk(t *testing.T) {
	f := newAgentFixture(t)
	action := "Update: mark 1.1 done\nDo not archive the plan"
	r := f.newRequest(store.NewRequest{Action: &action}, "demo")
	if err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		_, err := tx.AddRequestComment(context.Background(), r.Slug, "Also leave 1.3 alone.")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	f.checkQueued()
	p := f.runFor(r.Slug).req.Prompt
	for _, want := range []string{"Do not archive the plan", "The user, ", "Also leave 1.3 alone."} {
		if !strings.Contains(p, want) {
			t.Errorf("no %q in the prompt:\n%s", want, p)
		}
	}
}

// TestCheckPromptHoldsNoLock: others can write while a check's prompt is built. It asks git and GitHub, which took over a
// minute with the write lock held, and every other gad's write failed.
func TestCheckPromptHoldsNoLock(t *testing.T) {
	f := newAgentFixture(t)
	other := f.st
	wrote := make(chan error, 10)
	if err := f.st.Update(t.Context(), func(tx *store.Tx) error {
		id, err := tx.PlanIDBySlug(t.Context(), "demo")
		if err != nil {
			return err
		}
		return tx.SetPlanOrigin(t.Context(), id, "github.com/acme/api", "main", "") // another repo's, so that its checkout is looked for
	}); err != nil {
		t.Fatal(err)
	}
	f.agents.Checkout = func(context.Context, *store.Tx, plan.StoredPlan) string {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		select {
		case wrote <- other.Update(ctx, func(*store.Tx) error { return nil }):
		default:
		}
		return f.agents.Dir
	}
	f.newRequest(store.NewRequest{Kind: store.RequestArchive}, "demo")
	f.checkQueued()
	f.runFor("1")
	close(wrote)
	n := 0
	for err := range wrote {
		n++
		if err != nil {
			t.Errorf("a write while the prompt was built: %v", err)
		}
	}
	if n < 2 { // once to see whether the plan's code is here, and once for the prompt
		t.Errorf("the checkout was looked for %d times", n)
	}
}

func TestOncePerBranch(t *testing.T) {
	asked := map[string]int{}
	prs := oncePerBranch(func(_ context.Context, branch string) ([]gitrepo.PR, error) {
		asked[branch]++
		if branch == "gone" {
			return nil, errors.New("gh: no")
		}
		return []gitrepo.PR{{Number: len(branch)}}, nil
	})
	for range 3 {
		if got, err := prs(t.Context(), "main"); err != nil || len(got) != 1 || got[0].Number != 4 {
			t.Errorf("main: %v, %v", got, err)
		}
		if _, err := prs(t.Context(), "gone"); err == nil {
			t.Error("gone: want its error each time")
		}
	}
	if asked["main"] != 1 || asked["gone"] != 1 {
		t.Errorf("asked %v", asked)
	}
}

// TestOneServerChecks: of two servers on one database, one checks a request, and the other leaves it alone until that
// one's run ended, or until no run could still be at it. Once each kept starting it again, so that the other's
// finished check was refused.
func TestOneServerChecks(t *testing.T) {
	f := newAgentFixture(t)
	c, r := f.restarted(time.Now())
	g := f.on(c, r)
	f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
	runs := func(r *fakeRunner) int { r.mu.Lock(); defer r.mu.Unlock(); return len(r.runs) }

	f.checkQueued()
	first := f.runFor("1")
	was, _ := f.requestNow("1")
	g.checkQueued()
	// Also when the other server had queued it before this one started: its start is refused.
	if err := g.agents.check(context.Background(), f.st, was.ID, "serve-other"); !errors.Is(err, errChanged) {
		t.Errorf("the other server's check: %v, want it refused", err)
	}
	if now, _ := f.requestNow("1"); now.UpdatedAt != was.UpdatedAt || runs(g.runner) != 0 {
		t.Errorf("the other server started %d agents, and the request moved from %s to %s", runs(g.runner), was.UpdatedAt, now.UpdatedAt)
	}
	first.reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
	f.status("1", "done/unchanged")
	if n := runs(f.runner); n != 1 {
		t.Errorf("%d checks, want 1", n)
	}
}

// TestCheckLeftByAServer: a check whose server stopped is started again by another, at once when the server ended its
// run, and after a crash once no run could still be at it.
func TestCheckLeftByAServer(t *testing.T) {
	for name, crash := range map[string]bool{"a stop": false, "a crash": true} {
		t.Run(name, func(t *testing.T) {
			f := newAgentFixture(t)
			f.newRequest(store.NewRequest{Kind: store.RequestClose, CheckOnly: true}, "demo")
			f.checkQueued()
			first := f.runFor("1")
			f.agents.Close()
			<-first.ended
			exec := func(q string, args ...any) {
				t.Helper()
				if res, err := f.st.DB().Exec(q, args...); err != nil {
					t.Fatal(err)
				} else if n, _ := res.RowsAffected(); n != 1 {
					t.Fatalf("%s changed %d rows, want 1", q, n)
				}
			}
			c, r := f.restarted(time.Now())
			g := f.on(c, r)
			if crash {
				exec(`UPDATE run_stages SET ended_at = NULL, outcome = NULL WHERE stage = 'drafting'`)
				g.checkQueued()
				g.agents.mu.Lock()
				if len(g.agents.runs) != 0 {
					t.Error("started while the other server could still be at it")
				}
				g.agents.mu.Unlock()
				exec(`UPDATE run_stages SET created_at = ? WHERE stage = 'drafting'`, time.Now().Add(-recoverAfter-time.Second).UTC().Format("2006-01-02T15:04:05.000000Z"))
			}
			g.checkQueued()
			g.runFor("1").reply(map[string]any{"summary": "", "checks": []any{fine}, "changes": []any{}})
			g.status("1", "done/unchanged")

			var got string
			want := "queued done, drafting stopped, queued done, drafting done"
			if crash {
				want = "queued done, drafting lost, queued done, drafting done"
			}
			for range 300 { // the run ends just after the request
				if err := f.st.DB().QueryRow(`SELECT group_concat(stage || ' ' || coalesce(outcome, 'live'), ', ') FROM (SELECT * FROM run_stages ORDER BY id)`).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got == want {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("stages %q, want %q", got, want)
		})
	}
}

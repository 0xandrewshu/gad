package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/store"
)

// pageAgent is the plan's agents as the page's small route says them.
func (f agentFixture) pageAgent() (a PageAgent) {
	f.t.Helper()
	f.read("/api/plans/demo/agent", &a)
	return a
}

func (f agentFixture) reviews() []PageWork {
	f.t.Helper()
	var p struct {
		Reviews []PageWork `json:"reviews"`
	}
	f.read("/api/plans/demo", &p)
	return p.Reviews
}

func (f agentFixture) read(path string, into any) {
	f.t.Helper()
	w := request(f.h, "GET", path, "localhost")
	if w.Code != http.StatusOK {
		f.t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), into); err != nil {
		f.t.Fatal(err)
	}
}

// sayWork is a run in a line: "1.1 other, 2 ahead: queued done, drafting live; passed".
func sayWork(w PageWork) string {
	s := w.Task + " " + w.Kind
	if w.Ahead > 0 {
		s += fmt.Sprintf(", %d ahead", w.Ahead)
	}
	if w.Until != "" {
		s += ", until"
	}
	s += ":"
	for _, p := range w.Stages {
		how := p.Outcome
		if how == "" {
			how = "live"
		}
		s += " " + p.Stage + " " + how
		if p.Model != "" {
			s += " (" + p.Model + " " + p.Effort + ")"
		}
	}
	if w.Review != "" {
		s += "; " + w.Review
	}
	if w.Why != "" {
		s += ": " + w.Why
	}
	return s
}

func sayAll(ws []PageWork) string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = sayWork(w)
	}
	return strings.Join(out, " | ")
}

// sayBatch is a batch in a line: "1.1 ready rewritten, 1.6 queued" and whether it's over.
func sayBatch(b *PageBatch) string {
	if b == nil {
		return "none"
	}
	out := make([]string, len(b.Items))
	for i, x := range b.Items {
		out[i] = strings.TrimSpace(x.Task + " " + x.State + " " + x.Review)
	}
	s := strings.Join(out, ", ")
	if b.EndedAt != "" {
		s += "; over"
	}
	return s
}

// until waits until get says want.
func until(t *testing.T, want string, get func() string) {
	t.Helper()
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if got = get(); got == want {
			return
		}
	}
	t.Errorf("got  %s\nwant %s", got, want)
}

func (f agentFixture) wantWork(want string) {
	f.t.Helper()
	until(f.t, want, func() string { return sayAll(f.pageAgent().Work) })
}

func (f agentFixture) wantBatch(want string) {
	f.t.Helper()
	until(f.t, want, func() string { return sayBatch(f.pageAgent().Batch) })
}

const (
	byAuthor   = " (claude-opus-5-5 high)"
	byReviewer = " (claude-sonnet-5-5 max)"
)

// newWorkFixture has an author and a reviewer that can be told apart.
func newWorkFixture(t *testing.T) agentFixture {
	f := newReviewedFixture(t)
	f.agents.Author = agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	f.agents.Reviewer = agent.Model{Name: "claude-sonnet-5-5", Effort: "max"}
	return f
}

// TestPageStages: the page hears of each stage, how many are ahead, how much of the batch is ready, and at the end what
// the review did and which reply it's of.
func TestPageStages(t *testing.T) {
	f := newWorkFixture(t)
	if a := f.pageAgent(); len(a.Work) != 0 || a.Batch != nil {
		t.Fatalf("before any send: %+v", a)
	}
	f.answer("1.1", "B", "But keep a copy.")
	f.clarify("1.6", "1.7", "1.8")
	f.send("1.1", "1.6", "1.7", "1.8")
	one := f.runOf("1.1")
	f.runOf("1.6")
	writing := "queued done drafting live" + byAuthor
	f.wantWork("1.1 review: " + writing + " | 1.6 clarify: " + writing + " | 1.7 clarify: queued live | 1.8 clarify, 1 ahead: queued live")
	f.wantBatch("1.1 drafting, 1.6 drafting, 1.7 queued, 1.8 queued")

	one.reply(review("concern", question("Which hatch?", raised, "1.3")))
	look := f.reviewerRun(2)
	f.wantBatch("1.1 checking, 1.6 drafting, 1.7 queued, 1.8 queued")
	look.reply(findings(judged("question 1", 90, "Nobody knows what the hatch is.")))
	again := f.run(3)
	f.wantBatch("1.1 rewriting flagged, 1.6 drafting, 1.7 queued, 1.8 queued")
	again.reply(review("concern", question("Which export button?", raised, "1.3")))
	f.reviewerRun(4).reply(findings(judged("question 1", 5)))
	f.runOf("1.7")
	f.wantBatch("1.1 ready rewritten, 1.6 drafting, 1.7 drafting, 1.8 queued")

	done := f.reviews()
	want := "1.1 review: queued done drafting done" + byAuthor + " checking flagged" + byReviewer + " rewriting done" + byAuthor +
		" checking passed" + byReviewer + "; rewritten: Nobody knows what the hatch is."
	if got := sayAll(done); got != want {
		t.Fatalf("ended: %s\nwant   %s", got, want)
	}
	reply := ""
	for _, c := range f.comments2() {
		if c.Body == "See `a.go`." {
			reply = c.ID
		}
	}
	if done[0].Reply != reply || reply == "" {
		t.Errorf("its reply is %q, want %q", done[0].Reply, reply)
	}

	request(f.h, "DELETE", "/api/plans/demo/agent", "localhost")
	f.wantBatch("1.1 ready rewritten, 1.6 stopped, 1.7 stopped, 1.8 stopped; over")
	f.wantWork("")
}

// TestBatchesOverlap: what's sent while agents work joins the line, and what's sent after they're done starts another.
func TestBatchesOverlap(t *testing.T) {
	f := newWorkFixture(t)
	f.agents.Reviewer = agent.Model{}
	f.clarify("1.1", "1.6", "1.7")
	f.send("1.1")
	first := f.runOf("1.1")
	f.send("1.6")
	second := f.runOf("1.6")
	f.wantBatch("1.1 drafting, 1.6 drafting")
	first.reply(map[string]any{"reply": "Yes."})
	f.wantBatch("1.6 drafting") // the first batch is over
	second.reply(map[string]any{"reply": "Yes."})
	f.wantBatch("1.6 ready; over")
	f.send("1.7")
	f.runOf("1.7")
	f.wantBatch("1.7 drafting")
}

// TestPageStagesAfterRestart: another server says how far the run is, and takes its stage for gone once no run takes
// that long.
func TestPageStagesAfterRestart(t *testing.T) {
	f := newWorkFixture(t)
	f.asksWhich("Which hatch?")
	f.reviewerRun(1)
	stages := "1.1 review: queued done drafting done" + byAuthor + " checking live" + byReviewer
	f.wantWork(stages)

	soon, runner := f.restarted(time.Now())
	other := f.on(soon, runner)
	other.wantWork(stages)
	other.wantBatch("1.1 checking")

	late, runner := f.restarted(time.Now().Add(recoverAfter + time.Minute))
	other = f.on(late, runner)
	other.wantWork("")
	other.wantBatch("1.1 stopped; over")
	if got, want := sayAll(other.reviews()), strings.Replace(stages, "checking live", "checking lost", 1); got != want {
		t.Errorf("ended: %s\nwant   %s", got, want)
	}
}

// TestPageStagesOnMachine: a client machine's run has its stages too, and what waits for the machine its place.
func TestPageStagesOnMachine(t *testing.T) {
	f := newJobFixture(t)
	f.daemon = steppingDaemon
	on := f.agentFixture
	on.h = f.h
	work := f.review()
	f.sendAs("1.6", func() { f.answer("1.6", "B", "Why?") })
	f.sendAs("1.7", func() { f.answer("1.7", "B", "Why?") })
	on.wantWork("1.1 review: queued done drafting live" + byAuthor + " | 1.6 review: queued live | 1.7 review, 1 ahead: queued live")
	on.wantBatch("1.1 drafting, 1.6 queued, 1.7 queued")
	f.goesOn(work, output(t, review("concern", question("Which hatch?", raised, "1.3"))), RoleReviewer)
	on.wantBatch("1.1 checking, 1.6 queued, 1.7 queued")
}

// TestFiledStages: what an agent files shows as being read on its plan's page and on the Blockers page, from the moment it's
// filed, with the time the user is asked at the latest. Once they have it, it doesn't.
func TestFiledStages(t *testing.T) {
	f := newFiledFixture(t)
	f.agents.Author = agent.Model{Name: "claude-opus-5-5", Effort: "high"}
	f.agents.Reviewer = agent.Model{Name: "claude-sonnet-5-5", Effort: "max"}
	both := func(want string) { // the Blockers page has only the stage they're in
		t.Helper()
		f.wantWork(want)
		want = strings.ReplaceAll(want, "queued done ", "")
		until(t, want, func() string {
			var in struct {
				Work map[string][]PageWork `json:"work"`
			}
			f.read(strings.TrimPrefix(blockersWorkPattern, "GET "), &in)
			return sayAll(in.Work["demo"])
		})
		until(t, want, func() string {
			var in struct {
				Plans []BlockersPlan `json:"plans"`
			}
			f.read("/api/blockers", &in)
			return sayAll(in.Plans[0].Work)
		})
	}
	both("")
	made, _ := f.files(asks("Keep the hatch?", "1.3"), asks("Keep the door?", "1.3"))
	a, b := made[0].Slug, made[1].Slug
	both(a + " filed, until: | " + b + " filed, until:")
	f.look()
	look := f.run(0)
	reading := " filed, until: queued done checking live" + byReviewer
	both(a + reading + " | " + b + reading)
	if got := sayBatch(f.pageAgent().Batch); got != "none" {
		t.Errorf("a batch of what nobody submitted: %s", got)
	}
	f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	if w := f.answer(a, "A", ""); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	both(b + reading)
	look.reply(findings(judged("question "+a, 5), judged("question "+b, 5)))
	f.over()
	both("")
	until(t, "passed", func() string {
		for _, w := range f.reviews() {
			if w.Task == b {
				return w.Review
			}
		}
		return ""
	})
}

// TestRequestStages: a request's page hears of the stages of its check, also from another server, and what came of them.
func TestRequestStages(t *testing.T) {
	f := newWorkFixture(t)
	r := f.newRequest(store.NewRequest{Kind: store.RequestClose}, "demo")
	ask := func(g agentFixture) (a RequestAgent) {
		g.t.Helper()
		g.read("/api/requests/"+r.Slug+"/agent", &a)
		return a
	}
	f.checkQueued()
	f.run(0)
	writing := "check check: queued done drafting live" + byAuthor
	until(t, writing, func() string { return sayAll(ask(f).Work) })
	c, runner := f.restarted(time.Now())
	until(t, writing, func() string { return sayAll(ask(f.on(c, runner)).Work) })
}

// TestReviewOf: what a run's stages say of its review.
func TestReviewOf(t *testing.T) {
	stage := func(s string) PageStage {
		a, note, _ := strings.Cut(s, ": ")
		x, y, _ := strings.Cut(a, " ")
		return PageStage{Stage: x, Outcome: y, Note: note}
	}
	for in, want := range map[string]string{
		"drafting done":                                                                     "",
		"drafting done|checking ":                                                           "",
		"drafting done|checking passed":                                                     "passed",
		"checking passed|rewriting done|checking passed":                                    "passed",
		"drafting done|checking failed: no login":                                           "failed no login",
		"drafting done|checking flagged: a|rewriting ":                                      "flagged a",
		"drafting done|checking flagged: a|rewriting done|checking passed":                  "rewritten a",
		"drafting done|checking flagged: a|rewriting done|checking flagged: b":              "flagged b",
		"drafting done|checking flagged: a|rewriting done|checking failed: no login":        "rewritten a",
		"drafting done|checking flagged: a|rewriting failed: no login":                      "flagged a",
		"drafting done|checking flagged: a|rewriting done|drafting done|checking passed":    "passed",
		"drafting done|checking flagged: a|rewriting changed|drafting done|checking passed": "passed",
	} {
		stages := []PageStage{}
		for _, s := range strings.Split(in, "|") {
			stages = append(stages, stage(s))
		}
		review, why := reviewOf(stages)
		if got := strings.TrimSpace(review + " " + why); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// TestStagesMoveNoPage: a stage that begins or ends isn't a change that open pages load everything again for. The run's
// start and end are.
func TestStagesMoveNoPage(t *testing.T) {
	f := newWorkFixture(t)
	version := func() string {
		v, err := f.st.Version(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	sent := version()
	f.asksWhich("Which hatch?")
	look := f.reviewerRun(1)
	writing := version()
	if writing == sent {
		t.Error("the run's start didn't move it")
	}
	look.reply(findings(judged("question 1", 90, "Nobody knows what the hatch is.")))
	again := f.run(2)
	if now := version(); now != writing {
		t.Errorf("a stage moved it from %s to %s", writing, now)
	}
	again.reply(review("concern", question("Which export button?", raised, "1.3")))
	f.reviewerRun(3).reply(findings(judged("question 1", 5)))
	f.wait("")
	if version() == writing {
		t.Error("the run's end didn't move it")
	}
}

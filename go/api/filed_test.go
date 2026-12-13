package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gad/internal/agent"
	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// filedFixture is a server with a reviewer, and an agent's session that files things.
type filedFixture struct {
	agentFixture
	c Config
}

func newFiledFixture(t *testing.T) filedFixture {
	f := filedFixture{agentFixture: newReviewedFixture(t)}
	f.agents.Change.Machine = &store.Machine{ID: "01a24ead-0000-7000-8000-00000000000a", Host: "laptop"}
	f.c = Config{Store: f.st, Agents: f.agents, Now: time.Now}
	if err := f.c.sayReviewer(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f
}

// files has an agent's session file blockers, as gad blockers create does, and returns what it's told.
func (f filedFixture) files(items ...map[string]any) (out []plan.StoredBlocker, said string) {
	f.t.Helper()
	ctx := context.Background()
	f.st.SetChange(store.Change{Actor: "agent", Agent: "claude-code", Command: "blockers create", Session: "theirs"})
	defer f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	var lines []string
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		doc, err := tx.Load(ctx, "demo")
		if err != nil {
			return err
		}
		in := ops.BulkInput{}
		for _, item := range items {
			var held []string
			for _, n := range item["holds"].([]string) {
				for _, task := range doc.Tasks {
					if task.Slug == n {
						held = append(held, task.ID)
					}
				}
			}
			var obj ops.Object
			all := map[string]any{"plan_id": doc.Plan.ID, "kind": "user_question"}
			for k, v := range item {
				all[k] = v
			}
			all["holds"] = held
			if err := json.Unmarshal(mustJSON(f.t, all), &obj); err != nil {
				return err
			}
			in.Items = append(in.Items, obj)
		}
		in.IDs = make([]string, len(in.Items))
		out, err = ops.CreateBlockers(ops.NewBlockerBatch(ctx, tx, in, plan.NewID, false))
		lines = tx.Warnings()
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return out, strings.Join(lines, "\n")
}

func asks(title string, holds ...string) map[string]any {
	return map[string]any{"title": title, "body": raised, "holds": holds}
}

// look is one look of the server for what was filed.
func (f filedFixture) look() {
	f.t.Helper()
	if err := f.c.reviewFiled(context.Background()); err != nil {
		f.t.Fatal(err)
	}
}

// is checks a question's status and step, its title, and what agents said on it.
func (f filedFixture) is(id, status, title string, said ...string) {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.View(ctx, func(tx *store.Tx) error {
		planID, err := tx.BlockerPlanID(ctx, id)
		if err != nil {
			return err
		}
		doc, err := tx.LoadByID(ctx, planID)
		if err != nil {
			return err
		}
		stamps, err := tx.BlockerStamps(ctx, planID)
		if err != nil {
			return err
		}
		thread, err := tx.Comments(ctx, planID)
		if err != nil {
			return err
		}
		for _, b := range doc.Blockers {
			if b.ID != id {
				continue
			}
			if got := strings.TrimSuffix(stamps[id].Status+"/"+stamps[id].Step, "/"); got != status || b.Title != title {
				f.t.Errorf("%s is %s, %q; want %s, %q", b.Slug, got, b.Title, status, title)
			}
		}
		got := ""
		for _, c := range thread {
			if string(c.BlockerID) == id && !store.Theirs(c) {
				got += c.Body + "\n"
			}
		}
		for _, w := range said {
			if !strings.Contains(got, w) {
				f.t.Errorf("agents said %q, want %q", got, w)
			}
		}
		if len(said) == 0 && got != "" {
			f.t.Errorf("agents said %q", got)
		}
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// over waits until no filed question is being reviewed.
func (f filedFixture) over() {
	f.t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		f.agents.mu.Lock()
		live := false
		for k, r := range f.agents.runs {
			live = live || k.plan == filedRuns && r.live()
		}
		f.agents.mu.Unlock()
		if !live {
			return
		}
	}
	f.t.Fatal("a review didn't end")
}

func texts(items ...filedText) map[string]any { return map[string]any{"questions": items} }

// TestFiled: a clear question waits for one look, and then the user is asked it as it was filed.
func TestFiled(t *testing.T) {
	f := newFiledFixture(t)
	out, said := f.files(asks("Which copy?", "1.3"))
	id, n := out[0].ID, out[0].Slug
	if out[0].Status != store.StatusNotReady || out[0].Step != store.StepChecking || !strings.Contains(said, "Don't tell the user that it's ready") {
		t.Errorf("filed as %s/%s, and said %q", out[0].Status, out[0].Step, said)
	}
	// The page says when it's the user's at the latest, from before a server takes it (store.FiledPickUp is only then).
	until := func() string {
		var p PageAgent
		f.read("/api/plans/demo/agent", &p)
		if len(p.Work) != 1 {
			t.Fatalf("work %+v", p.Work)
		}
		return p.Work[0].Until
	}
	latest := until()
	if at, err := time.Parse(time.RFC3339Nano, latest); err != nil || time.Until(at) < store.FiledLimit-time.Minute {
		t.Errorf("until %q, %v", latest, err)
	}
	f.look()
	if now := until(); now != latest {
		t.Errorf("until moved from %s to %s", latest, now)
	}
	r := f.reviewerRun(0)
	for _, want := range []string{"Question " + n + ", a question:", "Title: Which copy?", "These tasks wait on " + n + ": 1.3 (Build it).", "<plan>"} {
		if !strings.Contains(r.req.Prompt, want) {
			t.Errorf("the prompt has no %q", want)
		}
	}
	f.look() // the same one isn't taken twice
	f.is(id, "not_ready/checking", "Which copy?")
	r.reply(findings(judged("question "+n, 5)))
	f.over()
	f.is(id, "open", "Which copy?")
	if f.ran() != 1 {
		t.Errorf("%d runs", f.ran())
	}
	f.wantStages("filed queued done", "filed checking passed")
}

// TestFiledRewritten: an unclear one is rewritten in place, once, and the history has both texts. What's still wrong is
// said on it. One that was filed with it and is fine stays as it was.
func TestFiledRewritten(t *testing.T) {
	f := newFiledFixture(t)
	out, _ := f.files(asks("Which hatch?", "1.3"), asks("Which copy?", "1.5"))
	a, b := out[0], out[1]
	f.look()
	f.reviewerRun(0).reply(findings(judged("question "+a.Slug, 90, "The hatch is a word of the plan's."), judged("question "+b.Slug, 5)))
	again := f.run(1)
	if !again.req.ReadOnly || again.req.Model != f.agents.Author || again.req.Schema != filedSchema || !strings.Contains(again.req.Prompt, "On question "+a.Slug+`: "the hatch"`) || !strings.Contains(again.req.Prompt, "<plan>") {
		t.Errorf("rewritten by %+v", again.req)
	}
	again.reply(texts(filedText{a.Slug, "Which export button?", raised}, filedText{b.Slug, "Which copy?", raised}))
	f.reviewerRun(2).reply(findings(judged("question "+a.Slug, 60, "Two buttons export."), judged("question "+b.Slug, 5)))
	f.over()
	f.is(a.ID, "open", "Which export button?", "Still not right", "Two buttons export.")
	f.is(b.ID, "open", "Which copy?")
	if f.ran() != 3 {
		t.Errorf("%d runs", f.ran())
	}
	f.wantStages("filed queued done", "filed queued done", "filed checking flagged: The hatch is a word of the plan's.", "filed checking passed",
		"filed rewriting done", "filed rewriting done", "filed checking flagged: Two buttons export.", "filed checking passed")
	rows, err := f.st.DB().Query(`SELECT row->>'title' FROM change_items WHERE row_id = ? ORDER BY rowid`, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // a read's
	var titles []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		titles = append(titles, s)
	}
	if got := strings.Join(titles, ", "); rows.Err() != nil || got != "Which hatch?, Which export button?" {
		t.Errorf("the history has %s", got)
	}
	// The page says what the one that was rewritten was first called.
	first := map[string]string{}
	for _, w := range f.reviews() {
		first[w.Task] = w.First + "; " + w.Review
	}
	if first[out[0].Slug] != "Which hatch?; flagged" || first[out[1].Slug] != "; passed" {
		t.Errorf("first called %q", first)
	}
}

// TestFiledAnsweredEarly: the user's answer, or a comment of theirs, ends the review, and the words stay as they read them.
func TestFiledAnsweredEarly(t *testing.T) {
	for _, what := range []string{"answered", "commented on"} {
		t.Run(what, func(t *testing.T) {
			f := newFiledFixture(t)
			out, _ := f.files(asks("Which hatch?", "1.3"))
			id, n := out[0].ID, out[0].Slug
			f.look()
			f.reviewerRun(0).reply(findings(judged("question "+n, 90, "The hatch is a word of the plan's.")))
			again := f.run(1)
			ctx := context.Background()
			want := "open"
			if err := f.st.Update(ctx, func(tx *store.Tx) error {
				if what != "answered" {
					_, err := tx.AddComment(ctx, plan.Comment{BlockerID: plan.NullID(id), Kind: plan.CommentPlain, Body: "The back one?", Actor: "user"})
					return err
				}
				want = "review"
				doc, err := tx.Load(ctx, "demo")
				if err != nil {
					return err
				}
				for i := range doc.Blockers {
					if doc.Blockers[i].ID == id {
						a := "A: Keep one."
						doc.Blockers[i].Outcome = &a
					}
				}
				_, err = tx.SaveByID(ctx, doc)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			again.reply(texts(filedText{n, "Which export button?", raised}))
			f.over()
			f.is(id, want, "Which hatch?")
			if f.ran() != 2 {
				t.Errorf("%d runs", f.ran())
			}
			f.wantStages("filed queued done", "filed checking flagged: The hatch is a word of the plan's.", "filed rewriting changed")
		})
	}
}

// TestFiledNotHeld: the user is asked at once when no server has a reviewer, or it went silent, and for what they file
// themselves or bring back.
func TestFiledNotHeld(t *testing.T) {
	restored := asks("Which copy?", "1.3")
	restored["created_at"] = "2026-12-01T00:00:00.000000Z"
	old := asks("Which copy?", "1.3")
	old["created_at"], old["body"] = restored["created_at"], "Why.\n\n- A: Keep it.\n- B: Drop it."
	for _, c := range []struct {
		name string
		sql  string
		item map[string]any
	}{
		{"no server", `UPDATE machines SET reviewer_at = NULL`, asks("Which copy?", "1.3")},
		{"one that stopped", `UPDATE machines SET reviewer_at = '2026-12-01T00:00:00.000000Z'`, asks("Which copy?", "1.3")},
		{"restored", `SELECT 1`, restored},
		{"restored, from before gad refused it", `SELECT 1`, old},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFiledFixture(t)
			if _, err := f.st.DB().Exec(c.sql); err != nil {
				t.Fatal(err)
			}
			out, said := f.files(c.item)
			if out[0].Status != store.StatusOpen || out[0].Step != "" || strings.Contains(said, "reviewer") {
				t.Errorf("%s/%s, and said %q", out[0].Status, out[0].Step, said)
			}
			f.look()
			if f.ran() != 0 {
				t.Errorf("%d runs", f.ran())
			}
		})
	}
}

// TestFiledReviewFails: without a usable review the user is asked all the same, and told.
func TestFiledReviewFails(t *testing.T) {
	f := newFiledFixture(t)
	out, _ := f.files(asks("Which copy?", "1.3"))
	f.look()
	f.reviewerRun(0).fail(agent.NotLoggedIn)
	f.over()
	f.is(out[0].ID, "open", "Which copy?", "Not reviewed:", "isn't logged in")
}

// TestFiledTooLong: the user is asked when the time is up, and what an agent writes after that isn't used.
func TestFiledTooLong(t *testing.T) {
	f := newFiledFixture(t)
	out, _ := f.files(asks("Which copy?", "1.3"))
	at := time.Now().Add(-store.FiledLimit + 700*time.Millisecond).UTC().Format("2006-01-02T15:04:05.000000Z07:00")
	if _, err := f.st.DB().Exec(`UPDATE blockers SET created_at = ? WHERE id = ?`, at, out[0].ID); err != nil {
		t.Fatal(err)
	}
	f.look()
	late := f.reviewerRun(0)
	f.over()
	late.reply(findings(judged("question "+out[0].Slug, 90, "The copy is a word of the plan's.")))
	f.look()
	f.agents.wg.Wait()
	f.is(out[0].ID, "open", "Which copy?", "Review not finished:", "over 10 minutes")
	if f.ran() != 1 {
		t.Errorf("%d runs", f.ran())
	}
}

// TestFiledTooLongForOne: when the time of the question filed first is up, one filed later is reviewed again, not given to
// the user unread.
func TestFiledTooLongForOne(t *testing.T) {
	f := newFiledFixture(t)
	out, _ := f.files(asks("Which copy?", "1.3"), asks("Which button?", "1.5"))
	at := time.Now().Add(-store.FiledLimit + 700*time.Millisecond).UTC().Format("2006-01-02T15:04:05.000000Z07:00")
	if _, err := f.st.DB().Exec(`UPDATE blockers SET created_at = ? WHERE id = ?`, at, out[0].ID); err != nil {
		t.Fatal(err)
	}
	f.look()
	f.reviewerRun(0)
	f.over()
	f.is(out[0].ID, "open", "Which copy?", "Review not finished:")
	f.is(out[1].ID, "not_ready/checking", "Which button?")
	f.look()
	r := f.reviewerRun(1)
	if strings.Contains(r.req.Prompt, "Title: Which copy?") {
		t.Error("the first one is read again")
	}
	r.reply(findings(judged("question "+out[1].Slug, 5)))
	f.over()
	f.is(out[1].ID, "open", "Which button?")
}

// TestFiledOneServerAPlan: what's filed while another server reviews a question of the plan waits for that server, and one
// that has been given to the user meanwhile isn't taken back.
func TestFiledOneServerAPlan(t *testing.T) {
	f := newFiledFixture(t)
	first, _ := f.files(asks("Which copy?", "1.3"))
	f.look()
	r := f.reviewerRun(0)
	second, _ := f.files(asks("Which button?", "1.5"))
	c, runner := f.restarted(time.Now())
	c.Agents.Reviewer = f.agents.Reviewer
	other := filedFixture{f.on(c, runner), c}
	other.look()
	if other.ran() != 0 {
		t.Errorf("the other server started %d runs", other.ran())
	}
	r.reply(findings(judged("question "+first[0].Slug, 5)))
	f.over()
	f.is(first[0].ID, "open", "Which copy?")
	other.look()
	next := other.reviewerRun(0)
	if strings.Contains(next.req.Prompt, "Title: Which copy?") {
		t.Error("the first one is read again")
	}
	next.reply(findings(judged("question "+second[0].Slug, 5)))
	other.over()
	f.is(first[0].ID, "open", "Which copy?")
	f.is(second[0].ID, "open", "Which button?")
}

// TestFiledRestart: a server that stops leaves the question to the next one, which starts on it at once.
func TestFiledRestart(t *testing.T) {
	f := newFiledFixture(t)
	out, _ := f.files(asks("Which copy?", "1.3"))
	f.look()
	f.reviewerRun(0)
	f.agents.Close()
	f.is(out[0].ID, "not_ready/checking", "Which copy?")
	c, runner := f.restarted(time.Now())
	c.Agents.Reviewer = f.agents.Reviewer
	next := filedFixture{f.on(c, runner), c}
	next.look()
	next.reviewerRun(0).reply(findings(judged("question "+out[0].Slug, 5)))
	next.over()
	next.is(out[0].ID, "open", "Which copy?")
	next.wantStages("filed queued done", "filed checking stopped", "filed queued done", "filed checking passed")
}

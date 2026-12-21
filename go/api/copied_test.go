package api

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gad/internal/ops"
	"gad/internal/store"
)

// TestCopiedWork: what waits for the shared database's agents is left alone by the server of a copy of it, and by a
// session that asks for work there, until the user changes it in the copy. The shared one still takes it.
func TestCopiedWork(t *testing.T) {
	ctx := context.Background()
	shared := newFiledFixture(t)
	out, _ := shared.files(asks("Which copy?", "1.3"))
	filed := out[0].ID
	shared.crashed("1.1") // a server's agent was on it
	if err := shared.st.Update(ctx, func(tx *store.Tx) error {
		return tx.SetBlockerChecking(ctx, filed, time.Now().Add(time.Hour))
	}); err != nil {
		t.Fatal(err)
	}
	shared.addPlan("other")
	body, why := "Check it.", "Why?"
	queued := shared.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: &body}, "demo")
	asked := shared.newRequest(store.NewRequest{Kind: store.RequestGeneral, Body: &body}, "other")
	if err := shared.st.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.CancelRequest(ctx, asked.Slug); err != nil {
			return err
		}
		_, err := tx.AddRequestComment(ctx, asked.Slug, why)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// look is one look of a new server on a database at everything that can be taken there, long after the crash.
	look := func(t *testing.T, st *store.Store) filedFixture {
		t.Helper()
		f := shared
		f.t, f.st = t, st
		c, runner := f.restarted(time.Now().Add(recoverAfter + time.Minute))
		c.Agents.Reviewer = shared.agents.Reviewer
		f.agentFixture, f.c = f.on(c, runner), c
		if _, err := c.recoverRuns(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
		f.checkQueued()
		c.Now = time.Now
		f.c = c
		f.look()
		return f
	}
	taken := func(f filedFixture) (out []string) {
		f.agents.mu.Lock()
		defer f.agents.mu.Unlock()
		for k := range f.agents.runs {
			what := "question"
			if i := slices.Index([]string{requestRuns, replyRuns, filedRuns}, k.plan); i >= 0 {
				what = []string{"check", "reply", "filed"}[i]
			}
			out = append(out, what)
		}
		slices.Sort(out)
		return out
	}
	waiting := func(f filedFixture) (n []string) {
		f.t.Helper()
		if err := f.st.View(ctx, func(tx *store.Tx) error {
			qs, held, err := tx.QueuedForAgent(ctx, []string{"github.com/acme/shop"}, "mine", time.Now().Add(time.Hour))
			for _, q := range append(qs, held...) {
				n = append(n, q.Number)
			}
			return err
		}); err != nil {
			f.t.Fatal(err)
		}
		return n
	}
	copyTo := func(t *testing.T) *store.Store {
		t.Helper()
		from := ""
		if err := shared.st.DB().QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&from); err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(t.TempDir(), "gad.db")
		if err := store.CopyFile(ctx, from, to); err != nil {
			t.Fatal(err)
		}
		st, err := store.Open(ctx, to)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		return st
	}
	const all = "check, filed, question, reply"

	t.Run("a copy", func(t *testing.T) {
		f := look(t, copyTo(t))
		if got := taken(f); len(got) != 0 {
			t.Errorf("took %q", got)
		}
		if err := f.st.Update(ctx, func(tx *store.Tx) error {
			id, err := tx.PlanIDBySlug(ctx, "demo")
			if err != nil {
				return err
			}
			next, err := ops.Next(ctx, tx, ops.Deps{}, ops.NextInput{PlanID: id})
			if next.Question != nil {
				t.Errorf("the next thing to do is %s", next.Question.Slug)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got := waiting(f); len(got) != 0 {
			t.Errorf("offers a session %q", got)
		}
		p := f.pageAgent()
		if got := strings.Join(p.Copied, " "); !strings.Contains(got, "1.1") || len(p.Copied) != 2 || len(p.Work) != 0 {
			t.Errorf("the page says %q wait in the shared one, and %v are at work", got, p.Work)
		}
		for _, r := range []store.Request{queued, asked} {
			var a RequestAgent
			f.read("/api/requests/"+r.Slug+"/agent", &a)
			if a.Off != "copied" {
				t.Errorf("request %s: off %q", r.Slug, a.Off)
			}
		}

		// Changed here, each is this one's. Sending a question takes its mark off, as sending changes its status only.
		marks := func() (n int) {
			t.Helper()
			if err := f.st.View(ctx, func(tx *store.Tx) error {
				c, err := tx.Copied(ctx)
				n = len(c)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return n
		}
		before := marks()
		if w := f.answer("1.1", "clarify", "And here?"); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if w := f.send("1.1"); w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		if after := marks(); after != before-1 {
			t.Errorf("sent: %d marks, want %d", after, before-1)
		}
		if err := f.st.Update(ctx, func(tx *store.Tx) error {
			for _, r := range []store.Request{queued, asked} {
				if _, err := tx.AddRequestComment(ctx, r.Slug, "And here?"); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		f.checkQueued()
		if got := strings.Join(taken(f), ", "); got != "question, reply, reply" {
			t.Errorf("changed: took %q", got)
		}
		var a RequestAgent
		f.read("/api/requests/"+asked.Slug+"/agent", &a)
		if a.Off != "" {
			t.Errorf("asked again: off %q", a.Off)
		}
	})
	t.Run("without the marks", func(t *testing.T) { // so the copy is what the marks keep from being taken
		st := copyTo(t)
		if _, err := st.DB().Exec(`DELETE FROM copied_work`); err != nil {
			t.Fatal(err)
		}
		f := look(t, st)
		if got := strings.Join(taken(f), ", "); got != all {
			t.Errorf("took %q, want %q", got, all)
		}
	})
	t.Run("the shared one", func(t *testing.T) {
		f := look(t, shared.st)
		if got := strings.Join(taken(f), ", "); got != all {
			t.Errorf("took %q, want %q", got, all)
		}
	})
}

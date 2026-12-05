package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gad/internal/store"
)

// edit changes task 1.3's title as an agent's session would.
func (f fixture) retitle(session, title string) {
	f.t.Helper()
	f.st.SetChange(store.Change{Actor: "agent", Command: "tasks update", Session: session})
	defer f.st.SetChange(store.Change{Actor: "user", Command: "serve", Session: "human"})
	err := f.st.Update(context.Background(), func(tx *store.Tx) error {
		doc, err := tx.Load(context.Background(), "demo")
		if err != nil {
			return err
		}
		for i := range doc.Tasks {
			if doc.Tasks[i].Slug == "1.3" {
				doc.Tasks[i].Title = title
			}
		}
		_, err = tx.Save(context.Background(), doc)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

// activity is GET /api/activity's entries, newest first.
func (f fixture) entries() []ActivityEntry {
	f.t.Helper()
	var a Activity
	if err := json.Unmarshal(request(f.h, "GET", "/api/activity", "localhost").Body.Bytes(), &a); err != nil {
		f.t.Fatal(err)
	}
	return a.Entries
}

func (f fixture) undo(body string, hs ...header) (int, Undone, string) {
	f.t.Helper()
	w := f.post("/api/undo", body, hs...)
	var out struct {
		Error string `json:"error"`
		Undone
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out.Undone, out.Error
}

// TestUndo: a dry run says what would go back and saves nothing; later work in the way stops an undo, which then gives
// the command; a session is undone whole, as a request that's done; and another website can't undo.
func TestUndo(t *testing.T) {
	f := newFixture(t)
	f.retitle("s1", "Build it badly")
	change := f.entries()[0].Changes[0].ID
	body := `{"changes": ["` + change + `"], "title": "Undo: the title", "dry_run": true}`

	code, out, _ := f.undo(body)
	if code != http.StatusOK || out.Result == nil || len(out.Result.Rows) != 1 || out.Request != nil || out.Result.ChangeID != "" {
		t.Fatalf("dry run: %d %+v", code, out)
	}
	if got := f.task("1.3").Title; got != "Build it badly" {
		t.Errorf("a dry run saved: %q", got)
	}

	f.retitle("s2", "Build it later")
	code, out, _ = f.undo(body)
	if code != http.StatusOK || out.Result != nil || len(out.Conflicts) != 1 || out.Command != "gad changes undo "+change {
		t.Errorf("in the way, dry run: %d %+v", code, out)
	}
	code, out, msg := f.undo(strings.Replace(body, `"dry_run": true`, `"dry_run": false`, 1))
	if code != http.StatusConflict || len(out.Conflicts) != 1 || !strings.Contains(msg, "later work") {
		t.Errorf("in the way: %d %s %+v", code, msg, out)
	}

	code, out, _ = f.undo(`{"session": "s2", "plan": "demo", "title": "Undo all 1"}`)
	if code != http.StatusOK || out.Request == nil || out.Request.Kind != store.RequestUndo || out.Request.Status != store.RequestDone ||
		out.Request.Title != "Undo all 1" || out.Command != "gad changes undo demo --of-session s2" {
		t.Fatalf("session: %d %+v", code, out)
	}
	if got := f.task("1.3").Title; got != "Build it badly" {
		t.Errorf("after the undo: %q", got)
	}
	if e := f.entries()[0]; e.Request != out.Request.Slug || e.Changes[0].Command != store.CommandUndo || !strings.HasPrefix(e.Sentence[0].Text, "Undid") {
		t.Errorf("the undo's entry: %+v", e)
	}
	if code, _, msg := f.undo(`{"session": "s2", "plan": "demo"}`); code != http.StatusConflict || !strings.Contains(msg, "undone already") {
		t.Errorf("again: %d %s", code, msg)
	}

	for _, bad := range []string{`{}`, `{"changes": ["x"], "session": "s1"}`} {
		if code, _, _ := f.undo(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, code)
		}
	}
	if code, _, _ := f.undo(`{"session": "s1", "plan": "nope"}`); code != http.StatusNotFound {
		t.Errorf("no plan: %d", code)
	}
	before := f.task("1.3").Title
	if code, _, _ := f.undo(`{"session": "s1"}`, header{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}); code != http.StatusForbidden {
		t.Errorf("another website: %d", code)
	}
	if f.task("1.3").Title != before {
		t.Error("another website undid")
	}
}

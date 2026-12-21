package cli

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"gad/internal/store"
)

// TestFiledIsChecked: with a server that reviews what agents file, a new question
// is being checked and the agent is told, also one in a plan's JSON. The user's own is asked at once.
func TestFiledIsChecked(t *testing.T) {
	t.Parallel()
	u := newUndoDB(t)
	st, err := store.Open(t.Context(), u.db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close() //nolint:errcheck // nothing to save
	st.SetChange(store.Change{Actor: "agent", Command: "serve", Machine: &store.Machine{ID: "01a24ead-0000-7000-8000-00000000000a", Host: "studio"}})
	if err := st.Update(t.Context(), func(tx *store.Tx) error { return tx.SeeReviewer(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	is := func(number, want string) {
		t.Helper()
		if b := blockerOf(t, u.run("a", "blockers", "get", "p:"+number)); b.Status+"/"+b.Step != want {
			t.Errorf("%s is %s/%s, want %s", number, b.Status, b.Step, want)
		}
	}
	question := func(title string) string {
		return `{"kind":"user_question","title":"` + title + `","plan_id":"p","holds":["p:1.3"],"body":"` + goodQuestion + `"}`
	}
	const told = "gad's reviewer reads what you filed before the user is asked"
	code, _, stderr := u.try("a", "blockers", "create", `{"blockers":[`+question("Keep it?")+`,`+question("Drop it?")+`]}`)
	if code != ExitOK || strings.Count(stderr, told) != 1 || !strings.Contains(stderr, "gad: warning: p B1, B2: ") {
		t.Errorf("exit %d, %s", code, stderr)
	}
	is("B1", "not_ready/checking")
	is("B2", "not_ready/checking")
	if code, _, stderr := u.try("human", "blockers", "create", question("Mine?")); code != ExitOK || strings.Contains(stderr, told) {
		t.Errorf("the user's own: exit %d, %s", code, stderr)
	}
	is("B3", "open/")

	var doc map[string]any
	if err := json.Unmarshal([]byte(u.run("a", "plans", "get", "--json", "p")), &doc); err != nil {
		t.Fatal(err)
	}
	all := doc["blockers"].([]any)
	added := maps.Clone(all[len(all)-1].(map[string]any)) // B3
	added["id"], added["slug"], added["title"] = "01a24ead-0000-7000-8000-00000000000b", "B4", "In the plan?"
	doc["blockers"] = append(all, added)
	in, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := u.try("a", "plans", "update", "p", string(in)); code != ExitOK || !strings.Contains(stderr, "gad: warning: p B4: "+told) {
		t.Errorf("a plan with a new one: exit %d, %s", code, stderr)
	}
	is("B4", "not_ready/checking")
	is("B3", "open/")
}

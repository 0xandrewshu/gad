package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"gad/internal/plan"
)

// TestRequests: a request goes through each status, a plan has one open request at a time, and a request outlives its plan.
func TestRequests(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	d := basic(t)
	save(t, s, d)
	other := basic(t)
	other.Plan.ID, other.Plan.Slug = plan.NewID(), "other"
	for i := range other.Phases {
		other.Phases[i].ID, other.Phases[i].PlanID = plan.NewID(), other.Plan.ID
	}
	other.Tasks, other.Notes, other.Blockers, other.Waits, other.Links, other.Artifacts = nil, nil, nil, nil, nil, nil
	save(t, s, other)

	update := func(fn func(*Tx) (Request, error)) (r Request, err error) {
		err = s.Update(ctx, func(tx *Tx) error { r, err = fn(tx); return err })
		return r, err
	}
	create := func(in NewRequest) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.CreateRequest(ctx, in) })
	}
	cancel := func(ref string) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.CancelRequest(ctx, ref) })
	}
	start := func(ref string) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.StartCheck(ctx, ref) })
	}
	fail := func(ref, why string) (Request, error) {
		return update(func(tx *Tx) (Request, error) { return tx.FailRequest(ctx, ref, why) })
	}

	r, err := create(NewRequest{Kind: RequestClose, Plans: []string{d.Plan.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Slug != "1" || r.Title != "Close: "+d.Plan.Title || r.Status != StatusReview || len(r.Plans) != 1 || r.Plans[0].Role != "source" {
		t.Fatalf("created %+v", r)
	}
	// One open request for a plan.
	if _, err := create(NewRequest{Kind: RequestArchive, Plans: []string{d.Plan.ID}}); err == nil || !strings.Contains(err.Error(), "open request already, number 1") {
		t.Errorf("a second request: %v", err)
	}
	if _, err := create(NewRequest{Kind: RequestCombine, Plans: []string{other.Plan.ID, d.Plan.ID}}); err == nil {
		t.Error("a combine with a plan that has an open request was stored")
	}
	if r, err = start("1"); err != nil || r.Status != StatusReview || *r.Step != StepChecking {
		t.Fatalf("started: %+v, %v", r, err)
	}
	if r, err = fail("1", "the plan changed"); err != nil || r.Status != StatusOpen || *r.Step != StepFailed || r.FinishedAt != nil || r.Error == nil || *r.Error != "the plan changed" {
		t.Fatalf("failed: %+v, %v", r, err)
	}
	// A failed one can be cancelled, and then nothing changes it.
	if r, err = cancel("1"); err != nil || r.Status != StatusDropped || r.FinishedAt == nil || r.Error != nil {
		t.Fatalf("cancelled: %+v, %v", r, err)
	}
	for name, move := range map[string]func() (Request, error){
		"cancel": func() (Request, error) { return cancel("1") }, "fail": func() (Request, error) { return fail("1", "x") },
		"start": func() (Request, error) { return start("1") },
	} {
		if _, err := move(); err == nil {
			t.Errorf("%s changed a finished request", name)
		}
	}
	for i := range 3 {
		r, err := create(NewRequest{Kind: RequestArchive, Plans: []string{d.Plan.ID}})
		if err != nil {
			t.Fatal(err)
		}
		if r.Slug != string(rune('2'+i)) {
			t.Errorf("number %s, want %d", r.Slug, 2+i)
		}
		if _, err = cancel(r.Slug); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range []NewRequest{
		{Kind: "shelve", Plans: []string{d.Plan.ID}},
		{Kind: RequestUndo, Plans: []string{d.Plan.ID}},
		{Kind: RequestCombine, Plans: []string{d.Plan.ID}},
		{Kind: RequestClose, Plans: []string{d.Plan.ID, other.Plan.ID}},
		{Kind: RequestSpinOff, Plans: []string{d.Plan.ID}},
		{Kind: RequestClose, Plans: []string{d.Plan.ID}, Tasks: []string{d.Tasks[0].ID}},
		{Kind: RequestSpinOff, Plans: []string{other.Plan.ID}, Tasks: []string{d.Tasks[0].ID}},
		{Kind: RequestClose, Plans: []string{"nope"}},
		{Kind: RequestCombine, Plans: []string{d.Plan.ID, d.Plan.ID}},
	} {
		if _, err := create(in); err == nil {
			t.Errorf("%+v was stored", in)
		}
	}
	// A spin-off keeps its tasks' numbers, and the request outlives the plan.
	r, err = create(NewRequest{Kind: RequestSpinOff, Plans: []string{d.Plan.ID}, Tasks: []string{d.Tasks[0].ID}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Spin off: 1 task of "+d.Plan.Title || r.Body == nil || !strings.Contains(*r.Body, SpinOffLabel+d.Tasks[0].Slug) {
		t.Errorf("spin-off: %+v", r)
	}
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.Delete(ctx, d.Plan.ID); return err }); err != nil {
		t.Fatal(err)
	}
	var all []Request
	if err := s.View(ctx, func(tx *Tx) error { all, err = tx.Requests(ctx); return err }); err != nil {
		t.Fatal(err)
	}
	if len(all) != 5 || all[4].Plans[0].PlanSlug != d.Plan.Slug || all[4].Body == nil || !strings.Contains(*all[4].Body, SpinOffLabel) {
		t.Errorf("after the plan was deleted: %d requests, %+v", len(all), all[len(all)-1])
	}
}

// TestRequestsInWords: a request in words takes its kind from the action's first word, else is general; general and
// new_plan may name no plan; archive and update take several plans of different repos, combine only of one; the first
// check names a request that the user didn't.
func TestRequestsInWords(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	var ids []string
	for i, repo := range []string{"github.com/acme/shop", "github.com/acme/api", "github.com/acme/shop"} {
		d := basic(t)
		d.Plan.ID, d.Plan.Slug = plan.NewID(), []string{"a", "b", "c"}[i]
		for j := range d.Phases {
			d.Phases[j].ID, d.Phases[j].PlanID = plan.NewID(), d.Plan.ID
		}
		d.Tasks, d.Notes, d.Blockers, d.Waits, d.Links, d.Artifacts = nil, nil, nil, nil, nil, nil
		save(t, s, d)
		if err := s.Update(ctx, func(tx *Tx) error { return tx.SetPlanOrigin(ctx, d.Plan.ID, repo, "main", "") }); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, d.Plan.ID)
	}
	str := func(s string) *string { return &s }
	create := func(in NewRequest) (r Request, err error) {
		err = s.Update(ctx, func(tx *Tx) error { r, err = tx.CreateRequest(ctx, in); return err })
		return r, err
	}
	cancel := func(r Request) {
		t.Helper()
		if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.CancelRequest(ctx, r.ID); return err }); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		action, body string
		plans        []string
		kind, title  string
	}{
		{"", "Why does 1.2 wait on 1.1?", nil, RequestGeneral, "Why does 1.2 wait on 1.1?"},
		{"Explain the schema", "", nil, RequestGeneral, "Explain the schema"},
		{"New plan", "For the CSV export.", nil, RequestNewPlan, "New plan"},
		{"create one from these", "x", ids[:1], RequestNewPlan, "create one from these"},
		{"Update: mark 1.1 done", "", ids[:2], RequestUpdate, "Update: mark 1.1 done"},
		{"Archive", "", ids[:1], RequestClose, "Close: " + basic(t).Plan.Title},
	} {
		in := NewRequest{Plans: tc.plans}
		if tc.action != "" {
			in.Action = str(tc.action)
		}
		if tc.body != "" {
			in.Body = str(tc.body)
		}
		r, err := create(in)
		if err != nil || r.Kind != tc.kind || r.Title != tc.title || len(r.Plans) != len(tc.plans) {
			t.Errorf("%q %q: %+v, %v; want kind %s, title %q", tc.action, tc.body, r, err, tc.kind, tc.title)
			continue
		}
		cancel(r)
	}
	for in, want := range map[*NewRequest]string{
		{Kind: RequestGeneral}:                                       "general needs a body",
		{Action: str("Update")}:                                      "update needs a plan",
		{Kind: RequestCombine, Plans: []string{ids[0], ids[1]}}:      "of different repos",
		{Kind: RequestClose, Plans: []string{ids[0], ids[2]}}:        "close is for one plan",
		{Kind: RequestGeneral, Body: str(" "), Action: str("  ")}:    "general needs a body",
		{Kind: RequestArchive, Plans: []string{ids[0], ids[0]}}:      "given twice",
		{Kind: RequestGeneral, Body: str("x"), NewTitle: str("New")}: "only combine, spin_off and new_plan",
	} {
		if _, err := create(*in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v, want %q", *in, err, want)
		}
	}
	if r, err := create(NewRequest{Kind: RequestCombine, Plans: []string{ids[0], ids[2]}}); err != nil {
		t.Errorf("combine of one repo: %v", err)
	} else {
		cancel(r)
	}

	// The first check names it, unless the user did.
	check := func(r Request, title string) Request {
		t.Helper()
		err := s.Update(ctx, func(tx *Tx) (err error) {
			if r, err = tx.StartCheck(ctx, r.ID); err != nil {
				return err
			}
			r, err = tx.SaveCheck(ctx, r.ID, r.UpdatedAt, Check{Title: title, Checked: []CheckNote{{Verdict: "fine", Body: "ok"}}})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r, _ := create(NewRequest{Body: str("why is it slow?")})
	if r = check(r, "Why the page is slow"); r.Title != "Why the page is slow" {
		t.Errorf("named by the check: %q", r.Title)
	}
	cancel(r)
	r, _ = create(NewRequest{Title: "Mine", Body: str("why is it slow?")})
	if r = check(r, "Why the page is slow"); r.Title != "Mine" {
		t.Errorf("the user's title: %q", r.Title)
	}
}

// TestMessageMovesVersion: a message on a request, or the agent's reply, changes the data version, so an
// open request page loads it, though neither is in a change.
func TestMessageMovesVersion(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	var r Request
	err := s.Update(ctx, func(tx *Tx) (err error) {
		r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	was, _ := s.Version(ctx)
	var c plan.Comment
	if err := s.Update(ctx, func(tx *Tx) (err error) { c, err = tx.AddRequestComment(ctx, r.Slug, "Why?"); return err }); err != nil {
		t.Fatal(err)
	}
	mid, _ := s.Version(ctx)
	if err := s.Update(ctx, func(tx *Tx) error { _, err := tx.AnswerRequestComment(ctx, r.Slug, c.ID, "Because."); return err }); err != nil {
		t.Fatal(err)
	}
	now, _ := s.Version(ctx)
	if was == mid || mid == now {
		t.Errorf("versions %q, %q, %q: want each different", was, mid, now)
	}
}

// TestUnansweredByParent: a message sent while the agent answered an earlier one still waits for its
// own answer, though that answer is saved after it.
func TestUnansweredByParent(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	err := s.Update(ctx, func(tx *Tx) error {
		r, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")})
		if err != nil {
			return err
		}
		u1, err := tx.AddRequestComment(ctx, r.Slug, "Why?")
		if err != nil {
			return err
		}
		u2, err := tx.AddRequestComment(ctx, r.Slug, "And 1.3?")
		if err != nil {
			return err
		}
		if _, err := tx.AnswerRequestComment(ctx, r.Slug, u1.ID, "Because."); err != nil {
			return err
		}
		if got, err := tx.Unanswered(ctx, r.ID); err != nil || got == nil || got.ID != u2.ID {
			t.Errorf("unanswered %+v, %v; want the second message", got, err)
		}
		if _, err := tx.AnswerRequestComment(ctx, r.Slug, u2.ID, "Also."); err != nil {
			return err
		}
		if got, err := tx.Unanswered(ctx, r.ID); err != nil || got != nil {
			t.Errorf("after both answers: %+v, %v", got, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestEditedBlockerCommentMovesRequest: editing what the user wrote on a request's blocker moves the
// request's updated_at, so a check that read the old text isn't saved.
func TestEditedBlockerCommentMovesRequest(t *testing.T) {
	ctx := context.Background()
	s, _ := openTemp(t)
	tick := fakeClock(s)
	var r Request
	var b RequestBlocker
	err := s.Update(ctx, func(tx *Tx) (err error) {
		if r, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: new("Explain 1.2.")}); err != nil {
			return err
		}
		if _, err = tx.AddRequestBlocker(ctx, r.Slug, NewRequestBlocker{Kind: plan.BlockerQuestion, Title: "Which?"}); err != nil {
			return err
		}
		b, err = tx.SendBackRequestBlocker(ctx, r.Slug, "B1", "Say more.")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func() string {
		var got Request
		if err := s.View(ctx, func(tx *Tx) (err error) { got, err = tx.Request(ctx, r.Slug); return err }); err != nil {
			t.Fatal(err)
		}
		return got.UpdatedAt
	}
	before := get()
	tick()
	if err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.EditComment(ctx, b.Thread[len(b.Thread)-1].ID, "Say much more.")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if after := get(); after == before {
		t.Errorf("updated_at stayed %s", after)
	}
}

// TestSeveralRequestsInWords: requests in words don't count against each other, the second to apply is checked again,
// and a request that ends or reshapes a plan still needs it to itself.
func TestSeveralRequestsInWords(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	body := "Add a task."
	var one, two Request
	check := func(tx *Tx, r *Request, title string) (err error) {
		if *r, err = tx.StartCheck(ctx, r.Slug); err != nil {
			return err
		}
		v, err := tx.PlanVersion(ctx, d.Plan.ID)
		if err != nil {
			return err
		}
		proposal, err := json.Marshal(map[string]any{"changes": []Proposed{{Op: "task", Plan: "plan-b", Title: title}}})
		if err != nil {
			return err
		}
		*r, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, Check{Proposal: proposal, Versions: map[string]string{d.Plan.ID: v}})
		return err
	}
	update := func(f func(tx *Tx) error) {
		t.Helper()
		if err := s.Update(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	update(func(tx *Tx) (err error) {
		if one, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestUpdate, Body: &body, Plans: []string{d.Plan.ID}}); err != nil {
			return err
		}
		two, err = tx.CreateRequest(ctx, NewRequest{Kind: RequestGeneral, Body: &body, Plans: []string{d.Plan.ID}})
		return err
	})
	for _, kind := range []string{RequestClose, RequestArchive} {
		err := s.Update(ctx, func(tx *Tx) error {
			_, err := tx.CreateRequest(ctx, NewRequest{Kind: kind, Plans: []string{d.Plan.ID}})
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "open request") {
			t.Errorf("%s beside requests in words: %v", kind, err)
		}
	}
	update(func(tx *Tx) error {
		if err := check(tx, &one, "First"); err != nil {
			return err
		}
		return check(tx, &two, "Second")
	})
	tick := fakeClock(s) // restarts at the fixture's time: tick, so the first change moves the plan's version
	tick()
	update(func(tx *Tx) error { _, err := tx.CarryOut(ctx, one.Slug); return err })
	err := s.Update(ctx, func(tx *Tx) error { _, err := tx.CarryOut(ctx, two.Slug); return err })
	if !errors.Is(err, ErrPlansChanged) {
		t.Fatalf("carrying out the second: %v, want ErrPlansChanged", err)
	}
	update(func(tx *Tx) error {
		if err := tx.RequeueRequest(ctx, two.Slug); err != nil {
			return err
		}
		if err := check(tx, &two, "Second"); err != nil {
			return err
		}
		_, err := tx.CarryOut(ctx, two.Slug)
		return err
	})
	var titles []string
	for _, tk := range load(t, s, "plan-b").Tasks {
		titles = append(titles, tk.Title)
	}
	if !slices.Contains(titles, "First") || !slices.Contains(titles, "Second") {
		t.Errorf("tasks are %q, want both new ones", titles)
	}
	// One that needs the plan to itself keeps requests in words out too.
	update(func(tx *Tx) error {
		_, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestClose, Plans: []string{d.Plan.ID}})
		return err
	})
	err = s.Update(ctx, func(tx *Tx) error {
		_, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestUpdate, Body: &body, Plans: []string{d.Plan.ID}})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "open request") {
		t.Errorf("update beside a close: %v", err)
	}
}

// TestReviewRequest: a review is about one plan, needs no body, and may be open beside a request in words but not beside
// another review or a close. It records an AI review of the plan, with its model, once a check asks nothing, and again
// after gad makes the changes it proposed, which don't count as changes since it.
func TestReviewRequest(t *testing.T) {
	ctx := context.Background()
	s, d, _ := blockedFixture(t)
	body := "Add a task."
	var review Request
	update := func(f func(tx *Tx) error) {
		t.Helper()
		if err := s.Update(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	reviewOf := func() (r plan.Review) {
		t.Helper()
		if err := s.View(ctx, func(tx *Tx) (err error) { r, err = tx.Review(ctx, d.Plan.ID); return err }); err != nil {
			t.Fatal(err)
		}
		return r
	}
	create := func() {
		update(func(tx *Tx) (err error) {
			action := "Review this"
			review, err = tx.CreateRequest(ctx, NewRequest{Action: &action, Plans: []string{d.Plan.ID}})
			return err
		})
	}
	check := func(c Check) {
		update(func(tx *Tx) error {
			r, err := tx.StartCheck(ctx, review.Slug)
			if err != nil {
				return err
			}
			if c.Versions == nil {
				v, err := tx.PlanVersion(ctx, d.Plan.ID)
				if err != nil {
					return err
				}
				c.Versions = map[string]string{d.Plan.ID: v}
			}
			review, err = tx.SaveCheck(ctx, r.Slug, r.UpdatedAt, c)
			return err
		})
	}
	update(func(tx *Tx) error {
		_, err := tx.CreateRequest(ctx, NewRequest{Kind: RequestUpdate, Body: &body, Plans: []string{d.Plan.ID}})
		return err
	})
	create()
	if review.Kind != RequestReview || review.Title != "Review: "+d.Plan.Title {
		t.Errorf("made %s %q, want a review titled after the plan", review.Kind, review.Title)
	}
	for _, kind := range []string{RequestReview, RequestClose} {
		err := s.Update(ctx, func(tx *Tx) error {
			_, err := tx.CreateRequest(ctx, NewRequest{Kind: kind, Plans: []string{d.Plan.ID}})
			return err
		})
		if err == nil || !strings.Contains(err.Error(), "open request") {
			t.Errorf("%s beside a review: %v", kind, err)
		}
	}
	check(Check{Model: "opus_5.5", Issues: []string{"Keep 1.3?\n\n- A: Keep it. Cost: none.\n- B: Drop it. Cost: none.\n\nRecommendation: A."}})
	if got := reviewOf(); got.AIAt != nil {
		t.Errorf("AI review while it asks you something: %+v, want none yet", got)
	}
	update(func(tx *Tx) error { _, err := tx.CancelRequest(ctx, review.Slug); return err })

	// A check that read the plan as it was before a change didn't review that change.
	create()
	check(Check{Model: "opus_5.5", Versions: map[string]string{d.Plan.ID: "2000-01-01T00:00:00Z"}})
	if got := reviewOf(); got.AIAt != nil {
		t.Errorf("AI review from a check of an older version of the plan: %+v, want none", got)
	}
	update(func(tx *Tx) error { _, err := tx.CancelRequest(ctx, review.Slug); return err })

	create()
	proposal, err := json.Marshal(map[string]any{"changes": []Proposed{{Op: "task", Plan: d.Plan.Slug, Title: "Reviewed"}}})
	if err != nil {
		t.Fatal(err)
	}
	check(Check{Model: "opus_5.5", Proposal: proposal})
	if got := reviewOf(); got.AIAt == nil || deref(got.AIModel) != "opus_5.5" {
		t.Fatalf("AI review after a check that asks nothing: %+v, want one by opus_5.5", got)
	}
	fakeClock(s)() // gad makes the changes later
	update(func(tx *Tx) error { _, err := tx.CarryOut(ctx, review.Slug); return err })
	got := reviewOf()
	if deref(got.AIModel) != "opus_5.5" || got.AIChanges != 0 {
		t.Errorf("after gad made its changes: model %q, %d changes since, want opus_5.5 and none", deref(got.AIModel), got.AIChanges)
	}
	if !slices.ContainsFunc(load(t, s, d.Plan.Slug).Tasks, func(tk plan.Task) bool { return tk.Title == "Reviewed" }) {
		t.Error("the review's task wasn't added")
	}
}

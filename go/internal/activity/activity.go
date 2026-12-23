// Package activity says in sentences what the history recorded: "Completed 2.1 Add the endpoint". It has no
// database: the caller gives it the rows as they were before and after.
package activity

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"gad/internal/plan"
	"gad/internal/store"
)

// Kind is what an entry is mostly about, for the page's filter.
type Kind string

// The kinds. An entry that did several things has the first that fits.
const (
	KindPlan   Kind = "plan"   // a plan was added, closed, archived or deleted, or got a phase
	KindAnswer Kind = "answer" // a question was asked, answered, sent back, rewritten or reviewed
	KindTask   Kind = "task"
	KindFile   Kind = "file" // a file or web page was linked to the plan, or removed
)

// Valid reports whether k is one of the kinds.
func (k Kind) Valid() bool {
	return slices.Contains([]Kind{KindPlan, KindAnswer, KindTask, KindFile}, k)
}

// Rows are the kinds of rows (store.Activity.Wrote) that an entry of this kind wrote at least one of. It's nil
// for a task's, which can be any.
func (k Kind) Rows() []string {
	switch k {
	case KindPlan:
		return []string{"plans", "phases", "links"}
	case KindAnswer:
		return []string{"questions", "comments"}
	case KindFile:
		return []string{"artifacts", "artifact_tasks"}
	}
	return nil
}

// Part is a piece of a sentence. Bold ones are what it's about.
type Part struct {
	Text string `json:"text"`
	Bold bool   `json:"bold,omitempty"`
}

// Detail is one thing that changed: a value from and to, or a text.
type Detail struct {
	Label string  `json:"label"`
	From  *string `json:"from,omitempty"`
	To    *string `json:"to,omitempty"`
	Text  string  `json:"text,omitempty"`
}

// Description is what an entry did.
type Description struct {
	Kind     Kind
	Sentence []Part
	Details  []Detail
	More     int       // details left out, past maxDetails
	Subjects []Subject // what it changed and how, most telling first
}

const (
	maxDetails = 30
	maxText    = 300 // characters of a long text that a detail shows
	maxNamed   = 3   // tasks that a sentence names; with more it counts them
	maxClauses = 3   // things that a sentence says
)

// Names finds a task of the plan by its ID, or an action for the user, also a deleted one.
type Names func(id string) (plan.Task, error)

// clause is one thing that a sentence says, such as "completed 2.1 and 2.2".
type clause struct {
	kind  Kind
	parts []Part
}

// describer collects what one entry did.
type describer struct {
	names   Names
	rows    []store.ActivityRow
	clauses []clause
	details []Detail
	// planText is whether the plan's own title, objective or name changed. It's said last, with its sections.
	planText bool
	err      error
}

// Describe says what rows, the rows that one entry changed in one plan, amount to.
func Describe(rows []store.ActivityRow, names Names) (Description, error) {
	d := &describer{names: names, rows: rows}
	added := d.plan()
	if !added {
		d.phases()
		d.answers()
		d.priorities()
		d.tasks()
		d.files()
		d.notes()
		d.blockers()
		d.links()
	}
	if d.err != nil {
		return Description{}, d.err
	}
	out := Description{Kind: KindTask, Details: d.details, Subjects: Subjects(rows)}
	if len(d.clauses) == 0 {
		d.say(KindTask, text("changed nothing that shows in the plan"))
	}
	out.Kind = d.clauses[0].kind
	out.Sentence = join(d.clauses)
	if len(out.Details) > maxDetails {
		out.More = len(out.Details) - maxDetails
		out.Details = out.Details[:maxDetails]
	}
	return out, nil
}

// Baseline is the description for the change that history starts with: the plan was there already.
func (d Description) Baseline(title string) Description {
	d.Sentence = []Part{text("Started to keep the history of "), bold(title)}
	d.Subjects = As(d.Subjects, "Recorded")
	for i := range d.Details {
		if d.Details[i].Label == "Added" {
			d.Details[i].Label = "It had"
		}
	}
	return d
}

// Undid is the description for a change that undid another, which of describes. Its own details stay: they're
// what went back.
func (d Description) Undid(of Description, undo bool) Description {
	d.Kind = of.Kind
	start := "Undid: "
	if undo {
		start = "Undid an undo: "
	}
	d.Sentence = merge(append([]Part{text(start)}, of.Sentence...))
	d.Subjects = As(d.Subjects, "Undo")
	return d
}

// join makes one sentence of the clauses, with a capital: "Completed 2.1, started 2.2 and edited 3 tasks".
func join(cs []clause) []Part {
	rest := 0 // what it leaves to the details
	if len(cs) > maxClauses {
		rest = len(cs) - maxClauses
		cs = cs[:maxClauses]
	}
	var out []Part
	for i, c := range cs {
		switch {
		case i == 0:
		case i == len(cs)-1 && rest == 0:
			out = append(out, text(" and "))
		default:
			out = append(out, text(", "))
		}
		out = append(out, c.parts...)
	}
	if rest > 0 {
		out = append(out, text(" and more"))
	}
	first, n := utf8.DecodeRuneInString(out[0].Text)
	out = slices.Clone(out)
	out[0].Text = strings.ToUpper(string(first)) + out[0].Text[n:]
	return merge(out)
}

// merge joins neighbors that are both bold, or both not.
func merge(ps []Part) []Part {
	var out []Part
	for _, p := range ps {
		if n := len(out); n > 0 && out[n-1].Bold == p.Bold {
			out[n-1].Text += p.Text
		} else if p.Text != "" {
			out = append(out, p)
		}
	}
	return out
}

func text(s string) Part { return Part{Text: s} }
func bold(s string) Part { return Part{Text: s, Bold: true} }

func count(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func (d *describer) say(k Kind, ps ...Part) { d.clauses = append(d.clauses, clause{k, ps}) }

func (d *describer) detail(label, txt string) {
	d.details = append(d.details, Detail{Label: label, Text: cut(txt)})
}

// changed adds a detail with a value before and after, and shows only where they differ when they're long.
func (d *describer) changed(label, from, to string) {
	from, to = differ(from, to)
	d.details = append(d.details, Detail{Label: label, From: &from, To: &to})
}

// task names a task by its row's ID.
func (d *describer) task(id string) plan.Task {
	t, err := d.names(id)
	if err != nil && d.err == nil {
		d.err = err
	}
	if t.Slug == "" && t.Title == "" {
		t.Title = "a task"
	}
	return t
}

// str is a column's text, "" for NULL.
func str(row map[string]any, col string) string { s, _ := row[col].(string); return s }

// priorityOf is the priority in a plan's or a blocker's row. One recorded before they had priorities is medium, as
// they all became.
func priorityOf(row map[string]any) plan.Priority {
	return cmp.Or(plan.Priority(str(row, "priority")), plan.PriorityMedium)
}

// plan handles the plan's own row. It reports whether the entry added or deleted the whole plan, which says
// everything else too.
func (d *describer) plan() bool {
	for _, r := range d.rows {
		if r.Entity != "plans" {
			continue
		}
		switch {
		case r.Before == nil:
			d.say(KindPlan, text("added the plan "), bold(str(r.After, "title")))
			d.counts("Added", func(r store.ActivityRow) bool { return r.After != nil })
			return true
		case r.After == nil:
			d.say(KindPlan, text("deleted the plan "), bold(str(r.Before, "title")))
			d.counts("Deleted", func(r store.ActivityRow) bool { return r.Before != nil })
			return true
		}
		title := bold(str(r.After, "title"))
		if from, to := str(r.Before, "status"), str(r.After, "status"); from != to {
			verb := map[string]string{
				string(plan.PlanCompleted): "closed the plan ", string(plan.PlanArchived): "archived the plan ", string(plan.PlanActive): "made the plan active again: ",
				string(plan.PlanPaused): "paused the plan ",
			}[to]
			if from == string(plan.PlanPaused) && to == string(plan.PlanActive) {
				verb = "resumed the plan "
			}
			if verb == "" {
				verb = "changed the status of the plan "
			}
			d.say(KindPlan, text(verb), title)
			d.changed("Status", from, to)
		}
		d.tags(r, title)
		if from, to := priorityOf(r.Before), priorityOf(r.After); from != to {
			d.say(KindPlan, text("set the priority of the plan "), title, text(" to "), bold(to.Label()))
			d.changed("Priority", from.Label(), to.Label())
		}
		for _, f := range [][2]string{{"title", "Title"}, {"objective", "Objective"}, {"slug", "Name"}} {
			if from, to := str(r.Before, f[0]), str(r.After, f[0]); from != to {
				d.changed("Plan "+strings.ToLower(f[1]), from, to)
				d.planText = true
			}
		}
	}
	return false
}

// tags says which tags a change to the plan's row put on and took off: "tagged the plan
// X with ui", "took the tag cli off the plan X".
func (d *describer) tags(r store.ActivityRow, title Part) {
	read := func(row map[string]any) []string {
		var tags []string
		_ = json.Unmarshal([]byte(str(row, "tags")), &tags) //nolint:errcheck // no tags, or not a list: none
		return tags
	}
	before, after := read(r.Before), read(r.After)
	on := slices.DeleteFunc(slices.Clone(after), func(t string) bool { return slices.Contains(before, t) })
	off := slices.DeleteFunc(slices.Clone(before), func(t string) bool { return slices.Contains(after, t) })
	list := strings.Join
	if len(on) > 0 {
		d.say(KindPlan, text("tagged the plan "), title, text(" with "), bold(list(on, ", ")))
	}
	if len(off) > 0 {
		noun := "the tag "
		if len(off) > 1 {
			noun = "the tags "
		}
		d.say(KindPlan, text("took "+noun), bold(list(off, ", ")), text(" off the plan "), title)
	}
	if len(on)+len(off) > 0 {
		d.changed("Tags", cmp.Or(list(before, ", "), "none"), cmp.Or(list(after, ", "), "none"))
	}
}

// counts says how many phases, tasks and so on a whole plan had.
func (d *describer) counts(label string, has func(store.ActivityRow) bool) {
	var out []string
	for _, e := range [][2]string{{"phases", "phase"}, {"tasks", "task"}, {"artifacts", "file"}, {"links", "link"}} {
		n := 0
		for _, r := range d.rows {
			if r.Entity == e[0] && has(r) {
				n++
			}
		}
		if n > 0 && e[0] == "links" {
			out = append(out, count(n, "link")+" to other plans")
		} else if n > 0 {
			out = append(out, count(n, e[1]))
		}
	}
	if len(out) > 0 {
		d.detail(label, strings.Join(out, ", "))
	}
}

func (d *describer) phases() {
	for _, r := range d.rows {
		if r.Entity != "phases" {
			continue
		}
		name := func(row map[string]any) Part { return bold("Phase " + str(row, "slug")) }
		switch {
		case r.Before == nil:
			n := 0
			for _, t := range d.rows {
				if t.Entity == "tasks" && t.Before == nil && str(t.After, "phase_id") == r.ID {
					n++
				}
			}
			ps := []Part{text("added "), name(r.After), text(" " + str(r.After, "title"))}
			if n > 0 {
				ps = append(ps, text(" with "+count(n, "task")))
			}
			d.say(KindPlan, ps...)
		case r.After == nil:
			d.say(KindPlan, text("deleted "), name(r.Before), text(" "+str(r.Before, "title")))
		default:
			if from, to := str(r.Before, "title"), str(r.After, "title"); from != to {
				d.say(KindPlan, text("renamed "), name(r.After))
				d.changed("Phase "+str(r.After, "slug"), from, to)
			}
		}
	}
}

// answers handles the questions for the user, and what was said about them.
func (d *describer) answers() {
	said := map[string]bool{} // questions that have a sentence
	var verbs []string        // in the order they were done
	did := map[string][]plan.Task{}
	say := func(verb string, q plan.Task) {
		if _, ok := did[verb]; !ok {
			verbs = append(verbs, verb)
		}
		if !slices.ContainsFunc(did[verb], func(t plan.Task) bool { return t.ID == q.ID }) {
			did[verb] = append(did[verb], q)
		}
	}
	commented := map[string]bool{} // questions that a comment says something about
	for _, r := range d.rows {
		if r.Entity == "comments" && r.After != nil {
			commented[str(r.After, "blocker_id")] = true
		}
	}
	for _, r := range d.rows {
		if r.Entity != "blockers" || str(cmpRow(r), "kind") != string(plan.BlockerQuestion) {
			continue
		}
		q := plan.Task{ID: r.ID, Slug: str(cmpRow(r), "slug"), Title: str(cmpRow(r), "title")}
		from, to := str(r.Before, "resolved_at"), str(r.After, "resolved_at")
		ans, was := str(r.After, "outcome"), str(r.Before, "outcome")
		switch {
		case r.After == nil:
			say("deleted the question ", q)
		case r.Before == nil && to != "":
			say("added the answered question ", q)
			d.detail("Answer", ans)
		case r.Before == nil:
			say("asked ", q)
		case from == "" && to != "" && strings.HasPrefix(ans, plan.MarkDropped):
			say("dropped the question ", q)
			d.detail("Why", strings.TrimSpace(strings.TrimPrefix(ans, plan.MarkDropped)))
		case from == "" && to != "":
			say("answered ", q)
			d.detail("Answer", ans)
		case to != "" && ans != was:
			say("changed the answer to ", q)
			d.changed("Answer", was, ans)
		case from != "" && to == "" && ans == "":
			say("took back the answer to ", q)
			d.detail("Answer it had", was)
		default:
			edited := false
			for _, f := range [][2]string{{"title", "title"}, {"body", "text"}, {"relevant_files", "relevant files"}} {
				if a, b := str(r.Before, f[0]), str(r.After, f[0]); a != b {
					edited = true
					d.changed(q.Slug+" "+f[1], a, b)
				}
			}
			if !edited || commented[r.ID] {
				continue
			}
			say("edited the question ", q)
		}
		said[r.ID] = true
	}
	actions := map[string]bool{} // verbs about an action
	for _, r := range d.rows {
		if r.Entity != "blockers" || str(cmpRow(r), "kind") != string(plan.BlockerAction) {
			continue
		}
		row := cmpRow(r)
		verb := ""
		from, to := str(r.Before, "resolved_at"), str(r.After, "resolved_at")
		switch {
		case r.Before == nil && to == "":
			verb = "filed for the user: "
		case r.Before == nil:
			verb = "added the resolved action "
		case r.After == nil:
			verb = "deleted the action "
		case from == "" && to != "":
			verb = "resolved "
			d.detail("Outcome", str(row, "outcome"))
		case from != "" && to == "":
			verb = "reopened "
		default:
			for _, f := range [][2]string{{"title", "title"}, {"body", "steps"}, {"relevant_files", "relevant files"}, {"outcome", "outcome"}} {
				if a, b := str(r.Before, f[0]), str(r.After, f[0]); a != b {
					verb = "edited the action "
					d.changed(str(row, "slug")+" "+f[1], a, b)
				}
			}
		}
		if verb != "" {
			actions[verb], said[r.ID] = true, true
			say(verb, plan.Task{ID: r.ID, Slug: str(row, "slug"), Title: str(row, "title")})
		}
	}
	for _, r := range d.rows {
		if r.Entity != "comments" {
			continue
		}
		row := cmpRow(r)
		on := str(row, "blocker_id")
		q := d.task(on)
		if q.Slug == "" {
			q.Title = "a blocker"
		}
		kind := plan.CommentKind(str(row, "kind"))
		if r.After == nil {
			say("deleted a comment on ", q)
			d.detail("Comment", str(row, "body"))
			continue
		}
		if kind == plan.CommentAnswer && said[on] {
			continue // its text is the answer
		}
		verb, label := "commented on ", "Comment"
		switch kind {
		case plan.CommentSendBack:
			verb, label = "sent back ", "Asked for"
		case plan.CommentRewrite:
			verb, label = "rewrote the question ", "What changed"
		case plan.CommentReview:
			verb, label = "reviewed the answer to ", "Review"
			if str(row, "verdict") == plan.VerdictConcern {
				verb = "raised a concern about the answer to "
			}
		case plan.CommentAnswer:
			verb, label = "answered a question about ", "Answer"
		case plan.CommentRaised:
			continue // the new question says it
		}
		say(verb, q)
		d.detail(label, str(row, "body"))
		said[on] = true
	}
	for _, v := range verbs {
		d.say(KindAnswer, append([]Part{text(v)}, named(did[v], map[bool]string{true: "action", false: "question"}[actions[v]])...)...)
	}
}

// priorities says which blockers of any kind got another priority.
func (d *describer) priorities() {
	for _, r := range d.rows {
		if r.Entity != "blockers" || r.Before == nil || r.After == nil {
			continue
		}
		from, to := priorityOf(r.Before), priorityOf(r.After)
		if from == to {
			continue
		}
		on, what, as := plan.Task{ID: r.ID, Title: str(r.After, "title")}, "the priority of ", KindTask
		switch kind := plan.BlockerKind(str(r.After, "kind")); {
		case kind.OnUser():
			on.Slug, as = str(r.After, "slug"), KindAnswer
		case kind == plan.BlockerTask:
			on, what = d.task(str(r.After, "watched_task_id")), "the priority of the wait on "
		}
		d.say(as, append(append([]Part{text("set " + what)}, name(on)...), text(" to "), bold(to.Label()))...)
		d.changed(strings.TrimSpace(on.Slug+" priority"), from.Label(), to.Label())
	}
}

// cmpRow is a row as it is now, or as it was when it was deleted.
func cmpRow(r store.ActivityRow) map[string]any {
	if r.After != nil {
		return r.After
	}
	return r.Before
}

// name names one task in a sentence.
func name(t plan.Task) []Part {
	if t.Slug == "" {
		return []Part{bold(t.Title)}
	}
	return []Part{bold(t.Slug), text(" " + t.Title)}
}

// named names one task with its title, a few by number, and counts more.
func named(ts []plan.Task, noun string) []Part {
	if len(ts) == 1 {
		return name(ts[0])
	}
	if len(ts) > maxNamed || slices.ContainsFunc(ts, func(t plan.Task) bool { return t.Slug == "" }) {
		return []Part{text(count(len(ts), noun))}
	}
	var out []Part
	for i, t := range ts {
		if i > 0 {
			out = append(out, text(map[bool]string{true: " and ", false: ", "}[i == len(ts)-1]))
		}
		out = append(out, bold(t.Slug))
	}
	return out
}

// taskFields are a task's texts, in the order they're shown.
var taskFields = [][2]string{
	{"title", "title"},
	{"priority", "priority"},
	{"comments", "brief comments"},
	{"design", "design"},
	{"relevant_files", "relevant files"},
	{"unknowns", "risks"},
	{"verification", "verification"},
}

func (d *describer) tasks() {
	newPhase := map[string]bool{}
	for _, r := range d.rows {
		if r.Entity == "phases" && r.Before == nil {
			newPhase[r.ID] = true
		}
	}
	did := map[string][]plan.Task{}
	for _, r := range d.rows {
		if r.Entity != "tasks" {
			continue
		}
		row := cmpRow(r)
		t := plan.Task{ID: r.ID, Slug: str(row, "slug"), Title: str(row, "title"), Kind: plan.TaskKind(str(row, "kind"))}
		todo := t.Kind == plan.KindTodo
		if todo {
			t.Slug = ""
		}
		label := strings.TrimSpace(t.Slug)
		if label == "" {
			label = "To-do"
		}
		switch {
		case r.Before == nil:
			d.detail("Added", strings.TrimSpace(t.Slug+" "+t.Title))
			switch {
			case newPhase[str(row, "phase_id")]:
			case todo:
				did["todo"] = append(did["todo"], t)
			default:
				did["added"] = append(did["added"], t)
			}
			continue
		case r.After == nil:
			d.detail("Deleted", strings.TrimSpace(t.Slug+" "+t.Title))
			did["deleted"] = append(did["deleted"], t)
			continue
		}
		from, to := plan.Status(str(r.Before, "status")), plan.Status(str(r.After, "status"))
		if from != to {
			d.changed(label+" status", string(from), string(to))
			verb := ""
			switch {
			case to == plan.StatusCompleted, to == plan.StatusSkipped, to == plan.StatusPaused:
				verb = string(to)
			case to == plan.StatusInProgress:
				verb = "started"
			case from == plan.StatusCompleted, from == plan.StatusSkipped:
				verb = "reopened"
			case from == plan.StatusInProgress:
				verb = "stopped work on"
			case from == plan.StatusPaused:
				verb = "resumed"
			} // between blocked and todo: gad does that by itself
			if verb != "" {
				did[verb] = append(did[verb], t)
			}
		}
		edited := false
		for _, f := range taskFields {
			a, b := str(r.Before, f[0]), str(r.After, f[0])
			if a == b {
				continue
			}
			d.changed(label+" "+f[1], a, b)
			edited = true
		}
		if a, b := str(r.Before, "slug"), str(r.After, "slug"); a != b && !todo {
			d.changed("Number", a, b)
			did["renumbered"] = append(did["renumbered"], t)
		}
		if edited {
			did["edited"] = append(did["edited"], t)
		}
	}
	// What else happened to a task that was finished, say, is in the details.
	did["edited"] = slices.DeleteFunc(did["edited"], func(t plan.Task) bool {
		for v, ts := range did {
			if v != "edited" && slices.ContainsFunc(ts, func(x plan.Task) bool { return x.ID == t.ID }) {
				return true
			}
		}
		return false
	})
	for _, v := range []string{
		string(plan.StatusCompleted), "started", string(plan.StatusSkipped), string(plan.StatusPaused), "reopened", "resumed", "stopped work on",
		"added", "deleted", "renumbered", "edited",
	} {
		if len(did[v]) > 0 {
			d.say(KindTask, append([]Part{text(v + " ")}, named(did[v], "task")...)...)
		}
	}
	if ts := did["todo"]; len(ts) > 0 {
		d.say(KindTask, append([]Part{text("saved for later: ")}, named(ts, "to-do")...)...)
	}
}

func (d *describer) files() {
	did := map[string][]string{}
	for _, r := range d.rows {
		if r.Entity != "artifacts" {
			continue
		}
		row := cmpRow(r)
		title := str(row, "title")
		switch {
		case r.Before == nil:
			did["added"] = append(did["added"], title)
			d.detail("Added", title+" ("+str(row, "target")+")")
		case r.After == nil:
			did["removed"] = append(did["removed"], title)
			d.detail("Removed", title+" ("+str(row, "target")+")")
		default:
			n := len(d.details)
			for _, f := range [][2]string{{"title", "title"}, {"target", "address"}, {"kind", "kind"}} {
				if a, b := str(r.Before, f[0]), str(r.After, f[0]); a != b {
					d.changed("File "+f[1], a, b)
				}
			}
			if len(d.details) > n {
				did["changed"] = append(did["changed"], title)
			}
		}
	}
	for _, v := range []string{"added", "removed", "changed"} {
		switch ts := did[v]; len(ts) {
		case 0:
		case 1:
			d.say(KindFile, text(v+" the file "), bold(ts[0]))
		default:
			d.say(KindFile, text(v+" "+count(len(ts), "file")))
		}
	}
	if len(did) > 0 {
		return
	}
	for _, r := range d.rows { // only which tasks a file is for
		if r.Entity == "artifact_tasks" && (r.Before == nil || r.After == nil) {
			d.say(KindFile, text("changed which tasks a file is for"))
			return
		}
	}
}

// noteKind is the kind of note a row of the plan's text is: a Work Log entry, one of the sections kept as one text
// (Project Background, Agent Instructions), or a note from before those were kept apart. It's "" for any other row.
func noteKind(entity string, row map[string]any) string {
	switch entity {
	case "notes":
		return str(row, "kind")
	case "work_log":
		return string(plan.NoteLog)
	case "plan_sections":
		return str(row, "field")
	}
	return ""
}

// notes handles the plan's sections. The Work Log says the most, since it's why something was done.
func (d *describer) notes() {
	var log []plan.Task
	logged, edited := false, 0
	for _, r := range d.rows {
		row := cmpRow(r)
		kind := noteKind(r.Entity, row)
		if kind == "" {
			continue
		}
		body, was := str(r.After, "body"), str(r.Before, "body")
		if r.Before != nil && r.After != nil && body == was && str(r.Before, "title") == str(r.After, "title") {
			continue // moved
		}
		if kind == string(plan.NoteLog) {
			if r.After == nil || body == "" && r.Before == nil {
				if r.After == nil {
					d.detail("Work Log, removed", was)
					edited++
				}
				continue
			}
			d.detail(strings.TrimSpace("Work Log "+d.slugOf(str(row, "task_id"))), strings.TrimSpace(strings.TrimPrefix(body, was)))
			logged = true
			if id := str(row, "task_id"); id != "" {
				if t := d.task(id); !slices.ContainsFunc(log, func(x plan.Task) bool { return x.ID == t.ID }) {
					log = append(log, t)
				}
			}
			continue
		}
		if kind == string(plan.NoteBreakdown) && str(row, "task_id") != "" && body == "" && was == "" {
			continue // a task's heading, which comes and goes with the task
		}
		edited++
		switch section := sectionName(kind); {
		case r.Before == nil:
			d.detail(section+", added", body)
		case r.After == nil:
			d.detail(section+", removed", was)
		default:
			d.changed(section, was, body)
		}
	}
	if logged && len(d.clauses) == 0 {
		if len(log) > 0 {
			d.say(KindTask, append([]Part{text("wrote in the Work Log about ")}, named(log, "task")...)...)
		} else {
			d.say(KindTask, text("wrote in the Work Log"))
		}
	}
	if edited > 0 || d.planText {
		d.say(KindTask, text("edited the plan's text"))
	}
}

func (d *describer) slugOf(id string) string {
	if id == "" {
		return ""
	}
	return d.task(id).Slug
}

// sectionName is a section's heading in the plan's markdown.
func sectionName(kind string) string {
	switch plan.NoteKind(kind) {
	case plan.NoteBackground:
		return "Project Background"
	case plan.NoteBreakdown:
		return "Task Breakdown"
	case plan.NoteWorkflow:
		return "Task Update Workflow"
	case plan.NoteInstructions:
		return "Agent Instructions"
	case plan.NoteAdditional:
		return "Additional Notes"
	case plan.NoteTodos:
		return "Future to-dos"
	}
	return "Text"
}

func (d *describer) blockers() {
	var ts []plan.Task
	ext := map[string][]plan.Task{} // external blockers resolved or reopened, by verb
	for _, r := range d.rows {
		row := cmpRow(r)
		if r.Entity == "blocker_waits" {
			t, on := d.task(str(row, "task_id")+str(row, "waiting_blocker_id")), d.slugOf(str(row, "blocker_id"))
			if on == "" {
				on = "something in another plan"
			}
			verb := " waits on"
			if r.After == nil {
				verb = " no longer waits on"
			}
			d.detail(t.Slug+verb, on)
			if !slices.ContainsFunc(ts, func(x plan.Task) bool { return x.ID == t.ID }) {
				ts = append(ts, t)
			}
			continue
		}
		// An external blocker: the waits on it say who waits, and here only its resolving is said.
		if r.Entity != "blockers" || plan.BlockerKind(str(row, "kind")) != plan.BlockerExternal || r.Before == nil || r.After == nil {
			continue
		}
		on := str(row, "title")
		b := plan.Task{ID: r.ID, Title: on}
		switch {
		case str(r.Before, "resolved_at") == "" && str(r.After, "resolved_at") != "":
			d.detail("Resolved", strings.TrimSuffix(on+": "+str(r.After, "outcome"), ": "))
			ext["resolved"] = append(ext["resolved"], b)
		case str(r.Before, "resolved_at") != "" && str(r.After, "resolved_at") == "":
			d.detail("Open again", on)
			ext["reopened"] = append(ext["reopened"], b)
		}
	}
	if len(ts) > 0 && len(d.clauses) == 0 {
		d.say(KindTask, append([]Part{text("changed what ")}, append(named(ts, "task"), text(map[bool]string{true: " waits on", false: " wait on"}[len(ts) == 1]))...)...)
	}
	// What the tasks that wait on it do then, between blocked and todo, gad does by itself, so that isn't said.
	for _, v := range []string{"resolved", "reopened"} {
		if bs := ext[v]; len(bs) > 0 {
			d.say(KindTask, append([]Part{text(v + map[bool]string{true: " the blocker ", false: " "}[len(bs) == 1])}, named(bs, "blocker")...)...)
		}
	}
}

func (d *describer) links() {
	for _, r := range d.rows {
		if r.Entity == "links" {
			if len(d.clauses) == 0 {
				d.say(KindPlan, text("changed the plan's links to other plans"))
			}
			return
		}
	}
}

// cut shortens a text to maxText characters.
func cut(s string) string {
	r := []rune(s)
	if len(r) <= maxText {
		return s
	}
	return strings.TrimSpace(string(r[:maxText])) + "…"
}

// differ shortens two versions of a text to where they differ, with a few words around it.
func differ(a, b string) (from, to string) {
	x, y := []rune(a), []rune(b)
	if len(x) <= maxText && len(y) <= maxText {
		return a, b
	}
	pre := 0
	for pre < len(x) && pre < len(y) && x[pre] == y[pre] {
		pre++
	}
	end := 0
	for end < len(x)-pre && end < len(y)-pre && x[len(x)-1-end] == y[len(y)-1-end] {
		end++
	}
	const around = 40
	start, tail := max(0, pre-around), max(0, end-around)
	part := func(r []rune) string {
		s := cut(string(r[start : len(r)-tail]))
		if start > 0 {
			s = "…" + s
		}
		if tail > 0 && !strings.HasSuffix(s, "…") {
			s += "…"
		}
		return s
	}
	return part(x), part(y)
}

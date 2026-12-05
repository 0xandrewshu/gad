package plan

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Questions for the user used to be rows of the Task List: tasks of kind decision, "**Decision:** <question>" in the
// markdown. They are blockers now. Migration
// 00010 converted the stored ones, and this does the same to a file that was written before.

// KindDecision is a question in a document from before questions were blockers. No stored task has it.
const KindDecision TaskKind = "decision"

// NoDecisions says where a question goes now.
const NoDecisions = "a question for the user is a blocker, not a task: gad blockers create with kind user_question"

// DecisionLabel started a question's Task cell in the markdown.
const DecisionLabel = "**Decision:**"

// asksRe is what makes an old decision without a question mark a question: options to pick from.
var asksRe = regexp.MustCompile(`(?m)^- (\*\*)?(A|Approve|Request changes)(\*\*)?:`)

// ConvertDecisions turns the document's decisions into questions, or into actions when there's nothing to answer. Each
// keeps its ID and number.
func (d *Document) ConvertDecisions() {
	old := map[string]Task{}
	for _, t := range d.Tasks {
		if t.Kind == KindDecision {
			old[t.ID] = t
		}
	}
	if len(old) == 0 {
		return
	}
	isOld := func(id NullID) bool { _, ok := old[string(id)]; return ok }
	more := map[string]string{} // what else a question waits on, for its text

	waits := []Wait{}
	for _, w := range d.Waits {
		if isOld(w.TaskID) {
			w.TaskID, w.BlockerID = "", w.TaskID
		}
		if isOld(w.BlockingTaskID) {
			w.BlockingTaskID, w.BlockingBlockerID = "", w.BlockingTaskID
		}
		waits = append(waits, w)
	}
	blockers := []Blocker{}
	for _, b := range d.Blockers {
		switch {
		case b.Kind == BlockerTask && (isOld(b.TaskID) || isOld(b.BlockingTaskID)):
			// One that was resolved by hand no longer waits, and a wait has no state of its own.
			if t, here := d.task(b.BlockingTaskID); b.ResolvedAt != nil && (!here || !t.Status.Done()) {
				continue
			}
			w := Wait{ID: b.ID, PlanID: b.PlanID, TaskID: b.TaskID, BlockingTaskID: b.BlockingTaskID, BlockingRef: b.BlockingTaskRef}
			if b.BlockingTaskStatus != nil {
				open := !b.BlockingTaskStatus.Done()
				w.BlockingOpen = &open
			}
			if isOld(b.TaskID) {
				w.TaskID, w.BlockerID = "", b.TaskID
			}
			if isOld(b.BlockingTaskID) {
				w.BlockingTaskID, w.BlockingBlockerID = "", b.BlockingTaskID
			}
			waits = append(waits, w)
		case isOld(b.TaskID): // a day, or something outside the plan
			if b.ResolvedAt == nil {
				on := b.Title
				if b.NotBefore != nil {
					on = *b.NotBefore
				}
				more[string(b.TaskID)] += "\n\nWaits for: " + on
			}
		default:
			blockers = append(blockers, b)
		}
	}
	d.Waits = waits

	day := time.Now().UTC().Format("2006-01-02") + "T00:00:00Z" // the file doesn't say when
	d.Tasks = slices.DeleteFunc(d.Tasks, func(t Task) bool {
		if t.Kind != KindDecision {
			return false
		}
		b := Blocker{ID: t.ID, PlanID: t.PlanID, Slug: t.Slug, Title: t.Title, Kind: BlockerAction}
		body, said := deref(t.Design), strings.TrimSpace(deref(t.Comments))
		sentBack := strings.HasPrefix(said, MarkClarify) || strings.HasPrefix(said, MarkChanges)
		if strings.HasSuffix(t.Title, "?") || asksRe.MatchString(body) || sentBack {
			b.Kind = BlockerQuestion
		}
		for _, f := range []*string{t.Unknowns, t.Verification} {
			if f != nil {
				body += "\n\n" + *f
			}
		}
		switch {
		case t.Status == StatusSkipped:
			said = strings.TrimSpace(MarkDropped + " " + said)
			b.Outcome, b.ResolvedAt = &said, &day
		case t.Status == StatusCompleted:
			b.ResolvedAt = &day
			if said != "" {
				b.Outcome = &said
			}
		case sentBack:
			b.Outcome = &said
		case said != "":
			body += "\n\n" + said
		}
		if body = strings.Trim(body+more[t.ID], "\n"); body != "" {
			b.Body = &body
		}
		files := deref(t.RelevantFiles)
		var tied []Artifact
		for i := range d.Artifacts {
			a := &d.Artifacts[i]
			if slices.Contains(a.TaskIDs, t.ID) {
				a.TaskIDs = slices.DeleteFunc(slices.Clone(a.TaskIDs), func(id string) bool { return id == t.ID })
				tied = append(tied, *a)
			}
		}
		slices.SortFunc(tied, func(a, b Artifact) int { return strings.Compare(a.Target, b.Target) })
		for _, a := range tied {
			if !strings.Contains(deref(t.RelevantFiles), a.Target) {
				files += "\n- [" + a.Title + "](" + a.Target + ")"
			}
		}
		if files = strings.Trim(files, "\n"); files != "" {
			b.RelevantFiles = &files
		}
		blockers = append(blockers, b)
		return true
	})
	d.Blockers = blockers
	d.Notes = slices.DeleteFunc(d.Notes, func(n Note) bool { return isOld(n.TaskID) && n.Kind == NoteBreakdown && n.Body == "" })
	for i := range d.Notes {
		if isOld(d.Notes[i].TaskID) {
			d.Notes[i].TaskID = "" // a Work Log entry stays, under its title
		}
	}
	d.Links = slices.DeleteFunc(d.Links, func(l Link) bool { return isOld(l.FromTaskID) })
	for i := range d.Links {
		if l := &d.Links[i]; isOld(l.ToTaskID) {
			ref := old[string(l.ToTaskID)].Slug
			l.Orphan, l.ToRef, l.ToPlanID, l.ToTaskID = true, &ref, "", ""
		}
	}
}

func (d Document) task(id NullID) (Task, bool) {
	for _, t := range d.Tasks {
		if t.ID == string(id) {
			return t, true
		}
	}
	return Task{}, false
}

var oldDecisionKind = regexp.MustCompile(`"kind"\s*:\s*"decision"`)

// oldDecisions is ConvertDecisions on a document's JSON. Data it can't read is returned as it is, for the caller to
// report.
func oldDecisions(data []byte) []byte {
	if !oldDecisionKind.Match(data) {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var d Document
	if dec.Decode(&d) != nil {
		return data
	}
	d.ConvertDecisions()
	var out bytes.Buffer
	if Encode(&out, d) != nil {
		return data
	}
	return out.Bytes()
}

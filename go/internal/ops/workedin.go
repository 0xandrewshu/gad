package ops

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"gad/internal/plan"
	"gad/internal/store"
)

// workedInInput is the worked_in that tasks update records: where the task was worked when gad didn't see it.
type workedInInput struct {
	Machine   string  `json:"machine"`
	Repo      *string `json:"repo"`
	Directory string  `json:"directory"`
	Branch    *string `json:"branch"`
	At        string  `json:"at"`
}

const workedInShape = `{"machine", "directory", "branch", "at"} records where it was worked, and null clears that`

// workedInItem reads an update item's worked_in. As tasks get prints it, unchanged, it says nothing, so that get's
// output still goes back in; null clears a recorded one; {"machine", "directory", …} records one. A task has one only
// once it's in progress or completed, and a todo never.
// printedShape reports whether raw is a worked_in as get prints it, not one to record: its machine is an object, or
// it has session, commit or recorded.
func printedShape(raw json.RawMessage) bool {
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	for _, k := range []string{"session", "commit", "recorded"} {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return bytes.HasPrefix(bytes.TrimSpace(m["machine"]), []byte("{"))
}

func (b *TaskBatch) workedInItem(obj Object, t plan.Task, st store.Stamps) error {
	raw, ok := obj["worked_in"]
	if !ok || samePrinted(raw, st.WorkedIn) {
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if st.WorkedIn != nil && st.WorkedIn.Recorded {
			b.workedIn[t.ID] = nil
		}
		return nil
	}
	if printedShape(raw) { // get's output, changed: what gad works out isn't set this way
		if err := obj.ReadOnly(map[string]*plan.WorkedIn{"worked_in": st.WorkedIn}, "worked_in"); err != nil {
			return fmt.Errorf("%w; %s", err, workedInShape)
		}
		return nil
	}
	var in workedInInput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return errors.New("worked_in: " + workedInShape + ": " + strings.TrimPrefix(err.Error(), "json: "))
	}
	switch {
	case in.Machine == "":
		return errors.New("worked_in.machine: required, a machine's slug or ID (gad machines list)")
	case in.Directory == "":
		return errors.New("worked_in.directory: required, the checkout's directory, home written as ~")
	case t.Kind == plan.KindTodo:
		return errors.New("worked_in: a to-do isn't worked in a checkout")
	case t.Status != plan.StatusCompleted && t.Status != plan.StatusInProgress:
		return errors.New("worked_in: only a task in progress or completed was worked somewhere")
	}
	r := &store.WorkedInRecord{Machine: in.Machine, Directory: in.Directory, Branch: in.Branch, At: in.At}
	if in.Repo != nil {
		r.Repo = *in.Repo
	} else {
		p, err := b.tx.PlanOrigin(b.ctx, t.PlanID)
		if err != nil {
			return err
		}
		if p.Repo == nil || *p.Repo == "" {
			return errors.New("worked_in.repo: the plan has no repo, so give the checkout's")
		}
		r.Repo = *p.Repo
	}
	b.workedIn[t.ID] = r
	return nil
}

// samePrinted reports whether raw is the worked_in that tasks get prints for the task now.
func samePrinted(raw json.RawMessage, now *plan.WorkedIn) bool {
	printed, err := json.Marshal(now)
	if err != nil {
		return false
	}
	var a, b any
	return json.Unmarshal(raw, &a) == nil && json.Unmarshal(printed, &b) == nil && reflect.DeepEqual(a, b)
}

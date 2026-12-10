package store

import (
	"errors"
	"fmt"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
)

// The edit change of a request: it rewords text a plan already has. Unlike gad plans replace, which splices the plan's
// markdown, it reaches only the fields that hold words, so it can't change a status, delete a row or answer a blocker.

// textField is a field an edit may reword.
type textField struct {
	name     string
	get      func() string
	set      func(string)
	oneLine  bool // a title, or a cell of the Task List
	required bool
	// breakdown is a field of the task's entry in the Task Breakdown, where a bold label or a heading would be read as
	// something else (mdplan.CheckField).
	breakdown bool
}

func required(name string, s *string) textField {
	return textField{name: name, get: func() string { return *s }, set: func(v string) { *s = v }, oneLine: true, required: true}
}

// optional is a field that's nil, never "", when it's empty.
func optional(name string, s **string, oneLine bool) textField {
	return textField{name: name, get: func() string { return deref(*s) }, set: func(v string) {
		*s = nil
		if strings.TrimSpace(v) != "" {
			*s = &v
		}
	}, oneLine: oneLine}
}

func breakdown(name string, s **string) textField {
	f := optional(name, s, false)
	f.breakdown = true
	return f
}

func taskFields(t *plan.Task) []textField {
	return []textField{
		required("title", &t.Title), optional("brief comments", &t.Comments, true), breakdown("design", &t.Design),
		breakdown("relevant files", &t.RelevantFiles), breakdown("unknowns", &t.Unknowns), breakdown("verification", &t.Verification),
	}
}

// planFields are the plan's own words: its title and objective, its phases' titles, and its sections.
func planFields(d *plan.Document) []textField {
	out := []textField{required("title", &d.Plan.Title), optional("objective", &d.Plan.Objective, false)}
	for i := range d.Phases {
		out = append(out, required("phase "+d.Phases[i].Slug+"'s title", &d.Phases[i].Title))
	}
	for i := range d.Notes {
		n := &d.Notes[i]
		name := "a section"
		if n.Title != "" {
			name = "the section " + n.Title
			out = append(out, required(name+"'s title", &n.Title))
		}
		out = append(out, textField{name: name, get: func() string { return n.Body }, set: func(v string) { n.Body = v }})
	}
	return out
}

// edit puts p.New in the place of p.Old in a task's text (p.Task), or the plan's own (p.Plan). p.Old has to be there
// exactly once: the agent read the plan at the version being changed, so text that isn't there was misquoted.
func (c *carry) edit(p Proposed) (string, error) {
	var where string
	var fields []textField
	if p.Task != "" {
		d, t, err := c.task(p.Task, true)
		if err != nil {
			return "", err
		}
		where, fields = d.Plan.Slug+":"+t.Slug, taskFields(t)
	} else {
		d, err := c.doc(p.Plan, true)
		if err != nil {
			return "", err
		}
		where, fields = d.Plan.Slug, planFields(d)
	}
	switch {
	case strings.TrimSpace(p.Old) == "":
		return "", errors.New("an edit needs old, the text that's there")
	case p.Old == p.New:
		return "", errors.New("an edit's old and new are the same")
	case strings.Contains(p.New, "<!-- gad:"):
		return "", errors.New("an edit can't write an ID comment")
	}
	var found []textField
	for _, f := range fields {
		for range strings.Count(f.get(), p.Old) {
			found = append(found, f)
		}
	}
	switch {
	case len(found) == 0:
		return "", fmt.Errorf("%s doesn't have the text %q", where, p.Old)
	case len(found) > 1:
		return "", fmt.Errorf("%s has the text %q %d times: quote more of the text around the one to change", where, p.Old, len(found))
	}
	f := found[0]
	v := strings.Replace(f.get(), p.Old, p.New, 1)
	switch {
	case f.required && strings.TrimSpace(v) == "":
		return "", fmt.Errorf("%s: %s can't be empty", where, f.name)
	case f.oneLine && strings.ContainsAny(v, "\n\r"):
		return "", fmt.Errorf("%s: %s is one line", where, f.name)
	}
	if f.breakdown {
		if err := mdplan.CheckField(v); err != nil {
			return "", fmt.Errorf("%s: %s: %w", where, f.name, err)
		}
	}
	f.set(v)
	return fmt.Sprintf("%s: changed %s: %s → %s", where, f.name, quoted(p.Old), quoted(p.New)), nil
}

// quoted is s on one line, cut to a length a step can hold.
func quoted(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return "“" + s + "”"
}

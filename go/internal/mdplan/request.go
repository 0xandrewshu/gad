package mdplan

import (
	"errors"
	"fmt"
	"strings"

	"gad/internal/plan"
)

// What the user can ask for about a blocker outside the plan (PageRequest). OptionReset takes it back.
const OptionCheck = "check" // find out now whether it has happened

// PageRequest is a task that asks an agent to do something about a blocker. The page makes it, and it's an
// ordinary task from then on: `gad tasks next` offers it like any other.
type PageRequest struct {
	Task      string      `json:"task"`       // its number
	UpdatedAt string      `json:"updated_at"` // the task's
	Status    plan.Status `json:"status"`
	Option    string      `json:"option"` // OptionCheck, OptionClarify or OptionNew
	Note      string      `json:"note"`
}

// requestTitles start a request's title, and the blocker's text ends it. That's what ties the two, so a
// request that an agent renames is only a task.
var requestTitles = []struct{ option, title string }{
	{OptionCheck, "Check now: "}, {OptionClarify, "Clarify: "}, {OptionNew, "New option: "},
}

// The note is the last paragraph of a request's Design.
const userWrote = "\n\nThe user wrote: "

// requestFor is the newest request about what a blocker waits for, with one that's still open first, or nil.
// updated is NewPage's.
func requestFor(doc plan.Document, stamps map[string]plan.Stamp, text string) *PageRequest {
	var found *PageRequest
	for _, t := range doc.Tasks {
		if t.Kind.Or() != plan.KindTask || t.Status == plan.StatusSkipped {
			continue
		}
		for _, r := range requestTitles {
			if t.Title != r.title+text || (found != nil && found.Status != plan.StatusCompleted && t.Status == plan.StatusCompleted) {
				continue
			}
			found = &PageRequest{Task: t.Slug, UpdatedAt: stamps[t.ID].UpdatedAt, Status: t.Status, Option: r.option}
			if t.Design != nil {
				if i := strings.LastIndex(*t.Design, userWrote); i >= 0 {
					found.Note = (*t.Design)[i+len(userWrote):]
				}
			}
		}
	}
	return found
}

// RequestTask is the title and Design of the task that asks an agent for option. held are the tasks that
// wait for text, as "2.1 (add the table)".
func RequestTask(slug, text, option, note string, held []string) (title, design string, err error) {
	note = strings.Join(strings.Fields(note), " ")
	where := fmt.Sprintf("It holds up %s, and `gad blockers list %s --open` has its ID.", strings.Join(held, ", "), slug)
	switch option {
	case OptionCheck:
		design = fmt.Sprintf("The user asked for this from the plan's page. Find out whether this has happened: %s. %s\n\n"+
			"If it has, resolve the blocker, with how you know as its outcome. If it hasn't, leave it open, and say in the "+
			"Work Log what's still missing. Either way, this task is then done.", text, where)
	case OptionClarify:
		design = fmt.Sprintf("The user asked for this from the plan's page: it isn't clear to them what this blocker is. "+
			"Its text is: %s. %s\n\nExplain in the Work Log, for someone who hasn't seen the code, what it waits for, who does "+
			"that, how to tell that it has happened, and why the work can't go on without it. Reword the blocker "+
			"to match. Don't resolve it, unless it turns out to hold nothing up.", text, where)
	case OptionNew:
		if note == "" {
			return "", "", errors.New("describe your option")
		}
		design = fmt.Sprintf("The user asked for this from the plan's page: they want something else than to wait for this: %s. %s\n\n"+
			"Change the plan to do what they wrote below, and resolve the blocker if nothing waits for it any more, with their "+
			"choice as its outcome. If what they wrote leaves a choice open, file that as a decision.", text, where)
	default:
		return "", "", fmt.Errorf("there's no option %q", option)
	}
	if note != "" {
		design += userWrote + note
	}
	for _, r := range requestTitles {
		if r.option == option {
			title = r.title + text
		}
	}
	return title, design, nil
}

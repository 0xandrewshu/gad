package config

import (
	"fmt"
	"slices"
	"strings"
)

// The models that gad's own agents run as.

// Agents is what the agents that gad starts on this machine run as, and how many at a time.
type Agents struct {
	Parallel int   // how many work at a time
	Author   Model // writes replies, rewrites and questions
	Reviewer Model // checks what the author wrote; no Name, no check
}

// Model is a Claude model and its effort, as claude's --model and --effort take them. Empty is Claude Code's default.
type Model struct {
	Name, Effort string
}

// DefaultAgents is without any of the settings: a mid-tier model, so that a first run does not spend the top one.
var DefaultAgents = Agents{
	Parallel: 2, // they use up the user's Claude plan, and any program on this machine can start one
	Author:   Model{Name: "claude-sonnet-5-5", Effort: "high"},
	Reviewer: Model{Name: "claude-sonnet-5-5", Effort: "high"},
}

// Efforts are the values of claude's --effort, lowest first. Claude Code only warns about another one, and then uses
// its default, so gad has to refuse it.
var Efforts = []string{"low", "medium", "high", "xhigh", "max"}

const maxParallel = 20

// readAgents overlays what the global config sets.
func (r *Resolved) readAgents(t agentsTable) error {
	if t.Parallel != nil {
		if *t.Parallel < 1 || *t.Parallel > maxParallel {
			return fmt.Errorf("%s: must be 1 to %d, not %d (serve.agents = false runs none)", KeyParallel, maxParallel, *t.Parallel)
		}
		r.Agents.Parallel, r.Sources[KeyParallel] = *t.Parallel, SourceGlobal
	}
	for _, m := range []struct {
		set               modelTable
		to                *Model
		keyName, keyLevel string
	}{
		{t.Author, &r.Agents.Author, KeyAuthorModel, KeyAuthorEffort},
		{t.Reviewer, &r.Agents.Reviewer, KeyReviewModel, KeyReviewEffort},
	} {
		if m.set.Model != nil {
			if strings.HasPrefix(*m.set.Model, "-") || strings.ContainsAny(*m.set.Model, " \t\n") {
				return fmt.Errorf("%s: %q isn't a model: want a name such as %s", m.keyName, *m.set.Model, DefaultAgents.Author.Name)
			}
			m.to.Name, r.Sources[m.keyName] = *m.set.Model, SourceGlobal
		}
		if m.set.Effort != nil {
			if *m.set.Effort != "" && !slices.Contains(Efforts, *m.set.Effort) {
				return fmt.Errorf("%s: %q is not one of %s", m.keyLevel, *m.set.Effort, strings.Join(Efforts, ", "))
			}
			m.to.Effort, r.Sources[m.keyLevel] = *m.set.Effort, SourceGlobal
		}
	}
	return nil
}

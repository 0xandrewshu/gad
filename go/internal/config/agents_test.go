package config

import (
	"strings"
	"testing"
)

// TestAgents: the models, efforts and number of agents come from the global config, and only from there.
func TestAgents(t *testing.T) {
	home, _, repo := layout(t, "", "")
	r, err := Load(env(map[string]string{"HOME": home}), repo)
	if err != nil {
		t.Fatal(err)
	}
	want(t, r.Agents, DefaultAgents)
	want(t, r.Sources[KeyAuthorModel], SourceDefault)

	home, _, repo = layout(t, trust+"[agents]\nparallel = 3\n[agents.author]\nmodel = \"claude-sonnet-5-5\"\n[agents.reviewer]\nmodel = \"\"\neffort = \"xhigh\"\n", "")
	if r, err = Load(env(map[string]string{"HOME": home}), repo); err != nil {
		t.Fatal(err)
	}
	want(t, r.Agents, Agents{Parallel: 3, Author: Model{"claude-sonnet-5-5", "high"}, Reviewer: Model{"", "xhigh"}})
	for key, v := range map[string]any{
		KeyParallel: 3, KeyAuthorModel: "claude-sonnet-5-5", KeyAuthorEffort: "high", KeyReviewModel: "", KeyReviewEffort: "xhigh",
	} {
		want(t, r.Values[key], v)
		source := SourceGlobal
		if key == KeyAuthorEffort {
			source = SourceDefault
		}
		want(t, r.Sources[key], source)
	}

	for _, tc := range []struct{ name, global, repo, want string }{
		{"no agents", "[agents]\nparallel = 0\n", "", "agents.parallel: must be 1 to 20, not 0"},
		{"too many", "[agents]\nparallel = 21\n", "", "agents.parallel: must be 1 to 20, not 21"},
		// Claude Code only warns about one, and uses its default effort.
		{"unknown effort", "[agents.reviewer]\neffort = \"higher\"\n", "", `agents.reviewer.effort: "higher" is not one of low, medium, high, xhigh, max`},
		{"a flag as a model", "[agents.author]\nmodel = \"--verbose\"\n", "", "agents.author.model: \"--verbose\" isn't a model"},
		{"a trusted repo's number", trust, "[agents]\nparallel = 5\n", "read from the global config only"},
		{"a trusted repo's model", trust, "[agents.author]\nmodel = \"claude-opus-5-5\"\n", "read from the global config only"},
		{"an untrusted repo's effort", "", "[agents.reviewer]\neffort = \"max\"\n", "a repo doesn't decide which model runs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, _, repo := layout(t, tc.global, tc.repo)
			if _, err := Load(env(map[string]string{"HOME": home}), repo); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

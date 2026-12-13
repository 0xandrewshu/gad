package api

import "testing"

// TestLaterFailure: of a server run's failure and a client machine's, the later attempt's is the one the page shows.
func TestLaterFailure(t *testing.T) {
	old := PageRun{Task: "B1", State: "failed", StartedAt: "2026-12-09T01:00:00Z", Detail: "not logged in", Machine: thisServer}
	later := PageRun{Task: "B1", State: "failed", Detail: "studio stopped answering.", Machine: "studio", sent: "2026-12-09T02:00:00Z"}
	earlier := later
	earlier.sent = "2026-12-09T00:30:00Z"
	live := PageRun{Task: "B1", State: "running", StartedAt: "2026-12-09T03:00:00Z", Machine: thisServer}
	for _, c := range []struct {
		name  string
		local PageRun
		job   PageRun
		want  string
	}{
		{"a resend to a machine after a server failure", old, later, "studio"},
		{"a machine's failure before a later server failure", old, earlier, thisServer},
		{"a server run in progress after a machine's failure", live, later, thisServer},
	} {
		e := elsewhere{used: true, runs: []PageRun{c.job}}
		got := e.on(nil, PageAgent{Runs: []PageRun{c.local}}).Runs
		if len(got) != 1 || got[0].Machine != c.want {
			t.Errorf("%s: %+v, want the run on %s", c.name, got, c.want)
		}
	}
}

package release

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestState(t *testing.T) {
	dir := t.TempDir()
	if got := LoadState(dir); got != (State{}) {
		t.Errorf("with no file: %+v", got)
	}
	s := State{CheckedAt: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC), Latest: "v0.3.0", Error: "x", Held: "v0.2.9"}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(dir); got != s {
		t.Errorf("saved %+v, loaded %+v", s, got)
	}
	if err := os.WriteFile(filepath.Join(dir, stateFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadState(dir); got != (State{}) {
		t.Errorf("with a broken file: %+v", got)
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	for _, tc := range []struct {
		name  string
		state State
		every time.Duration
		want  bool
	}{
		{"never checked", State{}, 24 * time.Hour, true},
		{"just checked", State{CheckedAt: ago(time.Minute), Latest: "v0.2.0"}, 24 * time.Hour, false},
		{"a day ago", State{CheckedAt: ago(24 * time.Hour), Latest: "v0.2.0"}, 24 * time.Hour, true},
		{"in the future", State{CheckedAt: ago(-time.Minute), Latest: "v0.2.0"}, 24 * time.Hour, true},
		{"just failed", State{CheckedAt: ago(59 * time.Minute), Latest: "v0.3.0", Error: "x"}, 24 * time.Hour, false},
		{"failed an hour ago", State{CheckedAt: ago(time.Hour), Error: "x"}, 24 * time.Hour, true},
		{"a newer one is known", State{CheckedAt: ago(time.Minute), Latest: "v0.3.0"}, 24 * time.Hour, true},
		{"it's held", State{CheckedAt: ago(time.Minute), Latest: "v0.3.0", Held: "v0.3.0"}, 24 * time.Hour, false},
		{"newer than the held one", State{CheckedAt: ago(time.Minute), Latest: "v0.3.1", Held: "v0.3.0"}, 24 * time.Hour, true},
	} {
		if got := tc.state.Due(now, tc.every, Version{0, 2, 0}); got != tc.want {
			t.Errorf("%s: due %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNotice(t *testing.T) {
	dir := t.TempDir()
	if err := LeaveNotice(dir, "updated"); err != nil {
		t.Fatal(err)
	}
	if a, b := TakeNotice(dir), TakeNotice(dir); a != "updated" || b != "" {
		t.Errorf("took %q, then %q", a, b)
	}
}

// TestWantsPrerelease: a private prerelease moves to the public release of its own version or a later one, which
// Latest returns, and never back to an earlier one. Latest never returns a prerelease, so a private build can't
// update onto another private build.
func TestWantsPrerelease(t *testing.T) {
	for _, tc := range []struct {
		current, latest string
		want            bool
	}{
		{"v0.22.0-dev.1", "v0.22.0", true},  // the release it was tried for
		{"v0.22.0-rc.2", "v0.23.0", true},   // a later one
		{"v0.23.0-dev.1", "v0.22.0", false}, // ahead of the public repo: stays
		{"v0.22.0-rc.1", "v0.21.0", false},
	} {
		current, _ := ParseVersion(tc.current)
		latest, _ := ParseVersion(tc.latest)
		if got := (State{}).Wants(latest, current); got != tc.want {
			t.Errorf("%s with %s the latest: Wants = %v, want %v", tc.current, tc.latest, got, tc.want)
		}
	}
}

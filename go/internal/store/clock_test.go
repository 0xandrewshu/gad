package store

import (
	"testing"
	"time"
)

// TestClockSetBack: what's saved later has a later time, also when the clock is set back a little. A clock that was
// wrong by more is believed once it's set right.
func TestClockSetBack(t *testing.T) {
	at := time.Date(2026, 12, 12, 21, 6, 50, 0, time.UTC)
	s := &Store{clock: func() time.Time { return at }}
	first := s.now()
	at = at.Add(-110 * time.Millisecond)
	second, third := s.now(), s.now()
	if second <= first || third <= second {
		t.Errorf("%s, then %s, then %s", first, second, third)
	}
	at = at.Add(time.Second)
	if got := s.now(); got != at.Format(timeFormat) {
		t.Errorf("%s once the clock has caught up at %s", got, at)
	}
	at = at.Add(-time.Hour)
	if got := s.now(); got != at.Format(timeFormat) {
		t.Errorf("%s with the clock set to %s", got, at)
	}
}

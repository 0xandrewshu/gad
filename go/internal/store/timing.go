package store

import (
	"runtime"
	"strings"
	"time"
)

// SlowWrite is how long a write transaction waits for the database's write lock, or holds it, before SetSlow is told.
// Other writers give up after busy_timeout (DSN), so one that holds it this long is on its way to failing theirs.
const SlowWrite = time.Second

// WriteTiming is how long a write transaction waited for the database's write lock and then held it. Only one
// transaction, of all the gads on the database, holds it at a time.
type WriteTiming struct {
	Waited time.Duration
	Held   time.Duration // 0 when it never got the lock
	Caller string        // the function that started the transaction: "gad/api.(*Agents).check"
	By     Change        // who it was recorded as
	Err    error         // why it failed; nil when it was committed
}

// SetSlow sets what's told of each write transaction that waits or holds the lock for SlowWrite or longer.
func (s *Store) SetSlow(fn func(WriteTiming)) { s.slow = fn }

// timeWrite starts timing a write transaction. locked is called once it has the lock, free when it has given it back while
// there's more to do, and done when it has ended.
func (s *Store) timeWrite() (locked, free func(), done func(by Change, err error)) {
	if s.slow == nil {
		return func() {}, func() {}, func(Change, error) {}
	}
	limit := s.slowAfter
	if limit == 0 {
		limit = SlowWrite
	}
	start := time.Now()
	var got, end time.Time
	return func() { got = time.Now() }, func() { end = time.Now() }, func(by Change, err error) {
		if end.IsZero() {
			end = time.Now()
		}
		w := WriteTiming{Waited: end.Sub(start), By: by, Err: err}
		if !got.IsZero() {
			w.Waited, w.Held = got.Sub(start), end.Sub(got)
		}
		if w.Waited >= limit || w.Held >= limit {
			w.Caller = writeCaller()
			s.slow(w)
		}
	}
}

// writeCaller is the function outside this package that started the transaction, without its closures' suffix.
func writeCaller() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		if !strings.Contains(f.Function, "internal/store.") || strings.HasSuffix(f.File, "_test.go") {
			name, _, _ := strings.Cut(f.Function, ".func")
			return name
		}
		if !more {
			return ""
		}
	}
}

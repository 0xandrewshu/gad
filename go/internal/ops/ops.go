// Package ops holds what gad's commands do to the database, apart from how they're called.
//
// Each operation is a function of a store transaction, its Deps and its input, and returns its output
// or an error. The CLI parses flags, opens the store, runs an operation in a transaction and prints
// what it returns; a server will run the same function for a client. So an operation reads nothing about the process it runs in:
// not the environment, the working directory, the clock or stdin, except through Deps.
package ops

import (
	"errors"
	"fmt"
	"time"

	"gad/internal/plan"
	"gad/internal/store"
)

// Deps is what an operation takes from where it runs. What it warns about, it tells the
// transaction (store.Tx.Warn), whose store passes it on.
type Deps struct {
	Now   func() time.Time // the clock; nil means time.Now
	NewID plan.IDGen       // makes IDs; nil means plan.NewID
}

// ids is d.NewID, or plan.NewID.
func (d Deps) ids() plan.IDGen {
	if d.NewID == nil {
		return plan.NewID
	}
	return d.NewID
}

// today is the day by d.Now, as a Work Log entry has it.
func (d Deps) today() string {
	now := time.Now
	if d.Now != nil {
		now = d.Now
	}
	return now().Format("2006-01-02")
}

// The kinds of error an operation returns, so a caller can choose an exit code or an HTTP status
// without reading the message. Test with errors.Is; an error of none of these kinds is a failure
// (exit 1).
var (
	ErrUsage    = errors.New("usage")     // the input is malformed (exit 2)
	ErrNotFound = errors.New("not found") // a row the input names doesn't exist
	ErrStale    = errors.New("stale")     // the input was made from data that has changed since
	ErrNeedsFix = errors.New("needs fix") // the input needs a fix the message describes, then a retry (exit 4)
)

// kindError is an error of a kind, whose text is its message alone.
type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }

// errorOf returns an error of kind with the given message.
func errorOf(kind error, format string, a ...any) error {
	return &kindError{kind: kind, msg: fmt.Sprintf(format, a...)}
}

// notFound returns an ErrNotFound error with the given message.
func notFound(format string, a ...any) error { return errorOf(ErrNotFound, format, a...) }

// IsNotFound reports whether err says a row doesn't exist, from ops or from the store.
func IsNotFound(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, store.ErrNotFound)
}

// Usage returns an ErrUsage error with msg: the input is malformed, and the caller exits 2.
func Usage(msg string) error { return errorOf(ErrUsage, "%s", msg) }

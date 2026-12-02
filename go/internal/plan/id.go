package plan

import (
	"fmt"

	"github.com/google/uuid"
)

// IDGen makes a new ID for a plan, phase or task.
type IDGen func() string

// NewID makes a random UUIDv7. It's the IDGen used outside tests.
func NewID() string {
	return uuid.Must(uuid.NewV7()).String()
}

// SeqIDs returns an IDGen for tests: valid UUIDv7s numbered from 1 in call order,
// 00000000-0000-7000-8000-000000000001, …002, so golden files don't change between runs.
func SeqIDs() IDGen {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("00000000-0000-7000-8000-%012x", n)
	}
}

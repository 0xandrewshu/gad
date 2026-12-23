package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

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

// SectionNoteID is the ID of the note that holds a plan's Project Background or Agent Instructions (kind) as stored:
// the store keeps each as one text, not as notes with IDs of their own, so the ID is made from the plan's. It's a
// UUIDv7 with the plan's time, and it's the same at every load, so a section reads and merges by its name.
func SectionNoteID(planID string, kind NoteKind) string {
	sum := sha256.Sum256([]byte(planID + "/" + string(kind)))
	h := hex.EncodeToString(sum[:])
	ts := strings.ReplaceAll(planID, "-", "")
	if len(ts) < 12 {
		ts = "000000000000"
	}
	variant := "89ab"[sum[0]%4 : sum[0]%4+1]
	return ts[:8] + "-" + ts[8:12] + "-7" + h[:3] + "-" + variant + h[3:6] + "-" + h[6:18]
}

// IsSectionNoteID reports whether id is the SectionNoteID of the plan, for either section, and which.
func IsSectionNoteID(planID, id string) (NoteKind, bool) {
	for _, k := range []NoteKind{NoteBackground, NoteInstructions} {
		if SectionNoteID(planID, k) == id {
			return k, true
		}
	}
	return "", false
}

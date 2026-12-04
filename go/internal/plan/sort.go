package plan

import (
	"cmp"
	"slices"
	"strings"
)

// CompareSlugs orders slugs naturally, comparing runs of digits as numbers and the rest as text:
// 1 < 2 < 2B < 10, and 1.1 < 1.2 < 1.2B < 1.10. It's how phases and tasks are ordered, since the
// database stores no position (docs/guidelines/schema.md).
func CompareSlugs(a, b string) int {
	for a != "" && b != "" {
		ca, ra := chunk(a)
		cb, rb := chunk(b)
		if c := compareChunk(ca, cb); c != 0 {
			return c
		}
		a, b = ra, rb
	}
	return cmp.Compare(len(a), len(b))
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// chunk splits off the leading run of digits, or of non-digits.
func chunk(s string) (string, string) {
	d := isDigit(s[0])
	i := 1
	for i < len(s) && isDigit(s[i]) == d {
		i++
	}
	return s[:i], s[i:]
}

func compareChunk(a, b string) int {
	if isDigit(a[0]) && isDigit(b[0]) {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if c := cmp.Compare(len(a), len(b)); c != 0 {
			return c
		}
	}
	return strings.Compare(a, b)
}

// Sort orders phases by slug, then tasks by their phase's order, then slug, with to-dos after
// them in the order given, then notes by kind (NoteKinds order) keeping their order within a
// kind.
func (d *Document) Sort() {
	slices.SortStableFunc(d.Phases, func(a, b Phase) int { return CompareSlugs(a.Slug, b.Slug) })
	rank := make(map[string]int, len(d.Phases))
	for i, ph := range d.Phases {
		rank[ph.ID] = i
	}
	slices.SortStableFunc(d.Tasks, func(a, b Task) int {
		if c := cmp.Compare(b2i(a.Kind == KindTodo), b2i(b.Kind == KindTodo)); c != 0 {
			return c
		}
		if a.Kind == KindTodo {
			return 0
		}
		if c := cmp.Compare(rank[string(a.PhaseID)], rank[string(b.PhaseID)]); c != 0 {
			return c
		}
		return CompareSlugs(a.Slug, b.Slug)
	})
	d.SortNotes()
	d.SortArtifacts()
}

// SortNotes groups notes by kind, in NoteKinds order, keeping their order within a kind. It's
// the order the store reads them back in.
func (d *Document) SortNotes() {
	slices.SortStableFunc(d.Notes, func(a, b Note) int { return cmp.Compare(a.Kind.order(), b.Kind.order()) })
}

// order is k's index in NoteKinds; unknown kinds sort last.
func (k NoteKind) order() int {
	if i := slices.Index(NoteKinds, k); i >= 0 {
		return i
	}
	return len(NoteKinds)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

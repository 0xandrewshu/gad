package rank

import (
	"math/rand"
	"slices"
	"testing"
)

func TestBetween(t *testing.T) {
	for _, c := range []struct{ a, b string }{
		{"", ""}, {"", "V"}, {"V", ""}, {"V", "W"}, {"a", "a1"}, {"z", ""}, {"", "01"}, {"Vzz", "W"}, {"1", "11"},
	} {
		got := Between(c.a, c.b)
		if !Valid(got) || got <= c.a || (c.b != "" && got >= c.b) {
			t.Errorf("Between(%q, %q) = %q, not strictly between", c.a, c.b, got)
		}
	}
}

func TestRepeatedInserts(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	list := []string{Between("", "")}
	for range 2000 {
		i := r.Intn(len(list) + 1)
		lo, hi := "", ""
		if i > 0 {
			lo = list[i-1]
		}
		if i < len(list) {
			hi = list[i]
		}
		list = slices.Insert(list, i, Between(lo, hi))
	}
	if !slices.IsSorted(list) {
		t.Fatal("ranks out of order")
	}
	for i := 1; i < len(list); i++ {
		if list[i] == list[i-1] {
			t.Fatalf("duplicate rank %q", list[i])
		}
	}
}

func TestSpreadIsShort(t *testing.T) {
	got := Spread("", "", 500)
	if !slices.IsSorted(got) {
		t.Fatal("not sorted")
	}
	for _, s := range got {
		if len(s) > 3 || !Valid(s) {
			t.Fatalf("rank %q: want a valid rank of at most 3 digits", s)
		}
	}
}

func TestAssignKeepsInOrderRanks(t *testing.T) {
	old := []string{"A", "", "C", "B", "D", ""}
	got := Assign(old)
	if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Fatalf("Assign(%q) = %q, not strictly increasing", old, got)
	}
	kept := 0
	for i := range old {
		if old[i] != "" && got[i] == old[i] {
			kept++
		}
	}
	if kept != 3 { // A, C, D (or A, B, D): one of C and B moves
		t.Errorf("kept %d stored ranks, want 3: %q", kept, got)
	}
}

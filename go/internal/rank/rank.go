// Package rank makes fractional indexes: strings that sort, as plain text, in the order items
// should appear, so an item can go between two others without renumbering anything. gad stores
// one for each note and to-do (the `rank` columns), and works it out from array order on save, so
// nobody writes ranks by hand.
//
// A rank is a non-empty string of base-62 digits (0-9, A-Z, a-z, in ASCII order) that doesn't end
// in "0". The last rule keeps every pair of ranks with room between them.
package rank

import "strings"

const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

const base = len(digits)

// Valid reports whether r is a well-formed rank.
func Valid(r string) bool {
	if r == "" || r[len(r)-1] == '0' {
		return false
	}
	for i := 0; i < len(r); i++ {
		if strings.IndexByte(digits, r[i]) < 0 {
			return false
		}
	}
	return true
}

// Between returns a rank that sorts after a and before b. "" means no bound: Between("", "")
// is the first rank of an empty list. a must sort before b, and both must be Valid or "".
func Between(a, b string) string {
	if b != "" && a >= b {
		panic("rank.Between: " + a + " >= " + b)
	}
	return midpoint(a, b)
}

// midpoint is Greenspan's fractional-indexing midpoint: a < b, b == "" means +infinity, and
// neither ends in "0".
func midpoint(a, b string) string {
	if b != "" {
		// Skip the common prefix, padding a with zeros.
		n := 0
		for n < len(b) && digitAt(a, n) == b[n] {
			n++
		}
		if n > 0 {
			rest := ""
			if n < len(a) {
				rest = a[n:]
			}
			return b[:n] + midpoint(rest, b[n:])
		}
	}
	da := 0
	if a != "" {
		da = strings.IndexByte(digits, a[0])
	}
	db := base
	if b != "" {
		db = strings.IndexByte(digits, b[0])
	}
	if db-da > 1 {
		return string(digits[(da+db+1)/2])
	}
	// Consecutive digits.
	if len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if len(a) > 1 {
		rest = a[1:]
	}
	return string(digits[da]) + midpoint(rest, "")
}

func digitAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return '0'
}

// Spread returns n ranks in order, all after lo and before hi ("" for no bound), as short as it
// can make them: it splits the gap in half, then each half, so 500 ranks need about 2 digits.
func Spread(lo, hi string, n int) []string {
	out := make([]string, n)
	var fill func(lo, hi string, from, to int)
	fill = func(lo, hi string, from, to int) {
		if from >= to {
			return
		}
		mid := (from + to) / 2
		out[mid] = Between(lo, hi)
		fill(lo, out[mid], from, mid)
		fill(out[mid], hi, mid+1, to)
	}
	fill(lo, hi, 0, n)
	return out
}

// Assign works out ranks for items in the order wanted. old[i] is item i's stored rank, or ""
// for an item with none (a new one). It keeps the stored ranks of the longest run of items that
// are already in order, and gives every other item a new rank between its kept neighbors, so a
// save changes as few rows as it can. The result is in item order and strictly increasing.
func Assign(old []string) []string {
	n := len(old)
	keep := longestIncreasing(old)
	out := make([]string, n)
	i := 0
	for i < n {
		if keep[i] {
			out[i] = old[i]
			i++
			continue
		}
		j := i
		for j < n && !keep[j] {
			j++
		}
		lo, hi := "", ""
		if i > 0 {
			lo = out[i-1]
		}
		if j < n {
			hi = old[j]
		}
		copy(out[i:j], Spread(lo, hi, j-i))
		i = j
	}
	return out
}

// longestIncreasing marks a longest strictly increasing subsequence of the valid ranks in r.
func longestIncreasing(r []string) []bool {
	// Patience sorting: tails[k] is the index ending the best run of length k+1.
	var tails []int
	prev := make([]int, len(r))
	for i, v := range r {
		prev[i] = -1
		if !Valid(v) {
			continue
		}
		lo, hi := 0, len(tails)
		for lo < hi {
			m := (lo + hi) / 2
			if r[tails[m]] < v {
				lo = m + 1
			} else {
				hi = m
			}
		}
		if lo > 0 {
			prev[i] = tails[lo-1]
		}
		if lo == len(tails) {
			tails = append(tails, i)
		} else {
			tails[lo] = i
		}
	}
	keep := make([]bool, len(r))
	if len(tails) > 0 {
		for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
			keep[i] = true
		}
	}
	return keep
}

package api

import (
	"net/http"
	"strconv"
)

const (
	defaultPageSize = 25
	maxPageSize     = 100
)

// paging is which page of a list a request asks for: ?page=1&size=25.
type paging struct{ page, size int }

// pagingOf reads a request's page and size. With one that's wrong, it answers the request and ok is false.
func pagingOf(w http.ResponseWriter, r *http.Request) (p paging, ok bool) {
	p = paging{page: 1, size: defaultPageSize}
	for _, f := range []struct {
		name string
		to   *int
		most int
	}{{"page", &p.page, 0}, {"size", &p.size, maxPageSize}} {
		q := r.FormValue(f.name)
		if q == "" {
			continue
		}
		v, err := strconv.Atoi(q)
		switch {
		case f.most > 0 && (err != nil || v < 1 || v > f.most):
			writeError(w, http.StatusBadRequest, f.name+": want 1 to "+strconv.Itoa(f.most))
			return p, false
		case err != nil || v < 1:
			writeError(w, http.StatusBadRequest, f.name+": want 1 or more")
			return p, false
		}
		*f.to = v
	}
	return p, true
}

// on is the part of a list that's on the page. Past the last page it's the last one, since a list can get shorter
// while someone reads it.
func on[T any](p paging, list []T) []T {
	last := max((len(list)+p.size-1)/p.size, 1)
	from := (min(p.page, last) - 1) * p.size
	return list[from:min(from+p.size, len(list))]
}

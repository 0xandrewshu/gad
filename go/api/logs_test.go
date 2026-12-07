package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gad.log")
	if err := os.WriteFile(path, []byte("{\"msg\":\"a\"}\n{\"msg\":\"b\"}\n{\"msg\":\"c\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file, query string
		code        int
		want        []string
	}{
		{path, "", http.StatusOK, []string{`{"msg":"a"}`, `{"msg":"b"}`, `{"msg":"c"}`}},
		{path, "?n=2", http.StatusOK, []string{`{"msg":"b"}`, `{"msg":"c"}`}},
		{path, "?n=0", http.StatusBadRequest, nil},
		{path, "?n=x", http.StatusBadRequest, nil},
		{filepath.Join(t.TempDir(), "none.log"), "", http.StatusOK, []string{}},
		{"", "", http.StatusOK, []string{}},
	} {
		h := New(Config{Store: newStore(t), UI: builtUI, About: About{LogFile: tc.file}})
		w := request(h, "GET", "/api/server/logs"+tc.query, "localhost")
		if w.Code != tc.code {
			t.Errorf("%s%s: %d, want %d: %s", tc.file, tc.query, w.Code, tc.code, w.Body)
			continue
		}
		if tc.want == nil {
			continue
		}
		var got struct{ Lines []string }
		if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Lines, tc.want) {
			t.Errorf("%s%s: %q, want %q", tc.file, tc.query, got.Lines, tc.want)
		}
	}
}

func TestTailLinesCutsThePartialFirstLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gad.log")
	long := strings.Repeat("x", logTail) + "\n" + "last\n"
	if err := os.WriteFile(path, []byte(long), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tailLines(path, 10)
	if err != nil || !slices.Equal(got, []string{"last"}) {
		t.Errorf("tailLines: %q, %v; want [last]", got, err)
	}
}

// A whole line that starts exactly where the window does is kept, not taken for a cut-off one.
func TestTailLinesKeepsALineAtTheWindowEdge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gad.log")
	edge := strings.Repeat("y", logTail-1) + "\n" // logTail bytes with its newline
	if err := os.WriteFile(path, []byte("before\n"+edge), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := tailLines(path, 1)
	if err != nil || len(got) != 1 || got[0] != strings.TrimSuffix(edge, "\n") {
		t.Errorf("tailLines: %d lines, %v; want the %d-byte line", len(got), err, logTail-1)
	}
}

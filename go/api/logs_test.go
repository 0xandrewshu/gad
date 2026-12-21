package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const testLog = `{"time":"2026-12-06T10:00:00Z","level":"INFO","msg":"Request received","pid":1,"request_id":"r1","exe":"/x/gad","url":"/api/plans","status":200,"user_agent":"Chrome"}
{"time":"2026-12-06T10:00:01Z","level":"DEBUG","msg":"Request received","pid":1,"source":"api","url":"/api/plans/a/agent","delegated_from":""}
{"time":"2026-12-06T10:00:02Z","level":"ERROR","msg":"save failed","pid":2,"source":"cli","err":"locked"}
not json
`

func TestLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gad.log")
	if err := os.WriteFile(path, []byte(testLog), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file, query string
		code, total int
		want        []int // the lines' numbers
	}{
		{path, "", http.StatusOK, 4, []int{4, 3, 2, 1}},
		{path, "size=3", http.StatusOK, 4, []int{4, 3, 2}},
		{path, "size=3&page=2", http.StatusOK, 4, []int{1}},
		{path, "size=3&page=9", http.StatusOK, 4, []int{1}},
		// A line that isn't JSON always shows.
		{path, "level=INFO", http.StatusOK, 3, []int{4, 3, 1}},
		{path, "level=WARN", http.StatusOK, 2, []int{4, 3}},
		{path, "source=api", http.StatusOK, 3, []int{4, 2, 1}},
		{path, "pid=2", http.StatusOK, 2, []int{4, 3}},
		{path, "q=LOCKED", http.StatusOK, 2, []int{4, 3}},
		{path, "q=" + url.QueryEscape("url=/api/plans/"), http.StatusOK, 2, []int{4, 2}},
		{path, "q=Chrome", http.StatusOK, 1, []int{4}}, // not in what's left out
		{path, "level=LOUD", http.StatusBadRequest, 0, nil},
		{path, "pid=x", http.StatusBadRequest, 0, nil},
		{path, "size=1000", http.StatusBadRequest, 0, nil},
		{filepath.Join(t.TempDir(), "none.log"), "", http.StatusOK, 0, nil},
		{"", "", http.StatusOK, 0, nil},
	} {
		h := New(Config{Store: newStore(t), About: About{LogFile: tc.file}})
		w := request(h, "GET", "/api/server/logs?"+tc.query, "localhost")
		if w.Code != tc.code {
			t.Errorf("%s: %d, want %d: %s", tc.query, w.Code, tc.code, w.Body)
			continue
		}
		if tc.code != http.StatusOK {
			continue
		}
		if !strings.Contains(w.Body.String(), `"lines": [`) && !strings.Contains(w.Body.String(), `"lines":[`) {
			t.Errorf("%s: lines isn't a list: %s", tc.query, w.Body)
		}
		var got struct {
			Total int
			Lines []LogLine
		}
		if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		var ns []int
		for _, l := range got.Lines {
			ns = append(ns, l.N)
		}
		if !slices.Equal(ns, tc.want) || got.Total != tc.total {
			t.Errorf("%s: lines %v of %d, want %v of %d", tc.query, ns, got.Total, tc.want, tc.total)
		}
	}
}

func TestParseLogLine(t *testing.T) {
	first, _, _ := strings.Cut(testLog, "\n")
	for raw, want := range map[string]LogLine{
		first: {Time: "2026-12-06T10:00:00Z", Level: "INFO", Msg: "Request received", PID: 1, Source: "api", // only the API logs requests
			Details: [][2]string{{"request_id", "r1"}, {"url", "/api/plans"}, {"status", "200"}}},
		`{"level":"INFO","msg":"m","b":null,"a":["x",1]}`: {Level: "INFO", Msg: "m", Details: [][2]string{{"a", `["x",1]`}}},
		`{"level":"INFO","msg":"cut o`:                    {Msg: `{"level":"INFO","msg":"cut o`, Details: [][2]string{}},
		`{"level":"INFO","msg":"m"} and more`:             {Msg: `{"level":"INFO","msg":"m"} and more`, Details: [][2]string{}},
		`{"level":"INFO","msg":"m"}{}`:                    {Msg: `{"level":"INFO","msg":"m"}{}`, Details: [][2]string{}},
		"{\"level\":\"INFO\",\"msg\":\"m\"} \t":           {Level: "INFO", Msg: "m", Details: [][2]string{}},
		`["a"]`:                                           {Msg: `["a"]`, Details: [][2]string{}},
		``:                                                {Details: [][2]string{}},
	} {
		if got := parseLogLine([]byte(raw)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n%+v, want\n%+v", raw, got, want)
		}
	}
}

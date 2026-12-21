package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
)

// logsPattern is the route the Admin page's Logs tab asks every few seconds while it shows the log.
const logsPattern = "GET /api/server/logs"

// LogLine is a line of gad's log (logx: one JSON object per line), as the Admin page's Logs tab shows it. Time, level
// and source are empty for a line that isn't a JSON object, which is kept as its message.
type LogLine struct {
	N     int    `json:"n"`    // its number in the file, from 1
	Time  string `json:"time"` // RFC 3339
	Level string `json:"level"`
	Msg   string `json:"msg"`
	PID   int    `json:"pid,omitempty"`
	// Source is api (gad serve), ui (gad serve in dev mode, which runs the page's dev server) or cli (any other
	// command), or empty when the line doesn't say, as before gad logged it.
	Source  string      `json:"source"`
	Details [][2]string `json:"details"` // the other attributes, in the order they were logged, without logNoise
}

// logNoise is the attributes every line has, or that only repeat what the Runtime tab already says.
var logNoise = []string{"time", "level", "msg", "pid", "source", "exe", "delegated_from", "cwd", "proto", "host", "remote_addr", "user_agent", "referer"}

var logRank = map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}

// logFilter is the lines to send. A line without a level isn't one gad wrote whole, so it's always sent, and nothing
// unexpected is hidden.
type logFilter struct {
	q      string // in the message, or in a detail as key=value; lowercase
	level  string // this one and up; "" for every line
	source string
	pid    int
}

func (f logFilter) match(l LogLine) bool {
	if l.Level == "" {
		return true
	}
	rank, ok := logRank[l.Level]
	if !ok {
		rank = logRank["INFO"]
	}
	if rank < logRank[f.level] || f.source != "" && l.Source != f.source || f.pid != 0 && l.PID != f.pid {
		return false
	}
	return f.q == "" || strings.Contains(strings.ToLower(l.Msg), f.q) ||
		slices.ContainsFunc(l.Details, func(d [2]string) bool { return strings.Contains(strings.ToLower(d[0]+"="+d[1]), f.q) })
}

// getLogs is GET /api/server/logs?q=&level=DEBUG|INFO|WARN|ERROR&source=api|ui|cli&pid=&page=1&size=25: {"file": "…",
// "total": 0, "lines": […]}, a page of the lines of the log this server writes to that match, newest first, and how many
// match in all. Other gad commands run in the same checkout write to the same log; their lines carry their own pid. No
// log: an empty list.
func (c Config) getLogs(w http.ResponseWriter, r *http.Request) {
	p, ok := pagingOf(w, r)
	if !ok {
		return
	}
	f := logFilter{q: strings.ToLower(strings.TrimSpace(r.FormValue("q"))), level: r.FormValue("level"), source: r.FormValue("source")}
	if _, ok := logRank[f.level]; !ok && f.level != "" {
		writeError(w, http.StatusBadRequest, "level: want DEBUG, INFO, WARN or ERROR")
		return
	}
	if q := r.FormValue("pid"); q != "" {
		v, err := strconv.Atoi(q)
		if err != nil || v < 1 {
			writeError(w, http.StatusBadRequest, "pid: want a process's number")
			return
		}
		f.pid = v
	}
	lines, err := readLog(c.About.LogFile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	lines = slices.DeleteFunc(lines, func(l LogLine) bool { return !f.match(l) })
	slices.Reverse(lines)
	writeValue(w, http.StatusOK, map[string]any{"file": c.About.LogFile, "total": len(lines), "lines": on(p, lines)})
}

// readLog is every line of the log at path, oldest first. It reads the whole file, which logx starts anew once it's a
// few megabytes (log.max_size_mb). A file that isn't there has none.
func readLog(path string) ([]LogLine, error) {
	lines := []LogLine{}
	if path == "" {
		return lines, nil
	}
	b, err := os.ReadFile(path) //nolint:gosec // gad's own log, which the cli names
	if errors.Is(err, fs.ErrNotExist) {
		return lines, nil
	}
	if err != nil {
		return nil, err
	}
	n := 0
	for raw := range bytes.Lines(b) {
		n++
		l := parseLogLine(bytes.TrimRight(raw, "\r\n"))
		l.N = n
		lines = append(lines, l)
	}
	return lines, nil
}

// parseLogLine reads one line, its details in the order they were logged.
func parseLogLine(raw []byte) LogLine {
	text := LogLine{Msg: string(raw), Details: [][2]string{}}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return text
	}
	l := LogLine{Details: [][2]string{}}
	asked := false // only the API logs requests
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return text
		}
		key, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return text
		}
		var s string
		isText := json.Unmarshal(v, &s) == nil // null too, as ""
		switch key {
		case "time":
			l.Time = s
		case "level":
			l.Level = s
		case "msg":
			l.Msg = s
		case "source":
			l.Source = s
		case "pid":
			_ = json.Unmarshal(v, &l.PID) // 0 for one that isn't a number
		case "request_id":
			asked = true
		}
		if slices.Contains(logNoise, key) || isText && s == "" {
			continue
		}
		if !isText {
			s = string(v)
		}
		l.Details = append(l.Details, [2]string{key, s})
	}
	if _, err := dec.Token(); err != nil { // cut off before its }
		return text
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) { // more after its }
		return text
	}
	if l.Source == "" && asked {
		l.Source = "api"
	}
	return l
}

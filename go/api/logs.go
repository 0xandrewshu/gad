package api

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strconv"
)

// logsPattern is the route the Admin page's Logs tab asks every few seconds while it shows the log.
const logsPattern = "GET /api/server/logs"

// logTail is how much of the end of the log getLogs reads: enough for maxLogLines lines of a few hundred bytes.
const logTail = 1 << 20

const (
	defaultLogLines = 200
	maxLogLines     = 2000
)

// getLogs is GET /api/server/logs?n=200: {"file": "…", "lines": ["…"]}, the last n lines of the log this server
// writes to, oldest first. Each line is the JSON object slog wrote, as text. Other gad commands run in the same
// checkout write to the same log; their lines carry their own pid. No log: an empty list.
func (c Config) getLogs(w http.ResponseWriter, r *http.Request) {
	n := defaultLogLines
	if q := r.FormValue("n"); q != "" {
		v, err := strconv.Atoi(q)
		if err != nil || v < 1 || v > maxLogLines {
			writeError(w, http.StatusBadRequest, "n: want 1 to "+strconv.Itoa(maxLogLines))
			return
		}
		n = v
	}
	lines := []string{}
	if c.About.LogFile != "" {
		var err error
		lines, err = tailLines(c.About.LogFile, n)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeValue(w, http.StatusOK, map[string]any{"file": c.About.LogFile, "lines": lines})
}

// tailLines is the last n lines of the file at path, from at most its last logTail bytes. A file that isn't
// there has none.
func tailLines(path string, n int) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // gad's own log, which the cli names
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint:errcheck // read only
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	// One byte more than the window, from before it: a newline there means the window starts on a whole line.
	from := max(info.Size()-logTail-1, 0)
	buf := make([]byte, info.Size()-from)
	if _, err := f.ReadAt(buf, from); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if from > 0 { // up to the first newline is the byte before the window, and the rest of a line cut off
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf = buf[i+1:]
		}
	}
	all := bytes.Split(bytes.TrimRight(buf, "\n"), []byte("\n"))
	if len(all) == 1 && len(all[0]) == 0 {
		return []string{}, nil
	}
	all = all[max(len(all)-n, 0):]
	out := make([]string, len(all))
	for i, l := range all {
		out[i] = string(l)
	}
	return out, nil
}

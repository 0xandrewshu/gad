package cli

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// serveLog is env.Logger, with each line at info or above also on the terminal that `gad serve` runs in,
// whatever log.level is: the requests, and the agents' runs.
func serveLog(env Env) *slog.Logger {
	// Not the writer that copies stderr to the log: it isn't for use by several goroutines, and would have
	// nothing to copy.
	env.Stderr = unwrapStderr(env.Stderr)
	terminal := terminalHandler{env: env}
	if env.Logger == nil {
		return slog.New(terminal)
	}
	return slog.New(slog.NewMultiHandler(env.Logger.Handler(), terminal))
}

// terminalAttr shortens a line for the terminal: the file has the rest.
func terminalAttr(_ []string, a slog.Attr) slog.Attr {
	switch a.Key {
	case slog.TimeKey:
		if t, ok := a.Value.Any().(time.Time); ok {
			return slog.String(a.Key, t.Format(time.TimeOnly))
		}
	case slog.LevelKey:
		if a.Value.String() == slog.LevelInfo.String() {
			return slog.Attr{}
		}
	case slog.MessageKey, "proto", "host", "user_agent", "referer", "plan_id", "task_id":
		return slog.Attr{}
	}
	return a
}

// terminalHandler prints each record as a line of the API's: the message and a colon, then the rest as key=value.
type terminalHandler struct {
	env   Env
	attrs []slog.Attr
}

func (h terminalHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= slog.LevelInfo }

func (h terminalHandler) Handle(ctx context.Context, r slog.Record) error {
	var rest bytes.Buffer
	text := slog.NewTextHandler(&rest, &slog.HandlerOptions{ReplaceAttr: terminalAttr}).WithAttrs(h.attrs)
	if err := text.Handle(ctx, r); err != nil {
		return err
	}
	tagged(h.env, tagAPI, "%s: %s", r.Message, strings.TrimSuffix(rest.String(), "\n"))
	return nil
}

func (h terminalHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = slices.Concat(h.attrs, attrs)
	return h
}

// WithGroup leaves the group's name out: gad serve logs none.
func (h terminalHandler) WithGroup(string) slog.Handler { return h }

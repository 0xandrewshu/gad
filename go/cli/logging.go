package cli

import (
	"bytes"
	"flag"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// maxLogged caps, in characters, a stderr line copied into the log.
const maxLogged = 500

// logged runs a command, writing a start and an end line to env.Logger, and copying each "gad: "
// line written to stderr into the log (warnings at warn, the rest at error). It logs the
// command's name only when it's a registered command, and the names of the flags the command
// parsed (from its FlagSets, after it ran), never argument or flag values. Error text copied
// from stderr can quote input, such as a reference that wasn't found; an unknown command's
// stderr isn't copied at all.
func logged(env Env, args []string, run func(Env, []string) int) int {
	log := env.Logger
	if log == nil {
		return run(env, args)
	}
	start := time.Now()
	cmd := commandName(args)
	log = log.With("source", logSource(env, cmd, args))
	env.Logger = log
	attrs := []any{"cmd", cmd}
	if env.Config != nil {
		attrs = append(attrs, "db", env.Config.DBPath, "repo_root", env.Config.RepoRoot)
	}
	log.Info("start", attrs...)
	for _, w := range env.Warnings {
		log.Warn(w)
	}
	// An unknown command's usage error quotes the words typed, which could be anything (a
	// token pasted in the wrong place), so its stderr isn't copied: the end line's exit code
	// and cmd "unknown" are enough.
	tee := &stderrLog{w: env.Stderr, log: log, quiet: cmd == "unknown"}
	env.Stderr = tee
	env.flagSets = &[]*flag.FlagSet{}
	code := run(env, args)
	tee.flush()
	log.Info("end", "cmd", cmd, "flags", flagNames(*env.flagSets), "exit", code, "duration_ms", time.Since(start).Milliseconds())
	return code
}

// logSource is what kind of gad wrote a line, which the Admin page's Logs tab shows: ui for a gad serve in dev mode,
// which runs the page's dev server (and a gad serve behind it for the API), api for any other gad serve, and cli for
// every other command.
func logSource(env Env, cmd string, args []string) string {
	switch {
	case cmd != "serve":
		return "cli"
	case !wantsHelp(args[1:]) && servesDev(env):
		return "ui"
	default:
		return "api"
	}
}

// commandName is "<noun> <verb>" for a registered command, "help", or "unknown": never a word the
// user typed that gad doesn't know, which could be anything.
func commandName(args []string) string {
	switch {
	case len(args) == 0 || args[0] == "help" || isHelpArg(args[0]):
		return "help"
	case args[0] == "schema":
		return "schema"
	case args[0] == "serve":
		return "serve"
	case isVersionArg(args[0]):
		return "version"
	case args[0] == "update":
		return "update"
	case args[0] == "uninstall":
		return "uninstall"
	case len(args) < 2 || isHelpArg(args[1]):
		if _, ok := commands[args[0]]; ok {
			return args[0] // a noun alone, or its --help, prints the noun's help
		}
		return "unknown"
	}
	if _, ok := commands[args[0]][args[1]]; ok {
		return args[0] + " " + args[1]
	}
	return "unknown"
}

// flagNames lists, sorted and without duplicates, the flags the command's FlagSets parsed.
func flagNames(sets []*flag.FlagSet) []string {
	names := []string{}
	for _, fs := range sets {
		fs.Visit(func(f *flag.Flag) {
			if !slices.Contains(names, f.Name) {
				names = append(names, f.Name)
			}
		})
	}
	slices.Sort(names)
	return names
}

// stderrLog passes writes through to w and logs each complete "gad: " line.
type stderrLog struct {
	w     io.Writer
	log   *slog.Logger
	buf   bytes.Buffer
	quiet bool // pass writes through, log nothing
}

func (s *stderrLog) Write(p []byte) (int, error) {
	s.buf.Write(p)
	for {
		i := bytes.IndexByte(s.buf.Bytes(), '\n')
		if i < 0 {
			break
		}
		s.logLine(string(s.buf.Next(i + 1)))
	}
	return s.w.Write(p)
}

// flush logs a last line that didn't end in a newline.
func (s *stderrLog) flush() {
	if s.buf.Len() > 0 {
		s.logLine(s.buf.String())
		s.buf.Reset()
	}
}

func (s *stderrLog) logLine(line string) {
	if s.quiet {
		return
	}
	line = strings.TrimRight(line, "\n")
	if r := []rune(line); len(r) > maxLogged {
		line = string(r[:maxLogged]) + "…" // characters, not bytes, so UTF-8 isn't split
	}
	if msg, ok := strings.CutPrefix(line, "gad: warning: "); ok {
		s.log.Warn(msg)
	} else if msg, ok := strings.CutPrefix(line, "gad: "); ok {
		s.log.Error(msg)
	}
}

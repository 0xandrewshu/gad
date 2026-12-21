package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// readInput returns the JSON a create or update command was given: arg itself when it starts with
// "{" or "[", or stdin when arg is "" or "-". gad doesn't open files: anything else is an error
// that says to redirect it. With no input at all, the error is errNoInput. name is for error messages.
func readInput(env Env, arg string) (data []byte, name string, err error) {
	switch t := strings.TrimSpace(arg); {
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
		return []byte(arg), "<argument>", nil
	case arg == "" || arg == "-":
		data, err = readStdin(env, arg)
		if err == nil && len(bytes.TrimSpace(data)) == 0 {
			err = errNoInput
		}
		return data, "<stdin>", err
	case strings.HasSuffix(arg, ".md"):
		return nil, arg, fmt.Errorf("%s: gad takes JSON or markdown on stdin, not a file: < %s (gad help markdown). To store a plan's file, or save its edits:\n  gad sync push %s", arg, arg, arg)
	default:
		return nil, arg, fmt.Errorf("%q isn't JSON: give JSON inline (starting with \"{\") or on stdin, e.g. < %s", arg, arg)
	}
}

// errNoInput is readInput's error when there's no input: failInput then prints what the command wants.
var errNoInput = errors.New("no input on stdin")

// What a command without its input wants, for failInput.
const (
	wantJSON   = "a JSON object, inline or on stdin"
	wantFields = "the fields to change as a JSON object, inline or on stdin"
)

// failInput reports an error from reading a command's input. No input at all is a usage error that says what the
// command wants.
func failInput(env Env, err error, want string) int {
	if errors.Is(err, errNoInput) {
		return usageError(env, "%s: want %s", env.cmd, want)
	}
	return fail(env, "%v", err)
}

// readStdin reads all of stdin, for a command whose input argument is arg. A terminal counts as empty: waiting there
// for input that nobody knows to type looks like gad hangs. "-" asks for stdin by name, so it's read even then.
func readStdin(env Env, arg string) ([]byte, error) {
	if arg != "-" && isTerminal(env.Stdin) {
		return nil, nil
	}
	return io.ReadAll(env.Stdin)
}

// isTerminal reports whether r is a terminal. Other character devices count too, such as /dev/null, which is empty.
func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

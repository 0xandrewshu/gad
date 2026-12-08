package cli

import (
	"fmt"
	"io"
	"strings"
)

// readInput returns the JSON a create or update command was given: arg itself when it starts with
// "{" or "[", or stdin when arg is "" or "-". gad doesn't open files: anything else is an error
// that says to redirect it. name is for error messages.
func readInput(env Env, arg string) (data []byte, name string, err error) {
	switch t := strings.TrimSpace(arg); {
	case strings.HasPrefix(t, "{") || strings.HasPrefix(t, "["):
		return []byte(arg), "<argument>", nil
	case arg == "" || arg == "-":
		data, err = io.ReadAll(env.Stdin)
		return data, "<stdin>", err
	case strings.HasSuffix(arg, ".md"):
		return nil, arg, fmt.Errorf("%s: gad takes JSON or markdown on stdin, not a file: < %s (gad help markdown). To store a plan's file, or save its edits:\n  gad sync push %s", arg, arg, arg)
	default:
		return nil, arg, fmt.Errorf("%q isn't JSON: give JSON inline (starting with \"{\") or on stdin, e.g. < %s", arg, arg)
	}
}

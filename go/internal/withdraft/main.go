// Command withdraft prints a markdown plan with the drafted "## Blockers" and "## Links"
// appendices added, as an agent would after `gad plans convert` exits 4 (mdplan.WithDraft). It's
// for utils/checks/corpus-check.sh, whose corpus plans predate the appendices; gad itself never
// stores a draft.
//
//	go -C go run ./internal/withdraft ../plans/x.md > x.md
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gad/internal/mdplan"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: withdraft <plan.md>")
		os.Exit(2)
	}
	src, err := os.ReadFile(os.Args[1]) //nolint:gosec // a dev script reading the file it was given
	if err != nil {
		fmt.Fprintln(os.Stderr, "withdraft:", err)
		os.Exit(1)
	}
	out, err := mdplan.WithDraft(src, strings.TrimSuffix(filepath.Base(os.Args[1]), ".md"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "withdraft: %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintln(os.Stderr, "withdraft:", err) //nolint:errcheck // stderr: nowhere left to report a failed write
		os.Exit(1)
	}
}

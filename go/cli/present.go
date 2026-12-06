package cli

import (
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
)

// The commands about gad itself (version, update, config, daemon) are for people, so they print text by default.
// Each builds a plain struct, and presented prints it at the very end: as text, or as JSON with --json. The commands
// about plans print JSON only: agents read them.

const jsonUsage = "print JSON instead of text"

// jsonFlag adds --json to fs.
func jsonFlag(fs *flag.FlagSet) *bool { return fs.Bool("json", false, jsonUsage) }

// presented is what prints v: JSON when asJSON, else text(w, v).
func presented[T any](asJSON bool, v T, text func(io.Writer, T) error) func(io.Writer) error {
	if asJSON {
		return encodeIndented(v)
	}
	return func(w io.Writer) error { return text(w, v) }
}

// field is one line of a text block: a label and its value.
type field struct{ label, value string }

// writeFields prints fields as aligned "label: value" lines, indented by indent. An empty value prints "-".
func writeFields(w io.Writer, indent string, fields ...field) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, f := range fields {
		v := f.value
		if v == "" {
			v = "-"
		}
		if _, err := fmt.Fprintf(tw, "%s%s:\t%s\n", indent, f.label, v); err != nil {
			return err
		}
	}
	return tw.Flush()
}

// writeLines prints each line on its own.
func writeLines(w io.Writer, lines []string) error {
	for _, l := range lines {
		if _, err := fmt.Fprintln(w, l); err != nil {
			return err
		}
	}
	return nil
}

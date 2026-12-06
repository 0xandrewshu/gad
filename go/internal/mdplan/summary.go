package mdplan

import (
	"strings"
	"unicode/utf8"
)

// summaryMax is the most characters a Summary keeps.
const summaryMax = 280

// Summary is the first paragraph of a field's markdown as plain text on one line, cut at summaryMax characters: what
// a list shows under a task's or a question's title.
func Summary(md string) string {
	para, _, _ := strings.Cut(strings.TrimSpace(strings.ReplaceAll(md, "\r\n", "\n")), "\n\n")
	if para == "" {
		return ""
	}
	html, err := fieldInline(para, nil)
	if err != nil {
		html = para
	}
	s := strings.Join(strings.Fields(plainText(html)), " ")
	if utf8.RuneCountInString(s) <= summaryMax {
		return s
	}
	cut := []rune(s)[:summaryMax]
	if i := strings.LastIndexByte(string(cut), ' '); i > summaryMax/2 {
		return string(cut)[:i] + "…"
	}
	return string(cut) + "…"
}

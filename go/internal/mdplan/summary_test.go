package mdplan

import (
	"strings"
	"testing"
)

func TestSummary(t *testing.T) {
	long := strings.Repeat("word ", 100)
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"Use `gad` **now**.\nSecond line.\n\nNext paragraph.", "Use gad now. Second line."},
		{"  \n\nOnly after blank lines.", "Only after blank lines."},
		{"A [link](https://example.com) & more", "A link & more"},
	} {
		if got := Summary(tc.in); got != tc.want {
			t.Errorf("Summary(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
	if got := Summary(long); !strings.HasSuffix(got, "word…") || len([]rune(got)) > summaryMax+1 {
		t.Errorf("Summary(long) = %q: want it cut at a word, with an ellipsis", got)
	}
}

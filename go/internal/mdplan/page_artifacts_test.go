package mdplan

import (
	"strings"
	"testing"
)

// TestDiffLines: a diff block's added and removed lines are marked, and no other block is.
func TestDiffLines(t *testing.T) {
	got, err := FileHTML([]byte("```diff\n--- a\n+++ b\n-old <x>\n+new\n same\n```\n\n```go\n-x\n```\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := `<pre class="diff"><code class="language-diff">--- a
+++ b
<span class="del">-old &lt;x&gt;</span>
<span class="add">+new</span>
 same
</code></pre>`
	if !strings.Contains(got, want) || strings.Contains(got, `<span class="del">-x`) {
		t.Errorf("got:\n%s", got)
	}
}

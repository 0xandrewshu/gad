package release_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// strip-private.sh takes the private blocks out of AGENTS.md in an exported copy of this repo's files. These tests
// also run in the public copy, whose AGENTS.md has none.
const stripScript = "../../../utils/release/internal/strip-private.sh"

// stripIn writes files into a new directory, runs the script there with args, and returns the directory, the
// script's output and whether it succeeded.
func stripIn(t *testing.T, files map[string]string, args ...string) (string, string, bool) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.CommandContext(t.Context(), "bash", append([]string{stripScript, dir}, args...)...).CombinedOutput()
	return dir, string(out), err == nil
}

func readAgents(t *testing.T, dir string) string {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func TestStripPrivate(t *testing.T) {
	const two = "# Agents\n- keep 1\n<!-- private -->\n- secret 1\n<!-- /private -->\n- keep 2\n" +
		"<!-- private -->\n## Private\n- secret 2\n<!-- /private -->\n- keep 3\n"
	for _, tc := range []struct{ name, in, want string }{
		{"two blocks", two, "# Agents\n- keep 1\n- keep 2\n- keep 3\n"},
		{"no block", "# Agents\n- keep\n", "# Agents\n- keep\n"},
		{"at the end", "# Agents\n- keep\n<!-- private -->\n- secret\n<!-- /private -->\n", "# Agents\n- keep\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, out, ok := stripIn(t, map[string]string{"AGENTS.md": tc.in}, "--yes")
			if !ok {
				t.Fatalf("refused: %s", out)
			}
			if got := readAgents(t, dir); got != tc.want {
				t.Fatalf("AGENTS.md is %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("preview", func(t *testing.T) {
		dir, out, ok := stripIn(t, map[string]string{"AGENTS.md": two})
		if !ok || !strings.Contains(out, "remove 2 private block(s), 7 line(s)") || !strings.Contains(out, "preview only") {
			t.Fatalf("ok %v, output %q", ok, out)
		}
		if got := readAgents(t, dir); got != two {
			t.Fatalf("a preview changed AGENTS.md to %q", got)
		}
	})

	// The script and its test name the markers, so a marker in either is let through.
	t.Run("its own files", func(t *testing.T) {
		_, out, ok := stripIn(t, map[string]string{
			"AGENTS.md": two,
			"utils/release/internal/strip-private.sh":   "<!-- private -->\n",
			"go/internal/release/strip_private_test.go": "<!-- /private -->\n",
		}, "--yes")
		if !ok {
			t.Fatalf("refused: %s", out)
		}
	})
}

// A broken marker could publish private text or cut public text, so the script refuses and changes nothing.
func TestStripPrivateRefuses(t *testing.T) {
	for _, tc := range []struct{ name, agents, other, want string }{
		{"left open", "a\n<!-- private -->\nsecret\n", "", "line 2: a block opens and never closes"},
		{"nested", "<!-- private -->\n<!-- private -->\n<!-- /private -->\n<!-- /private -->\n", "", "line 2: a block opens inside another"},
		{"stray close", "a\n<!-- /private -->\n", "", "line 2: a block closes that never opened"},
		{"inline", "a <!-- private --> b\n", "", "line 1: a private marker that is not a line of its own"},
		{"indented", "  <!-- private -->\nsecret\n<!-- /private -->\n", "", "line 1: a private marker that is not a line of its own"},
		{"other file", "a\n", "<!-- private -->\nsecret\n<!-- /private -->\n", "a private marker is outside AGENTS.md, in: docs/x.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"AGENTS.md": tc.agents}
			if tc.other != "" {
				files["docs/x.md"] = tc.other
			}
			dir, out, ok := stripIn(t, files, "--yes")
			if ok || !strings.Contains(out, tc.want) {
				t.Fatalf("ok %v, output %q, want it to fail with %q", ok, out, tc.want)
			}
			if got := readAgents(t, dir); got != tc.agents {
				t.Fatalf("a refusal changed AGENTS.md to %q", got)
			}
		})
	}

	t.Run("git checkout", func(t *testing.T) {
		_, out, ok := stripIn(t, map[string]string{"AGENTS.md": "a\n", ".git/HEAD": "ref: refs/heads/main\n"}, "--yes")
		if ok || !strings.Contains(out, "is a git checkout") {
			t.Fatalf("ok %v, output %q", ok, out)
		}
	})
}

// This repo's own AGENTS.md has to strip cleanly, and keep the lines that TestAgentLines checks for.
func TestStripPrivateRepoAgents(t *testing.T) {
	agents, err := os.ReadFile("../../../AGENTS.md")
	if err != nil {
		t.Fatal(err)
	}
	dir, out, ok := stripIn(t, map[string]string{"AGENTS.md": string(agents)}, "--yes")
	if !ok {
		t.Fatalf("this repo's AGENTS.md doesn't strip: %s", out)
	}
	got := readAgents(t, dir)
	if strings.Contains(got, "<!-- private") || strings.Contains(got, "<!-- /private") {
		t.Fatal("a private marker is left in the stripped AGENTS.md")
	}
	for _, line := range []string{"gad tasks next <plan>", "gad tasks start <plan>:<number>", "gad tasks finish <plan>:<number>"} {
		if !strings.Contains(got, line) {
			t.Errorf("the stripped AGENTS.md lost %q", line)
		}
	}
}

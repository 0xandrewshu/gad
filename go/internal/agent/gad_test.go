package agent

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestGad: the agent's gad is the one given, with its database and the run's session.
func TestGad(t *testing.T) {
	saw := filepath.Join(t.TempDir(), "gad")
	dir := fake(t, `gad plans list > "$SAW"
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	gad := filepath.Join(t.TempDir(), "it's gad")
	script := `#!/bin/sh
echo "CI=$CI GAD_DELEGATED=$GAD_DELEGATED GAD_ACTOR=$GAD_ACTOR AI_AGENT=$AI_AGENT GAD_SESSION=$GAD_SESSION GAD_DB=$GAD_DB $*"
`
	if err := os.WriteFile(gad, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c := Claude{Gad: gad, DB: "/data/a b.db"}
	if _, err := c.Run(context.Background(), Request{Dir: dir, Prompt: "p", Schema: "{}", Session: "serve-r1"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(saw)
	if err != nil {
		t.Fatal(err)
	}
	if want := "CI=1 GAD_DELEGATED=1 GAD_ACTOR=agent AI_AGENT=gad-serve GAD_SESSION=serve-r1 GAD_DB=/data/a b.db plans list\n"; string(got) != want {
		t.Errorf("gad said %q, want %q", got, want)
	}
}

// TestGadHome: a client daemon's agent reads its server and token where the daemon does, though the run has no GAD_ variables.
func TestGadHome(t *testing.T) {
	saw := filepath.Join(t.TempDir(), "gad")
	dir := fake(t, `gad plans list > "$SAW"
echo '`+good+"'\n")
	t.Setenv("SAW", saw)
	gad := filepath.Join(t.TempDir(), "gad")
	if err := os.WriteFile(gad, []byte("#!/bin/sh\necho \"GAD_HOME=$GAD_HOME GAD_SERVER=$GAD_SERVER\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := Claude{Gad: gad, Server: "central", Home: "/data/my gad"}
	if _, err := c.Run(context.Background(), Request{Dir: dir, Prompt: "p", Schema: "{}", Session: "serve-r1"}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(saw)
	if err != nil {
		t.Fatal(err)
	}
	if want := "GAD_HOME=/data/my gad GAD_SERVER=central\n"; string(got) != want {
		t.Errorf("gad said %q, want %q", got, want)
	}
}

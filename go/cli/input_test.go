package cli

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// TestNoInput: a command run without its input says what it wants and exits 2, whether stdin is empty or a terminal,
// where reading would wait for someone to type.
func TestNoInput(t *testing.T) {
	t.Parallel()
	const id = "0193b0a0-0000-7000-8000-000000000001"
	for _, tc := range []struct{ cmd, want string }{
		{"plans render", "want a <plan-id>, or a plan document inline or on stdin"},
		{"plans convert --slug demo", "want a markdown plan: a file, or on stdin"},
		{"plans create", "or a markdown plan on stdin"},
		{"plans update demo", wantFields},
		{"plans replace demo", `{"old": …, "new": …}, inline or on stdin`},
		{"requests create", wantJSON},
		{"requests update 1", wantFields},
		{"machines update mini", "want the fields to change"},
		{"artifacts create", wantJSON},
		{"blockers create", wantJSON},
		{"comments create", wantJSON},
		{"links create", wantJSON},
		{"notes create", wantJSON},
		{"phases create", wantJSON},
		{"tasks create", wantJSON},
		{"artifacts update " + id, wantFields},
		{"blockers update " + id, wantFields},
		{"comments update " + id, wantFields},
		{"links update " + id, wantFields},
		{"notes update " + id, wantFields},
		{"phases update " + id, wantFields},
		{"tasks update " + id, wantFields},
		{"tasks update", "want <task-id> [json], or a body with several tasks on stdin"},
		{"tasks delete", "want <task-id>…, or a body with a tasks list on stdin"},
		{"tasks move", "or a body with several tasks on stdin"},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			t.Parallel()
			args := strings.Fields(tc.cmd)
			if args[1] != "convert" {
				args = append(args, "--db", t.TempDir()+"/gad.db")
			}
			check := func(stdin io.Reader, what string) {
				var out, errb bytes.Buffer
				done := make(chan int, 1)
				go func() {
					done <- Run(Env{
						Stdin: stdin, Stdout: &out, Stderr: &errb,
						Getenv: func(k string) string { return map[string]string{"GAD_SESSION": "human"}[k] },
					}, args)
				}()
				select {
				case code := <-done:
					stderr := strings.TrimPrefix(errb.String(), "gad: warning: "+notesGoing+"\n") // gad notes, the old name
					if name := args[0] + " " + args[1]; code != ExitUsage || out.Len() > 0 ||
						!strings.HasPrefix(stderr, "gad: "+name+": want ") || !strings.Contains(stderr, tc.want) {
						t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 2 and %q", what, code, out.String(), errb.String(), tc.want)
					}
				case <-time.After(20 * time.Second):
					t.Fatalf("%s: still waiting for input", what)
				}
			}
			check(strings.NewReader("\n"), "empty stdin")
			// The controlling side of a new pseudo-terminal: a read of it waits, as on a person's terminal.
			tty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
			if err != nil {
				t.Skipf("no pseudo-terminal here: %v", err)
			}
			defer tty.Close() //nolint:errcheck // nothing was written
			check(tty, "a terminal")
		})
	}
}

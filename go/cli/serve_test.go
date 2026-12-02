package cli

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestServeUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"serve", "--help"}, ExitOK, "gad serve "},
		{[]string{"help", "serve"}, ExitOK, "gad serve "},
		{[]string{"serve", "x"}, ExitUsage, "gad: serve: takes no arguments\n  see: gad serve --help"},
		{[]string{"serve", "--port", "65536"}, ExitUsage, "gad: serve: --port 65536: want 0 to 65535"},
		{[]string{"serve", "--nope"}, ExitUsage, "gad: serve: flag provided but not defined"},
	} {
		code, stdout, stderr := run(t, nil, tc.args...)
		if code != tc.code || stdout != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: exit %d, stdout %q, stderr %q; want exit %d and %q", tc.args, code, stdout, stderr, tc.code, tc.want)
		}
	}
}

// TestServePortTaken: it says so and never picks another port, nor makes the database.
func TestServePortTaken(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close() //nolint:errcheck // test cleanup
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	db := filepath.Join(t.TempDir(), "gad.db")
	code, _, stderr := run(t, nil, "serve", "--port", port, "--db", db)
	if want := "gad: serve: port " + port + " is in use; give another with --port\n"; code != ExitError || stderr != want {
		t.Errorf("exit %d, stderr %q; want 1 and %q", code, stderr, want)
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Errorf("the database was made: %v", err)
	}
}

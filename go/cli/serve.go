package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"gad/api"
	"gad/internal/config"
)

const defaultPort = 4321

// runServe is `gad serve`: the API and the web page, on this machine only, until interrupted.
func runServe(env Env, args []string) int {
	env.cmd = "serve"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("serve"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad serve")
	dbPath := dbFlag(env, fs)
	port := fs.Int("port", defaultPort, "the port to listen on")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 0 {
		return usageError(env, "serve: takes no arguments")
	}
	if *port < 0 || *port > 65535 {
		return usageError(env, "serve: --port %d: want 0 to 65535 (0 picks a free one)", *port)
	}

	// Before the database, so a second `gad serve` fails without touching it.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return fail(env, "serve: port %d is in use; give another with --port", *port)
	}
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	defer ln.Close() //nolint:errcheck // Serve closes it; this is for the returns before that
	st, err := openStore(env, *dbPath)
	if err != nil {
		return fail(env, "serve: %v", err)
	}
	defer st.Close() //nolint:errcheck // the server only reads

	days := config.DefaultStaleDays
	if env.Config != nil {
		days = env.Config.StaleDays
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{
		Handler:           api.New(api.Config{Store: st, StaleDays: days, Now: env.Now}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	fmt.Fprintf(env.Stderr, "Serving %s at http://%s (Ctrl-C to stop)\n", *dbPath, ln.Addr()) //nolint:errcheck // stderr: nowhere left to report a failed write

	select {
	case err := <-failed:
		return fail(env, "serve: %v", err)
	case <-ctx.Done():
	}
	stop() // a second Ctrl-C kills gad at once
	// Requests take milliseconds; anything still open after this is an idle browser connection.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close() // gave up waiting; exiting closes the connections anyway
	}
	return ExitOK
}

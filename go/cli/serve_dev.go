package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gad/internal/config"
)

// envServePlain, when set, makes a local gad serve as an installed one does. ui/dev.js sets it on the
// gad it runs, which would otherwise start another dev server.
const envServePlain = "GAD_SERVE_PLAIN"

// envDevPagePort is the port Vite serves the page on, which ui/dev.js sets for the gad it runs: that gad then opens no
// page port of its own, and its API takes the page's calls from Vite's. It's read only with envServePlain.
const envDevPagePort = "GAD_SERVE_DEV_PAGE_PORT"

// builtIn is the checkout of gad's own repo that this gad was built in. It's empty for an installed gad.
func (env Env) builtIn() (string, error) {
	if env.Config == nil {
		return "", nil
	}
	return env.builtInFor(env.Config)
}

// builtInFor is builtIn with the config given: only its GlobalDir is used.
func (env Env) builtInFor(c *config.Resolved) (string, error) {
	root, ok, err := c.BuiltIn(env.exe(), env.Getenv("HOME"))
	if err != nil || !ok {
		return "", err
	}
	// Another repo can have a .config/gad too, and a gad installed inside it.
	for _, f := range []string{"ui/dev.js", "go/api/server.go"} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			return "", nil //nolint:nilerr // not gad's repo
		}
	}
	return root, nil
}

// LoadConfig loads the config for cwd, for this gad: one built in a checkout of gad's repo uses that checkout's own database
// unless told otherwise (config.LoadBuild). When gad can't tell where it was built, it goes on as an installed one, and the
// warning says so: mayUpgrade still keeps it from upgrading the shared database.
func LoadConfig(env Env, cwd string) (c *config.Resolved, warning string, err error) {
	d, err := config.Defaults(env.Getenv)
	if err != nil {
		return nil, "", err
	}
	build, err := env.builtInFor(d)
	if err != nil {
		warning = fmt.Sprintf("can't tell whether this gad was built in a checkout, so it uses the database an installed one would: %v", err)
	}
	c, err = config.LoadBuild(env.Getenv, cwd, build)
	return c, warning, err
}

// devRoot is the checkout that `gad serve` runs in dev mode for: the one this gad was built in, if any.
func devRoot(env Env) (string, error) {
	if env.Getenv(envServePlain) != "" {
		return "", nil
	}
	return env.builtIn()
}

// hasNode reports whether Node is installed, which dev mode needs.
func hasNode() bool {
	_, err := exec.LookPath("node")
	return err == nil
}

// servesDev reports whether `gad serve` runs in dev mode here, as runServe decides it.
func servesDev(env Env) bool {
	root, err := devRoot(env)
	return err == nil && root != "" && hasNode()
}

// serveDev is `gad serve` in dev mode: root's ui/dev.js, which runs Vite's dev server for the page and
// a `gad serve` for the API, rebuilt when go/ changes.
func serveDev(env Env, fs *flag.FlagSet, root string) int {
	tagged(env, tagUI, "Local gad, built in %s: starting in dev mode, which follows changes in ui/ and go/", root)
	if env.Logger != nil {
		env.Logger.Info("dev mode", "root", root)
	}
	// Only the flags that were given: dev.js has its own default ports, the checkout's. It runs in this
	// directory, so relative paths, and the repo whose plans it shows, stay the same.
	node := []string{"node", filepath.Join(root, "ui", "dev.js")}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "db" || f.Name == "dir" || f.Name == "port" || f.Name == "api-port" {
			node = append(node, "--"+f.Name+"="+f.Value.String())
		}
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	for _, c := range [][]string{{"make", "-s", "-C", root, "ui/node_modules"}, node} {
		cmd := exec.CommandContext(ctx, c[0], c[1:]...) //nolint:gosec // the dev server of the checkout this gad was built in
		// The terminal itself when there is one, so that the colors stay. gad's stdout is only for JSON.
		out := unwrapStderr(env.Stderr)
		cmd.Stdout, cmd.Stderr = out, out
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) } // dev.js then stops its gad
		cmd.WaitDelay = 5 * time.Second
		err := cmd.Run()
		if ctx.Err() != nil {
			return ExitOK // Ctrl-C
		}
		if err != nil {
			return fail(env, "serve: dev mode: %s: %v", c[0], err)
		}
	}
	return ExitOK
}

// The tags that start gad serve's lines, as in ui/dev.js: the API's and the page's, equally wide.
const (
	tagAPI = "[api]"
	tagUI  = "[ui ]"
)

// tagged prints a line to stderr after its tag, which is in color on a terminal (unless NO_COLOR is set).
func tagged(env Env, tag, format string, a ...any) {
	if f, ok := unwrapStderr(env.Stderr).(*os.File); ok && os.Getenv("NO_COLOR") == "" {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			color := map[string]string{tagAPI: "94", tagUI: "92"}[tag] // bright blue, bright green
			tag = "\x1b[" + color + "m" + tag + "\x1b[39m"
		}
	}
	fmt.Fprintf(env.Stderr, tag+" "+format+"\n", a...) //nolint:errcheck // stderr: nowhere left to report a failed write
}

// unwrapStderr is the writer under the one that copies stderr to the log.
func unwrapStderr(w io.Writer) io.Writer {
	if s, ok := w.(*stderrLog); ok {
		return s.w
	}
	return w
}

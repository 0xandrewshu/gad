package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"gad/internal/config"
	"gad/internal/logx"
	"gad/internal/service"
)

// gad daemon keeps gad serve running in the background, for the database that repos share

const (
	// comeUp is how long the daemon may take to show its page. It may first have to upgrade the database.
	comeUp = 30 * time.Second
	// settle is how long it may take to have a process at all. One that's gone after that has failed, and the
	// service manager is waiting to try again.
	settle = 2 * time.Second
)

// IsDaemon reports whether args are a gad daemon command, which is about the installed gad and the shared
// database, whatever repo it's run in.
func IsDaemon(args []string) bool { return len(args) > 0 && args[0] == "daemon" }

// DaemonConfig is the config the daemon will have: no repo's, and nothing that's only set in this shell. Stopping
// the daemon needs none, and neither does gad uninstall, so a config that can't be read is only a warning then.
func DaemonConfig(getenv func(string) string, args []string) (cfg *config.Resolved, warning string, err error) {
	cfg, err = config.Load(func(k string) string {
		if k == "GAD_DB" || k == "GAD_UI_PORT" || k == "GAD_API_PORT" || k == "GAD_SERVER" && len(args) > 1 && args[1] != "poll" {
			return ""
		}
		return getenv(k)
	}, "/")
	if err != nil && IsUninstall(args) {
		warning = fmt.Sprintf("config: %v. Uninstalling without it", err)
		cfg, err = config.Defaults(getenv)
	}
	if err != nil && len(args) > 1 && args[1] == "stop" {
		warning = fmt.Sprintf("config: %v. Stopping the daemon without it", err)
		cfg, err = config.Defaults(getenv)
	}
	return cfg, warning, err
}

// The daemon's status, in daemonStatus.Status.
const (
	daemonUp    = "up"    // its page answers
	daemonDown  = "down"  // it isn't installed: gad daemon stop, or never started
	daemonError = "error" // it's installed, but its page doesn't answer: starting, crashing, or another server has its port
)

// daemonStatus is what every gad daemon command prints.
type daemonStatus struct {
	Status    string `json:"status"`     // daemonUp, daemonDown or daemonError
	Installed bool   `json:"installed"`  // it starts at login
	Running   bool   `json:"running"`    // its page answers
	URL       string `json:"url"`        // the page's; "" when it isn't installed
	APIURL    string `json:"api_url"`    // where it answers other machines; "" when not known
	Version   string `json:"version"`    // the gad that runs; "" when none does
	StartedAt string `json:"started_at"` // when the gad that runs started, RFC 3339; "" when none does, or it's a gad that doesn't say
	PID       int    `json:"pid"`
	DB        string `json:"db"`
	Log       string `json:"log"`
	Service   string `json:"service"` // the service manager's file
	// Of a client machine's daemon, which polls a server instead of showing a page: the server's URL, when it last
	// answered, and why the last poll failed.
	Server   string `json:"server,omitempty"`
	PolledAt string `json:"polled_at,omitempty"`
	Problem  string `json:"problem,omitempty"`
}

func localURL(port int) string {
	return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// served is the version and process of the gad serve on port, or "" when there's none. port is its API's, or its
// page's, which says in /config.json where the API is.
func served(ctx context.Context, port int) (version string, pid int) {
	s := servedAt(ctx, port, "/api/version")
	if s.PID == 0 {
		if c := servedAt(ctx, port, "/config.json"); c.APIPort != 0 {
			s = servedAt(ctx, c.APIPort, "/api/version")
		}
	}
	return s.Version, s.PID
}

// askDaemon is the port the daemon in s answers its API on, and what it says there: its API port, which a service
// written before there were two doesn't name and gad serve then takes from the config; else its page's, where a daemon
// older than the API port has its API; else the one its page names, for a gad serve that had to move its API. 0 when none
// answers as the daemon.
func (env Env) askDaemon(ctx context.Context, s service.State) (port int, v servedInfo) {
	api := s.APIPort
	if api == 0 {
		api = env.Config.ServeAPIPort
	}
	for _, p := range []int{api, s.Port} {
		if v = servedAt(ctx, p, "/api/version"); v.PID == s.PID {
			return p, v
		}
	}
	if p := servedAt(ctx, s.Port, "/config.json").APIPort; p != 0 {
		if v = servedAt(ctx, p, "/api/version"); v.PID == s.PID {
			return p, v
		}
	}
	return 0, servedInfo{}
}

// servedInfo is what a gad serve says about itself.
type servedInfo struct {
	Version   string `json:"version"`
	PID       int    `json:"pid"`
	APIPort   int    `json:"api_port"`   // only at /api/server and the page's /config.json, which say where the API is
	StartedAt string `json:"started_at"` // only at /api/server, which a gad before v0.7.0 doesn't have
}

// servedAt is what the gad serve on port says about itself at path; zero when there's none.
func servedAt(ctx context.Context, port int, path string) servedInfo {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, localURL(port)+path, nil)
	if err != nil {
		return servedInfo{}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return servedInfo{}
	}
	defer resp.Body.Close() //nolint:errcheck // only read
	var v servedInfo
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v) != nil {
		return servedInfo{}
	}
	return v
}

func (env Env) services() (*service.Manager, error) {
	if env.Services == nil {
		return nil, service.ErrUnavailable
	}
	return env.Services()
}

func (env Env) daemonStatus(ctx context.Context, m *service.Manager) (daemonStatus, error) {
	s, err := m.State(ctx)
	d := daemonStatus{
		Installed: s.Installed, PID: s.PID, Service: s.File,
		DB: env.Config.SharedDB, Log: filepath.Join(env.Config.GlobalDir, "logs", logx.FileName),
	}
	if s.Installed && s.Port == 0 {
		env.pollStatus(&d, s.PID)
		return d, err
	}
	if s.Installed {
		d.URL = localURL(s.Port)
	}
	if s.APIPort != 0 {
		d.APIURL = localURL(s.APIPort)
	}
	if s.PID != 0 && s.Port != 0 {
		// Another gad serve may have taken a port, while the daemon is still trying to.
		if at, v := env.askDaemon(ctx, s); at != 0 {
			d.Version, d.Running = v.Version, true
			// /api/version, which open pages ask every 2 seconds, doesn't say when it started.
			if a := servedAt(ctx, at, "/api/server"); a.PID == s.PID {
				d.StartedAt = a.StartedAt
				if a.APIPort != 0 {
					d.APIURL = localURL(a.APIPort)
				}
			}
		}
	}
	switch {
	case d.Running:
		d.Status = daemonUp
	case d.Installed:
		d.Status = daemonError
		d.Problem = env.whyStopped()
	default:
		d.Status = daemonDown
	}
	return d, err
}

// printDaemon prints d: as text, or as JSON with --json.
func printDaemon(env Env, d daemonStatus, asJSON bool) int {
	if asJSON {
		return output(env, encodeIndented(map[string]daemonStatus{"daemon": d}))
	}
	return output(env, presented(false, d, writeDaemon))
}

func writeDaemon(w io.Writer, d daemonStatus) error {
	if d.Server != "" {
		return writePolling(w, d)
	}
	state := "not installed"
	switch {
	case d.Running:
		state = fmt.Sprintf("running at %s (gad %s, pid %d)", d.URL, d.Version, d.PID)
	case d.Installed && d.PID != 0:
		state = fmt.Sprintf("installed, starting or failing (pid %d), at %s", d.PID, d.URL)
	case d.Installed:
		state = "installed, not running, at " + d.URL
	}
	status := d.Status
	switch {
	case d.Status == daemonError && d.Problem != "":
		status += ": it stopped. " + d.Problem
	case d.Status == daemonError:
		status += ": its page doesn't answer. See the log"
	}
	return writeFields(w, "", field{"Status", status}, field{"Daemon", state}, field{"API", d.APIURL}, field{"Started", startedAt(d.StartedAt)},
		field{"Database", d.DB}, field{"Log", d.Log}, field{"Service file", d.Service})
}

// startedAt is an RFC 3339 time in the local zone, and how long ago, or "" for none.
func startedAt(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return fmt.Sprintf("%s (%s ago)", t.Local().Format("2006-01-02 15:04:05 MST"), time.Since(t).Round(time.Second))
}

// daemonPorts are the ports a daemon is started on, and which of them the user gave.
type daemonPorts struct {
	page, api           int
	pageGiven, apiGiven bool
}

// daemonCommand parses what start, restart, stop and status have in common. A nil manager means: return code.
// ports is nil for a command that takes none.
func daemonCommand(env Env, verb string, args []string, ports *daemonPorts, asJSON *bool) (m *service.Manager, code int) {
	name := "daemon " + verb
	fs := newFlagSet(env, "gad "+name)
	fs.BoolVar(asJSON, "json", false, jsonUsage)
	if ports != nil && env.Config != nil {
		fs.IntVar(&ports.page, "port", env.Config.ServePort, "the port to show the page on (default: serve.port from the global config, else 8989)")
		fs.IntVar(&ports.api, "api-port", env.Config.ServeAPIPort, "the API's port, for the page and other machines (default: serve.api_port from the global config, else 8990)")
	}
	pos, code, done := parseFlags(fs, args)
	if done {
		return nil, code
	}
	if len(pos) > 0 {
		return nil, usageError(env, "%s: takes no arguments", name)
	}
	if cfg, code := loadedConfig(env, name); cfg == nil {
		return nil, code
	}
	if ports != nil {
		fs.Visit(func(f *flag.Flag) {
			ports.pageGiven = ports.pageGiven || f.Name == "port"
			ports.apiGiven = ports.apiGiven || f.Name == "api-port"
		})
		if ports.page < 1 || ports.page > 65535 {
			return nil, usageError(env, "%s: --port %d: want 1 to 65535", name, ports.page)
		}
		if ports.api < 1 || ports.api > 65535 {
			return nil, usageError(env, "%s: --api-port %d: want 1 to 65535", name, ports.api)
		}
	}
	m, err := env.services()
	if err != nil {
		return nil, daemonFail(env, name, err)
	}
	return m, ExitOK
}

func daemonFail(env Env, name string, err error) int {
	if errors.Is(err, service.ErrUnavailable) {
		return fail(env, "%s: %v. gad serve works without one, in a terminal that stays open", name, err)
	}
	return fail(env, "%s: %v", name, err)
}

// runDaemonStart has the service manager run gad serve, now and at each login, and waits for its page. It
// replaces a daemon that's there.
func runDaemonStart(env Env, args []string) int {
	var ports daemonPorts
	var asJSON bool
	m, code := daemonCommand(env, "start", args, &ports, &asJSON)
	if m == nil {
		return code
	}
	return startDaemon(env, m, "start", ports, false, asJSON)
}

// runDaemonRestart stops the daemon and starts it again, on the ports it had unless --port or --api-port says another.
// With no daemon, it starts one.
func runDaemonRestart(env Env, args []string) int {
	var ports daemonPorts
	var asJSON bool
	m, code := daemonCommand(env, "restart", args, &ports, &asJSON)
	if m == nil {
		return code
	}
	return startDaemon(env, m, "restart", ports, true, asJSON)
}

// startDaemon installs the daemon on ports, in place of the one that's there, and waits for its page. keep: the one
// that's there keeps its own ports, where none was given.
func startDaemon(env Env, m *service.Manager, verb string, ports daemonPorts, keep, asJSON bool) int {
	name := "daemon " + verb
	_, exe, err := env.installed()
	if err != nil { // its own words are about updating
		return fail(env, "%s: the daemon has to be an installed release, and this gad (%s, %s) isn't one. "+
			"Use the gad on your PATH, or install one: docs/releasing.md", name, env.exe(), buildVersion())
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	unlock, err := m.Lock()
	if err != nil {
		return daemonFail(env, name, err)
	}
	defer unlock()
	was, err := m.State(ctx)
	if err != nil {
		return daemonFail(env, name, err)
	}
	path := env.Getenv("PATH")
	if env.Config.Server != "" {
		return startPoller(ctx, env, m, name, exe, path, asJSON)
	}
	if keep && was.Installed {
		if !ports.pageGiven && was.Port != 0 {
			ports.page = was.Port
		}
		if !ports.apiGiven && was.APIPort != 0 {
			ports.api = was.APIPort
		}
	}
	// A service from before there were two ports may have its page on the API's usual one: its API moves to the next.
	old := was.Installed && was.APIPort == 0 && was.Port == ports.page
	if old && ports.page == ports.api && !ports.apiGiven && ports.page < 65535 {
		ports.api++
	}
	if ports.page == ports.api {
		return usageError(env, "%s: the page and the API need a port each, and both are %d", name, ports.page)
	}
	for _, p := range []struct {
		port int
		flag string
	}{{ports.page, "--port"}, {ports.api, "--api-port"}} {
		if !daemonHasPort(ctx, was, p.port) {
			if err := portFree(ctx, p.port, p.flag); err != nil {
				return fail(env, "%s: %v", name, err)
			}
		}
	}
	// Only launchd needs this file. It starts empty, so what's in it is about this start.
	logs := filepath.Join(env.Config.GlobalDir, "logs")
	errLog := filepath.Join(logs, "daemon.err")
	if err := os.MkdirAll(logs, 0o700); err != nil {
		return fail(env, "%s: %v", name, err)
	}
	if err := os.Remove(errLog); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fail(env, "%s: %v", name, err)
	}
	if err := m.Install(ctx, service.Spec{Exe: exe, Port: ports.page, APIPort: ports.api, Home: env.Config.GlobalDir, ErrLog: errLog, Path: path}); err != nil {
		return daemonFail(env, name, err)
	}
	d, err := env.awaitDaemon(ctx, m)
	if err != nil {
		// Left there, the service manager would go on trying, now and at each login.
		if _, undo := m.Remove(context.WithoutCancel(ctx)); undo != nil {
			return fail(env, "%s: %v. It couldn't be removed either: %v", name, err, undo)
		}
		return fail(env, "%s: %v, so it's removed again. See %s%s", name, err, d.Log, orErrLog(errLog))
	}
	if verb == "restart" && !was.Installed {
		fmt.Fprintln(env.Stderr, "There was no daemon to restart, so it's started") //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	if cwd, err := env.Getwd(); err == nil {
		if here, _, err := LoadConfig(env, cwd); err == nil && here.DBPath != d.DB {
			fmt.Fprintf(env.Stderr, "The daemon shows the shared database, %s. Here, gad uses another one, %s: to see that, run gad serve\n", d.DB, here.DBPath) //nolint:errcheck // stderr: nowhere left to report a failed write
		}
	}
	return printDaemon(env, d, asJSON)
}

// daemonHasPort reports whether the daemon that was there may have port, so portFree would only find it there. Another
// gad serve answering on the port means it's not the daemon's: replacing the daemon then would only fail. A port of its
// service file where nothing answers is still the daemon's, which may be starting or stuck: restarting it is the way out.
func daemonHasPort(ctx context.Context, was service.State, port int) bool {
	if was.PID == 0 {
		return false
	}
	_, pid := served(ctx, port)
	return pid == was.PID || pid == 0 && (was.Port == port || was.APIPort == port)
}

func orErrLog(path string) string {
	if info, err := os.Stat(path); err == nil && info.Size() > 0 {
		return " and " + path
	}
	return ""
}

// portFree says who has port, if someone does. flagName is the flag that would give another.
func portFree(ctx context.Context, port int, flagName string) error {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err == nil {
		return ln.Close()
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		return err
	}
	if v, _ := served(ctx, port); v != "" {
		return fmt.Errorf("a gad serve is already running on port %d: stop it first, or give another port with %s", port, flagName)
	}
	return fmt.Errorf("port %d is in use; give another with %s", port, flagName)
}

// awaitDaemon waits until the daemon that was just installed answers.
func (env Env) awaitDaemon(ctx context.Context, m *service.Manager) (daemonStatus, error) {
	begin := time.Now()
	for {
		d, err := env.daemonStatus(ctx, m)
		switch took := time.Since(begin); {
		case err != nil:
			return d, err
		case d.Running:
			return d, nil
		case took > settle && d.PID == 0:
			return d, errors.New("gad serve stopped right after it started")
		case took > comeUp:
			return d, fmt.Errorf("it didn't answer within %s", comeUp)
		}
		select {
		case <-ctx.Done():
			return d, errors.New("interrupted")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// runDaemonStop stops the daemon and removes its service. It's fine when there's none.
func runDaemonStop(env Env, args []string) int {
	var asJSON bool
	m, code := daemonCommand(env, "stop", args, nil, &asJSON)
	if m == nil {
		return code
	}
	unlock, err := m.Lock()
	if err != nil {
		return daemonFail(env, "daemon stop", err)
	}
	defer unlock()
	ctx := context.Background()
	was, err := m.Remove(ctx)
	if err != nil {
		return daemonFail(env, "daemon stop", err)
	}
	if !was {
		fmt.Fprintln(env.Stderr, "There was no daemon to stop") //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	d, err := env.daemonStatus(ctx, m)
	if err != nil {
		return daemonFail(env, "daemon stop", err)
	}
	return printDaemon(env, d, asJSON)
}

// runDaemonStatus prints whether there's a daemon, and where.
func runDaemonStatus(env Env, args []string) int {
	var asJSON bool
	m, code := daemonCommand(env, "status", args, nil, &asJSON)
	if m == nil {
		return code
	}
	d, err := env.daemonStatus(context.Background(), m)
	if err != nil {
		return daemonFail(env, "daemon status", err)
	}
	return printDaemon(env, d, asJSON)
}

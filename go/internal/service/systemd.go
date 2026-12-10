package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// unit names the service to systemd.
const unit = "gad.service"

// systemd runs a user unit: a service of one user, while they're logged in, or always with lingering on.
type systemd struct {
	file string
	run  Run
}

func (systemd) render(s Spec) string {
	command := "serve --port=" + strconv.Itoa(s.Port) + " --api-port=" + strconv.Itoa(s.APIPort)
	if s.Poll {
		command = "daemon poll"
	}
	// % starts a specifier in a unit, also inside quotes.
	quote := func(v string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(v) + `"`
	}
	path := ""
	if s.Path != "" {
		path = " " + quote("PATH="+s.Path)
	}
	// It runs in / so that it's in no repo. An empty GAD_DB is none, whatever the user's systemd has. A clean
	// exit is someone stopping it, so it stays stopped.
	return `# ` + marker + `. To remove it: gad daemon stop
[Unit]
Description=gad serve: the web page for your plans

[Service]
ExecStart=` + quote(s.Exe) + ` ` + command + `
WorkingDirectory=/
Environment=` + quote("GAD_HOME="+s.Home) + ` GAD_DB= ` + EnvDaemon + `=1` + path + `
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`
}

func (d systemd) start(ctx context.Context) error {
	if err := d.do(ctx, "daemon-reload"); err != nil {
		return err
	}
	return d.do(ctx, "enable", "--now", unit)
}

// stop can't disable a unit whose file is gone. The link that's then left in default.target.wants does nothing.
func (d systemd) stop(ctx context.Context) error {
	if _, err := os.Stat(d.file); err != nil {
		return d.do(ctx, "stop", unit)
	}
	return d.do(ctx, "disable", "--now", unit)
}

func (d systemd) removed(ctx context.Context) error { return d.do(ctx, "daemon-reload") }

func (d systemd) do(ctx context.Context, args ...string) error {
	_, err := d.ctl(ctx, args...)
	return err
}

func (d systemd) ctl(ctx context.Context, args ...string) (string, error) {
	args = append([]string{"--user"}, args...)
	out, code, err := d.run(ctx, "systemctl", args...)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", fmt.Errorf("%w: this machine has no systemd", ErrUnavailable)
	case err != nil:
		return "", err
	case code != 0 && strings.Contains(out, "Failed to connect to"):
		return "", fmt.Errorf("%w: systemd isn't running for you here (%s). In WSL, turn systemd on in /etc/wsl.conf", ErrUnavailable, strings.TrimSpace(out))
	case code != 0:
		return "", failed(out, code, "systemctl", args...)
	}
	return out, nil
}

// look: a unit whose file was deleted while it runs is still loaded.
func (d systemd) look(ctx context.Context) (loaded, error) {
	out, err := d.ctl(ctx, "show", unit, "--property=LoadState,MainPID,FragmentPath")
	if err != nil {
		return loaded{}, err
	}
	var found loaded
	for line := range strings.Lines(out) {
		switch k, v, _ := strings.Cut(strings.TrimSpace(line), "="); k {
		case "LoadState":
			found.is = v != "not-found"
		case "MainPID":
			found.pid, _ = strconv.Atoi(v) //nolint:errcheck // 0 then
		case "FragmentPath":
			found.from = v
		}
	}
	return found, nil
}

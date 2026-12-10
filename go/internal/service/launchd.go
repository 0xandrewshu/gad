package service

import (
	"context"
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
)

// label names the service to launchd.
const label = "dev.gad.daemon"

// launchd runs a LaunchAgent: a service of one user, while they're logged in.
type launchd struct {
	file   string
	domain string // gui/<uid>
	run    Run
}

func (l launchd) render(s Spec) string {
	text := func(v string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(v)) // a Builder takes every write
		return "<string>" + b.String() + "</string>"
	}
	command := "<string>serve</string>\n\t\t" + text("--port="+strconv.Itoa(s.Port)) + "\n\t\t" + text("--api-port="+strconv.Itoa(s.APIPort))
	if s.Poll {
		command = "<string>daemon</string>\n\t\t<string>poll</string>"
	}
	path := ""
	if s.Path != "" {
		path = "\n\t\t<key>PATH</key>\n\t\t" + text(s.Path)
	}
	// It runs in / so that it's in no repo. An empty GAD_DB is none, whatever the login session has. A clean
	// exit is someone stopping it, so it stays stopped.
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- ` + marker + `. To remove it: gad daemon stop -->
<plist version="1.0">
<dict>
	<key>Label</key>
	` + text(label) + `
	<key>ProgramArguments</key>
	<array>
		` + text(s.Exe) + `
		` + command + `
	</array>
	<key>WorkingDirectory</key>
	<string>/</string>
	<key>EnvironmentVariables</key>
	<dict>
		<key>GAD_HOME</key>
		` + text(s.Home) + `
		<key>GAD_DB</key>
		<string></string>
		<key>` + EnvDaemon + `</key>
		<string>1</string>` + path + `
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
	<key>StandardErrorPath</key>
	` + text(s.ErrLog) + `
</dict>
</plist>
`
}

func (l launchd) start(ctx context.Context) error {
	return l.do(ctx, "bootstrap", l.domain, l.file)
}

func (l launchd) stop(ctx context.Context) error {
	return l.do(ctx, "bootout", l.domain+"/"+label)
}

func (l launchd) removed(context.Context) error { return nil }

func (l launchd) do(ctx context.Context, args ...string) error {
	out, code, err := l.run(ctx, "launchctl", args...)
	if err == nil && code != 0 {
		err = failed(out, code, "launchctl", args...)
	}
	return err
}

var (
	launchdPID  = regexp.MustCompile(`(?m)^\tpid = (\d+)$`)
	launchdPath = regexp.MustCompile(`(?m)^\tpath = (.+)$`)
)

// look uses little of what launchctl prints, which Apple says not to rely on: whether it knows the service, its
// process and its file.
func (l launchd) look(ctx context.Context) (loaded, error) {
	out, code, err := l.run(ctx, "launchctl", "print", l.domain+"/"+label)
	if err != nil || code != 0 {
		return loaded{}, err
	}
	found := loaded{is: true}
	if m := launchdPID.FindStringSubmatch(out); m != nil {
		found.pid, _ = strconv.Atoi(m[1]) //nolint:errcheck // digits
	}
	if m := launchdPath.FindStringSubmatch(out); m != nil {
		found.from = m[1]
	}
	return found, nil
}

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// ServersFileName is the file in the global layer's directory that keeps the token this machine got from each server it
// joined. It's secret, so it's mode 0600 and apart from config.toml, which a
// person shares and edits.
const ServersFileName = "servers.toml"

// ServerToken is what this machine keeps about one server it joined.
type ServerToken struct {
	Token     string `toml:"token"`      // sent as Authorization: Bearer on every command to that server
	MachineID string `toml:"machine_id"` // the machine it was given to, as in machine.toml
	JoinedAt  string `toml:"joined_at"`  // when (RFC 3339, UTC)
}

// CheckServerURL checks a server's url as [servers.<name>] url is checked, and returns it without a trailing slash.
func CheckServerURL(s string) (string, error) { return serverURL(s) }

// ReadTokens reads dir's servers.toml, by server url. It's empty, with no error, when the file doesn't exist.
func ReadTokens(dir string) (map[string]ServerToken, error) {
	path := filepath.Join(dir, ServersFileName)
	tokens := map[string]ServerToken{}
	md, err := toml.DecodeFile(path, &tokens)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return map[string]ServerToken{}, nil
	case err != nil:
		return nil, fmt.Errorf("%s: %w", path, err)
	case len(md.Undecoded()) > 0:
		return nil, fmt.Errorf("%s: unknown key %s", path, md.Undecoded()[0])
	}
	return tokens, nil
}

// SaveToken keeps the token for the server at url, in place of any it had. The file is written whole to a temporary
// file and renamed over the old one, so a crash leaves one or the other, and it's mode 0600 from the start.
func SaveToken(dir, url string, t ServerToken) error {
	tokens, err := ReadTokens(dir)
	if err != nil {
		return err
	}
	tokens[url] = t
	var b bytes.Buffer
	b.WriteString("# The token this machine got from each gad server it joined (gad machines join), by the server's url.\n" +
		"# Secret: anyone with one can act as this machine there. To stop one, run gad machines revoke on the server.\n\n")
	if err := toml.NewEncoder(&b).Encode(tokens); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".servers-*.toml") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // gone after the rename; left only when something failed
	if _, err := f.Write(b.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, ServersFileName))
}

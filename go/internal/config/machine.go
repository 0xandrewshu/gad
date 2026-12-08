package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/BurntSushi/toml"

	"gad/internal/plan"
)

// MachineFileName is the file in the global layer's directory that names this machine. The first gad that writes on the machine makes it; nothing changes it after.
const MachineFileName = "machine.toml"

// Machine is what machine.toml holds.
type Machine struct {
	ID   string `toml:"id"`   // the machine's ID (UUIDv7), as in the machines table of every database it writes to
	Name string `toml:"name"` // its name when the file was written, for a person reading it; `gad machines rename` doesn't change it
}

// ReadMachine reads dir's machine.toml. It returns the zero Machine, and no error, when the file doesn't exist yet.
func ReadMachine(dir string) (Machine, error) {
	path := filepath.Join(dir, MachineFileName)
	var m Machine
	md, err := toml.DecodeFile(path, &m)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Machine{}, nil
	case err != nil:
		return Machine{}, fmt.Errorf("%s: %w", path, err)
	case len(md.Undecoded()) > 0:
		return Machine{}, fmt.Errorf("%s: unknown key %s", path, md.Undecoded()[0])
	case !plan.ValidID(m.ID):
		return Machine{}, fmt.Errorf("%s: id %q isn't a gad ID; delete the file to make a new machine", path, m.ID)
	}
	return m, nil
}

// WriteMachine makes dir's machine.toml. It refuses to replace one: another gad may have just written it.
func WriteMachine(dir string, m Machine) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, MachineFileName)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644) //nolint:gosec // the global config dir, from GAD_HOME or HOME
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s was written by another gad meanwhile; run the command again", path)
	}
	if err != nil {
		return err
	}
	text := "# This machine's ID for gad, made by the first gad that wrote on it. Every change, workspace and run gad\n" +
		"# records names the machine by it. Don't copy this file to another machine: the two would be one machine.\n" +
		"id = " + strconv.Quote(m.ID) + "\n" +
		"name = " + strconv.Quote(m.Name) + "\n"
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

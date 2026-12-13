package release

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// ErrLocked means that another gad is updating.
var ErrLocked = errors.New("another gad is updating right now")

// Lock lets one gad at a time update the gad at exe and write the state in dir, the global directory. Two
// commands can share a gad and not a global directory ($GAD_HOME), so it takes a lock on dir/update.lock and one on
// the directory that exe is in. The system frees them when the process ends, however it ends.
func Lock(dir, exe string) (unlock func(), err error) {
	real, err := filepath.EvalSymlinks(exe) // first: once gad is uninstalled, an update mustn't put dir back
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	state, err := lockFile(filepath.Join(dir, "update.lock"), os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	bin, err := lockFile(filepath.Dir(real), os.O_RDONLY) // the directory itself, so that no file is left beside gad
	if err != nil {
		state()
		return nil, err
	}
	return func() { bin(); state() }, nil
}

func lockFile(path string, flag int) (unlock func(), err error) {
	f, err := os.OpenFile(path, flag, 0o600) //nolint:gosec // in gad's own global dir, or the one gad is in
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // a file descriptor fits an int
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("lock %s: %w", f.Name(), err)
	}
	return func() { _ = f.Close() }, nil
}

// tempPattern names the new gad until it's in place. It isn't install.sh's .gad.XXXXXX, so that
// removeLeftovers never takes a file of that script's.
const tempPattern = ".gad-update-*"

// Install downloads r and puts it in place of the gad at exe. The new one is written beside it, run once,
// and renamed over it: a running gad keeps its file, and after a failure the old one is still there. The
// caller holds the lock.
func (c *Client) Install(ctx context.Context, r *Release, exe string) error {
	real, err := filepath.EvalSymlinks(exe) // replace gad, not a link to it
	if err != nil {
		return err
	}
	dir := filepath.Dir(real)
	removeLeftovers(dir)
	f, err := os.CreateTemp(dir, tempPattern) // before the download, which would be wasted
	if err != nil {
		return fmt.Errorf("can't write to %s, where gad is: %w", dir, err)
	}
	defer os.Remove(f.Name()) //nolint:errcheck // gone once it's renamed
	defer f.Close()           //nolint:errcheck // closed below, unless something failed

	bin, err := c.Download(ctx, r)
	if err != nil {
		return err
	}
	if _, err := f.Write(bin); err != nil {
		return err
	}
	if err := f.Chmod(0o755); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil { // Linux doesn't run a file that's open for writing
		return err
	}
	got, err := versionOf(ctx, f.Name())
	if err != nil {
		return fmt.Errorf("the downloaded gad %s doesn't run: %w", r.Version, err)
	}
	if got != r.Version {
		return fmt.Errorf("the downloaded gad says it's %s, not %s", got, r.Version)
	}
	return os.Rename(f.Name(), real)
}

// removeLeftovers deletes what an update that was killed left in dir.
func removeLeftovers(dir string) {
	old, _ := filepath.Glob(filepath.Join(dir, tempPattern)) //nolint:errcheck // the pattern is fine
	for _, p := range old {
		// An update with another global dir has another lock, so leave a file that may be in use.
		if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.Remove(p)
		}
	}
}

// printedVersion finds the version in what `gad version` prints: JSON up to v0.2.0, and lines since.
var printedVersion = regexp.MustCompile(`(?m)^(?:\s*"version": "|Current version: )([^"\s]+)`)

// Installed is the version of the gad at exe now, which another one may have replaced since this one started. The
// caller holds the lock.
func Installed(ctx context.Context, exe string) (Version, error) { return versionOf(ctx, exe) }

// EnvNoCheck keeps gad version from asking GitHub for the latest release: versionOf only wants the version.
const EnvNoCheck = "GAD_NO_UPGRADE_CHECK"

// versionOf runs the gad at exe to see that it starts, and returns its version. It runs in an empty
// directory that's also its global one, so that no config or log has a part in it.
func versionOf(ctx context.Context, exe string) (Version, error) {
	empty, err := os.MkdirTemp("", "gad-update-")
	if err != nil {
		return Version{}, err
	}
	defer os.RemoveAll(empty) //nolint:errcheck // a temporary directory
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "version") //nolint:gosec // the gad that was just downloaded and checked
	cmd.WaitDelay = 5 * time.Second                 // for something it started that keeps its output open
	cmd.Dir = empty
	cmd.Env = append(os.Environ(), "GAD_HOME="+empty, "GAD_DELEGATED=1", EnvNoCheck+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Version{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	if m := printedVersion.FindSubmatch(out); m != nil {
		if v, ok := ParseVersion(string(m[1])); ok {
			return v, nil
		}
	}
	return Version{}, fmt.Errorf("gad version printed %q", out)
}

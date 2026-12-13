package release

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLockUninstalled: an update that was waiting while gad was uninstalled doesn't make the global directory again.
func TestLockUninstalled(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gad")
	if _, err := Lock(dir, filepath.Join(t.TempDir(), "gone")); err == nil {
		t.Error("it locked a gad that isn't there")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s is there: %v", dir, err)
	}
}

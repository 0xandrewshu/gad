package plan

import (
	"crypto/sha1" //nolint:gosec // git's object name, not a security check
	"encoding/hex"
	"errors"
	"strconv"
)

// FileVersion names a plan file's text: git's name for it, so `git log --find-object` finds a copy that's in git. It's ""
// for a file that isn't there. A write names the version it changes, so that it never goes over one it hasn't seen.
func FileVersion(text []byte) string {
	if text == nil {
		return ""
	}
	h := sha1.New() //nolint:gosec // as above
	h.Write([]byte("blob " + strconv.Itoa(len(text)) + "\x00"))
	h.Write(text)
	return hex.EncodeToString(h.Sum(nil))
}

// ErrStale is a write over a version of a file that the writer hadn't seen.
var ErrStale = errors.New("the file changed since it was read")

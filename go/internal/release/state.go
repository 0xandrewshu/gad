package release

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Files in the global directory, next to update.lock.
const (
	stateFile  = "update.json"
	noticeFile = "update.notice"
)

// retryAfter is how long after a failed check the next one may start.
const retryAfter = time.Hour

// State is what gad remembers about updates, in update.json.
type State struct {
	CheckedAt time.Time `json:"checked_at"`      // the last check, also a failed one
	Latest    string    `json:"latest"`          // the newest release it knows of
	Error     string    `json:"error,omitempty"` // why the last automatic update failed
	// Held is the newest release that the user went back from. Automatic updates pass over it and older ones.
	Held string `json:"held,omitempty"`
	// Announced is the newest prerelease that gad said is out on the channel and repo in AnnouncedOn. The background
	// check never installs one: it says so once, for each newer one. On another channel or repo, it starts again.
	Announced   string `json:"announced,omitempty"`
	AnnouncedOn string `json:"announced_on,omitempty"` // "<channel> <repo>"
}

// LoadState reads dir's update.json. One that's missing or can't be read is an empty State, as if gad had never
// checked.
func LoadState(dir string) State {
	var s State
	b, err := os.ReadFile(filepath.Join(dir, stateFile)) //nolint:gosec // dir is gad's own global dir
	if err != nil || json.Unmarshal(b, &s) != nil {
		return State{}
	}
	return s
}

// Save writes s to dir's update.json, whole or not at all. The caller holds the lock.
func (s State) Save(dir string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(dir, stateFile), append(b, '\n'))
}

// writeWhole writes path so that nobody reads half of it. The caller holds the lock.
func writeWhole(path string, b []byte) error {
	tmp := path + ".tmp" // only the lock's holder writes it
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// Newer is the release that's newer than current, if gad knows of one.
func (s State) Newer(current Version) (Version, bool) {
	v, ok := ParseVersion(s.Latest)
	return v, ok && v.Compare(current) > 0
}

// Wants reports whether an automatic update to v is right: it's newer than current, and not one that the user
// went back from.
func (s State) Wants(v, current Version) bool {
	held, ok := ParseVersion(s.Held)
	return v.Compare(current) > 0 && (!ok || v.Compare(held) > 0)
}

// Due reports whether it's time to check again: every so often, an hour after a failure, and at once when a newer
// release is known and only has to be installed, as after `gad update --check`.
func (s State) Due(now time.Time, every time.Duration, current Version) bool {
	since := now.Sub(s.CheckedAt)
	if since < 0 { // the clock was set back
		return true
	}
	if s.Error != "" {
		return since >= min(every, retryAfter)
	}
	v, ok := s.Newer(current)
	return since >= every || ok && s.Wants(v, current)
}

// LeaveNotice leaves text for the next command to show. The caller holds the lock.
func LeaveNotice(dir, text string) error {
	return writeWhole(filepath.Join(dir, noticeFile), []byte(text))
}

// TakeNotice returns the text that an automatic update left, to one caller only: the one that gets to
// delete the file.
func TakeNotice(dir string) string {
	path := filepath.Join(dir, noticeFile)
	b, err := os.ReadFile(path) //nolint:gosec // dir is gad's own global dir
	if err != nil || os.Remove(path) != nil {
		return ""
	}
	return string(b)
}

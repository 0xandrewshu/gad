package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// The values of update.channel: which builds `gad update` installs and gad says are out. The background check
// installs only releases, whatever the channel.
const (
	ChannelRelease = "release" // releases only
	ChannelRC      = "rc"      // releases, and the alpha, beta and rc builds of update.rc_repo
	ChannelDev     = "dev"     // releases, and the dev builds of update.dev_repo
)

// Update is the global config's [update].
type Update struct {
	Auto  bool          // install new releases without being asked
	Every time.Duration // the least time between two checks
	// Channel is update.channel, a Channel* constant.
	Channel string
	// RCRepo and DevRepo are update.rc_repo and update.dev_repo: the GitHub repos, as owner/name, that the rc and dev
	// channels' prereleases come from. Empty for the repo releases come from.
	RCRepo  string
	DevRepo string
}

var defaultUpdate = Update{Auto: DefaultUpdateAuto, Every: DefaultUpdateHours * time.Hour, Channel: DefaultUpdateChannel}

// DefaultUpdate is [update] as it is with nothing set.
func DefaultUpdate() Update { return defaultUpdate }

// githubRepo is a GitHub repo as owner/name, with the characters GitHub allows in each.
var githubRepo = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9._-]{1,100}$`)

func (u *Update) apply(t updateTable) error {
	if t.Auto != nil {
		u.Auto = *t.Auto
	}
	if h := t.CheckHours; h != nil {
		if *h < 1 || *h > 8760 {
			return fmt.Errorf("%s: must be 1 to 8760, not %d", KeyUpdateHours, *h)
		}
		u.Every = time.Duration(*h) * time.Hour
	}
	if c := t.Channel; c != nil {
		switch *c {
		case ChannelRelease, ChannelRC, ChannelDev:
			u.Channel = *c
		default:
			return fmt.Errorf("%s: must be %q, %q or %q, not %q", KeyUpdateChannel, ChannelRelease, ChannelRC, ChannelDev, *c)
		}
	}
	for _, r := range []struct {
		key  string
		from *string
		to   *string
	}{{KeyUpdateRCRepo, t.RCRepo, &u.RCRepo}, {KeyUpdateDevRepo, t.DevRepo, &u.DevRepo}} {
		if r.from == nil {
			continue
		}
		if !githubRepo.MatchString(*r.from) || strings.HasSuffix(*r.from, "/.") || strings.HasSuffix(*r.from, "/..") {
			return fmt.Errorf("%s: must be a GitHub repo as owner/name, such as acme/gad, not %q", r.key, *r.from)
		}
		*r.to = *r.from
	}
	return nil
}

// AutoUpdate reads only [update] from the global config in dir. Like Handover it ignores keys it
// doesn't know, since it runs before the command is handed to a repo's own build, whose gad may know more of
// them. A file it can't read, or a value that isn't allowed, means no automatic updates: auto may be false
// in there.
func AutoUpdate(dir string) Update {
	var f struct {
		Update updateTable `toml:"update"`
	}
	u := defaultUpdate
	if _, err := toml.DecodeFile(filepath.Join(dir, FileName), &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Update{}
	}
	if err := u.apply(f.Update); err != nil {
		return Update{}
	}
	return u
}

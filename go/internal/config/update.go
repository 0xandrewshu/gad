package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

// Update is the global config's [update].
type Update struct {
	Auto  bool          // install new releases without being asked
	Every time.Duration // the least time between two checks
}

var defaultUpdate = Update{Auto: DefaultUpdateAuto, Every: DefaultUpdateHours * time.Hour}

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

package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestUpdateSettings: Load and AutoUpdate, which is lenient, agree on every config that both can read.
func TestUpdateSettings(t *testing.T) {
	on, off := Update{Auto: true, Every: 24 * time.Hour}, Update{Every: 24 * time.Hour}
	for _, tc := range []struct {
		name, global string
		strict, lax  Update
		loads        bool
		autoSource   string
		hoursSource  string
	}{
		{"no section", "", on, on, true, SourceDefault, SourceDefault},
		{"off", "[update]\nauto = false\n", off, off, true, SourceGlobal, SourceDefault},
		{"on", "[update]\nauto = true\n", on, on, true, SourceGlobal, SourceDefault},
		{"hours", "[update]\ncheck_hours = 6\n", Update{true, 6 * time.Hour}, Update{true, 6 * time.Hour}, true, SourceDefault, SourceGlobal},
		{"off, with a key of a newer gad", "[update]\nauto = false\nnew = 1\n[future]\nx = 1\n", Update{}, off, false, "", ""},
		{"malformed", "[update\n", Update{}, Update{}, false, "", ""},
		{"not a boolean", "[update]\nauto = 1\n", Update{}, Update{}, false, "", ""},
		{"bad hours", "[update]\ncheck_hours = 0\n", Update{}, Update{}, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, global, repo := layout(t, tc.global, "")
			want(t, AutoUpdate(global), tc.lax)
			r, err := Load(env(map[string]string{"HOME": home}), repo)
			if (err == nil) != tc.loads {
				t.Fatalf("Load: %v", err)
			}
			if err != nil {
				return
			}
			want(t, r.Update, tc.strict)
			want(t, r.Sources[KeyUpdateAuto], tc.autoSource)
			want(t, r.Sources[KeyUpdateHours], tc.hoursSource)
			want(t, r.Values[KeyUpdateAuto], any(tc.strict.Auto))
			want(t, r.Values[KeyUpdateHours], any(int(tc.strict.Every.Hours())))
		})
	}
	want(t, AutoUpdate(filepath.Join(t.TempDir(), "none")), on)
}

// TestExampleWithoutUpdate: `gad config init` copies the example to config.toml, where an [update] line would
// stop every gad from before v0.3.0, even with no key under it.
func TestExampleWithoutUpdate(t *testing.T) {
	if strings.Contains(Example, "\n[update]") {
		t.Error("the example has [update], not commented out")
	}
}

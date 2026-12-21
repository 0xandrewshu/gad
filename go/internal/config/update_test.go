package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestUpdateSettings: Load and AutoUpdate, which is lenient, agree on every config that both can read.
func TestUpdateSettings(t *testing.T) {
	on := Update{Auto: true, Every: 24 * time.Hour, Channel: ChannelRelease}
	off := Update{Every: 24 * time.Hour, Channel: ChannelRelease}
	with := func(f func(*Update)) Update { u := on; f(&u); return u }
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
		{"hours", "[update]\ncheck_hours = 6\n", with(func(u *Update) { u.Every = 6 * time.Hour }), with(func(u *Update) { u.Every = 6 * time.Hour }), true, SourceDefault, SourceGlobal},
		{"off, with a key of a newer gad", "[update]\nauto = false\nnew = 1\n[future]\nx = 1\n", Update{}, off, false, "", ""},
		{"malformed", "[update\n", Update{}, Update{}, false, "", ""},
		{"not a boolean", "[update]\nauto = 1\n", Update{}, Update{}, false, "", ""},
		{"bad hours", "[update]\ncheck_hours = 0\n", Update{}, Update{}, false, "", ""},
		{
			"rc channel", "[update]\nchannel = \"rc\"\nrc_repo = \"acme/gad-dev\"\n",
			with(func(u *Update) { u.Channel, u.RCRepo = ChannelRC, "acme/gad-dev" }), with(func(u *Update) { u.Channel, u.RCRepo = ChannelRC, "acme/gad-dev" }), true, SourceDefault, SourceDefault,
		},
		{
			"dev channel", "[update]\nchannel = \"dev\"\ndev_repo = \"acme/gad.dev_2\"\n",
			with(func(u *Update) { u.Channel, u.DevRepo = ChannelDev, "acme/gad.dev_2" }), with(func(u *Update) { u.Channel, u.DevRepo = ChannelDev, "acme/gad.dev_2" }), true, SourceDefault, SourceDefault,
		},
		{"bad channel", "[update]\nchannel = \"beta\"\n", Update{}, Update{}, false, "", ""},
		{"repo without an owner", "[update]\nrc_repo = \"gad\"\n", Update{}, Update{}, false, "", ""},
		{"repo as a URL", "[update]\nrc_repo = \"https://github.com/acme/gad\"\n", Update{}, Update{}, false, "", ""},
		{"repo with a path", "[update]\ndev_repo = \"acme/gad/x\"\n", Update{}, Update{}, false, "", ""},
		{"repo that's a parent", "[update]\ndev_repo = \"acme/..\"\n", Update{}, Update{}, false, "", ""},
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
			want(t, r.Values[KeyUpdateChannel], any(tc.strict.Channel))
			want(t, r.Values[KeyUpdateRCRepo], any(tc.strict.RCRepo))
			want(t, r.Values[KeyUpdateDevRepo], any(tc.strict.DevRepo))
		})
	}
	want(t, AutoUpdate(filepath.Join(t.TempDir(), "none")), on)
}

// TestUpdateChannelSources: gad config show says where the channel and its repos come from.
func TestUpdateChannelSources(t *testing.T) {
	home, _, repo := layout(t, "[update]\nchannel = \"rc\"\nrc_repo = \"acme/gad-dev\"\n", "")
	r, err := Load(env(map[string]string{"HOME": home}), repo)
	if err != nil {
		t.Fatal(err)
	}
	want(t, r.Sources[KeyUpdateChannel], SourceGlobal)
	want(t, r.Sources[KeyUpdateRCRepo], SourceGlobal)
	want(t, r.Sources[KeyUpdateDevRepo], SourceUnset)
}

// TestUpdateChannelNotInRepo: a repo's config can't send its own builds to the updater.
func TestUpdateChannelNotInRepo(t *testing.T) {
	for _, repoConfig := range []string{"[update]\nchannel = \"dev\"\n", "[update]\nrc_repo = \"acme/evil\"\n", "[update]\ndev_repo = \"acme/evil\"\n"} {
		home, _, repo := layout(t, "", repoConfig)
		if _, err := Load(env(map[string]string{"HOME": home}), repo); err == nil || !strings.Contains(err.Error(), "global config only") {
			t.Errorf("%q: Load = %v, want the global-only refusal", repoConfig, err)
		}
	}
}

// TestExampleWithoutUpdate: `gad config init` copies the example to config.toml, where an [update] line would
// stop every gad from before v0.3.0, even with no key under it.
func TestExampleWithoutUpdate(t *testing.T) {
	if strings.Contains(Example, "\n[update]") {
		t.Error("the example has [update], not commented out")
	}
}

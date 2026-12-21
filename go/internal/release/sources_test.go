package release

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gad/internal/release/releasetest"
)

// devRepo is another repo, such as the private one prereleases are tried in.
const devRepo = "acme/gad-dev"

func TestTrack(t *testing.T) {
	for in, want := range map[string]string{
		"v1.2.3": TrackRelease, "v1.2.3-dev.4": TrackDev, "v1.2.3-alpha.1": TrackRC, "v1.2.3-beta.2": TrackRC, "v1.2.3-rc.3": TrackRC,
	} {
		v, ok := ParseVersion(in)
		if !ok || v.Track() != want {
			t.Errorf("%s: track %q, want %q", in, v.Track(), want)
		}
	}
}

// sources is a fake GitHub with releases in gad's own repo, and prereleases of both tracks in a private one.
func sources(t *testing.T) *releasetest.GitHub {
	t.Helper()
	srv := releasetest.New(t)
	srv.Publish(t, "v1.2.0", []byte("v1.2.0"))
	srv.Publish(t, "v1.3.0-alpha.1", []byte("public alpha")) // gad's own may have prereleases too
	srv.Private(devRepo)
	for _, tag := range []string{"v1.1.0", "v1.3.0-dev.1", "v1.3.0-rc.1", "v1.3.0-rc.2", "v1.3.0-dev.2", "v9.0.0"} {
		srv.PublishIn(t, devRepo, tag, []byte("private "+tag))
	}
	srv.PublishDraftIn(t, devRepo, "v1.3.0-rc.3", []byte("draft"))
	return srv
}

// TestNewestOfTrack: each track takes only its own builds from its repo, and a draft isn't one.
func TestNewestOfTrack(t *testing.T) {
	srv := sources(t)
	for _, tc := range []struct {
		name, rc, dev, track, want, from string
	}{
		{"rc, from the private repo", devRepo, devRepo, TrackRC, "v1.3.0-rc.2", devRepo},
		{"dev, from the private repo", devRepo, devRepo, TrackDev, "v1.3.0-dev.2", devRepo},
		{"rc, from gad's own", "", "", TrackRC, "v1.3.0-alpha.1", releasetest.Repo},
		{"dev, from gad's own, which has none", "", "", TrackDev, "", ""},
		{"releases, never from the private repo", devRepo, devRepo, TrackRelease, "v1.2.0", releasetest.Repo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := client(t, srv, "", map[string]string{"GH_TOKEN": releasetest.Token}).Sources(tc.rc, tc.dev)
			r, err := c.Newest(context.Background(), tc.track)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == "" && r != nil:
				t.Errorf("got %s, want none", r.Version)
			case tc.want != "" && (r == nil || r.Version.String() != tc.want || r.Repo != tc.from):
				t.Errorf("got %+v, want %s from %s", r, tc.want, tc.from)
			}
		})
	}
}

// TestPrivateSource: a private repo is asked with a token from the first request, its builds download, and gad's own
// repo still gets none until its limit is reached (the fake fails the test if it does).
func TestPrivateSource(t *testing.T) {
	srv := sources(t)
	c := client(t, srv, "", map[string]string{"GH_TOKEN": releasetest.Token}).Sources(devRepo, "")
	v, _ := ParseVersion("v1.3.0-rc.1")
	r, err := c.Get(context.Background(), v)
	if err != nil || r.Repo != devRepo {
		t.Fatalf("get: %+v, %v", r, err)
	}
	bin, err := c.Download(context.Background(), r)
	if err != nil || string(bin) != "private v1.3.0-rc.1" {
		t.Fatalf("download: %q, %v", bin, err)
	}
	if r, err := c.Latest(context.Background()); err != nil || r.Version.String() != "v1.2.0" || r.Repo != releasetest.Repo {
		t.Errorf("latest: %+v, %v", r, err)
	}
	// A plain version is looked for in gad's own repo only, though the private one has it.
	v, _ = ParseVersion("v9.0.0")
	if _, err := c.Get(context.Background(), v); err == nil || !strings.Contains(err.Error(), "There's no such release") {
		t.Errorf("v9.0.0 from the private repo: %v", err)
	}
}

// TestPrivateSourceTokens: without a token, a private repo can't be read, and says so; a token that's refused is passed
// over for the next one.
func TestPrivateSourceTokens(t *testing.T) {
	srv := sources(t)
	v, _ := ParseVersion("v1.3.0-rc.1")

	c := client(t, srv, "", nil).Sources(devRepo, devRepo)
	if _, err := c.Get(context.Background(), v); !errors.Is(err, ErrNoToken) {
		t.Errorf("no token: %v", err)
	}
	if _, err := c.List(context.Background(), TrackDev); !errors.Is(err, ErrNoToken) {
		t.Errorf("no token, listing: %v", err)
	}

	c = client(t, srv, releasetest.Token, map[string]string{"GH_TOKEN": "another-projects-token"}).Sources(devRepo, "")
	if r, err := c.Get(context.Background(), v); err != nil || r.Version != v {
		t.Errorf("a refused token, then gh's: %+v, %v", r, err)
	}

	c = client(t, srv, "", map[string]string{"GH_TOKEN": "another-projects-token"}).Sources(devRepo, "")
	if _, err := c.Get(context.Background(), v); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("only a refused token: %v", err)
	}
}

// TestNoSourcesAsBefore: without other repos, gad asks only its own, as it always has, and lists nothing to install.
func TestNoSourcesAsBefore(t *testing.T) {
	srv := sources(t)
	c := client(t, srv, "", nil)
	if r, err := c.Latest(context.Background()); err != nil || r.Version.String() != "v1.2.0" {
		t.Errorf("latest: %+v, %v", r, err)
	}
	v, _ := ParseVersion("v1.3.0-alpha.1")
	if r, err := c.Get(context.Background(), v); err != nil || r.Repo != releasetest.Repo {
		t.Errorf("an alpha of gad's own: %+v, %v", r, err)
	}
	if srv.Lists() != 0 {
		t.Errorf("listed %d times", srv.Lists())
	}
}

// TestListOncePerRepo: tracks from the same repo share one read of its list.
func TestListOncePerRepo(t *testing.T) {
	srv := sources(t)
	c := client(t, srv, "", map[string]string{"GH_TOKEN": releasetest.Token}).Sources(devRepo, devRepo)
	for _, track := range []string{TrackRC, TrackDev, TrackRC} {
		if _, err := c.List(context.Background(), track); err != nil {
			t.Fatal(err)
		}
	}
	if n := srv.Lists(); n != 1 {
		t.Errorf("read the list %d times, want 1", n)
	}
	if _, err := c.List(context.Background(), TrackRelease); err != nil || srv.Lists() != 2 {
		t.Errorf("gad's own repo: %v, %d reads", err, srv.Lists())
	}
}

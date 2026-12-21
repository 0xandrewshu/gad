// Package release finds gad's GitHub releases, downloads and checks one, and puts it in place of the
// installed gad. It does what utils/release/external/install.sh does, which installs the first one
package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	repo       = "0xandrewshu/gad"
	defaultAPI = "https://api.github.com"
)

// The most that's read of each answer, so a wrong one can't fill the memory.
const (
	maxJSON    = 4 << 20
	maxSums    = 64 << 10
	maxArchive = 100 << 20
	maxBinary  = 300 << 20
)

// How long one request may take, its body included.
const (
	lookupTimeout   = 20 * time.Second
	downloadTimeout = 5 * time.Minute
)

// Version is a release's number: vX.Y.Z, or a prerelease's, such as vX.Y.Z-alpha.1. The fourth number is the
// prerelease's stage, below zero so that it comes before vX.Y.Z, where it's 0. The fifth is its build, from 1.
type Version [5]int

// stages are what a prerelease can be, in their order. A dev build is an internal one, below the others.
var stages = []string{"dev", "alpha", "beta", "rc"}

var versionRe = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})` +
	`(?:-(` + strings.Join(stages, "|") + `)\.([1-9][0-9]{0,8}))?$`)

// ParseVersion reads v1.2.3 or v1.2.3-alpha.1, also without the v. Anything else, such as a build from source, isn't
// a release.
func ParseVersion(s string) (Version, bool) {
	m := versionRe.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var v Version
	for i := range 3 {
		v[i], _ = strconv.Atoi(m[i+1]) //nolint:errcheck // at most 9 digits
	}
	if m[4] != "" {
		v[3] = slices.Index(stages, m[4]) - len(stages)
		v[4], _ = strconv.Atoi(m[5]) //nolint:errcheck // at most 9 digits
	}
	return v, true
}

func (v Version) String() string {
	s := fmt.Sprintf("v%d.%d.%d", v[0], v[1], v[2])
	if v.Prerelease() {
		s += fmt.Sprintf("-%s.%d", stages[v[3]+len(stages)], v[4])
	}
	return s
}

// Prerelease reports whether v is a dev, alpha, beta or rc build. Nobody gets one without asking for it.
func (v Version) Prerelease() bool { return v[3] < 0 }

// The tracks a build can be on, as Version.Track gives them. They're also the names of the update channels that add
// them to the releases.
const (
	TrackRelease = ""    // vX.Y.Z
	TrackRC      = "rc"  // alpha, beta and rc builds
	TrackDev     = "dev" // dev builds, numbered by themselves, so they don't mix with the others
)

// Track is which of the tracks v is on.
func (v Version) Track() string {
	switch {
	case !v.Prerelease():
		return TrackRelease
	case stages[v[3]+len(stages)] == "dev":
		return TrackDev
	default:
		return TrackRC
	}
}

// Compare is negative when v is older than w, and positive when it's newer.
func (v Version) Compare(w Version) int { return slices.Compare(v[:], w[:]) }

// Release is one GitHub release.
type Release struct {
	Version Version
	Repo    string           // the GitHub repo it's in, as owner/name
	assets  map[string]int64 // file name to asset ID
}

// Client reads gad's releases from GitHub. They're public, so it asks without a token, and takes one only when GitHub's
// hourly limit for requests without one is used up: everyone behind the same address shares that limit.
//
// Prereleases can also come from other repos (Sources), such as a private one. Those are asked with a token from the
// first request, since a private repo answers 404 without one.
type Client struct {
	api     string
	http    *http.Client
	tokens  []func() string         // tried in order once the limit is reached, or for another repo
	token   string                  // the one that worked, or "" while none was needed
	err     error                   // why it can't ask anything
	rcRepo  string                  // where alpha, beta and rc builds come from: "" for repo
	devRepo string                  // where dev builds come from: "" for repo
	theirs  map[string]string       // the token that worked for each other repo, by its name in lower case
	listed  map[string][]releaseDoc // each repo's list of releases, once read, by its name in lower case
}

// NewClient looks for a token where install.sh does: $GH_TOKEN, $GITHUB_TOKEN, then gh's own login.
// One that GitHub refuses is passed over, since a variable can hold another project's token. $GAD_GITHUB_API_URL is
// another address for GitHub's API, and must be https, or on this machine. It isn't install.sh's $GITHUB_API_URL, which can be
// set for other tools: nobody sees where a background update sends the token.
func NewClient(getenv func(string) string) *Client {
	c := &Client{api: defaultAPI, http: &http.Client{CheckRedirect: dropToken}, theirs: map[string]string{}}
	if v := getenv("GAD_GITHUB_API_URL"); v != "" {
		c.api = strings.TrimRight(v, "/")
		if !safeForToken(c.api) {
			c.err = errors.New("$GAD_GITHUB_API_URL must be an https address: a token may be sent there")
		}
	}
	for _, name := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := getenv(name); v != "" {
			c.tokens = append(c.tokens, func() string { return v })
		}
	}
	c.tokens = append(c.tokens, ghToken)
	return c
}

// Sources sets the repos, as owner/name, that the rc and dev tracks' builds come from, such as a private one; "" is gad's
// own. Releases come only from gad's own repo, whatever these are: another repo can't send one to every machine.
func (c *Client) Sources(rc, dev string) *Client {
	c.rcRepo, c.devRepo = rc, dev
	return c
}

// RepoOf is the repo that the builds of a track come from.
func (c *Client) RepoOf(track string) string {
	switch {
	case track == TrackRC && c.rcRepo != "":
		return c.rcRepo
	case track == TrackDev && c.devRepo != "":
		return c.devRepo
	}
	return repo
}

// Own reports whether r is gad's own repo, which is public: it's asked without a token until the limit is reached, and
// it's the only one releases come from.
func Own(r string) bool { return strings.EqualFold(r, repo) }

// ErrNoToken is the error of a request to a repo besides gad's own, when there's no token to ask it with.
var ErrNoToken = errors.New("it's read with a token, and none was found: run gh auth login, or set GH_TOKEN")

// safeForToken reports whether nobody on the way to api can read what's sent: it's https, or on this machine.
func safeForToken(api string) bool {
	u, err := url.Parse(api)
	if err != nil || u.Host == "" {
		return false
	}
	host := u.Hostname()
	return u.Scheme == "https" || u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

// dropToken keeps the token from any other host that GitHub redirects to. By itself, net/http would still send it
// to a subdomain.
func dropToken(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if first := via[0].URL; req.URL.Host != first.Host || req.URL.Scheme != first.Scheme {
		req.Header.Del("Authorization")
	}
	return nil
}

// ghToken is the token that gh has stored, or "" without one.
func ghToken() string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	// With these set, gh prints them instead of its own.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GH_TOKEN=") || strings.HasPrefix(kv, "GITHUB_TOKEN=")
	})
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// statusError is an answer other than 200.
type statusError int

func (s statusError) Error() string {
	return fmt.Sprintf("GitHub answered %d %s", int(s), http.StatusText(int(s)))
}

// limited reports whether GitHub's limit for this caller is used up, so that a token could do better.
func limited(err error) bool {
	var s statusError
	return errors.As(err, &s) && (s == http.StatusForbidden || s == http.StatusTooManyRequests)
}

// refused reports whether GitHub doesn't take the token at all, such as one that has expired.
func refused(err error) bool {
	var s statusError
	return errors.As(err, &s) && s == http.StatusUnauthorized
}

// explain adds to an answer of GitHub's about the repo r what it means for someone who wants a release.
func explain(r string, err error) error {
	var s statusError
	switch {
	case limited(err) && Own(r):
		return fmt.Errorf("%w. Its hourly limit for this network is probably used up: try again later, run gh auth login, or set GH_TOKEN", err)
	case errors.As(err, &s) && s == http.StatusNotFound && Own(r):
		return fmt.Errorf("%w. There's no such release", err)
	case errors.As(err, &s) && s == http.StatusNotFound:
		return fmt.Errorf("%w. There's no such release, or no token found can read %s (GH_TOKEN, GITHUB_TOKEN, then gh's login)", err, r)
	}
	return err
}

// Latest is the newest release that isn't a prerelease. GitHub passes over those itself, as long as they're marked as
// one there: one that isn't would otherwise go to every machine.
func (c *Client) Latest(ctx context.Context) (*Release, error) {
	r, err := c.release(ctx, repo, "latest", "the latest release")
	if err == nil && r.Version.Prerelease() {
		return nil, fmt.Errorf("the latest release of %s is %s, a prerelease that isn't marked as one on GitHub", repo, r.Version)
	}
	return r, err
}

// Get is the release v, from the repo of its track.
func (c *Client) Get(ctx context.Context, v Version) (*Release, error) {
	r, err := c.release(ctx, c.RepoOf(v.Track()), "tags/"+v.String(), "release "+v.String())
	if err == nil && r.Version != v {
		return nil, fmt.Errorf("asked GitHub for release %s and got %s", v, r.Version)
	}
	return r, err
}

// List is the builds of a track in its repo, newest first: of the last 100 that repo published, those on the track,
// without drafts. A build on another track is passed over, so another repo never gives a release.
func (c *Client) List(ctx context.Context, track string) ([]*Release, error) {
	if c.err != nil {
		return nil, c.err
	}
	r := c.RepoOf(track)
	docs, err := c.listRepo(ctx, r)
	if err != nil {
		return nil, err
	}
	var out []*Release
	for _, d := range docs {
		if v, ok := ParseVersion(d.Tag); ok && !d.Draft && v.Track() == track {
			out = append(out, d.release(v, r))
		}
	}
	slices.SortFunc(out, func(a, b *Release) int { return b.Version.Compare(a.Version) })
	return out, nil
}

// listRepo is the last 100 releases r published, read once for each client: tracks from the same repo share it.
func (c *Client) listRepo(ctx context.Context, r string) ([]releaseDoc, error) {
	if docs, ok := c.listed[strings.ToLower(r)]; ok {
		return docs, nil
	}
	body, err := c.fetch(ctx, r, c.api+"/repos/"+r+"/releases?per_page=100", "application/vnd.github+json", maxJSON, lookupTimeout)
	if err != nil {
		return nil, fmt.Errorf("can't list the releases of %s: %w", r, explain(r, err))
	}
	var docs []releaseDoc
	if err := json.Unmarshal(body, &docs); err != nil {
		return nil, fmt.Errorf("can't read GitHub's list of the releases of %s: %w", r, err)
	}
	if c.listed == nil {
		c.listed = map[string][]releaseDoc{}
	}
	c.listed[strings.ToLower(r)] = docs
	return docs, nil
}

// Newest is the newest build of a track, or nil if its repo has none.
func (c *Client) Newest(ctx context.Context, track string) (*Release, error) {
	all, err := c.List(ctx, track)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	return all[0], nil
}

// releaseDoc is what gad reads of a release in GitHub's answer.
type releaseDoc struct {
	Tag    string `json:"tag_name"`
	Draft  bool   `json:"draft"`
	Assets []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"assets"`
}

func (d releaseDoc) release(v Version, r string) *Release {
	out := &Release{Version: v, Repo: r, assets: map[string]int64{}}
	for _, a := range d.Assets {
		out.assets[a.Name] = a.ID
	}
	return out
}

func (c *Client) release(ctx context.Context, r, path, what string) (*Release, error) {
	if c.err != nil {
		return nil, c.err
	}
	body, err := c.fetch(ctx, r, c.api+"/repos/"+r+"/releases/"+path, "application/vnd.github+json", maxJSON, lookupTimeout)
	if err != nil {
		return nil, fmt.Errorf("can't read %s of %s: %w", what, r, explain(r, err))
	}
	var doc releaseDoc
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("can't read GitHub's answer about %s: %w", what, err)
	}
	v, ok := ParseVersion(doc.Tag)
	if !ok {
		return nil, fmt.Errorf("%s of %s is called %q, which isn't vX.Y.Z or a prerelease such as vX.Y.Z-alpha.1", what, r, doc.Tag)
	}
	return doc.release(v, r), nil
}

// fetch gets url, of the repo r. From gad's own repo, it's without a token, or with the one that worked before. When the
// limit is reached, it tries the tokens, and keeps the first that GitHub accepts for the next requests. Another repo
// is asked with a token from the start (fetchTheirs).
func (c *Client) fetch(ctx context.Context, r, url, accept string, limit int64, timeout time.Duration) ([]byte, error) {
	if !Own(r) {
		return c.fetchTheirs(ctx, r, url, accept, limit, timeout)
	}
	body, err := c.get(ctx, url, accept, c.token, limit, timeout)
	if c.token != "" || !limited(err) {
		return body, err
	}
	for _, find := range c.tokens {
		token := find()
		if token == "" {
			continue
		}
		body, tokenErr := c.get(ctx, url, accept, token, limit, timeout)
		if refused(tokenErr) || limited(tokenErr) {
			continue
		}
		if tokenErr == nil {
			c.token = token
		}
		return body, tokenErr
	}
	return nil, err
}

// fetchTheirs gets url, of the repo r that isn't gad's own, with the token that worked for r before, or else with each
// token in turn until one is answered: a private repo answers 404 to a token that can't read it, as to none.
func (c *Client) fetchTheirs(ctx context.Context, r, url, accept string, limit int64, timeout time.Duration) ([]byte, error) {
	key := strings.ToLower(r)
	if token := c.theirs[key]; token != "" {
		return c.get(ctx, url, accept, token, limit, timeout)
	}
	err := ErrNoToken
	for _, find := range c.tokens {
		token := find()
		if token == "" {
			continue
		}
		var body []byte
		body, err = c.get(ctx, url, accept, token, limit, timeout)
		var s statusError
		if err == nil {
			c.theirs[key] = token
			return body, nil
		}
		if !refused(err) && !limited(err) && (!errors.As(err, &s) || s != http.StatusNotFound) {
			return nil, err
		}
	}
	return nil, err
}

// get reads url. The token goes to that host only (dropToken): GitHub redirects a download to its storage host.
func (c *Client) get(ctx context.Context, url, accept, token string, limit int64, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "gad")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint:errcheck // only read
	if res.StatusCode != http.StatusOK {
		return nil, statusError(res.StatusCode)
	}
	return readAll(res.Body, limit)
}

// readAll reads r to its end, which must come within limit bytes.
func readAll(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(b)) > limit {
		return nil, fmt.Errorf("it's over %d bytes", limit)
	}
	return b, err
}

// Download returns r's gad for this platform, after comparing its archive with the release's checksums.
func (c *Client) Download(ctx context.Context, r *Release) ([]byte, error) {
	archive := fmt.Sprintf("gad_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH) // as release-build.sh names it
	sums, err := c.asset(ctx, r, "checksums.txt", maxSums)
	if err != nil {
		return nil, err
	}
	packed, err := c.asset(ctx, r, archive, maxArchive)
	if err != nil {
		return nil, err
	}
	want := "(none listed)"
	for line := range strings.Lines(string(sums)) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == archive {
			want = f[0]
		}
	}
	sum := sha256.Sum256(packed)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("checksum mismatch for %s of %s: want %s, got %s", archive, r.Version, want, got)
	}
	bin, err := unpack(packed)
	if err != nil {
		return nil, fmt.Errorf("%s of %s: %w", archive, r.Version, err)
	}
	return bin, nil
}

func (c *Client) asset(ctx context.Context, r *Release, name string, limit int64) ([]byte, error) {
	id, ok := r.assets[name]
	if !ok {
		return nil, fmt.Errorf("release %s has no %s", r.Version, name)
	}
	from := r.Repo
	if from == "" {
		from = repo
	}
	url := fmt.Sprintf("%s/repos/%s/releases/assets/%d", c.api, from, id)
	b, err := c.fetch(ctx, from, url, "application/octet-stream", limit, downloadTimeout)
	if err != nil {
		return nil, fmt.Errorf("can't download %s of %s: %w", name, r.Version, explain(from, err))
	}
	return b, nil
}

// unpack returns the file gad in a .tar.gz.
func unpack(packed []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("there's no gad in it")
		}
		if err != nil {
			return nil, err
		}
		if h.Name == "gad" && h.Typeflag == tar.TypeReg {
			return readAll(tr, maxBinary)
		}
	}
}

// Package updates checks the public release channel for a newer IPTV OS
// version (roadmap İ-18, plan 02).
//
// The releases are published as GitHub release assets (UPDATE_URL, by
// default https://github.com/IPTVOS/iptvos/releases; a mirror keeps the same
// layout): download/channels/<channel> holds the newest version of the
// channel on its first line, download/channels/<channel>.sig its Ed25519
// signature. The panel only shows a version whose signature matches the
// installation's public key; installing is done by the host (`iptvos
// update`, started as a maintenance job), which verifies the release again.
//
// While the repository is private (docs/release.md) the host keeps a release
// token that only root can read: the panel never sees it. The host then
// reads the channel for the panel (SetHost): the panel writes a request file
// into its data directory, the host's path unit runs `iptvos
// release-channels`, which writes the channel files with their signatures
// and a status line into a directory the panel may only read. The panel
// checks the signature itself, exactly as for a download. A compromised
// panel can do no more than ask for that read again (the host answers at
// most every 30 s).
//
// The panel follows the channel of its own setting (update_channel: stable,
// beta or dev). Stable and beta are the customers' channels; dev (K-247,
// #195) is ours: never offered in the panel, set only on the server
// (`iptvos update --channel dev`). Every check also notes whether the stable
// channel is published at all: until it is, the panel offers only beta.
// Reading the channel files is the only request it makes: no account,
// nothing about the panel is sent (K-117). Never a downgrade: a version
// older than the installed one is not an update.
package updates

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Status is what the panel shows.
type Status struct {
	Current    string     `json:"current"`
	Latest     string     `json:"latest,omitempty"`
	Available  bool       `json:"available"`
	Channel    string     `json:"channel"`
	Configured bool       `json:"configured"`       // an update server is set (installed from a release server)
	Dev        bool       `json:"dev"`              // development build
	Stable     string     `json:"stable,omitempty"` // StablePublished, StableNone; "" until a check could tell
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	// NextCheckAt: when the panel reads the channel by itself next (Run: a minute
	// after the start, then every 2 hours); nil while it does not check.
	NextCheckAt *time.Time `json:"next_check_at,omitempty"`
	Error       string     `json:"error,omitempty"`
}

type Checker struct {
	url, pubPath, current string
	channel               func() string // release channel (Settings › General, may change)
	http                  *http.Client
	// the host reads the channel (SetHost): its directory, the request file
	// and how long to wait for its answer
	hostDir, hostReq string
	hostWait         time.Duration

	mu   sync.Mutex
	st   Status
	next time.Time // the next automatic check (Run)
}

// The release channels: stable and beta for customers, dev for us (K-247).
const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"
	ChannelDev    = "dev"
)

// ValidChannel: a release channel the panel and the host know.
func ValidChannel(ch string) bool {
	return ch == ChannelStable || ch == ChannelBeta || ch == ChannelDev
}

// Status.Stable: the stable channel is published, or it is not (yet).
const (
	StablePublished = "published"
	StableNone      = "none"
)

// errNotPublished: the channel file does not exist (HTTP 404, or the host
// found none).
var errNotPublished = errors.New("not published")

func New(url string, channel func() string, pubPath, current string) *Checker {
	c := &Checker{url: strings.TrimRight(url, "/"), channel: channel, pubPath: pubPath, current: current,
		http: &http.Client{Timeout: 20 * time.Second}}
	c.st = Status{Current: current, Channel: c.ch(), Configured: c.url != "", Dev: IsDev(current)}
	return c
}

// SetHost has the host read the channel when dir exists (the release token
// on a private repository, see above): request is the file the panel writes
// to ask (in its data directory), dir the host's answer.
func (c *Checker) SetHost(dir, request string) {
	c.hostDir, c.hostReq = dir, request
	if c.hostWait == 0 {
		c.hostWait = 45 * time.Second
	}
}

// ViaHost tells whether this server reads the releases with a release
// token (a private repository): the move of Main names the token file in
// the new server's install command (#147).
func (c *Checker) ViaHost() bool { return c.viaHost() }

// viaHost: the host reads the channel now (its directory exists only while
// it keeps a release token).
func (c *Checker) viaHost() bool {
	if c.hostDir == "" || c.hostReq == "" {
		return false
	}
	st, err := os.Stat(c.hostDir)
	return err == nil && st.IsDir()
}

func (c *Checker) ch() string {
	if c.channel != nil {
		if ch := c.channel(); ch != "" {
			return ch
		}
	}
	return "beta"
}

// IsDev tells a development build (e.g. "dev" or "1.0.0-beta.2-dev").
func IsDev(v string) bool { return v == "dev" || strings.HasSuffix(v, "-dev") }

func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ch := c.ch(); ch != c.st.Channel { // the channel was changed: not checked yet
		return Status{Current: c.current, Channel: ch, Configured: c.st.Configured, Dev: c.st.Dev, Stable: c.st.Stable, NextCheckAt: c.nextLocked()}
	}
	st := c.st
	st.NextCheckAt = c.nextLocked()
	return st
}

func (c *Checker) nextLocked() *time.Time {
	if c.next.IsZero() {
		return nil
	}
	n := c.next
	return &n
}

func (c *Checker) setNext(t time.Time) {
	c.mu.Lock()
	c.next = t.UTC()
	c.mu.Unlock()
}

// Run checks shortly after the start and then every `every`.
func (c *Checker) Run(ctx context.Context, every time.Duration) {
	if c.url == "" {
		return
	}
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	c.setNext(time.Now().Add(time.Minute))
	for {
		select {
		case <-ctx.Done():
			c.setNext(time.Time{})
			return
		case <-t.C:
			c.Check(ctx)
			t.Reset(every)
			c.setNext(time.Now().Add(every))
		}
	}
}

var versionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$`)

// Check reads the channel file now. A check cut short by ctx (the request
// ended, or the caller's time ran out) is not recorded: the page keeps its
// last result instead of "context deadline exceeded".
func (c *Checker) Check(ctx context.Context) Status {
	st, _ := c.check(ctx)
	return st
}

// check is Check with its error ("" error: the channel was read); a check cut
// short by ctx changes nothing.
func (c *Checker) check(ctx context.Context) (Status, error) {
	ch := c.ch()
	latest, stable, err := c.fetch(ctx, ch)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		st := c.st
		st.NextCheckAt = c.nextLocked()
		return st, ctx.Err()
	}
	now := time.Now().UTC()
	c.st.CheckedAt, c.st.Channel = &now, ch
	if stable != "" {
		c.st.Stable = stable
	}
	if err != nil {
		c.st.Error = err.Error()
	} else {
		c.st.Error, c.st.Latest = "", latest
		c.st.Available = !c.st.Dev && Newer(latest, c.current)
	}
	st := c.st
	st.NextCheckAt = c.nextLocked()
	return st, err
}

// CheckTimeout is how long a check may take: the downloads, and the host's
// answer while it reads the channels for the panel (hostWait). A caller that
// bounds a check bounds it with this, not less.
func (c *Checker) CheckTimeout() time.Duration {
	d := 30 * time.Second
	if c.viaHost() {
		d += c.hostWait
	}
	return d
}

// ErrStableUnknown: whether the stable channel is published could not be
// told now (the update server or the host did not answer in time).
var ErrStableUnknown = errors.New("could not check the stable channel")

// StableState is whether the stable channel is published (StablePublished,
// StableNone): known once a check saw it published, else it reads the
// channels now (a release may have come since the last check), within
// CheckTimeout. ErrStableUnknown when that read could not tell; without an
// update server it is "" (not published).
func (c *Checker) StableState(ctx context.Context) (string, error) {
	c.mu.Lock()
	s := c.st.Stable
	c.mu.Unlock()
	if s == StablePublished || c.url == "" {
		return s, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.CheckTimeout())
	defer cancel()
	st, err := c.check(ctx)
	if err != nil && ctx.Err() != nil {
		return "", ErrStableUnknown
	}
	if st.Stable == "" {
		return "", ErrStableUnknown
	}
	return st.Stable, nil
}

// fetch reads the channel's signed version, and whether the stable channel
// is published ("" when that could not be told).
func (c *Checker) fetch(ctx context.Context, channel string) (version, stable string, err error) {
	if c.url == "" {
		return "", "", errors.New("no update server (UPDATE_URL)")
	}
	key, err := loadKey(c.pubPath)
	if err != nil {
		return "", "", fmt.Errorf("release key: %w", err)
	}
	read := c.getChannel
	if c.viaHost() {
		if err := c.askHost(ctx); err != nil {
			return "", "", err
		}
		read = c.hostChannel
	}
	version, err = readVersion(ctx, key, read, channel)
	if channel == ChannelStable {
		switch {
		case err == nil:
			stable = StablePublished
		case errors.Is(err, errNotPublished):
			stable = StableNone
		}
	} else if _, serr := readVersion(ctx, key, read, ChannelStable); serr == nil {
		stable = StablePublished
	} else if errors.Is(serr, errNotPublished) {
		stable = StableNone
	}
	if errors.Is(err, errNotPublished) {
		err = fmt.Errorf("the release channel %s is not published", channel)
	}
	return version, stable, err
}

// readVersion reads a channel file and its signature with read and returns
// the signed version.
func readVersion(ctx context.Context, key ed25519.PublicKey, read func(context.Context, string) ([]byte, []byte, error), channel string) (string, error) {
	body, sig, err := read(ctx, channel)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(key, body, sig) {
		return "", errors.New("the channel file is not signed with the release key")
	}
	v := strings.TrimSpace(strings.SplitN(string(body), "\n", 2)[0])
	if !versionRe.MatchString(v) {
		return "", fmt.Errorf("invalid version in the channel: %q", v)
	}
	return v, nil
}

// getChannel downloads a channel file and its signature from UPDATE_URL.
func (c *Checker) getChannel(ctx context.Context, channel string) (body, sig []byte, err error) {
	if body, err = c.get(ctx, ChannelPath(channel)); err != nil {
		return nil, nil, err
	}
	if sig, err = c.get(ctx, ChannelPath(channel)+".sig"); errors.Is(err, errNotPublished) {
		err = fmt.Errorf("the channel %s has no signature", channel)
	}
	return body, sig, err
}

// askHost asks the host to read the channels and waits for its answer: the
// status file written (or touched) after the request, "ok" or "error <why>".
func (c *Checker) askHost(ctx context.Context) error {
	status := filepath.Join(c.hostDir, "status")
	var before time.Time
	if st, err := os.Stat(status); err == nil {
		before = st.ModTime()
	}
	if err := os.WriteFile(c.hostReq, []byte("check\n"), 0o640); err != nil {
		return fmt.Errorf("cannot ask the host to read the release channel: %w", err)
	}
	deadline := time.NewTimer(c.hostWait)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		if st, err := os.Stat(status); err == nil && !st.ModTime().Equal(before) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("the server did not read the release channel in time (sudo iptvos release-token status)")
		case <-tick.C:
		}
	}
	st, err := readSmall(status)
	if err != nil {
		return err
	}
	if line := strings.TrimSpace(strings.SplitN(string(st), "\n", 2)[0]); line != "ok" {
		return fmt.Errorf("the server cannot read the release channel: %s", strings.TrimPrefix(line, "error "))
	}
	return nil
}

// hostChannel reads a channel file the host wrote (after askHost): none
// when the channel is not published.
func (c *Checker) hostChannel(_ context.Context, channel string) (body, sig []byte, err error) {
	if body, err = readSmall(filepath.Join(c.hostDir, channel)); err != nil {
		return nil, nil, errNotPublished
	}
	if sig, err = readSmall(filepath.Join(c.hostDir, channel+".sig")); err != nil {
		return nil, nil, fmt.Errorf("the channel %s has no signature", channel)
	}
	return body, sig, nil
}

// ChannelPath is the channel file under UPDATE_URL (a GitHub release
// "channels" whose assets are replaced with every release).
func ChannelPath(channel string) string { return "/download/channels/" + channel }

func (c *Checker) get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cannot reach the update server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, errNotPublished
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("update server: %s for %s", resp.Status, path)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4096))
}

// ErrUnsigned: a release file without a valid vendor signature.
var ErrUnsigned = errors.New("the release is not signed by the vendor")

// VerifyRelease checks an uploaded release in dir the way the host does
// before it installs it: SHA256SUMS signed with the installation's key
// (SHA256SUMS.sig next to it) lists name, and the file has that hash.
func VerifyRelease(pubPath, dir, name string) error {
	key, err := loadKey(pubPath)
	if err != nil {
		return fmt.Errorf("release key: %w", err)
	}
	sums, err := readSmall(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		return fmt.Errorf("%w: SHA256SUMS is missing", ErrUnsigned)
	}
	sig, err := readSmall(filepath.Join(dir, "SHA256SUMS.sig"))
	if err != nil {
		return fmt.Errorf("%w: SHA256SUMS.sig is missing", ErrUnsigned)
	}
	if !ed25519.Verify(key, sums, sig) {
		return fmt.Errorf("%w: SHA256SUMS.sig does not match", ErrUnsigned)
	}
	want := ""
	for _, l := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			want = strings.ToLower(f[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("%w: %s is not listed in SHA256SUMS", ErrUnsigned, name)
	}
	f, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return fmt.Errorf("%w: checksum of %s does not match", ErrUnsigned, name)
	}
	return nil
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 64<<10))
}

func loadKey(path string) (ed25519.PublicKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("no PEM public key in " + path)
	}
	k, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := k.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("not an ed25519 key")
	}
	return pub, nil
}

// Newer tells whether version a is newer than b (semver: 1.0.0 > 1.0.0-rc.1 > 1.0.0-beta.2).
func Newer(a, b string) bool {
	if !versionRe.MatchString(a) || !versionRe.MatchString(b) {
		return false
	}
	return compare(a, b) > 0
}

func compare(a, b string) int {
	ca, pa, _ := strings.Cut(a, "-")
	cb, pb, _ := strings.Cut(b, "-")
	if c := compareIDs(strings.Split(ca, "."), strings.Split(cb, ".")); c != 0 {
		return c
	}
	switch {
	case pa == pb:
		return 0
	case pa == "": // the release beats its pre-releases
		return 1
	case pb == "":
		return -1
	}
	return compareIDs(strings.Split(pa, "."), strings.Split(pb, "."))
}

// compareIDs compares dot-separated identifiers: numbers numerically, words
// alphabetically, numbers before words, more identifiers after fewer.
func compareIDs(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		na, ea := strconv.Atoi(a[i])
		nb, eb := strconv.Atoi(b[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				return cmp.Compare(na, nb)
			}
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		default:
			if c := strings.Compare(a[i], b[i]); c != 0 {
				return c
			}
		}
	}
	return cmp.Compare(len(a), len(b))
}

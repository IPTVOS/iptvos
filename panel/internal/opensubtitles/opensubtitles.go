// Package opensubtitles is a small client for the REST API of
// OpenSubtitles.com: sign-in, search and download of subtitles, with the
// operator's own API key and account.
//
// What the service asks of a client (its OpenAPI description): an Api-Key
// and a User-Agent naming the program and its version with every request;
// sign-in at most once a second, 10 times a minute and 30 times an hour, and
// after a 401 there the same user name and password are not sent again;
// search parameters sorted, in lower case, without those that have their
// default value and ids without leading zeros (anything else is redirected);
// searching is free; each download request counts against the account's
// allowance of 24 hours when it is answered with a link, which is good for
// three hours and can be read more than once. The description names only the
// answers 200; that 406 means the allowance is used up (with the time it is
// back) and 429 slower is what the service's other pages and its answers
// say.
package opensubtitles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultBase is the API's address; the sign-in may name another host for the
// account (Session.Base).
const DefaultBase = "https://api.opensubtitles.com/api/v1"

// LinkLife is how long a download link can be read.
const LinkLife = 3 * time.Hour

var (
	// ErrLogin: the service refused the user name and password.
	ErrLogin = errors.New("opensubtitles: user name or password refused")
	// ErrKey: the service refused the API key (or the program's name).
	ErrKey = errors.New("opensubtitles: API key refused")
	// ErrHost: an address that is not the service's, or not HTTPS.
	ErrHost = errors.New("opensubtitles: not an HTTPS address of the service")
	// ErrLarge: the file of a link is larger than asked for.
	ErrLarge = errors.New("opensubtitles: the file is too large")
)

// QuotaError: the account's downloads of 24 hours are used up.
type QuotaError struct {
	ResetAt time.Time // zero: the service did not say
}

func (e *QuotaError) Error() string { return "opensubtitles: the download limit is reached" }

// RateError: too many requests; wait before the next one.
type RateError struct{ Wait time.Duration }

func (e *RateError) Error() string { return "opensubtitles: too many requests" }

// Client talks to the service. It is safe for concurrent use; requests go
// out one at a time with a pause between them.
type Client struct {
	key, agent string
	base       string
	hc         *http.Client
	gap        time.Duration
	hosts      func(host string) bool

	mu   sync.Mutex
	last time.Time
	skew time.Duration // the service's clock minus ours (its answers' Date)
}

// num is a number of the service's JSON: whole, with a fraction, or written
// as text; anything else is 0.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	f, err := strconv.ParseFloat(strings.Trim(string(b), `"`), 64)
	if err != nil {
		f = 0
	}
	*n = num(f)
	return nil
}

// ours is a time of the service on this machine's clock: what it calls 13:00
// is, when its clock is two minutes ahead, 12:58 here.
func (c *Client) ours(t time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.IsZero() {
		return t
	}
	return t.Add(-c.skew)
}

// ServiceHost reports whether host is one of the service's.
func ServiceHost(host string) bool {
	host = strings.ToLower(host)
	for _, d := range []string{"opensubtitles.com", "opensubtitles.org"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// New returns a client. agent is the User-Agent ("Name v1.2.3"); hc makes the
// requests (the panel's guarded client: no private addresses). Redirects are
// followed to the service's own hosts over HTTPS only.
func New(key, agent string, hc *http.Client) *Client {
	c := &Client{key: key, agent: agent, base: DefaultBase, gap: 300 * time.Millisecond, hosts: ServiceHost}
	cp := *hc
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !c.allowed(req.URL) {
			return ErrHost
		}
		return nil
	}
	c.hc = &cp
	return c
}

// StandIn points the client at a stand-in for the service (tests): its API
// address, the hosts that count as the service's, and no pause.
func (c *Client) StandIn(base string, hosts func(host string) bool) *Client {
	c.base, c.hosts, c.gap = base, hosts, 0
	return c
}

func (c *Client) allowed(u *url.URL) bool {
	return u != nil && u.Scheme == "https" && u.User == nil && c.hosts(u.Hostname())
}

// Base is the API address on host (a sign-in's base_url), or an error when
// the host is not the service's.
func (c *Client) Base(host string) (string, error) {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "https://"), "/")
	u, err := url.Parse("https://" + host + "/api/v1")
	if err != nil || host == "" || strings.ContainsAny(host, "/?#@") || !c.allowed(u) {
		return "", ErrHost
	}
	return u.String(), nil
}

// wait keeps the pause between two requests.
func (c *Client) wait(ctx context.Context, gap time.Duration) error {
	c.mu.Lock()
	now := time.Now()
	at := c.last.Add(gap)
	if at.Before(now) {
		at = now
	}
	c.last = at
	c.mu.Unlock()
	if d := time.Until(at); d > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
		}
	}
	return nil
}

// do sends one API request and decodes a 200's JSON into out.
func (c *Client) do(ctx context.Context, method, base, path string, q url.Values, token string, in, out any) error {
	if base == "" {
		base = c.base
	}
	u, err := url.Parse(base + path)
	if err != nil || !c.allowed(u) {
		return ErrHost
	}
	// sorted by name and all in lower case, as the service wants them (the
	// values are; this is for the hex digits of an escaped letter), a list's
	// commas as they are
	u.RawQuery = strings.ReplaceAll(strings.ToLower(q.Encode()), "%2c", ",")
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	gap := c.gap
	if path == "/login" && gap > 0 {
		gap = 1100 * time.Millisecond
	}
	if err := c.wait(ctx, gap); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	req.Header.Set("Api-Key", c.key)
	req.Header.Set("User-Agent", c.agent)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.clean(err)
	}
	defer resp.Body.Close()
	if at, err := http.ParseTime(resp.Header.Get("Date")); err == nil {
		c.mu.Lock()
		if c.skew = at.Sub(time.Now()); c.skew > -5*time.Second && c.skew < 5*time.Second {
			c.skew = 0 // the header has whole seconds, and the answer was on its way
		}
		c.mu.Unlock()
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch resp.StatusCode {
	case http.StatusOK:
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(b, out); err != nil {
			return fmt.Errorf("opensubtitles: unreadable answer: %w", err)
		}
		return nil
	case http.StatusUnauthorized:
		if path == "/login" {
			return ErrLogin
		}
		return ErrExpired
	case http.StatusForbidden:
		return ErrKey
	case http.StatusNotAcceptable:
		var q quota
		_ = json.Unmarshal(b, &q)
		return &QuotaError{ResetAt: c.ours(q.reset())}
	case http.StatusTooManyRequests:
		wait := time.Minute
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = min(time.Duration(s)*time.Second, time.Hour)
		}
		return &RateError{Wait: wait}
	}
	return fmt.Errorf("opensubtitles: HTTP %d%s", resp.StatusCode, message(b))
}

// ErrExpired: the sign-in is no longer valid; sign in again.
var ErrExpired = errors.New("opensubtitles: the sign-in has expired")

// clean takes the API key out of an error's text (it travels in a header,
// but an error may quote a request).
func (c *Client) clean(err error) error {
	if c.key == "" || !strings.Contains(err.Error(), c.key) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), c.key, "***"))
}

// message is the service's own short word for an error, if it gave one.
func message(b []byte) string {
	var m struct {
		Message string   `json:"message"`
		Errors  []string `json:"errors"`
	}
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if m.Message == "" && len(m.Errors) > 0 {
		m.Message = m.Errors[0]
	}
	if r := []rune(m.Message); len(r) > 200 {
		m.Message = string(r[:200])
	}
	if m.Message == "" {
		return ""
	}
	return ": " + m.Message
}

// Session is a sign-in.
type Session struct {
	Token   string
	Base    string // the API address for this account
	Account Account
}

// Account is what the service says about the account.
type Account struct {
	Allowed   int // downloads in 24 hours
	Remaining int // -1: not told (the sign-in's answer)
	Level     string
	VIP       bool
}

type account struct {
	Allowed   num    `json:"allowed_downloads"`
	Remaining *num   `json:"remaining_downloads"`
	Level     string `json:"level"`
	VIP       bool   `json:"vip"`
}

func (a account) out() Account {
	o := Account{Allowed: int(a.Allowed), Remaining: -1, Level: clip(a.Level), VIP: a.VIP}
	if a.Remaining != nil {
		o.Remaining = max(int(*a.Remaining), 0)
	}
	return o
}

// Login signs in. ErrLogin: do not send these again.
func (c *Client) Login(ctx context.Context, user, pass string) (Session, error) {
	var out struct {
		User    account `json:"user"`
		BaseURL string  `json:"base_url"`
		Token   string  `json:"token"`
	}
	if err := c.do(ctx, http.MethodPost, "", "/login", nil, "", map[string]string{"username": user, "password": pass}, &out); err != nil {
		return Session{}, err
	}
	if out.Token == "" {
		return Session{}, errors.New("opensubtitles: the sign-in gave no token")
	}
	s := Session{Token: out.Token, Base: c.base, Account: out.User.out()}
	if out.BaseURL != "" {
		if b, err := c.Base(out.BaseURL); err == nil {
			s.Base = b
		}
	}
	return s, nil
}

// User asks what the account may still download.
func (c *Client) User(ctx context.Context, s Session) (Account, error) {
	var out struct {
		Data account `json:"data"`
	}
	err := c.do(ctx, http.MethodGet, s.Base, "/infos/user", nil, s.Token, nil, &out)
	return out.Data.out(), err
}

// Query is a search. Give ids where known; Text only without them.
type Query struct {
	TMDB, ParentTMDB int    // the movie or episode; the series
	IMDB, ParentIMDB string // "tt0123456"
	Season, Episode  int    // with a Parent id
	Text             string
	Languages        []string // the service's codes (en, de, pt-br)
	Hash             string   // the file's hash, 16 hex digits
	Machine          bool     // also subtitles translated by a machine or an AI
	NoForced         bool     // none that hold only what is foreign in the film
}

// Hit is one subtitle file of a search.
type Hit struct {
	FileID    int64     `json:"file_id"`
	Language  string    `json:"language"`
	Name      string    `json:"name"`
	Release   string    `json:"release"`
	Downloads int       `json:"downloads"`
	Hearing   bool      `json:"hearing_impaired"`
	Machine   bool      `json:"machine"` // machine or AI translated
	Forced    bool      `json:"forced"`  // only what is foreign in the film
	Trusted   bool      `json:"trusted"`
	HashMatch bool      `json:"hash_match"`
	Uploaded  time.Time `json:"uploaded"`
	Title     string    `json:"title"`
}

func imdbNumber(id string) string {
	id = strings.TrimLeft(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(id)), "tt"), "0")
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return ""
	}
	return id
}

// Search finds subtitles, best first: a match of the file's hash, then
// trusted uploaders, then the most downloaded. Searching costs nothing. The
// parameters go out as the service wants them: sorted by name, lower case,
// none with its default value (hearing_impaired, trusted_sources and
// moviehash_match: include; machine_translated: exclude; ai_translated and
// foreign_parts_only: include; type: all), no order_by.
func (c *Client) Search(ctx context.Context, s Session, q Query) ([]Hit, error) {
	v := url.Values{}
	set := func(k, val string) {
		if val != "" && val != "0" {
			v.Set(k, strings.ToLower(strings.TrimSpace(val)))
		}
	}
	set("tmdb_id", strconv.Itoa(q.TMDB))
	set("parent_tmdb_id", strconv.Itoa(q.ParentTMDB))
	set("imdb_id", imdbNumber(q.IMDB))
	set("parent_imdb_id", imdbNumber(q.ParentIMDB))
	if q.ParentTMDB > 0 || q.ParentIMDB != "" || q.Text != "" {
		set("season_number", strconv.Itoa(q.Season))
		set("episode_number", strconv.Itoa(q.Episode))
	}
	if len(v) == 0 {
		set("query", q.Text)
	}
	if len(v) == 0 {
		return nil, errors.New("opensubtitles: nothing to search for")
	}
	langs := make([]string, 0, len(q.Languages))
	for _, l := range q.Languages {
		langs = append(langs, strings.ToLower(l))
	}
	sort.Strings(langs)
	set("languages", strings.Join(langs, ","))
	set("moviehash", q.Hash)
	if q.Machine {
		v.Set("machine_translated", "include")
	} else {
		v.Set("ai_translated", "exclude")
	}
	if q.NoForced {
		v.Set("foreign_parts_only", "exclude")
	}
	var out struct {
		Data []struct {
			Attributes struct {
				Language          string `json:"language"`
				DownloadCount     num    `json:"download_count"`
				HearingImpaired   bool   `json:"hearing_impaired"`
				AITranslated      bool   `json:"ai_translated"`
				MachineTranslated bool   `json:"machine_translated"`
				ForeignPartsOnly  bool   `json:"foreign_parts_only"`
				FromTrusted       bool   `json:"from_trusted"`
				MoviehashMatch    bool   `json:"moviehash_match"`
				Release           string `json:"release"`
				UploadDate        string `json:"upload_date"` // a time as text: one that cannot be read is left out
				FeatureDetails    struct {
					MovieName string `json:"movie_name"`
					Title     string `json:"title"`
				} `json:"feature_details"`
				Files []struct {
					FileID   num    `json:"file_id"`
					FileName string `json:"file_name"`
				} `json:"files"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := c.do(ctx, http.MethodGet, s.Base, "/subtitles", v, s.Token, nil, &out); err != nil {
		return nil, err
	}
	var hits []Hit
	for _, d := range out.Data {
		a := d.Attributes
		if len(a.Files) != 1 || a.Files[0].FileID <= 0 { // several files: a film in parts, which ours is not
			continue
		}
		h := Hit{FileID: int64(a.Files[0].FileID), Language: strings.ToLower(a.Language), Name: clip(a.Files[0].FileName), Release: clip(a.Release),
			Downloads: int(a.DownloadCount), Hearing: a.HearingImpaired, Machine: a.AITranslated || a.MachineTranslated, Forced: a.ForeignPartsOnly,
			Trusted: a.FromTrusted, HashMatch: a.MoviehashMatch, Title: clip(a.FeatureDetails.MovieName)}
		h.Uploaded, _ = time.Parse(time.RFC3339, a.UploadDate)
		if h.Title == "" {
			h.Title = clip(a.FeatureDetails.Title)
		}
		if (h.Machine && !q.Machine) || (h.Forced && q.NoForced) {
			continue
		}
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		switch {
		case a.HashMatch != b.HashMatch:
			return a.HashMatch
		case a.Machine != b.Machine:
			return !a.Machine
		case a.Trusted != b.Trusted:
			return a.Trusted
		}
		return a.Downloads > b.Downloads
	})
	return hits, nil
}

func clip(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return strings.TrimSpace(s)
}

type quota struct {
	Requests     num    `json:"requests"`
	Remaining    *num   `json:"remaining"`
	ResetTimeUTC string `json:"reset_time_utc"`
}

// left is what the service says is left (-1: it did not say).
func (q quota) left() int {
	if q.Remaining == nil {
		return -1
	}
	return max(int(*q.Remaining), 0)
}

func (q quota) reset() time.Time {
	t, err := time.Parse(time.RFC3339, q.ResetTimeUTC)
	if err != nil {
		return time.Time{}
	}
	return t
}

// Link is the answer to a download request: where the file is for LinkLife,
// and what is left of the allowance.
type Link struct {
	URL       string
	FileName  string
	Remaining int       // -1: the service did not say
	ResetAt   time.Time // on this machine's clock; zero: the service did not say
}

// Download asks for file id as SubRip. Every call that is answered with a
// link counts against the account's allowance, also one for a file asked
// before: keep the link and read it again (Fetch) instead.
func (c *Client) Download(ctx context.Context, s Session, id int64) (Link, error) {
	var out struct {
		Link     string `json:"link"`
		FileName string `json:"file_name"`
		quota
	}
	if err := c.do(ctx, http.MethodPost, s.Base, "/download", nil, s.Token, map[string]any{"file_id": id, "sub_format": "srt"}, &out); err != nil {
		return Link{}, err
	}
	if u, err := url.Parse(out.Link); err != nil || !c.allowed(u) {
		return Link{}, ErrHost
	}
	return Link{URL: out.Link, FileName: clip(out.FileName), Remaining: out.left(), ResetAt: c.ours(out.reset())}, nil
}

// Fetch reads the file of a download link; it costs nothing. ErrLarge: the
// file has more than limit bytes.
func (c *Client) Fetch(ctx context.Context, link string, limit int) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil || !c.allowed(u) {
		return nil, ErrHost
	}
	if err := c.wait(ctx, c.gap); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.agent)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, c.clean(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opensubtitles: the file did not come (HTTP %d)", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit {
		return nil, ErrLarge
	}
	return b, nil
}

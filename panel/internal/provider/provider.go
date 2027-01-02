// Package provider manages upstream M3U lines ("providers"): it downloads and
// caches their playlists, tracks how many of their connections are in use
// (running ingests + checks) and runs single stream checks without ever
// exceeding the provider's connection limit — providers ban lines that open
// too many connections.
package provider

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/m3u"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/probe"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

const (
	resultTTL      = 7 * 24 * time.Hour
	playlistMaxAge = 6 * time.Hour
)

type Playlist struct {
	Entries   []store.ImportEntry
	FetchedAt time.Time
	LongLines int      // lines over 1 MB the parser skipped
	Rejected  int      // entries with a URL that is not a stream protocol
	EPGURLs   []string // guides the playlist names (x-tvg-url)
}

type Service struct {
	*Gate // the panel's source checks against the providers' connection limits

	st  *store.Store
	box *secure.Box
	c   *cache.Cache
	log *i18n.Logger

	mu       sync.Mutex
	lists    map[int64]*Playlist
	fetching map[int64]*sync.Mutex
	short    map[int64]shortList // guarded by mu

	notify *notify.Service
}

// SetNotifier reports account problems, backup switches and failed channels.
func (s *Service) SetNotifier(n *notify.Service) {
	s.notify = n
}

func New(st *store.Store, box *secure.Box, c *cache.Cache, log *i18n.Logger) *Service {
	return &Service{Gate: newGate(st, box, c), st: st, box: box, c: c, log: log,
		lists: map[int64]*Playlist{}, fetching: map[int64]*sync.Mutex{}, short: map[int64]shortList{}}
}

func (s *Service) Seal(plain string) string {
	if plain == "" {
		return ""
	}
	return s.box.Seal(plain)
}

// scrubURL names raw by its host only in msg (never leak credentials).
// An empty raw changes nothing: ReplaceAll of "" would put the host
// between every character.
func scrubURL(msg, raw string) string {
	if raw == "" {
		return msg
	}
	return strings.ReplaceAll(msg, raw, Host(raw)+"/…")
}

// Host returns "scheme://host[:port]" of a URL (no credentials or path).
func Host(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// ValidPlaylistURL accepts http(s) URLs only.
func ValidPlaylistURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ValidProxy accepts http://[user:pass@]host:port — the only kind FFmpeg's
// ingest can use as well.
func ValidProxy(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "http" && u.Host != "" && u.Port() != "" && (u.Path == "" || u.Path == "/")
}

// Playlist returns the provider's entries, downloading them when not cached,
// older than playlistMaxAge or when force is set.
func (s *Service) Playlist(ctx context.Context, p *store.Provider, force bool) (*Playlist, error) {
	s.mu.Lock()
	pl := s.lists[p.ID]
	lock := s.fetching[p.ID]
	if lock == nil {
		lock = &sync.Mutex{}
		s.fetching[p.ID] = lock
	}
	s.mu.Unlock()
	if pl != nil && !force && time.Since(pl.FetchedAt) < playlistMaxAge {
		return pl, nil
	}

	lock.Lock() // one download per provider at a time
	defer lock.Unlock()
	s.mu.Lock()
	if cur := s.lists[p.ID]; cur != nil && cur != pl && !force {
		s.mu.Unlock()
		return cur, nil // fetched while we waited
	}
	s.mu.Unlock()

	conn, err := s.Open(p)
	if err != nil {
		return nil, err
	}
	client, done := s.client(m3u.FetchTimeout, conn, p.ID)
	parsed, err := m3u.Fetch(ctx, conn.URL, m3u.FetchOptions{UserAgent: conn.UserAgent, Client: client})
	done()
	entries := parsed.Entries
	if err == nil && len(entries) == 0 {
		err = errors.New("the playlist has no entries") // a provider in trouble answers so: nothing is known to be gone
	}
	if err != nil {
		msg := scrubURL(err.Error(), conn.URL)
		_ = s.st.ProviderFetched(ctx, p.ID, store.EntryCounts{}, msg)
		return nil, errors.New(msg)
	}
	pl = &Playlist{Entries: entries, FetchedAt: time.Now(), LongLines: parsed.LongLines, Rejected: parsed.Rejected, EPGURLs: parsed.EPGURLs}
	s.mu.Lock()
	s.lists[p.ID] = pl
	s.mu.Unlock()
	_ = s.st.ProviderFetched(ctx, p.ID, CountEntries(entries), "")
	_ = s.st.SetProviderGuides(ctx, p.ID, guideHashes(parsed.EPGURLs))
	urls := make([]string, len(entries))
	for i, e := range entries {
		urls[i] = e.URL
	}
	if n, err := s.st.LinkProviderStreams(ctx, p.ID, urls); err == nil && n > 0 {
		s.log.Info("log.provider_linked", "provider", p.Name, "count", strconv.FormatInt(n, 10))
	}
	s.afterFetch(ctx, p, entries) // diff against the previous reload, channels whose entry is gone
	return pl, nil
}

// Cached returns the playlist held in memory for a provider, whatever its
// age, and nil when none was downloaded yet: no network access.
func (s *Service) Cached(id int64) *Playlist {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lists[id]
}

// Forget drops a cached playlist (provider changed or deleted).
func (s *Service) Forget(id int64) {
	s.mu.Lock()
	delete(s.lists, id)
	s.mu.Unlock()
}

// ---- connection accounting -------------------------------------------------

// ---- checks ------------------------------------------------------------------

// Check probes one URL using the provider's access data, only when a
// connection is free, one check at a time and with a short pause between
// checks; never for a disabled provider (ErrDisabled). p may be nil for
// streams without a provider. ua / referer are the
// source's own request headers ("" = the provider's user agent / none).
// timeout is the longest the check may take (0 = the probe default).
func (s *Service) Check(ctx context.Context, p *store.Provider, rawURL, ua, referer string, timeout time.Duration) (probe.Result, error) {
	return s.CheckSource(ctx, p, rawURL, ua, referer, timeout, 0)
}

// CheckSource is Check for a channel's source row with a highest bandwidth
// (bits/s, 0: none): a DASH source is checked as the channel would play it.
func (s *Service) CheckSource(ctx context.Context, p *store.Provider, rawURL, ua, referer string, timeout time.Duration, maxBandwidth int64) (probe.Result, error) {
	opts := probe.Options{Timeout: timeout, Referer: referer, MaxBandwidth: maxBandwidth}
	if timeout > 0 {
		// The whole check – the pause between two checks included – ends in time.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if p != nil {
		if !p.Enabled {
			return probe.Result{}, ErrDisabled
		}
		conn, err := s.Open(p)
		if err != nil {
			return probe.Result{}, err
		}
		opts.UserAgent, opts.Proxy = conn.UserAgent, conn.Proxy
		var done func()
		opts.Transport, done = s.transport(conn, p.ID)
		defer done()
	}
	if ua != "" {
		opts.UserAgent = ua
	}

	release, wait, err := s.ReserveCheck(ctx, p)
	if err != nil {
		return probe.Result{}, err
	}
	defer release()
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return probe.Result{}, ctx.Err()
		}
	}
	res := s.probe(ctx, rawURL, opts)
	if b, err := json.Marshal(res); err == nil {
		_ = s.c.KVSet(context.WithoutCancel(ctx), resultKey(rawURL), string(b), resultTTL)
	}
	return res, nil
}

// probe runs a check where the ingest would open the source (see SetRemote).
func (s *Service) probe(ctx context.Context, rawURL string, opts probe.Options) probe.Result {
	return probe.Probe(ctx, rawURL, opts)
}

func resultKey(rawURL string) string {
	sum := sha1.Sum([]byte(rawURL))
	return "chk:" + hex.EncodeToString(sum[:])
}

// LastResults returns stored check results for the given URLs.
func (s *Service) LastResults(ctx context.Context, urls []string) map[string]probe.Result {
	out := map[string]probe.Result{}
	if len(urls) == 0 {
		return out
	}
	keys := make([]string, len(urls))
	for i, u := range urls {
		keys[i] = resultKey(u)
	}
	vals, err := s.c.KVGetMany(ctx, keys...)
	if err != nil {
		return out
	}
	for i, v := range vals {
		if v == "" {
			continue
		}
		var r probe.Result
		if json.Unmarshal([]byte(v), &r) == nil {
			out[urls[i]] = r
		}
	}
	return out
}

// CountEntries counts a playlist by kind: live channels, movies and series
// (episodes). The kind is the entry's tvg-type, else its Xtream path
// (/movie/, /series/); a VOD entry with neither is a movie.
func CountEntries(entries []store.ImportEntry) store.EntryCounts {
	var n store.EntryCounts
	for i := range entries {
		e := &entries[i]
		switch {
		case e.Type != "vod":
			n.Live++
		case e.Kind == "series" || (e.Kind == "" && strings.Contains(strings.ToLower(e.URL), "/series/")):
			n.Series++
		default:
			n.Movies++
		}
	}
	return n
}

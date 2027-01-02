package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/proxyset"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// checkCooldown is the pause between two checks on the same provider.
const checkCooldown = 3 * time.Second

// Gate admits the panel's own source checks against a provider's
// connection limit: one check at a time per provider, a short pause between
// two, and none while every connection is in use by the channels the stream
// servers run (RunningFunc).
type Gate struct {
	st  *store.Store
	box *secure.Box
	c   *cache.Cache

	mu       sync.Mutex
	checking map[int64]bool      // provider -> a check runs
	lastEnd  map[int64]time.Time // provider -> when its last check ended

	running RunningFunc
	titles  func(provider int64) int

	// the operator's source proxies (proxies.go)
	pool  *srcproxy.Pool
	setMu sync.Mutex
	set   *proxyset.Set
	setAt time.Time
	// the check of a proxy (proxycheck.go)
	echoes   proxyEchoes
	panelURL func() string
	country  func(ip string) string
}

// RunningFunc lists the live channels that run on the stream servers now,
// each with its playing source (0: the main source, n: backup n; nil: none
// known).
type RunningFunc func() map[int64]int

func newGate(st *store.Store, box *secure.Box, c *cache.Cache) *Gate {
	g := &Gate{st: st, box: box, c: c, checking: map[int64]bool{}, lastEnd: map[int64]time.Time{}, pool: srcproxy.NewPool()}
	g.pool.Check = aliveProxy
	return g
}

// SetRunning plugs in the stream engine's running channels.
func (s *Gate) SetRunning(f RunningFunc) { s.running = f }

// SetTitles plugs in the movies and episodes read from a provider now.
func (s *Gate) SetTitles(f func(provider int64) int) { s.titles = f }

func (s *Gate) titlesOf(id int64) int {
	if s.titles == nil {
		return 0
	}
	return s.titles(id)
}

// ErrCheckRunning: one check at a time per provider.
var ErrCheckRunning = errors.New("a check is already running on this provider")

// ErrDisabled: a disabled provider's sources are neither played nor checked.
var ErrDisabled = errors.New("the provider is disabled")

// BusyError is returned when every connection of a provider is in use.
type BusyError struct{ Running []string }

func (e *BusyError) Error() string { return "provider busy: " + strings.Join(e.Running, ", ") }

// Conn holds a provider's decrypted access data.
type Conn struct {
	URL string
	// Route is the provider's proxy or group with its table (nil: none).
	// Single is the same as the one HTTP proxy of before, when that says
	// it ("": it does not), for a stream server that knows no other.
	Route  *srcproxy.Route
	Single string
	// Proxy is the single proxy of before, of a provider whose proxy was
	// not taken over (proxies.go).
	Proxy     *url.URL
	ProxyRaw  string
	UserAgent string
}

// Open decrypts a provider's URL and proxy.
func (s *Gate) Open(p *store.Provider) (Conn, error) {
	c := Conn{UserAgent: p.UserAgent}
	if p.URLEnc != "" {
		u, err := s.box.Open(p.URLEnc)
		if err != nil {
			return Conn{}, err
		}
		c.URL = u
	}
	route, single, err := s.proxyRoute(p)
	if err != nil {
		return Conn{}, err
	}
	if route != nil {
		c.Route, c.Single = route, single
		return c, nil
	}
	if p.ProxyEnc != "" {
		raw, err := s.box.Open(p.ProxyEnc)
		if err != nil {
			return Conn{}, err
		}
		c.ProxyRaw = raw
		c.Proxy, _ = url.Parse(raw)
	}
	return c, nil
}

// ReserveCheck takes the provider's check slot (p nil: streams without a
// provider): refused while another check runs or when every connection is
// in use. wait is the pause still due after the provider's last check;
// release must be called when the check ends.
func (s *Gate) ReserveCheck(ctx context.Context, p *store.Provider) (release func(), wait time.Duration, err error) {
	var id int64
	if p != nil {
		id = p.ID
	}
	s.mu.Lock()
	if s.checking[id] {
		s.mu.Unlock()
		return nil, 0, ErrCheckRunning
	}
	s.checking[id] = true
	wait = checkCooldown - time.Since(s.lastEnd[id])
	s.mu.Unlock()
	release = func() {
		s.mu.Lock()
		delete(s.checking, id)
		s.lastEnd[id] = time.Now()
		s.mu.Unlock()
	}
	if p == nil {
		return release, wait, nil
	}
	if limit, limited := s.limitFor(ctx, p); limited {
		running, err := s.Running(ctx)
		if err != nil {
			release()
			return nil, 0, err
		}
		if used := running[p.ID]; len(used)+s.titlesOf(p.ID) >= limit {
			release()
			return nil, 0, &BusyError{Running: used}
		}
	}
	return release, wait, nil
}

// Room is how many connections the panel may still open on provider id, as
// ReserveCheck counts (limited false: no limit).
func (s *Gate) Room(ctx context.Context, id int64) (free int, limited bool, err error) {
	p, err := s.st.ProviderByID(ctx, id)
	if err != nil {
		return 0, false, err
	}
	limit, limited := s.limitFor(ctx, p)
	if !limited {
		return 0, false, nil
	}
	running, err := s.Running(ctx)
	if err != nil {
		return 0, true, err
	}
	return max(limit-len(running[id])-s.titlesOf(id), 0), true, nil
}

// Running returns, per provider, the slugs of the live channels running
// on the stream servers; a channel on a backup source counts against that
// source's provider (none: not at all).
func (s *Gate) Running(ctx context.Context) (map[int64][]string, error) {
	out := map[int64][]string{}
	if s.running == nil {
		return out, nil
	}
	running := s.running()
	if len(running) == 0 {
		return out, nil
	}
	ids := make([]int64, 0, len(running))
	for id := range running {
		ids = append(ids, id)
	}
	slugs, err := s.st.StreamSlugsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	list := make([]string, 0, len(slugs))
	for _, slug := range slugs {
		list = append(list, slug)
	}
	owners, err := s.st.ProviderOfSlugs(ctx, list)
	if err != nil {
		return nil, err
	}
	for id, slug := range slugs {
		pid, ok := owners[slug]
		if src := running[id]; src > 0 { // a backup source: its own provider
			pid, ok = 0, false
			if list, err := s.st.StreamSources(ctx, id); err == nil && src <= len(list) && list[src-1].ProviderID != nil {
				pid, ok = *list[src-1].ProviderID, true
			}
		}
		if ok {
			out[pid] = append(out[pid], slug)
		}
	}
	return out, nil
}

// limitFor is the number of connections the panel may open on provider p:
// the provider's limit minus the connections its line has open elsewhere
// (other devices of the same line), as of the last account check. Without
// account data the panel's limit counts (0 = unlimited).
// limited is false when there is no limit at all.
func (s *Gate) limitFor(ctx context.Context, p *store.Provider) (limit int, limited bool) {
	if s.c == nil { // no cache (tests): the configured limit
		return p.MaxConnections, p.MaxConnections > 0
	}
	v, ok, _ := s.c.KVGet(ctx, "pacc:"+strconv.FormatInt(p.ID, 10))
	var a Account
	if !ok || json.Unmarshal([]byte(v), &a) != nil || !a.Supported || !a.Auth || a.Max <= 0 {
		return p.MaxConnections, p.MaxConnections > 0
	}
	elsewhere := max(a.Active-a.Running, 0)
	return max(a.Max-elsewhere, 0), true
}

// Account is the state of a provider line as its own Xtream Codes / XUI
// panel reports it (player_api.php user_info). Reading it costs no stream
// connection, so it is polled every few minutes.
type Account struct {
	Supported bool       `json:"supported"` // the playlist URL is an Xtream Codes line
	Auth      bool       `json:"auth"`      // the provider accepts the login
	Status    string     `json:"status"`    // Active, Banned, Disabled, Expired …
	ExpDate   *time.Time `json:"exp_date"`  // nil = unlimited
	IsTrial   bool       `json:"is_trial"`
	Active    int        `json:"active"` // connections open on the provider (all users of the line)
	Max       int        `json:"max"`    // connections the provider allows (0 = unknown)
	Running   int        `json:"running"`
	CheckedAt time.Time  `json:"checked_at"`
	Error     string     `json:"error,omitempty"`
	// Warnings: auth_failed, not_active, expired, expires_soon, full, unreachable.
	Warnings []string `json:"warnings"`
}

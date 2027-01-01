// Package refusals counts the requests the panel refused (Monitor ›
// Refusals): per hour and (reason, line, address), written in batches. A
// flood of refused requests costs one row per address and hour (an IPv6
// address counts as its /64), and an hour never has more than MaxPerHour
// distinct rows: what comes after is counted per reason without its line
// and address. What waits in memory is bounded too, whatever happens.
package refusals

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Reasons of refusals that belong to no line (the lines' own reasons are
// auth's: wrong_password, expired, country …).
const (
	UnknownLine    = "unknown_line"    // a user name that matches no line (the name is not kept: it may be a password in the wrong field)
	IPBlocked      = "ip_blocked"      // Security › Blocked IPs
	NetworkBlocked = "network_blocked" // Security › Blocked networks
	IPBanned       = "ip_banned"       // a temporary ban
	UserAgent      = "user_agent"      // Security › User agents
	RateLimit      = "rate_limit"      // too many requests of one address
	Box            = "box"             // a set-top box sign-in: unknown MAC, another portal address, not the bound box
	LineLocked     = "line_locked"     // a sign-in for a user name that is locked after too many wrong passwords (the name is not kept)
	FetchLimit     = "fetch_limit"     // more playlists or guides in an hour than the line may fetch
	BadLink        = "bad_link"        // an encrypted play or guide link that is invalid, outdated or must be reloaded (the link is not kept)
)

const (
	// MaxPerHour caps the distinct rows of one hour (30 days: at most 7.2
	// million rows, whatever is thrown at the panel).
	MaxPerHour = 10000
	// lineReserve of these rows are kept for refusals that belong to a line:
	// a flood of requests without one cannot use them up.
	lineReserve = 2000
	// maxPending bounds the counts waiting in memory, also while the database
	// is away or nothing writes them: a key that would go beyond it is
	// counted per reason, and beyond a last small margin dropped.
	maxPending    = MaxPerHour + 1000
	pendingMargin = 64
	flushEvery    = 10 * time.Second
	batch         = 1000 // rows per statement
	maxIP         = 45   // the longest IPv6 text
)

// Store is what the log needs of the database.
type Store interface {
	AddRefusals(ctx context.Context, rows []store.Refusal) error
	// RefusalHourKeys: the rows an hour already has (reason, line, address).
	RefusalHourKeys(ctx context.Context, hour time.Time) ([]store.Refusal, error)
}

// Geo knows the network and country of an address (geoip.Service).
type Geo interface {
	Country(ip string) string
	ASN(ip string) (uint, string)
}

type key struct {
	hour   time.Time
	reason string
	line   int64
	ip     string
}

type count struct {
	hits int64
	last time.Time
}

const (
	stateNew    = iota // nothing writes yet: Add drops
	stateOpen          // Run is (or was until the shutdown) writing
	stateClosed        // for good
)

// Log collects refusals in memory and writes them every few seconds.
type Log struct {
	st  Store
	geo Geo
	log *i18n.Logger
	now func() time.Time

	state atomic.Int32

	mu      sync.Mutex
	hour    time.Time        // the hour of seen
	seen    map[key]struct{} // the distinct rows of this hour
	anon    int              // those of them without a line
	pending map[key]*count   // not written yet
}

// New returns a log; geo may be nil (no network, no country). It counts
// nothing until Run has started.
func New(st Store, geo Geo, log *i18n.Logger) *Log {
	return &Log{st: st, geo: geo, log: log, now: time.Now, seen: map[key]struct{}{}, pending: map[key]*count{}}
}

// Address is the address a refusal is counted under: an IPv4 address as it
// is, an IPv6 address as its /64 (one subscriber, as clientip.RateKey).
func Address(ip string) string {
	if ip = clientip.RateKey(ip); len(ip) > maxIP {
		ip = ip[:maxIP]
	}
	return ip
}

// Add counts one refused request. line 0: no line. Without an address
// nothing is counted (a check inside the panel, not a request), and nothing
// while no Run writes (a panel that moved away). It never blocks on the
// database (the request path calls it).
func (l *Log) Add(reason string, line int64, ip string) {
	if l == nil || reason == "" || ip == "" || l.state.Load() != stateOpen {
		return
	}
	now := l.now().UTC()
	k := key{hour: now.Truncate(time.Hour), reason: reason, line: line, ip: Address(ip)}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !k.hour.Equal(l.hour) {
		l.hour, l.seen, l.anon = k.hour, map[key]struct{}{}, 0
	}
	if _, ok := l.seen[k]; !ok {
		if len(l.seen) >= MaxPerHour || (line == 0 && l.anon >= MaxPerHour-lineReserve) {
			k.line, k.ip = 0, "" // over the cap: only the reason is counted
		} else {
			l.see(k)
		}
	}
	c := l.pending[k]
	if c == nil {
		if len(l.pending) >= maxPending {
			k.line, k.ip = 0, ""
			if c = l.pending[k]; c == nil && len(l.pending) >= maxPending+pendingMargin {
				return
			}
		}
		if c == nil {
			c = &count{}
			l.pending[k] = c
		}
	}
	c.hits++
	c.last = now
}

func (l *Log) see(k key) {
	l.seen[k] = struct{}{}
	if k.line == 0 {
		l.anon++
	}
}

// Run writes the counts every few seconds until ctx ends, then once more.
// After that the log still takes what the web server refuses while it shuts
// down (bounded), until Close.
func (l *Log) Run(ctx context.Context) {
	// The rows the running hour already has (a restart) are known rows: they
	// count towards its cap once.
	hour := l.now().UTC().Truncate(time.Hour)
	known, err := l.st.RefusalHourKeys(ctx, hour)
	l.mu.Lock()
	if err == nil && (l.hour.IsZero() || l.hour.Equal(hour)) {
		l.hour = hour
		for _, r := range known {
			if r.Line == 0 && r.IP == "" {
				continue // the rows of what was over the cap
			}
			if k := (key{hour: hour, reason: r.Reason, line: r.Line, ip: r.IP}); !l.has(k) {
				l.see(k)
			}
		}
	}
	l.mu.Unlock()
	if !l.state.CompareAndSwap(stateNew, stateOpen) {
		return
	}
	t := time.NewTicker(flushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			l.Flush(wctx)
			cancel()
			return
		case <-t.C:
			l.Flush(ctx)
		}
	}
}

func (l *Log) has(k key) bool { _, ok := l.seen[k]; return ok }

// Close writes what is left and ends the log: Add drops from now on. The
// panel calls it after the web server has stopped.
func (l *Log) Close(ctx context.Context) {
	if l.state.Swap(stateClosed) == stateOpen {
		l.Flush(ctx)
	}
	l.Stop()
}

// Stop ends the log without writing (a panel that moved away writes
// nothing any more).
func (l *Log) Stop() {
	l.state.Store(stateClosed)
	l.mu.Lock()
	l.pending = map[key]*count{}
	l.mu.Unlock()
}

// Flush writes what was counted since the last flush. Counts that cannot be
// written are dropped (the log must not grow while the database is away).
func (l *Log) Flush(ctx context.Context) {
	l.mu.Lock()
	pending := l.pending
	l.pending = map[key]*count{}
	l.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	rows := make([]store.Refusal, 0, min(len(pending), batch))
	write := func() bool {
		if err := l.st.AddRefusals(ctx, rows); err != nil {
			if ctx.Err() == nil && l.log != nil {
				l.log.Warn("log.refusals_failed", "error", err.Error())
			}
			return false
		}
		rows = rows[:0]
		return true
	}
	for k, c := range pending {
		r := store.Refusal{Hour: k.hour, Reason: k.reason, Line: k.line, IP: k.ip, Hits: c.hits, Last: c.last}
		if host := Host(k.ip); l.geo != nil && host != "" {
			asn, _ := l.geo.ASN(host)
			r.ASN, r.Country = int64(asn), l.geo.Country(host)
		}
		if rows = append(rows, r); len(rows) == batch && !write() {
			return
		}
	}
	write()
}

// Host is an address inside what a refusal is counted under (the first of
// a /64), for looking up its network and country.
func Host(ip string) string {
	if p, err := netip.ParsePrefix(ip); err == nil {
		return p.Addr().String()
	}
	return ip
}

func (l *Log) pendingKeys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pending)
}

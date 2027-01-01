// Package refusals counts the requests the panel refused (Monitor ›
// Refusals): per hour and (reason, line, address), written in batches. A
// flood of refused requests costs one row per address and hour, and an hour
// never has more than MaxPerHour distinct rows: what comes after is counted
// per reason without its line and address.
package refusals

import (
	"context"
	"sync"
	"time"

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
)

const (
	// MaxPerHour caps the distinct rows of one hour (30 days: at most 7.2
	// million rows, whatever is thrown at the panel).
	MaxPerHour = 10000
	flushEvery = 10 * time.Second
	batch      = 1000 // rows per statement
	maxIP      = 45   // the longest IPv6 text
)

// Store is what the log needs of the database.
type Store interface {
	AddRefusals(ctx context.Context, rows []store.Refusal) error
	RefusalHourRows(ctx context.Context, hour time.Time) (int, error)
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

// Log collects refusals in memory and writes them every few seconds.
type Log struct {
	st  Store
	geo Geo
	log *i18n.Logger
	now func() time.Time

	mu      sync.Mutex
	hour    time.Time        // the hour of seen
	seen    map[key]struct{} // the distinct rows of this hour
	base    int              // rows the hour had when the panel started
	pending map[key]*count   // not written yet
}

// New returns a log; geo may be nil (no network, no country).
func New(st Store, geo Geo, log *i18n.Logger) *Log {
	return &Log{st: st, geo: geo, log: log, now: time.Now, seen: map[key]struct{}{}, pending: map[key]*count{}}
}

// Add counts one refused request. line 0: no line. It never blocks on the
// database (the request path calls it).
func (l *Log) Add(reason string, line int64, ip string) {
	if l == nil || reason == "" {
		return
	}
	if len(ip) > maxIP {
		ip = ip[:maxIP]
	}
	now := l.now().UTC()
	k := key{hour: now.Truncate(time.Hour), reason: reason, line: line, ip: ip}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !k.hour.Equal(l.hour) {
		l.hour, l.seen, l.base = k.hour, map[key]struct{}{}, 0
	}
	if _, ok := l.seen[k]; !ok {
		if l.base+len(l.seen) >= MaxPerHour {
			k.line, k.ip = 0, "" // over the cap: only the reason is counted
		} else {
			l.seen[k] = struct{}{}
		}
	}
	c := l.pending[k]
	if c == nil {
		c = &count{}
		l.pending[k] = c
	}
	c.hits++
	c.last = now
}

// Run writes the counts every few seconds until ctx ends, then once more.
func (l *Log) Run(ctx context.Context) {
	// Rows the running hour already has (a restart) count towards its cap.
	hour := l.now().UTC().Truncate(time.Hour)
	if n, err := l.st.RefusalHourRows(ctx, hour); err == nil {
		l.mu.Lock()
		if l.hour.IsZero() || l.hour.Equal(hour) {
			l.hour, l.base = hour, n
		}
		l.mu.Unlock()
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
		if l.geo != nil && k.ip != "" {
			asn, _ := l.geo.ASN(k.ip)
			r.ASN, r.Country = int64(asn), l.geo.Country(k.ip)
		}
		if rows = append(rows, r); len(rows) == batch && !write() {
			return
		}
	}
	write()
}

func (l *Log) baseRows() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.base
}

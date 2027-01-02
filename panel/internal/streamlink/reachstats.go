package streamlink

// Arrival statistics (Monitor › Reach): of the viewers Main sent to a stream
// server, how many arrived, per viewer network (ASN and country), server and
// quarter of an hour.
//
// Counted are lines, not starts: a player that cannot connect tries again
// every few seconds, and five of them must not look like a whole network. In
// a quarter each line counts once, as arrived when it arrived at least once.
//
// A channel start costs nothing here: the watch's loop picks the tokens up
// every ten seconds, counts in memory, and writes a quarter in one batch a
// minute after its end (a restart of the panel loses the one in progress). No
// viewer address is kept; a line is remembered for half an hour (to count it
// once, and to see whether its last start arrived) and in an open finding.
//
// Everything is bounded: the pairs of server and network in memory
// (reachMaxPairs; what comes after counts as "other networks"), the lines
// remembered (reachMaxMarks), the rows of one server and quarter (reachRowTop;
// a network with fewer than reachRowMin lines in it goes into the row of the
// other networks), the rows kept (30 days, reachMaxRows).

import (
	"context"
	"sort"
	"time"
)

const (
	reachQuarterSec = 900
	// a quarter is closed this long after its end: by then the fate of its
	// last tokens is known (their life, the grace and a sample)
	reachCloseLag = 60
	reachMaxPairs = 20000
	reachMaxMarks = 250000
	reachMarkKeep = 30 * 60 // seconds a line's last starts are remembered
	reachRowMin   = 3
	reachRowTop   = 200
	reachPending  = 200000 // rows waiting for the database at most
	reachKeepRows = 30 * 24 * time.Hour
	reachMaxRows  = 3_000_000
	reachBaseDays = 7 // a network's own past: the last seven days
)

// netKey is a viewer network: its ASN and the country of the address. The
// zero key is "the other networks" (too many, or too small for a row).
type netKey struct {
	asn int64
	cc  string
}

type reachPairKey struct {
	lb  uint32
	net netKey
}

// reachQ is a quarter of a pair that is not written yet.
type reachQ struct {
	q             int64 // Unix time / 900
	sent, arrived int   // lines
	delayMS       int64 // summed over the arrived
}

// lineMark is what is remembered of a line at a server (Unix seconds): its
// last start that did not arrive, the first of that row of failures, its last
// that arrived, and the last quarter it was counted in.
type lineMark struct {
	fail, first, ok int64
	q               int64
	qok             bool // counted as arrived there
}

// failing: the line's last start did not arrive.
func (m lineMark) failing() bool { return m.fail > m.ok }

type reachPair struct {
	open  []*reachQ
	marks map[uint64]lineMark
	well  bool // it arrived well at the last check (look)
}

// reachRow is a closed quarter on its way to the database.
type reachRow struct {
	Server  uint32
	ASN     int64
	Country string
	Quarter time.Time
	Sent    int
	Arrived int
	DelayMS int64
	Held    bool // a finding was open: not part of what is usual
}

type reachBase struct{ sent, arrived int64 }

// reachStats is the arrivals' state (inside reachState, under its lock).
type reachStats struct {
	pairs   map[reachPairKey]*reachPair
	marks   int              // the lines remembered over all pairs
	names   map[int64]string // ASN → the network's name
	closed  int64            // the newest quarter closed
	pending []reachRow
	base    map[reachPairKey]reachBase // own past, from the database
	baseAt  time.Time                  // when it was read (zero: not yet)
	pruned  time.Time

	finds reachFinds // reachfinding.go
}

// window counts the lines by their last start: those sent since from, and of
// them those since last (Unix seconds).
func (p *reachPair) window(from, last int64) (all, recent reachWin) {
	for _, m := range p.marks {
		at := max(m.fail, m.ok)
		if at < from {
			continue
		}
		w := reachWin{sent: 1}
		if m.failing() {
			w.failed = 1
		}
		all = all.plus(w)
		if at >= last {
			recent = recent.plus(w)
		}
	}
	return all, recent
}

// count takes the fate of one token (r.mu held).
func (r *reachState) count(lb uint32, net netKey, name string, t reachEnded) {
	if r.pairs == nil {
		r.pairs, r.names = map[reachPairKey]*reachPair{}, map[int64]string{}
	}
	sec := t.at.Unix()
	q := sec / reachQuarterSec
	if q <= r.closed { // its quarter is written (a clock that jumped)
		return
	}
	k := reachPairKey{lb, net}
	p := r.pairs[k]
	if p == nil {
		if len(r.pairs) >= reachMaxPairs && net != (netKey{}) {
			r.count(lb, netKey{}, "", t)
			return
		}
		p = &reachPair{marks: map[uint64]lineMark{}}
		r.pairs[k] = p
	}
	m, known := p.marks[t.line]
	if !known {
		if r.marks >= reachMaxMarks {
			return // too many lines to tell apart
		}
		r.marks++
	}
	if net.asn != 0 && name != "" {
		r.names[net.asn] = name
	}
	if t.failed {
		if !m.failing() || sec < m.first {
			m.first = sec
		}
		m.fail = max(m.fail, sec)
	} else {
		m.ok = max(m.ok, sec)
	}
	if q > m.q {
		m.q, m.qok = q, false
		p.quarter(q).sent++
	}
	if q == m.q && !t.failed && !m.qok {
		m.qok = true
		Q := p.quarter(q)
		Q.arrived++
		Q.delayMS += t.delay.Milliseconds()
	}
	p.marks[t.line] = m
	if f := r.finds.open[k]; f != nil {
		f.note(t.line, m.failing())
	}
}

func (p *reachPair) quarter(q int64) *reachQ {
	for _, x := range p.open {
		if x.q == q {
			return x
		}
	}
	x := &reachQ{q: q}
	p.open = append(p.open, x)
	return x
}

// reachClose closes the quarters that are over (r.mu held): their rows wait
// for the database, lines not sent lately and idle pairs go.
func (r *reachState) reachClose(now time.Time) {
	closable := (now.Unix()-reachCloseLag)/reachQuarterSec - 1
	if closable <= r.closed {
		return
	}
	r.closed = closable
	byServer := map[uint32][]reachRow{}
	seen := map[int64]bool{}
	for k, p := range r.pairs {
		keep := p.open[:0]
		for _, Q := range p.open {
			if Q.q > closable {
				keep = append(keep, Q)
				continue
			}
			byServer[k.lb] = append(byServer[k.lb], r.row(k, Q))
		}
		p.open = keep
		for line, m := range p.marks {
			if max(m.fail, m.ok) < now.Unix()-reachMarkKeep {
				delete(p.marks, line)
				r.marks--
			}
		}
		if len(p.open) == 0 && len(p.marks) == 0 {
			delete(r.pairs, k)
			continue
		}
		seen[k.net.asn] = true
	}
	for _, rows := range byServer {
		for _, row := range rows {
			seen[row.ASN] = true
		}
		r.pending = append(r.pending, reachBound(rows)...)
	}
	if over := len(r.pending) - reachPending; over > 0 { // the database is away for long: the oldest go
		r.pending = append(r.pending[:0], r.pending[over:]...)
	}
	for asn := range r.names { // names of networks nobody came from lately
		if !seen[asn] {
			delete(r.names, asn)
		}
	}
}

func (r *reachState) row(k reachPairKey, q *reachQ) reachRow {
	return reachRow{Server: k.lb, ASN: k.net.asn, Country: k.net.cc, Quarter: time.Unix(q.q*reachQuarterSec, 0).UTC(),
		Sent: q.sent, Arrived: q.arrived, DelayMS: q.delayMS, Held: r.finds.open[k] != nil}
}

// reachBound bounds the rows of one server: per quarter the reachRowTop
// networks with the most lines keep a row of their own when they had at least
// reachRowMin; the rest is one row "other networks".
func reachBound(rows []reachRow) []reachRow {
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].Quarter.Equal(rows[j].Quarter) {
			return rows[i].Quarter.Before(rows[j].Quarter)
		}
		return rows[i].Sent > rows[j].Sent
	})
	var out []reachRow
	var other *reachRow
	flush := func() {
		if other != nil {
			out = append(out, *other)
		}
		other = nil
	}
	n := 0
	for i, row := range rows {
		if i > 0 && !row.Quarter.Equal(rows[i-1].Quarter) {
			flush()
			n = 0
		}
		// a finding's quarter always keeps its row
		if row.Held || ((row.ASN != 0 || row.Country != "") && row.Sent >= reachRowMin && n < reachRowTop) {
			if !row.Held {
				n++
			}
			out = append(out, row)
			continue
		}
		if other == nil {
			other = &reachRow{Server: row.Server, Quarter: row.Quarter}
		}
		other.Sent += row.Sent
		other.Arrived += row.Arrived
		other.DelayMS += row.DelayMS
	}
	flush()
	return out
}

// reachFlush writes the closed quarters and, once an hour, reads each pair's
// own past again and deletes what is older than 30 days (the watch's loop,
// outside every lock; between two quarters it has nothing to do).
func (e *Engine) reachFlush(ctx context.Context, now time.Time) {
	r := &e.reach
	r.mu.Lock()
	r.reachClose(now)
	rows := r.pending
	r.pending = nil
	names := map[int64]string{}
	for _, row := range rows {
		if n := r.names[row.ASN]; n != "" {
			names[row.ASN] = n
		}
	}
	reload := r.baseAt.IsZero() || now.Sub(r.baseAt) >= time.Hour
	prune := now.Sub(r.pruned) >= time.Hour
	if prune {
		r.pruned = now
	}
	r.mu.Unlock()
	if len(rows) > 0 {
		if err := e.d.saveReach(ctx, rows, names); err != nil {
			if ctx.Err() == nil {
				e.log.Warn("arrival statistics not saved", "rows", len(rows), "err", err)
			}
			r.mu.Lock()
			r.pending = append(rows, r.pending...)
			r.mu.Unlock()
			return
		}
	}
	if prune {
		if err := e.d.pruneReach(ctx, now.Add(-reachKeepRows), reachMaxRows); err != nil && ctx.Err() == nil {
			e.log.Warn("old arrival statistics not deleted", "err", err)
		}
	}
	if reload {
		base, err := e.d.reachBase(ctx, now.Add(-reachBaseDays*24*time.Hour))
		if err != nil {
			if ctx.Err() == nil {
				e.log.Warn("arrival statistics not read", "err", err)
			}
			return
		}
		r.mu.Lock()
		r.base, r.baseAt = base, now
		r.mu.Unlock()
		return
	}
	r.mu.Lock()
	r.grow(rows)
	r.mu.Unlock()
}

// grow counts the quarters just written into what is usual, until it is read
// again (r.mu held).
func (r *reachState) grow(rows []reachRow) {
	if r.base == nil {
		r.base = map[reachPairKey]reachBase{}
	}
	for _, row := range rows {
		if row.Held {
			continue
		}
		k := reachPairKey{row.Server, netKey{row.ASN, row.Country}}
		b := r.base[k]
		b.sent += int64(row.Sent)
		b.arrived += int64(row.Arrived)
		r.base[k] = b
	}
}

// openRows are the quarters that are not in the database yet, without the
// ones in progress at a pair with fewer than reachRowMin lines (r.mu held):
// the views add them to what the database has.
func (r *reachState) openRows() []reachRow {
	out := append([]reachRow(nil), r.pending...)
	for k, p := range r.pairs {
		for _, q := range p.open {
			if q.sent >= reachRowMin {
				out = append(out, r.row(k, q))
			}
		}
	}
	return out
}

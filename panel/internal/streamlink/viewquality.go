package streamlink

import (
	"sort"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// How well each viewer's connection keeps up (Monitor › Live connections):
// good, fair or poor, with the reason in words. The panel judges by what the
// session reports carry anyway: the bytes sent against what the channel's
// output had for it, how often the server had to skip for the viewer, how far behind the
// channel's newest data its player reads, and for HLS the segments asked for
// late or left out. A summary per server and per viewer network tells "one
// viewer's line is bad" from "the server is bad".

// Verdicts.
const (
	QualityGood = "good"
	QualityFair = "fair"
	QualityPoor = "poor"
)

// Reasons of a verdict that is not good; the panel words them.
const (
	QReasonSkips    = "skips"    // the server had to skip for the viewer (N: times in the last minute)
	QReasonBehind   = "behind"   // it reads behind the channel's newest data (N: seconds)
	QReasonRate     = "rate"     // it takes less than the channel needs (N: percent of it)
	QReasonSegments = "segments" // HLS segments asked for late or left out (N: how many in the last minute)
)

// The thresholds, in one place. A minute of reports is judged; a session is
// not judged before it is half a minute old (a player fills its buffer
// first) nor while it plays nothing. The seconds behind count from where the
// connection began or went on after a pause: a viewer that got its first
// seconds at once (the start buffer) stays that far behind for good, and
// nothing is wrong with it.
const (
	qualSamples  = 12 // reports kept per session: a minute at the usual 5 s
	qualMinAge   = 30 * time.Second
	qualMinSeen  = 3  // reports a verdict needs
	qualRateSeen = 6  // reports the rate needs: half a minute evens out a burst
	qualPoorLag  = 15 // seconds behind: the buffer's end is near, the next step is a skip
	qualFairLag  = 6  // seconds behind
	qualPoorRate = 80 // percent of the needed rate
	qualFairRate = 93 // percent
	qualPoorSkip = 2  // skips in the minute
	qualPoorSeg  = 3  // segments left out in the minute
	qualFairLate = 2  // segments asked for late in the minute
	qualMaxTrack = 200_000
	// an HLS player asks for the playlist every few seconds while it plays;
	// one that asked for nothing this long is paused
	qualQuiet = 12 * time.Second
)

type sessKey struct {
	lb  uint32
	sid string
}

// qualSample is one report of a session, small: a panel with 50,000 viewers
// keeps 600,000 of them.
type qualSample struct {
	sentKbps, needKbps uint32
	lagDs              uint16 // tenths of a second, capped
	skips, late, miss  uint8
}

type sessQuality struct {
	seen    time.Time // the panel's time of its last report
	at      time.Time // the server's time of it
	started time.Time
	bytes   int64
	need    int64
	baseDs  uint16 // tenths of a second it is behind for good: where it began, or went on after a pause
	skips   int
	late    int
	missed  int
	n       int // samples taken since it began, or went on after a pause
	ring    [qualSamples]qualSample
	hls     bool
	still   bool // not judged now: paused, a film, a recording
}

type viewQuality struct {
	by    map[sessKey]*sessQuality
	sweep int
}

// sweepDue: the ended sessions are looked for once in twenty reports.
func (q *viewQuality) sweepDue() bool {
	if q.sweep < 20 {
		return false
	}
	q.sweep = 0
	return true
}

// ViewQuality is the verdict on one session ("": not judged).
type ViewQuality struct {
	Verdict string `json:"verdict,omitempty"`
	Reason  string `json:"reason,omitempty"`
	N       int    `json:"n,omitempty"`
	// what the verdict was made of, for the row's detail
	LagS     float64 `json:"lag_s,omitempty"`
	Skips    int     `json:"skips,omitempty"`    // in the last minute
	RatePct  int     `json:"rate_pct,omitempty"` // sent of needed (0: not known)
	SentKbps int     `json:"sent_kbps,omitempty"`
	NeedKbps int     `json:"need_kbps,omitempty"`
	Late     int     `json:"late,omitempty"`
	Missed   int     `json:"missed,omitempty"`
}

func cap8(n int) uint8 { return uint8(max(0, min(n, 255))) }

// deci is a time of a report in tenths of a second.
func deci(ms int64) uint16 { return uint16(max(0, min(ms/100, 65535))) }

// qualityReport takes the sessions of a fresh report (e.mu held): a map
// lookup and a few numbers per session, nothing is written anywhere.
func (e *Engine) qualityReport(id uint32, rep uplink.Report, now time.Time) {
	if rep.Protocol < adminProtocol { // no bytes in its reports: nothing to judge by
		return
	}
	q := &e.qual
	if q.by == nil {
		q.by = map[sessKey]*sessQuality{}
	}
	for _, s := range rep.Sessions {
		if s.Line == PreviewLine {
			continue
		}
		k := sessKey{id, s.Session}
		sq := q.by[k]
		if sq == nil {
			if len(q.by) >= qualMaxTrack {
				continue
			}
			sq = &sessQuality{started: s.Started, bytes: s.Bytes, need: s.NeedBytes, baseDs: deci(s.StartMS), skips: s.Skips, late: s.Late, missed: s.Missed, at: rep.At, seen: now}
			q.by[k] = sq
			continue // the first report is what the next ones are measured from
		}
		dt := rep.At.Sub(sq.at)
		if dt < time.Second { // the same report again, or a server whose clock went back
			sq.seen = now
			continue
		}
		sent, need := max(0, s.Bytes-sq.bytes), s.NeedBytes-sq.need
		if need < 0 || s.NeedBytes == 0 { // another connection of the session, or none that is compared
			need, sq.baseDs = 0, deci(s.StartMS)
		}
		// paused: no connection, an MPEG-TS player that took nothing at all, an HLS
		// player that asked for nothing. What it left out meanwhile says nothing of
		// its line: it is judged anew from the report after it went on
		sq.hls = s.QuietMS > 0 || s.Late > 0 || s.Missed > 0 || sq.hls
		still := s.Idle || s.Archive || isTitle(s.Channel) || (need > 0 && sent == 0) || s.QuietMS > qualQuiet.Milliseconds() ||
			(s.NeedBytes == 0 && !sq.hls) // an older agent, a Direct Stream: nothing to judge by
		if still || sq.still {
			sq.n, sq.baseDs = 0, deci(s.LagMS)
		} else {
			sq.baseDs = min(sq.baseDs, deci(s.LagMS)) // its player took the start into its own buffer
			sq.ring[sq.n%qualSamples] = qualSample{
				sentKbps: uint32(min(sent*8/dt.Milliseconds(), 1<<31)), needKbps: uint32(min(need*8/dt.Milliseconds(), 1<<31)),
				lagDs: deci(s.LagMS), skips: cap8(s.Skips - sq.skips), late: cap8(s.Late - sq.late), miss: cap8(s.Missed - sq.missed)}
			sq.n++
		}
		sq.still = still
		sq.bytes, sq.need, sq.skips, sq.late, sq.missed, sq.at, sq.seen = s.Bytes, s.NeedBytes, s.Skips, s.Late, s.Missed, rep.At, now
	}
	// sessions that ended: forgotten once the reports left them out for a while
	if q.sweep++; q.sweepDue() {
		for k, sq := range q.by {
			if now.Sub(sq.seen) > 4*reportFresh {
				delete(q.by, k)
			}
		}
	}
}

// judge is the verdict on a session as of now.
func (sq *sessQuality) judge(now time.Time) ViewQuality {
	n := min(sq.n, qualSamples)
	if sq.still || n < qualMinSeen || now.Sub(sq.started) < qualMinAge || now.Sub(sq.seen) > reportFresh {
		return ViewQuality{}
	}
	var v ViewQuality
	var sent, need int64
	rated := 0
	for i := range n {
		sm := sq.ring[i]
		v.Skips += int(sm.skips)
		v.Late += int(sm.late)
		v.Missed += int(sm.miss)
		if sm.needKbps > 0 {
			sent, need, rated = sent+int64(sm.sentKbps), need+int64(sm.needKbps), rated+1
		}
	}
	last := sq.ring[(sq.n-1)%qualSamples]
	v.LagS = float64(last.lagDs) / 10
	behind := v.LagS - float64(sq.baseDs)/10
	if rated > 0 {
		v.SentKbps, v.NeedKbps = int(sent/int64(rated)), int(need/int64(rated))
	}
	// HLS goes out a segment at a time: its rate over a minute says little, and
	// a player at the live edge asks for a segment that is a few seconds old.
	// Its segments asked for late or left out say how it does.
	if !sq.hls && rated >= qualRateSeen && need > 0 {
		v.RatePct = int(min(sent*100/need, 999))
	}
	set := func(verdict, reason string, n int) { v.Verdict, v.Reason, v.N = verdict, reason, n }
	switch {
	case v.Skips >= qualPoorSkip:
		set(QualityPoor, QReasonSkips, v.Skips)
	case v.Missed >= qualPoorSeg:
		set(QualityPoor, QReasonSegments, v.Missed+v.Late)
	case !sq.hls && behind >= qualPoorLag:
		set(QualityPoor, QReasonBehind, int(v.LagS))
	case v.RatePct > 0 && v.RatePct < qualPoorRate:
		set(QualityPoor, QReasonRate, v.RatePct)
	case v.Skips > 0:
		set(QualityFair, QReasonSkips, v.Skips)
	case v.Missed > 0 || v.Late >= qualFairLate:
		set(QualityFair, QReasonSegments, v.Missed+v.Late)
	case !sq.hls && behind >= qualFairLag:
		set(QualityFair, QReasonBehind, int(v.LagS))
	case v.RatePct > 0 && v.RatePct < qualFairRate:
		set(QualityFair, QReasonRate, v.RatePct)
	default:
		v.Verdict = QualityGood
	}
	return v
}

// quality is the verdict on a session (e.mu held).
func (e *Engine) quality(lb uint32, sid string, now time.Time) ViewQuality {
	if sq := e.qual.by[sessKey{lb, sid}]; sq != nil {
		return sq.judge(now)
	}
	return ViewQuality{}
}

// QualityGroup is the verdicts of the viewers of one server or one network.
type QualityGroup struct {
	Server uint32 `json:"server_id,omitempty"`
	Name   string `json:"name"`          // the server's name, or the network's
	ASN    int64  `json:"asn,omitempty"` // a network
	Good   int    `json:"good"`
	Fair   int    `json:"fair"`
	Poor   int    `json:"poor"`
	// Bad: so many of its viewers are poor that the cause is likely here
	// and not at each viewer (badShare of at least badViewers judged ones).
	Bad bool `json:"bad"`
}

// A group is bad when at least a third of its judged viewers are poor, and
// it has enough of them to tell.
const (
	badViewers = 5
	badShare   = 3 // one in three
)

func (g *QualityGroup) add(verdict string) {
	switch verdict {
	case QualityGood:
		g.Good++
	case QualityFair:
		g.Fair++
	case QualityPoor:
		g.Poor++
	}
}

func (g *QualityGroup) finish() {
	n := g.Good + g.Fair + g.Poor
	g.Bad = n >= badViewers && g.Poor*badShare >= n
}

// QualitySummary is the viewers' verdicts per server and per network.
type QualitySummary struct {
	Servers  []QualityGroup `json:"servers"`
	Networks []QualityGroup `json:"networks"` // those with a viewer that is not good, the worst first, at most 20
	Good     int            `json:"good"`
	Fair     int            `json:"fair"`
	Poor     int            `json:"poor"`
	Judged   bool           `json:"judged"` // a server reports what the verdicts need
}

// QualitySummary sums the verdicts up. only: the lines it may count (nil:
// all of them).
func (e *Engine) QualitySummary(only map[int64]bool) QualitySummary {
	now := time.Now()
	// every viewer's network is looked up: the whole summary is made once in
	// a few seconds, however many pages ask for it
	if only == nil {
		c := &e.qualSum
		c.mu.Lock()
		defer c.mu.Unlock()
		if !c.at.IsZero() && now.Sub(c.at) < qualSummaryKeeps {
			return c.sum
		}
		c.sum, c.at = e.qualitySummary(nil, now), time.Now()
		return c.sum
	}
	return e.qualitySummary(only, now)
}

const qualSummaryKeeps = 5 * time.Second

type qualSummaryCache struct {
	mu  sync.Mutex
	at  time.Time
	sum QualitySummary
}

func (e *Engine) qualitySummary(only map[int64]bool, now time.Time) QualitySummary {
	type seenSess struct {
		lb      uint32
		ip      string
		verdict string
	}
	var list []seenSess
	out := QualitySummary{Servers: []QualityGroup{}, Networks: []QualityGroup{}}
	srv := map[uint32]*QualityGroup{}
	e.mu.Lock()
	for id, l := range e.live {
		if !l.connected || l.repAt.IsZero() || now.Sub(l.repAt) > reportFresh {
			continue
		}
		g := &QualityGroup{Server: id, Name: e.servers[id].Name}
		srv[id] = g
		out.Judged = out.Judged || l.rep.Protocol >= adminProtocol
		for _, s := range l.rep.Sessions {
			if s.Line == PreviewLine || (only != nil && !only[int64(s.Line)]) {
				continue
			}
			v := e.quality(id, s.Session, now).Verdict
			if v == "" {
				continue
			}
			g.add(v)
			list = append(list, seenSess{id, s.IP, v})
		}
	}
	e.mu.Unlock()
	nets := map[int64]*QualityGroup{}
	for _, s := range list { // the GeoIP lookups, outside e.mu
		switch s.verdict {
		case QualityGood:
			out.Good++
		case QualityFair:
			out.Fair++
		case QualityPoor:
			out.Poor++
		}
		if e.o.ASN == nil {
			continue
		}
		asn, name := e.o.ASN(s.ip)
		if asn == 0 {
			continue
		}
		g := nets[asn]
		if g == nil {
			g = &QualityGroup{ASN: asn, Name: name}
			nets[asn] = g
		}
		g.add(s.verdict)
	}
	for _, g := range srv {
		g.finish()
		out.Servers = append(out.Servers, *g)
	}
	sort.Slice(out.Servers, func(i, j int) bool { return out.Servers[i].Server < out.Servers[j].Server })
	for _, g := range nets {
		if g.Fair+g.Poor == 0 {
			continue
		}
		g.finish()
		out.Networks = append(out.Networks, *g)
	}
	sort.Slice(out.Networks, func(i, j int) bool {
		a, b := out.Networks[i], out.Networks[j]
		if a.Poor != b.Poor {
			return a.Poor > b.Poor
		}
		if a.Fair != b.Fair {
			return a.Fair > b.Fair
		}
		return a.ASN < b.ASN
	})
	if len(out.Networks) > 20 {
		out.Networks = out.Networks[:20]
	}
	return out
}

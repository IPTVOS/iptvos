package streamlink

import (
	"net/netip"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Who watches on a server: what its limits (Max viewers, Max bandwidth) and
// the pages count.

// viewerAt is a viewer who asks for a channel or a title.
type viewerAt struct {
	line, ch uint64
	ip       string
}

func viewerFor(line uint64, addr netip.Addr, ch int64) viewerAt {
	return viewerAt{line: line, ch: uint64(ch), ip: addr.Unmap().String()}
}

// watches: the viewer has a session on this channel or title on server id,
// or a token for it on its way there (e.mu held). A seek or a reconnect of
// such a viewer adds nothing to the server.
func (e *Engine) watches(id uint32, v viewerAt) bool {
	if v.line == PreviewLine {
		return false
	}
	for _, s := range e.live[id].rep.Sessions {
		if v.has(s) {
			return true
		}
	}
	for _, t := range e.tokens {
		if t.lb == id && v.line == t.line && v.ch == t.ch && v.ip == t.ip.String() && e.pending(t) {
			return true
		}
	}
	return false
}

func (v viewerAt) has(s uplink.ReportSession) bool {
	return s.Line == v.line && s.Channel == v.ch && s.IP == v.ip
}

// busyFor: server id sends at its bandwidth limit and v does not watch there
// yet (e.mu held).
func (e *Engine) busyFor(id uint32, v viewerAt) bool {
	return overBandwidth(e.servers[id], e.live[id].rep) && !e.watches(id, v)
}

// placeOf is what a session takes a place for: a title's sessions from one
// address are one viewer, and so are those of a channel's catch-up (a seek
// opens a new one, and over HLS the last one is read no more only after a
// while).
func placeOf(s uplink.ReportSession) screen {
	k := screenOf(s)
	if s.Archive && !isTitle(s.Channel) {
		k.peer, k.sid = "", "catch-up"
	}
	return k
}

// places is how many places the sessions of one placeOf take.
func (u *screenUse) places() int {
	if isTitle(u.ch) {
		return u.connections()
	}
	return 1
}

// reportViewers is how many viewers a report shows: the sessions that are
// read, live, catch-up and Minute Delay alike, a title or a channel's
// catch-up once however often its player opened it (placeOf). Staff previews are none, and the
// other servers that pull a channel from this one have no session. An agent
// that does not say what is read (before idleProtocol) counts itself.
func reportViewers(rep uplink.Report) int {
	if rep.Protocol < idleProtocol {
		return min(max(0, rep.Viewers), len(rep.Sessions))
	}
	n := 0
	once := map[screen]*screenUse{}
	for _, s := range rep.Sessions {
		switch {
		case s.Line == PreviewLine || s.Idle:
		case s.Archive || isTitle(s.Channel):
			k := placeOf(s)
			if once[k] == nil {
				once[k] = &screenUse{screen: k}
			}
			once[k].add(rep.LB, s)
		default:
			n++
		}
	}
	for _, u := range once {
		n += u.places()
	}
	return n
}

// viewersBeside is how many viewers server id has next to v, who asks for a
// place: those of its last report and those on their way there, each once.
// v's own do not count: the session on the same channel or title (a
// reconnect, a seek), the sessions the new one takes the place of (old) and,
// on a line with one connection, whatever else its address plays (e.mu
// held).
func (e *Engine) viewersBeside(id uint32, v viewerAt, old []sessionRef, now time.Time) int {
	rep := &e.live[id].rep
	n := rep.Viewers
	one := e.snapshot[int64(v.line)].maxConn == 1
	mine := func(line, ch uint64, ip string) bool {
		return line == v.line && ip == v.ip && (one || ch == v.ch)
	}
	reads := rep.Protocol >= idleProtocol // else rep.Viewers is not made of the sessions
	if reads && v.line != PreviewLine {
		own := map[screen]*screenUse{}
		for _, s := range rep.Sessions {
			if s.Line == v.line && !s.Idle {
				k := placeOf(s)
				if own[k] == nil {
					own[k] = &screenUse{screen: k}
				}
				own[k].add(id, s)
			}
		}
		same := false
		for k, u := range own {
			gone := slices.ContainsFunc(u.refs, func(r sessionRef) bool {
				return slices.ContainsFunc(old, func(o sessionRef) bool { return o.lb == r.lb && o.sid == r.sid && o.nonce == r.nonce }) || e.ended(r.sid, now)
			})
			if !gone && !mine(k.line, k.ch, k.ip) {
				continue
			}
			if !gone && !one && !isTitle(k.ch) { // two devices behind one address: the new session is one of them
				if same {
					continue
				}
				same = true
			}
			n -= u.places()
		}
	}
	var coming map[screen]bool // line, channel, address
	for _, t := range e.tokens {
		if t.lb != id || t.line == PreviewLine || mine(t.line, t.ch, t.ip.String()) || !e.pending(t) {
			continue
		}
		if coming == nil {
			coming = map[screen]bool{}
		}
		coming[screen{line: t.line, ch: t.ch, ip: t.ip.String()}] = true
	}
	if len(coming) > 0 && reads {
		for _, s := range rep.Sessions { // there already: the player asked again
			if !s.Idle {
				delete(coming, screen{line: s.Line, ch: s.Channel, ip: s.IP})
			}
		}
	}
	return max(0, n+len(coming))
}

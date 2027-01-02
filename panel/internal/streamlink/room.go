package streamlink

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A server without room for one more channel (Report.Full and, for a Live
// channel, KeptFull: protocol 28) refuses to start it. While another server of
// the channel's list has room, the plan leaves the full one out for the
// channels that do not run there, so the source and the viewers go to the
// other, and a viewer's start passes a full server over at once (issue).

// fullHolds is how long a server counts as full in the plans after it last
// said so: a place that gets free must not draw every channel back at once.
const fullHolds = 10 * time.Minute

// noteRoom takes from a report whether the server has room (e.mu held).
func (l *lbLive) noteRoom(rep *uplink.Report, now time.Time) {
	if rep.Full {
		l.fullAt = now
	}
	if rep.Full || rep.KeptFull {
		l.keptFullAt = now
	}
}

// fullServer is a server that was full a short while ago.
type fullServer struct {
	all  bool            // for every channel, not only for Live ones
	runs map[string]bool // the channels that run there: they stay
}

// fullServers is the servers the plans leave out for other channels than
// those that run there (e.mu held).
func (e *Engine) fullServers(now time.Time) map[uint32]fullServer {
	out := map[uint32]fullServer{}
	for id, l := range e.live {
		if l.keptFullAt.IsZero() || now.Sub(l.keptFullAt) >= fullHolds {
			continue
		}
		f := fullServer{all: !l.fullAt.IsZero() && now.Sub(l.fullAt) < fullHolds, runs: map[string]bool{}}
		for _, cs := range l.rep.ChannelStates {
			if cs.Reason != ReasonServerFull {
				f.runs[cs.ID] = true
			}
		}
		out[id] = f
	}
	return out
}

// roomless tells of which servers of order channel ch stays away: those
// without room for it, unless no usable one is left.
func roomless(full map[uint32]fullServer, ch string, live bool, order []uint32, usable func(uint32) bool) map[uint32]bool {
	if len(full) == 0 {
		return nil
	}
	var out map[uint32]bool
	room := false
	for _, id := range order {
		if !usable(id) {
			continue
		}
		if f, ok := full[id]; ok && (f.all || live) && !f.runs[ch] {
			if out == nil {
				out = map[uint32]bool{}
			}
			out[id] = true
		} else {
			room = true
		}
	}
	if !room {
		return nil
	}
	return out
}

// startsFull: a viewer of channel ch on server l would have to start it
// there, and the server just said that it has no room (e.mu held).
func startsFull(l *lbLive, ch string) bool {
	if !l.rep.Full {
		return false
	}
	for _, cs := range l.rep.ChannelStates {
		if cs.ID == ch && cs.Reason != ReasonServerFull {
			return false
		}
	}
	return true
}

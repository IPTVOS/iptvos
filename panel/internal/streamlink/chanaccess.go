package streamlink

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// chanAccess tells which live channels a line may watch now (#50): a
// channel that is live, in one of its bouquets (every channel when it has
// none) and not adult when the line hides adult channels. Of a stopped
// channel it may watch what was recorded.
type chanAccess struct {
	live, adult map[int64]bool
	stopped     map[int64]bool // the stopped channels with catch-up
	bq          map[int][]int64
	sets        map[int]map[int64]bool // bouquet → its channels, made on first use
}

func (a *chanAccess) allowed(l line, ch int64, archive bool) bool {
	if !(a.live[ch] || archive && a.stopped[ch]) || (l.HideAdult && a.adult[ch]) {
		return false
	}
	if len(l.Bouquets) == 0 {
		return true
	}
	for _, b := range l.Bouquets {
		set := a.sets[b]
		if set == nil {
			set = make(map[int64]bool, len(a.bq[b]))
			for _, id := range a.bq[b] {
				set[id] = true
			}
			a.sets[b] = set
		}
		if set[ch] {
			return true
		}
	}
	return false
}

// deniedSessions returns, per connected server, the sessions in its
// report of lines that may still watch but no longer this channel (a
// bouquet changed, the channel left it or became adult for a line that
// hides adult channels, the channel stopped, unless it plays its
// recording): they close at once, also
// when a soft close (reconcile) is pending for them. Lines that may not
// watch at all are revoked instead (Build). The sessions go into e.closing
// so reconcile no longer counts them; now is from before the lines were
// read, and a session that started after it waits for the next build; a build before the server's next
// report sends them again, which closes nothing new (e.mu held).
func (e *Engine) deniedSessions(now time.Time, byLine map[int64]line, a *chanAccess) map[uint32][]uplink.SessionClose {
	out := map[uint32][]uplink.SessionClose{}
	for sid, until := range e.closing { // reconcile prunes too, but runs only after outages
		if now.After(until) {
			delete(e.closing, sid)
		}
	}
	for id, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if s.Channel&uplink.VODChannel(0) != 0 {
				continue // a VOD file, not a channel
			}
			if !s.Started.Before(now.Add(-access.ClockSkew)) {
				continue // it may have opened with access granted after the lines were read: the next build
			}
			ln, ok := byLine[int64(s.Line)]
			if !ok || a.allowed(ln, int64(s.Channel), s.Archive) {
				continue
			}
			e.closing[s.Session] = now.Add(2 * time.Minute)
			out[id] = append(out[id], uplink.SessionClose{Session: s.Session, At: now})
		}
	}
	return out
}

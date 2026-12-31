package streamlink

import (
	"github.com/IPTVOS/iptvos/internal/engine/access"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"slices"
	"sort"
	"time"
)

// archiveProtocol is the first agent protocol whose tokens tell catch-up
// from live, each used by the one session that names its nonce.
const archiveProtocol = 25

const grantWindow = access.TokenTTL + access.ClockSkew + 15*time.Second

// A new session needs a matching unspent grant. An established session keeps
// its binding across reports, including after its short-lived grant expires.
func (e *Engine) grantedSessions(l *lbLive, rep uplink.Report, now time.Time) []uplink.ReportSession {
	type key struct {
		line, ch, nonce uint64
		ip              string
	}
	prior := map[string]key{}
	archive := map[string]bool{} // the sessions known to play a recording
	for _, s := range l.rep.Sessions {
		if s.Archive {
			archive[s.Session] = true
		}
		prior[s.Session] = key{s.Line, s.Channel, s.Nonce, s.IP}
	}
	open := map[key][]*issued{}
	for i := range e.tokens {
		t := &e.tokens[i]
		if t.lb != rep.LB || t.spent || now.Sub(t.at) > grantWindow {
			continue
		}
		k := key{t.line, t.ch, t.nonce, t.ip.String()}
		// During a rolling update old agents report only the exact tuple.
		if rep.Protocol < 25 {
			k.nonce = 0
		}
		open[k] = append(open[k], t)
	}
	out := make([]uplink.ReportSession, 0, len(rep.Sessions))
	seen := map[string]bool{}
	for _, s := range rep.Sessions {
		if len(s.Session) == 0 || len(s.Session) > 96 || len(s.IP) > 64 || len(s.UserAgent) > 1024 || seen[s.Session] {
			continue
		}
		k := key{s.Line, s.Channel, s.Nonce, s.IP}
		if p, ok := l.parked[s.Session]; ok && k == (key{p.s.Line, p.s.Channel, p.s.Nonce, p.s.IP}) && now.Sub(p.at) <= parkedFor {
			e.reconcileSoon(now) // a paused film goes on: the line's connections are counted again
		} else if prev, ok := prior[s.Session]; !ok || prev != k {
			if len(open[k]) == 0 {
				continue
			}
			if h := open[k][0].holder; rep.Protocol >= 25 && h != "" && h != s.Session {
				continue
			}
			open[k][0].spent = true
			s.Archive = s.Archive || open[k][0].archive
			open[k] = open[k][1:]
			e.reconcileSoon(now)
		}
		s.Archive = s.Archive || archive[s.Session]
		seen[s.Session] = true
		out = append(out, s)
	}
	return out
}

func (e *Engine) reconnections(now time.Time, limits map[uint64]int) map[uint32]map[string]bool {
	type key struct {
		line, ch uint64
		ip       string
	}
	type endpoint struct {
		lb  uint32
		sid string
		at  time.Time
	}
	type at struct {
		line uint64
		ip   string
	}
	viewers := map[at][]*screenUse{}
	groups := map[key][]endpoint{}
	count := map[uint64]int{}
	for id, l := range e.live {
		if !l.connected || now.Sub(l.repAt) > reportFresh {
			continue
		}
		for _, s := range l.rep.Sessions {
			if now.Before(e.closing[s.Session]) || e.ended(s.Session, now) || limits[s.Line] <= 0 {
				continue
			}
			w := at{s.Line, s.IP}
			sc := screenOf(s)
			i := slices.IndexFunc(viewers[w], func(p *screenUse) bool { return p.screen == sc })
			if i < 0 {
				i = len(viewers[w])
				viewers[w] = append(viewers[w], &screenUse{screen: sc})
			}
			p := viewers[w][i]
			count[s.Line] -= p.connections() * min(1, len(p.refs))
			p.add(id, s)
			count[s.Line] += p.connections()
			if isTitle(s.Channel) { // its sessions are one connection: none is in the other's way
				continue
			}
			k := key{s.Line, s.Channel, s.IP}
			groups[k] = append(groups[k], endpoint{id, s.Session, s.Started})
		}
	}
	drop := map[uint32]map[string]bool{}
	for k, v := range groups {
		if len(v) < 2 || count[k.line] <= limits[k.line] {
			continue
		}
		sort.Slice(v, func(i, j int) bool {
			if v[i].at.Equal(v[j].at) {
				return v[i].sid < v[j].sid
			}
			return v[i].at.Before(v[j].at)
		})
		for _, old := range v[:len(v)-1] {
			if count[k.line] <= limits[k.line] {
				break
			}
			if drop[old.lb] == nil {
				drop[old.lb] = map[string]bool{}
			}
			drop[old.lb][old.sid] = true
			count[k.line]--
		}
	}
	// A viewer who went from one title to the next, or between titles and
	// channels, before a report showed the first: what was started last stays
	// (makeRoom).
	for w, list := range viewers {
		if count[w.line] <= limits[w.line] {
			continue
		}
		list = slices.DeleteFunc(list, func(p *screenUse) bool { return len(p.refs) == 1 && drop[p.refs[0].lb][p.refs[0].sid] })
		if len(list) < 2 {
			continue
		}
		last := slices.MaxFunc(list, func(a, b *screenUse) int { return a.since.Compare(b.since) })
		title := isTitle(last.ch)
		list = slices.DeleteFunc(list, func(p *screenUse) bool { return p == last || !title && !isTitle(p.ch) })
		for _, p := range makeRoom(list, limits[w.line] == 1) {
			if count[w.line] <= limits[w.line] {
				break
			}
			for _, r := range p.refs {
				if drop[r.lb] == nil {
					drop[r.lb] = map[string]bool{}
				}
				drop[r.lb][r.sid] = true
			}
			count[w.line] -= p.connections()
		}
	}
	return drop
}

// Direct streams open a provider connection per viewer. The slot can arrive
// before the first session report, but only one holder may use a grant.
func (e *Engine) directGrant(lb uint32, l *lbLive, req uplink.SlotRequest, sid string, now time.Time) bool {
	channel := uint64(e.chanInfo[req.Channel].ID)
	for _, s := range l.rep.Sessions {
		if s.Session == sid && s.Channel == channel && s.Nonce == req.Nonce {
			return true
		}
	}
	for i := range e.tokens {
		t := &e.tokens[i]
		if t.lb != lb || t.ch != channel || t.spent || now.Sub(t.at) > grantWindow {
			continue
		}
		if t.nonce != req.Nonce && (l.rep.Protocol >= 25 || req.Nonce != 0) {
			continue
		}
		// A legacy agent supplies no nonce. Reserve capacity only and
		// let the first full report match the line and IP, in any order.
		if l.rep.Protocol < 25 && req.Nonce == 0 {
			if e.slots[slotKey{lb, req.Holder}] != nil {
				return true
			}
			if t.holder == "" {
				t.holder = sid
				return true
			}
			continue
		}
		if t.holder == "" || t.holder == sid {
			t.holder = sid
			return true
		}
	}
	return false
}

// A server can only account for sources it carries. Shared feeds use one
// connection per channel and direct feeds use one per validated viewer.
func (e *Engine) assignedProviders(l *lbLive, r uplink.Report) []uplink.ProviderUse {
	direct, shared := map[int64]int{}, map[int64]int{}
	for _, s := range r.Sessions {
		key := chanID(int64(s.Channel))
		if c := e.chanInfo[key]; l.carry[key] && c.Opts.DirectStream {
			direct[c.First]++
		}
	}
	for key := range l.carry {
		if e.chanInfo[key].Opts.DirectStream {
			continue
		}
		if rt := l.routes[key]; rt.Role == uplink.RoleRelay && !rt.Fallback {
			continue
		}
		distinct := map[int64]bool{}
		for _, src := range e.sourcesFor(key, r.Protocol).list {
			if src.Provider > 0 && !distinct[src.Provider] {
				shared[src.Provider]++
				distinct[src.Provider] = true
			}
		}
	}
	var out []uplink.ProviderUse
	seen := map[int64]bool{}
	for _, u := range r.Providers {
		if seen[u.ID] || u.ID <= 0 {
			continue
		}
		seen[u.ID] = true
		u.Conns = min(max(0, u.Conns), direct[u.ID]+shared[u.ID])
		u.Direct = min(max(0, u.Direct), direct[u.ID], u.Conns)
		if u.Conns != 0 {
			out = append(out, u)
		}
	}
	return out
}

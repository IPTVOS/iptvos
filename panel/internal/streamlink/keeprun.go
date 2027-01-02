package streamlink

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Live channels (store.ChannelOptions.KeepRunning): a channel that runs
// without a viewer, all day or between two times of the panel's clock, so
// its first viewer gets a picture at once. It takes the way of a recorded
// channel: its source server gets the channel with Channel.KeepRunning and
// holds it (the agent's keep.go), on every tick while the channel is to run,
// so the list follows the clock by itself, and a source server that is away
// is followed by the next one of the channel's list. However the channel
// ends, its server starts it again. Stop, a disabled channel and a Direct
// Stream are not kept running: they are not in the list, or have no channel.
//
// A Live channel never gives its provider connection to another one
// (freeable leaves it out): a viewer's channel that finds the provider full
// is refused, as beside a recorded channel. It is started whatever the
// provider's limit says; where the panel hands the connections out (pool.go)
// it needs a free one of any of its sources. Without one it waits
// (Engine.keepWait, "no connection"): it is looked at again on every tick, and
// gets the next one that is free, before the channels on demand nobody
// watches, which are stopped for it (idleForLive). Only a viewer who is on
// the way to a channel comes before it (coming): changing channels must not
// fail because a connection was free for a moment.
//
// Engine.kept is the channels a server really has the order for: the source
// server is connected and its agent knows Channel.KeepRunning. Only those
// count as "runs all the time" (the dashboard's Down, Tools › Restart
// channels that are down): an older agent never starts them without a viewer.

const (
	// keepRunProtocol is the first agent protocol that keeps a channel running.
	keepRunProtocol = 28
	// liveTakes: a channel on demand that nobody has watched for this long
	// gives its provider connection to a Live channel that waits for one. Its
	// viewer may have left it just now and go to another one.
	liveTakes = 10 * time.Second
)

// clockNow is now on the panel's clock.
func (e *Engine) clockNow(now time.Time) time.Time {
	if e.o.Location != nil {
		return now.In(e.o.Location())
	}
	return now.UTC()
}

// poolFree is what the providers' accounts have free, counted once and then
// taken from (e.mu held).
type poolFree struct {
	e    *Engine
	free map[int64][]int // in the order of the accounts
}

// take takes a free connection for a channel with sources srcs: of its first
// source that can have one. False: none can. A source of a provider that
// hands out nothing needs none.
func (f *poolFree) take(srcs []uplink.Source) bool {
	for _, s := range srcs {
		p := f.e.pools[s.Provider]
		if !s.Pool || p == nil {
			return true
		}
		free, ok := f.free[s.Provider]
		if !ok {
			for _, a := range p.accounts {
				free = append(free, max(f.e.capOf(s.Provider, p, a)-f.e.slotsOn(s.Provider, a.id), 0))
			}
			f.free[s.Provider] = free
		}
		for i, a := range p.accounts {
			if free[i] == 0 {
				continue
			}
			if _, ok := p.accountURL(s.URL, a); ok {
				free[i]--
				return true
			}
		}
	}
	return false
}

// keptNow is the channels of list to keep running at now, and those of them
// that wait for a provider connection. can: the channel has a server that
// could keep it running; for another one no connection is kept free, and none
// taken (e.mu held).
func (e *Engine) keptNow(list []uplink.Channel, chans map[string]liveChannel, can func(ch string) bool, now time.Time) (kept, waits map[string]bool) {
	at := e.clockNow(now)
	kept, waits = map[string]bool{}, map[string]bool{}
	var holding map[string]bool // channels with a connection of a pool
	room := poolFree{e: e, free: map[int64][]int{}}
	for _, lc := range list {
		if len(lc.Sources) == 0 || !chans[lc.ID].Opts.KeepsAt(at) || !can(lc.ID) {
			continue
		}
		if !slices.ContainsFunc(lc.Sources, func(s uplink.Source) bool { return !s.Pool || e.pools[s.Provider] == nil }) && e.poolReady() {
			if holding == nil {
				holding = map[string]bool{}
				for _, s := range e.slots {
					if s.title == nil {
						holding[s.ch] = true
					}
				}
				for ch := range e.coming(now) {
					if !holding[ch] {
						room.take(e.chanSrc[ch])
					}
				}
			}
			if !holding[lc.ID] && !room.take(lc.Sources) {
				waits[lc.ID] = true
				continue
			}
		}
		kept[lc.ID] = true
	}
	return kept, waits
}

// coming is the channels viewers are on the way to (e.mu held).
func (e *Engine) coming(now time.Time) map[string]bool {
	out := map[string]bool{}
	for ch := range e.wanted {
		out[ch] = true
	}
	for _, t := range e.tokens {
		if !isTitle(t.ch) && now.Sub(t.at) < slotGrace && e.pending(t) {
			out[chanID(int64(t.ch))] = true
		}
	}
	return out
}

// idleForLive is the channels on demand that nobody watches to stop for the
// Live channels that wait for a provider connection: one for each, those
// without a viewer for liveTakes (e.mu held).
func (e *Engine) idleForLive(waits map[string]bool, now time.Time) []idleChannel {
	if len(waits) == 0 {
		e.unwatched = nil
		return nil
	}
	needs, want := map[int64]bool{}, map[int64]int{}
	for ch := range waits {
		if srcs := e.chanSrc[ch]; len(srcs) > 0 { // its main source's: one connection for one channel
			needs[srcs[0].Provider] = true
			want[srcs[0].Provider]++
		}
	}
	seen := map[channelAt]time.Time{}
	var out []idleChannel
	for _, c := range e.unwatchedOn(needs, leaving{idle: true}, now) {
		if info := e.chanInfo[c.ch]; info.yieldsPlan() || now.Before(e.idleChecks[c.ch]) {
			continue
		}
		k := channelAt{c.lb, c.ch}
		since, ok := e.unwatched[k]
		if !ok {
			since = now
		}
		seen[k] = since
		if now.Sub(since) < liveTakes || want[c.prov] <= 0 {
			continue
		}
		want[c.prov]--
		out = append(out, c)
	}
	e.unwatched = seen
	return out
}

// keepsOn tells whether server l can be told to keep a channel running: it
// is connected and its agent knows the order. On an older agent the channel
// starts with its first viewer, as before, and is not counted as kept.
func keepsOn(l *lbLive) bool {
	return l != nil && l.connected && l.rep.Protocol >= keepRunProtocol
}

// poolRoom is how many connections provider prov has free (e.mu held).
func (e *Engine) poolRoom(prov int64) int {
	p := e.pools[prov]
	if p == nil {
		return math.MaxInt
	}
	n := 0
	for _, a := range p.accounts {
		n += max(e.capOf(prov, p, a)-e.slotsOn(prov, a.id), 0)
	}
	return n
}

// allDay: the channel runs all the time: Live now, or recorded (e.mu held).
func (e *Engine) allDay(ch string, now time.Time) bool {
	c := e.chanInfo[ch]
	return c.Rec.Days > 0 || c.Opts.KeepsAt(e.clockNow(now))
}

// slotFollows gives server lb, the channel's source server, the connection
// the channel holds on another server that no longer reads the provider: it
// became a relay of this one, or it is away (then only for a channel that
// runs all the time: it need not wait for slotGone). The source moved (K-220),
// and with every account full the channel would wait for its own connection
// (e.mu held).
func (e *Engine) slotFollows(lb uint32, req uplink.SlotRequest, now time.Time) {
	if e.sources[req.Channel] != lb || e.chanInfo[req.Channel].Opts.DirectStream {
		return
	}
	prefix := stickyKey(req.Channel, req.Provider)
	for k, s := range e.slots {
		if k.lb == lb || k.lb == 0 || s.title != nil || s.ch != req.Channel || s.prov != req.Provider || !strings.HasPrefix(k.holder, prefix) {
			continue
		}
		l := e.live[k.lb]
		switch {
		case l != nil && l.connected && now.Sub(l.repAt) <= reportFresh:
			if rt := l.routes[req.Channel]; rt.Role != uplink.RoleRelay || rt.Fallback { // it may read the provider itself
				continue
			}
		case !e.allDay(req.Channel, now):
			continue
		case l != nil && !l.connected && now.Sub(l.lostAt) < slotGrace, now.Sub(e.poolSince) < slotGrace:
			continue // it may be back in a moment
		}
		e.log.Info("the channel's provider connection follows its source server", "channel", req.Channel, "from", k.lb, "to", lb)
		delete(e.slots, k)
		// its reports may list the slot until it lets go (the agent's linger)
		e.released[k] = now.Add(releasedFor)
	}
}

// KeptRunning is the channels the servers keep running now, by stream id.
func (e *Engine) KeptRunning() map[int64]bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[int64]bool, len(e.kept))
	for ch := range e.kept {
		if id, ok := streamOf(ch); ok {
			out[id] = true
		}
	}
	return out
}

// sortIdle puts what the viewer leaves first, then what began first.
func sortIdle(list []idleChannel) {
	slices.SortFunc(list, func(a, b idleChannel) int {
		if a.own != b.own {
			if a.own {
				return -1
			}
			return 1
		}
		return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.ch, b.ch))
	})
}

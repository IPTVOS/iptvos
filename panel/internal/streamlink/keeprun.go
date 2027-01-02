package streamlink

import (
	"math"
	"slices"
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
// Live is Live whatever the provider's connection limit says: with every
// account full it starts over the limit (onSlot), and what the provider does
// then is an ordinary source failure. It counts as a used
// connection, so a viewer's channel on demand may be refused, and it never
// gives its connection to another one (freeable leaves it out).
//
// Engine.kept is the channels a server really has the order for: the source
// server is connected and its agent knows Channel.KeepRunning. Only those
// count as "runs all the time" (the dashboard's Down, Tools › Restart
// channels that are down): an older agent never starts them without a viewer.

// keepRunProtocol is the first agent protocol that keeps a channel running.
const keepRunProtocol = 28

// clockNow is now on the panel's clock.
func (e *Engine) clockNow(now time.Time) time.Time {
	if e.o.Location != nil {
		return now.In(e.o.Location())
	}
	return now.UTC()
}

// isLive: channel ch is to run now whoever watches (e.mu held).
func (e *Engine) isLive(ch string, now time.Time) bool {
	c, ok := e.chanInfo[ch]
	return ok && c.Opts.KeepRunning && c.Opts.KeepsAt(e.clockNow(now))
}

// keptNow is the channels of list to keep running at now.
func (e *Engine) keptNow(list []uplink.Channel, chans map[string]liveChannel, now time.Time) map[string]bool {
	at, out := e.clockNow(now), map[string]bool{}
	for _, lc := range list {
		if len(lc.Sources) > 0 && chans[lc.ID].Opts.KeepsAt(at) {
			out[lc.ID] = true
		}
	}
	return out
}

// overAccount is the account a Live channel takes with every account of
// provider prov full: of those that can open raw the one the fewest
// connections over its limit, the channel's last one first (e.mu held).
func (e *Engine) overAccount(prov int64, ch, raw string) (acct int64, u string) {
	p, best := e.pools[prov], math.MaxInt
	u = raw
	last, had := e.slotAcct[stickyKey(ch, prov)]
	for _, a := range p.accounts {
		if v, ok := p.accountURL(raw, a); ok {
			if over := e.slotsOn(prov, a.id) - e.capOf(prov, p, a); over < best || over == best && had && a.id == last {
				acct, u, best = a.id, v, over
			}
		}
	}
	return acct, u
}

// adoptLive takes a Live channel's connection that a server reports and Main
// did not grant: it began while Main was away. It is never stopped to ask
// for it again (e.mu held).
func (e *Engine) adoptLive(k slotKey, ch string, s uplink.SlotHeld, now time.Time) bool {
	p := e.pools[s.Provider]
	if p == nil || !e.isLive(ch, now) || !slices.ContainsFunc(p.accounts, func(a poolAccount) bool { return a.id == s.Account }) {
		return false
	}
	e.slots[k] = &poolSlot{ch: ch, prov: s.Provider, acct: s.Account, at: now}
	return true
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

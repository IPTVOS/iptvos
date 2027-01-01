package streamlink

import (
	"math"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// "Keep running" (store.ChannelOptions.KeepRunning): a channel that runs
// without a viewer, all day or between two times of the panel's clock, so
// its first viewer gets a picture at once. It takes the way of a recorded
// channel: its source server gets the channel with Channel.KeepRunning and
// holds it (the agent's keep.go), on every tick while the channel is to run,
// so the list follows the clock by itself.
//
// A viewer's channel comes first. A channel whose provider hands out its
// connections (pool.go) is only started while one is free, and it gives its
// connection to a viewer who waits for one like any channel nobody watches
// (zap.go: the yield ends the server's hold). It is started again once the
// provider has a connection to spare. Stop, a disabled channel and a Direct
// Stream are not kept running: they are not in the list, or have no channel.

// keepRunProtocol is the first agent protocol that keeps a channel running.
const keepRunProtocol = 28

// keptNow is the channels of list to keep running at now (e.mu held).
func (e *Engine) keptNow(list []uplink.Channel, chans map[string]liveChannel, now time.Time) map[string]bool {
	at := now.UTC()
	if e.o.Location != nil {
		at = now.In(e.o.Location())
	}
	out := map[string]bool{}
	var holding map[string]bool // channels with a connection of a pool
	room := map[int64]int{}     // free connections per pooled provider, less those promised below
	for _, lc := range list {
		if len(lc.Sources) == 0 || !chans[lc.ID].Opts.KeepsAt(at) {
			continue
		}
		if src := lc.Sources[0]; src.Pool && e.pools[src.Provider] != nil {
			if holding == nil {
				holding = map[string]bool{}
				for _, s := range e.slots {
					if s.title == nil {
						holding[s.ch] = true
					}
				}
			}
			if !holding[lc.ID] { // it would start: only with a connection to spare
				n, ok := room[src.Provider]
				if !ok {
					n = e.poolRoom(src.Provider)
				}
				if n <= 0 {
					room[src.Provider] = n
					continue
				}
				room[src.Provider] = n - 1
			}
		}
		out[lc.ID] = true
	}
	return out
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

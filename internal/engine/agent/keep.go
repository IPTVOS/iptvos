package agent

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
)

// Channels that keep running (Config.KeepRunning; Main's Channel.KeepRunning,
// protocol 28): the channel is started and held like a recorded one, so it
// does not idle-stop and its first viewer gets a picture at once. A channel
// that is only kept running gives its provider connection to a viewer's
// channel: Main's yield (control.go) ends the hold, and the channel is left
// alone for keepYield before it is started again.

const (
	keepRetry = 5 * time.Second  // after a failed start or a stop
	keepYield = 30 * time.Second // after it gave its connection away
)

type keeper struct {
	mu           sync.Mutex
	on           map[string]*kept
	retry, yield time.Duration // 0: keepRetry, keepYield (tests shorten them)
}

// kept is one channel that is kept running.
type kept struct {
	stop    context.CancelFunc
	mu      sync.Mutex
	release func()        // the hold, while there is one
	until   time.Time     // left alone until then
	woke    chan struct{} // the hold was given away
}

// syncKeep applies the channel list (after ApplyChannels): the channels to
// keep running are started, the others are let go (they stop when idle).
func (a *Agent) syncKeep() {
	configs := a.tab().configs
	k := &a.keep
	k.mu.Lock()
	defer k.mu.Unlock()
	for id, x := range k.on {
		if c, ok := configs[id]; !ok || !c.KeepRunning || c.DirectStream {
			x.stop()
			delete(k.on, id)
		}
	}
	for id, c := range configs {
		if !c.KeepRunning || c.DirectStream || k.on[id] != nil {
			continue
		}
		if k.on == nil {
			k.on = map[string]*kept{}
		}
		ctx, cancel := context.WithCancel(a.ctx)
		x := &kept{stop: cancel, woke: make(chan struct{}, 1)}
		k.on[id] = x
		go a.keepRunning(ctx, id, x)
	}
}

func (a *Agent) keepRunning(ctx context.Context, id string, x *kept) {
	pause := func(d time.Duration) bool {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	retry := cmp.Or(a.keep.retry, keepRetry)
	for ctx.Err() == nil {
		x.mu.Lock()
		wait := time.Until(x.until)
		x.mu.Unlock()
		if wait > 0 {
			if !pause(wait) {
				return
			}
			continue
		}
		if a.lb != nil && a.lb.decide().Stop { // Main away or the server cancelled: nothing is started
			if !pause(retry) {
				return
			}
			continue
		}
		ch, err := a.channel(id)
		if err != nil {
			if !pause(retry) {
				return
			}
			continue
		}
		if !x.hold(ch) {
			continue
		}
		select {
		case <-ctx.Done():
			x.drop()
			return
		case <-x.woke: // given away (yield)
		case <-ch.Done(): // stopped by Main, a restart, its sources: not started again in a loop
			x.drop()
			if !pause(retry) {
				return
			}
		}
	}
}

// hold keeps ch running; false: it was given away meanwhile.
func (x *kept) hold(ch *channel.Channel) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if time.Now().Before(x.until) {
		return false
	}
	select {
	case <-x.woke:
	default:
	}
	x.release = ch.Hold()
	return true
}

func (x *kept) drop() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.release != nil {
		x.release()
		x.release = nil
	}
}

// yieldKept ends the hold of channel id, when it is kept running, and leaves
// the channel alone for a while: a viewer's channel needs its connection.
func (a *Agent) yieldKept(id string) {
	k := &a.keep
	k.mu.Lock()
	x := k.on[id]
	pause := cmp.Or(k.yield, keepYield)
	k.mu.Unlock()
	if x == nil {
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.release == nil {
		return
	}
	x.release()
	x.release, x.until = nil, time.Now().Add(pause)
	select {
	case x.woke <- struct{}{}:
	default:
	}
}

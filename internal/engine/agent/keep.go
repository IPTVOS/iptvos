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
//
// The kept channels do not start at the same moment: a list with hundreds of
// them (a bulk edit, a window that begins, a server that comes back) would
// open that many provider connections and ingests at once. They take turns,
// one every keepEvery, each channel once (it has one goroutine); a channel
// that runs already (a viewer has it) needs no turn. A viewer's start does
// not go through the turns and never waits behind them.

const (
	keepRetry    = 5 * time.Second        // after a failed start or a stop
	keepYield    = 30 * time.Second       // after it gave its connection away
	keepEvery    = 200 * time.Millisecond // between two starts: five a second
	keepRetryMax = time.Minute            // between two tries of a channel the server has no room for
)

type keeper struct {
	mu           sync.Mutex
	on           map[string]*kept
	next         time.Time                     // the next free turn to start one
	retry, yield time.Duration                 // 0: keepRetry, keepYield (tests shorten them)
	every        time.Duration                 // 0: keepEvery
	started      func(id string, at time.Time) // tests: a turn was taken
}

// turn reserves the next turn to start a kept channel and says how long it
// is away.
func (k *keeper) turn(now time.Time) time.Duration {
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.next
	if at.Before(now) {
		at = now
	}
	k.next = at.Add(cmp.Or(k.every, keepEvery))
	return at.Sub(now)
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
	fails := 0 // starts refused in a row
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
		if a.runningChannel(id) == nil { // it would start: in its turn
			if d := a.keep.turn(time.Now()); d > 0 && !pause(d) {
				return
			}
			if f := a.keep.started; f != nil {
				f(id, time.Now())
			}
		}
		ch, err := a.channel(id)
		if err != nil { // no room on the server, say: asked again ever more rarely, up to keepRetryMax apart
			if fails < 6 {
				fails++
			}
			if !pause(min(retry<<(fails-1), max(keepRetryMax, retry))) {
				return
			}
			continue
		}
		fails = 0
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

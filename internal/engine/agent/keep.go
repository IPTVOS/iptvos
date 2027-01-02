package agent

import (
	"cmp"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Channels that keep running (Config.KeepRunning; Main's Channel.KeepRunning,
// protocol 28): a Live channel is started and held like a recorded one, so it
// does not idle-stop and its first viewer gets a picture at once. However it
// ends (its sources, a restart, a stop for a new setting, Main away for too
// long) it is started again, for ever; while it has no source the channel
// itself tries them all again (channel.Timing.RecorderRetry). Nobody takes its
// provider connection: only a list without the order lets it go.
//
// The kept channels do not start at the same moment: a list with hundreds of
// them (a bulk edit, a window that begins, a server that comes back) would
// open that many provider connections and ingests at once. They take turns,
// one every keepEvery; a channel that runs already (a viewer has it) needs no
// turn, and one the server has no room for takes none (Main is told:
// uplink.ReasonServerFull). A viewer's start does
// not go through the turns and never waits behind them.

const (
	keepRetry    = 5 * time.Second        // after a failed start or a stop
	keepEvery    = 200 * time.Millisecond // between two starts: five a second
	keepRetryMax = 30 * time.Second       // between two tries of a channel the server has no room for
)

type keeper struct {
	mu      sync.Mutex
	on      map[string]context.CancelFunc // the channels kept running
	gate    chan struct{}                 // whose turn is next: one waits for last + every, the others for the gate
	last    time.Time                     // the last turn taken (by who holds the gate)
	retry   time.Duration                 // 0: keepRetry (tests shorten it)
	every   time.Duration                 // 0: keepEvery
	started func(id string, at time.Time) // tests: a turn was taken
	full    map[string]bool               // the channels the server has no room for
}

// setFull notes whether the server has no room for channel id.
func (k *keeper) setFull(id string, full bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !full {
		delete(k.full, id)
		return
	}
	if k.full == nil {
		k.full = map[string]bool{}
	}
	k.full[id] = true
}

// noRoom is the kept channels that do not run as the server has no room for
// them, as Main is told.
func (a *Agent) noRoom() (out []uplink.ChannelState) {
	configs := a.tab().configs
	a.keep.mu.Lock()
	var ids []string
	for id := range a.keep.full {
		if a.keep.on[id] != nil {
			ids = append(ids, id)
		}
	}
	a.keep.mu.Unlock()
	for _, id := range ids {
		if c, ok := configs[id]; ok && a.runningChannel(id) == nil {
			out = append(out, uplink.ChannelState{ID: id, State: uplink.ChannelDown, Reason: uplink.ReasonServerFull, Source: -1, Sources: len(c.Sources)})
		}
	}
	return out
}

// syncKeep applies the channel list (after ApplyChannels): the channels to
// keep running are started, the others are let go (they stop when idle).
func (a *Agent) syncKeep() {
	configs := a.tab().configs
	k := &a.keep
	k.mu.Lock()
	defer k.mu.Unlock()
	for id, stop := range k.on {
		if c, ok := configs[id]; !ok || !c.KeepRunning || c.DirectStream {
			stop()
			delete(k.on, id)
			delete(k.full, id)
		}
	}
	for id, c := range configs {
		if !c.KeepRunning || c.DirectStream || k.on[id] != nil {
			continue
		}
		if k.on == nil {
			k.on, k.gate = map[string]context.CancelFunc{}, make(chan struct{}, 1)
		}
		ctx, cancel := context.WithCancel(a.ctx)
		k.on[id] = cancel
		go a.keepRunning(ctx, id)
	}
}

// pauseFor waits d; false: ctx ended.
func pauseFor(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// keepTurn waits for the turn of channel id to start. One that runs when its
// turn comes takes none; one that is let go meanwhile (false) leaves no gap.
func (a *Agent) keepTurn(ctx context.Context, id string) bool {
	k := &a.keep
	select {
	case k.gate <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	defer func() { <-k.gate }()
	if a.runningChannel(id) != nil {
		return true
	}
	if d := time.Until(k.last.Add(cmp.Or(k.every, keepEvery))); d > 0 && !pauseFor(ctx, d) {
		return false
	}
	k.last = time.Now()
	if k.started != nil {
		k.started(id, k.last)
	}
	return true
}

func (a *Agent) keepRunning(ctx context.Context, id string) {
	retry := cmp.Or(a.keep.retry, keepRetry)
	refused := 0 // starts in a row
	kept := true // it leaves room for viewers' channels; one that ran before has its room
	for ctx.Err() == nil {
		if a.lb != nil && a.lb.decide().Stop { // Main away or the server cancelled: nothing is started
			if !pauseFor(ctx, retry) {
				return
			}
			continue
		}
		var ch *channel.Channel
		err := a.roomFor(id, kept)
		if err == nil {
			if !a.keepTurn(ctx, id) {
				return
			}
			ch, err = a.channelFor(id, kept)
		}
		if err != nil { // no room on the server, say: asked again ever more rarely, up to keepRetryMax apart
			refused = min(refused+1, 6)
			var r *admission.Refusal
			if ctx.Err() == nil {
				a.keep.setFull(id, errors.As(err, &r) && a.full(kept))
			}
			if !pauseFor(ctx, min(retry<<(refused-1), max(keepRetryMax, retry))) {
				return
			}
			continue
		}
		refused, kept = 0, false
		a.keep.setFull(id, false)
		release := ch.Hold()
		select {
		case <-ctx.Done():
			release()
			return
		case <-ch.Done(): // stopped by Main, a restart, its sources: not started again in a loop
			release()
			if !pauseFor(ctx, retry) {
				return
			}
		}
	}
}

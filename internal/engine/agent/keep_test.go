package agent

import (
	"fmt"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLBKeepRunning: a channel Main wants kept running starts without a
// viewer and stays; Main's yield takes it for another channel, and it comes
// back after its pause; without the flag it is let go (a yield stops it).
func TestLBKeepRunning(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{}, func(a *Agent) { a.keep.retry, a.keep.yield = 50*time.Millisecond, 700*time.Millisecond })
	waitUntil(t, "connected", 5*time.Second, connected(r))
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	send := func(m9 uplink.Message) {
		t.Helper()
		if !m.hub.Send(9, m9) {
			t.Fatal("not sent")
		}
	}
	list := func(keep bool) uplink.Message {
		return uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{{ID: "c202", Num: 202, KeepRunning: keep, Sources: []uplink.Source{{URL: src.URL}}}}}
	}
	yield := uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "c202", Action: uplink.ControlYield}}}
	running := func() bool {
		for _, c := range r.a.Status().Channels {
			if c.ID == "c202" {
				return c.Running
			}
		}
		return false
	}
	send(list(true))
	waitUntil(t, "kept running without a viewer", 5*time.Second, running)
	c := r.a.runningChannel("c202")
	if c == nil || c.Unwatched() {
		t.Fatal("the kept channel is not held: it would stop when idle")
	}

	// a viewer's channel needs its connection: it stops at once, and is started again later
	send(yield)
	waitUntil(t, "stopped for another channel", 3*time.Second, func() bool { return !running() })
	time.Sleep(300 * time.Millisecond)
	if running() {
		t.Fatal("started again at once: the other channel would not get the connection")
	}
	waitUntil(t, "kept running again after its pause", 5*time.Second, running)

	// a stop of Main's does not end the keeping: it comes back (as a recorded channel does)
	send(uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "c202", Action: uplink.ControlStop}}})
	waitUntil(t, "running again after a stop", 5*time.Second, func() bool { c2 := r.a.runningChannel("c202"); return c2 != nil && c2 != c && !c2.Unwatched() })

	// no longer kept: nothing holds it, so it stops when idle or asked for
	send(list(false))
	waitUntil(t, "let go", 3*time.Second, func() bool { c := r.a.runningChannel("c202"); return c == nil || c.Unwatched() })
	send(yield)
	waitUntil(t, "stopped", 3*time.Second, func() bool { return !running() })
	time.Sleep(200 * time.Millisecond)
	if running() {
		t.Fatal("a channel that is not kept was started again")
	}
}

// TestLBKeepRunningTakesTurns: 500 channels to keep running do not start at
// the same moment. They take turns, each starts once, and a viewer's start
// does not wait behind them: neither that of another channel nor that of a
// kept channel whose turn is far away.
func TestLBKeepRunningTakesTurns(t *testing.T) {
	const n, every = 500, 8 * time.Millisecond
	var mu sync.Mutex
	starts := map[string][]time.Time{}
	// the source first: it is closed last, after the agent that reads it 501 times
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 25, ADTS: true}, -1, 40*time.Millisecond))
	t.Cleanup(src.Close)
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{}, func(a *Agent) {
		a.keep.retry, a.keep.every = 50*time.Millisecond, every
		a.adm = admission.New(admission.Budget{}) // the rig's buffer budget is for a handful of channels
		a.keep.started = func(id string, at time.Time) {
			mu.Lock()
			starts[id] = append(starts[id], at)
			mu.Unlock()
		}
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	list := []uplink.Channel{{ID: "c9000", Num: 9000, Sources: []uplink.Source{{URL: src.URL}}}} // a viewer's channel
	for i := 1; i <= n; i++ {
		list = append(list, uplink.Channel{ID: fmt.Sprintf("c%d", i), Num: uint64(i), KeepRunning: true, Sources: []uplink.Source{{URL: src.URL}}})
	}
	began := time.Now()
	if !m.hub.Send(9, uplink.Message{Type: uplink.MsgChannels, Channels: list}) {
		t.Fatal("not sent")
	}
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(starts)
	}
	waitUntil(t, "the first kept channels started", 5*time.Second, func() bool { return count() >= 20 })
	if c := count(); c > n/2 {
		t.Fatalf("%d of %d channels started within %v: they do not take turns", c, n, time.Since(began))
	}
	// a viewer comes while most of them still wait for their turn
	late := ""
	mu.Lock()
	for i := n; i > 0 && late == ""; i-- {
		if id := fmt.Sprintf("c%d", i); starts[id] == nil {
			late = id
		}
	}
	mu.Unlock()
	for _, id := range []string{"c9000", late} {
		at := time.Now()
		if _, err := r.a.channel(id); err != nil {
			t.Fatalf("a viewer's start of %s: %v", id, err)
		}
		if d := time.Since(at); d > 500*time.Millisecond {
			t.Fatalf("a viewer's start of %s waited %v behind the kept channels", id, d)
		}
	}
	waitUntil(t, "every kept channel runs", 60*time.Second, func() bool {
		running := 0
		for _, c := range r.a.Status().Channels {
			if c.Running && c.ID != "c9000" {
				running++
			}
		}
		return running == n
	})
	mu.Lock()
	defer mu.Unlock()
	var all []time.Time
	for id, at := range starts {
		if len(at) != 1 {
			t.Errorf("%s took %d turns, want one", id, len(at))
		}
		all = append(all, at...)
	}
	if len(starts[late]) != 0 && r.a.runningChannel(late) == nil {
		t.Errorf("%s, which a viewer started, does not run", late)
	}
	slices.SortFunc(all, func(a, b time.Time) int { return a.Compare(b) })
	// the turns are every apart: the whole takes about n turns, and no half second holds many more than its share
	// (not a shorter time: on a loaded machine those whose turn came meanwhile wake up together)
	if span := all[len(all)-1].Sub(all[0]); span < time.Duration(len(all)-1)*every*9/10 {
		t.Errorf("%d starts within %v, want at least %v", len(all), span, time.Duration(len(all)-1)*every*9/10)
	}
	const window = 500 * time.Millisecond
	share := int(window/every) + 1
	for i := range all {
		j := i
		for j < len(all) && all[j].Sub(all[i]) < window {
			j++
		}
		if j-i > 2*share {
			t.Fatalf("%d starts within %v, want at most about %d", j-i, window, share)
		}
	}
}

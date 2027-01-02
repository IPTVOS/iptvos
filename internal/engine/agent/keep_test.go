package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/admission"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// TestLBKeepRunning: a channel Main wants kept running starts without a
// viewer and comes back however it ends, also when it was away for longer than
// any retry; only a list without the order lets it go.
func TestLBKeepRunning(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 9, uplink.Policy{Unreachable: 400 * time.Millisecond}, func(a *Agent) {
		a.keep.retry, a.keep.every = 50*time.Millisecond, time.Millisecond
		a.timing = channel.Timing{RecorderRetry: 500 * time.Millisecond, ViewerRetry: 500 * time.Millisecond, IdleStop: 700 * time.Millisecond}
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	var away atomic.Bool // the source
	gen := tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if away.Load() {
			http.NotFound(w, req) // its breaker opens for half an hour
			return
		}
		gen.ServeHTTP(w, req)
	}))
	t.Cleanup(src.Close)
	ch := uplink.Channel{ID: "c202", Num: 202, KeepRunning: true, RestartOnEdit: true, Sources: []uplink.Source{{URL: src.URL}}}
	send := func(m9 uplink.Message) {
		t.Helper()
		if !m.hub.Send(9, m9) {
			t.Fatal("not sent")
		}
	}
	list := func() { send(uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{ch}}) }
	control := func(action string) {
		send(uplink.Message{Type: uplink.MsgControl, Controls: []uplink.ChannelControl{{Channel: "c202", Action: action}}})
	}
	// plays: it runs, held, with a picture
	plays := func() bool {
		c := r.a.runningChannel("c202")
		return c != nil && !c.Unwatched() && c.Status().ActiveSource == 0 && c.Status().FirstPicture > 0
	}
	list()
	waitUntil(t, "kept running without a viewer", 5*time.Second, plays)

	// another channel needs a connection: not this one's, and no idle stop
	c := r.a.runningChannel("c202")
	control(uplink.ControlYield)
	time.Sleep(1500 * time.Millisecond)
	if r.a.runningChannel("c202") != c || !plays() {
		t.Fatal("a Live channel gave its connection away, or stopped as idle")
	}

	for _, x := range []struct {
		name       string
		end, again func()
		gone       func() bool // it has ended (nil: another channel runs in the end)
	}{
		{"a stop of Main's", func() { control(uplink.ControlStop) }, nil, nil},
		{"a change that restarts it", func() { ch.Probesize = 1 << 20; list() }, nil, nil},
		{"another source", func() { ch.Sources = []uplink.Source{{URL: src.URL + "/other"}}; list() }, nil, nil},
		{"its restart time", func() {
			r.a.mu.Lock()
			r.a.autoDone = nil
			r.a.mu.Unlock()
			ch.RestartOnEdit, ch.AutoRestart, ch.Probesize = false, time.Now().Format("15:04"), 2<<20 // stale: rebuilt
			list()
			waitUntil(t, "the new setting", 3*time.Second, func() bool { return r.a.tab().configs["c202"].AutoRestart != "" })
			r.a.autoRestart(time.Now())
		}, nil, nil},
		{"a source that is away for long", func() {
			away.Store(true)
			src.CloseClientConnections()
		}, func() { away.Store(false) }, func() bool {
			c := r.a.runningChannel("c202")
			return c != nil && c.Status().BreakerOpen[0]
		}},
		{"a server without room", func() {
			r.a.mu.Lock()
			r.a.adm = admission.New(admission.Budget{BufferBytes: 1})
			r.a.mu.Unlock()
			control(uplink.ControlStop)
		}, func() {
			r.a.mu.Lock()
			r.a.adm = admission.New(admission.Budget{})
			r.a.mu.Unlock()
		}, func() bool { return r.a.runningChannel("c202") == nil }},
		{"Main away for longer than the bridge", func() {
			r.lb.setBridge(0)
			m.goAway(9)
		}, func() { m.down.Store(false) }, func() bool { return r.lb.decide().Stop && r.a.runningChannel("c202") == nil }},
	} {
		c := r.a.runningChannel("c202")
		x.end()
		if x.gone != nil {
			waitUntil(t, x.name+": ended", 10*time.Second, x.gone)
			time.Sleep(700 * time.Millisecond) // longer than the idle stop and than a retry
			if plays() {
				t.Fatalf("%s: it still plays", x.name)
			}
			x.again()
		} else {
			waitUntil(t, x.name+": ended", 5*time.Second, func() bool { return r.a.runningChannel("c202") != c })
		}
		at := time.Now()
		waitUntil(t, x.name+": it runs again", 20*time.Second, plays)
		t.Logf("%s: back after %v", x.name, time.Since(at).Round(10*time.Millisecond))
	}

	// no longer kept: nothing holds it, so it stops when idle
	ch.KeepRunning = false
	list()
	waitUntil(t, "stopped when idle", 5*time.Second, func() bool { return r.a.runningChannel("c202") == nil })
	time.Sleep(200 * time.Millisecond)
	if r.a.runningChannel("c202") != nil {
		t.Fatal("a channel that is not kept was started again")
	}
}

// TestKeepTurnLeavesNoGap: channels let go while they wait for their turn
// keep nobody waiting, and one the server has no room for takes no turn.
func TestKeepTurnLeavesNoGap(t *testing.T) {
	a := New(Config{BufferBudgetMB: 256, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	defer a.Close()
	var started atomic.Int32
	a.keep.every, a.keep.retry = 300*time.Millisecond, 20*time.Millisecond
	a.keep.started = func(string, time.Time) { started.Add(1) }
	list := func(from, n int) {
		var l []channel.Config
		for i := from; i < from+n; i++ {
			l = append(l, channel.Config{ID: fmt.Sprintf("c%d", i), Num: uint64(i), KeepRunning: true, Sources: []source.Spec{{URL: "http://127.0.0.1:1/x"}}})
		}
		a.ApplyChannels(l)
	}
	list(1, 1000)
	list(2000, 1)
	waitUntil(t, "the only channel left starts at once", 2*time.Second, func() bool { return a.runningChannel("c2000") != nil })

	a.mu.Lock()
	a.adm = admission.New(admission.Budget{BufferBytes: 1})
	a.mu.Unlock()
	n := started.Load()
	list(3000, 50)
	time.Sleep(700 * time.Millisecond)
	if got := started.Load(); got != n {
		t.Fatalf("%d channels took a turn on a server without room", got-n)
	}
}

// TestKeepLeavesRoom: Live channels fill a server only so far that a viewer's
// channel still starts, Main is told of those it has no room for, and one that
// ran has its room when it is started again.
func TestKeepLeavesRoom(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 25, ADTS: true}, -1, 40*time.Millisecond))
	defer src.Close()
	a := New(Config{MaxChannels: 10, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	defer a.Close()
	a.keep.every, a.keep.retry = time.Millisecond, 20*time.Millisecond
	var l []channel.Config
	for i := 1; i <= 12; i++ {
		l = append(l, channel.Config{ID: fmt.Sprintf("c%d", i), Num: uint64(i), KeepRunning: i <= 10, Sources: []source.Spec{{URL: src.URL}}})
	}
	a.ApplyChannels(l)
	told := func() (out []string) {
		for _, cs := range a.noRoom() {
			if cs.State != uplink.ChannelDown || cs.Reason != uplink.ReasonServerFull || cs.Source != -1 {
				t.Fatalf("told: %+v", cs)
			}
			out = append(out, cs.ID)
		}
		return out
	}
	waitUntil(t, "eight of ten run, two have no room", 5*time.Second, func() bool { return len(a.runningChannels()) == 8 && len(told()) == 2 })
	if a.full(false) || !a.full(true) {
		t.Fatal("full for viewers, or not for Live channels")
	}
	for _, id := range []string{"c11", "c12"} {
		c, err := a.channel(id)
		if err != nil {
			t.Fatalf("a viewer's channel: %v", err)
		}
		_, release, err := c.Attach(t.Context(), 8*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
	}
	if _, err := a.channel(told()[0]); err == nil || !a.full(false) {
		t.Fatal("more channels than the server takes")
	}
	// a Live channel that ends beside the viewers' comes back
	for _, c := range a.runningChannels() {
		id := c.Status().ID
		if id != "c11" && id != "c12" {
			c.Stop()
			waitUntil(t, "it comes back", 5*time.Second, func() bool { n := a.runningChannel(id); return n != nil && n != c })
			break
		}
	}
	a.ApplyChannels(nil)
	if n := len(told()); n != 0 {
		t.Fatalf("%d channels that are on no list", n)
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

// TestLiveChannelAcrossUpdate: a Live channel nobody watches goes on in the
// next process with the same connection to its provider, and stays there.
func TestLiveChannelAcrossUpdate(t *testing.T) {
	src, hits := countedEvery(t, 12*time.Millisecond)
	m := newTestMain(t)
	short := func(a *Agent) { a.timing = channel.Timing{IdleStop: 500 * time.Millisecond} }
	r := newLBRig(t, m, 31, uplink.Policy{}, short)
	waitUntil(t, "connected", 5*time.Second, connected(r))
	list := uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{{ID: "c202", Num: 202, KeepRunning: true, Sources: []uplink.Source{{URL: src.URL}}}}}
	m.hub.Send(31, list)
	plays := func(a *Agent) func() bool {
		return func() bool {
			c := a.runningChannel("c202")
			return c != nil && !c.Unwatched() && c.Status().ActiveSource == 0 && c.Status().FirstPicture > 0
		}
	}
	waitUntil(t, "Live without a viewer", 5*time.Second, plays(r.a))
	res, err := r.a.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	n := newLBRig(t, m, 32, uplink.Policy{}, short)
	waitUntil(t, "the next one connected", 5*time.Second, connected(n))
	if err := n.a.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	r.a.HandedOver()
	waitUntil(t, "Live in the next process", 5*time.Second, plays(n.a))
	c := n.a.runningChannel("c202")
	m.hub.Send(32, list) // Main sends its list again
	time.Sleep(2 * time.Second)
	if n.a.runningChannel("c202") != c || !plays(n.a)() {
		t.Error("the Live channel ended after the update")
	}
	if h := hits.Load(); h != 1 {
		t.Errorf("%d connections to the provider, want 1", h)
	}
}

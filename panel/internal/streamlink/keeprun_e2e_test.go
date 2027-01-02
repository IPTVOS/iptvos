package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// liveRig is a rig with a source and a provider that hands out max
// connections; channel makes a channel of it, state is its run state.
type liveRig struct {
	*rig
	src   *httptest.Server
	deny  atomic.Bool // the source refuses everybody
	prov  int64
	stamp int64
}

func newLiveRig(t *testing.T, max int) *liveRig {
	r := &liveRig{rig: newRig(t), stamp: time.Now().UnixNano() % 1e9}
	play := tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond)
	r.src = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if r.deny.Load() {
			http.Error(w, "too many connections", http.StatusForbidden)
			return
		}
		play(w, q)
	}))
	t.Cleanup(r.src.Close)
	r.prov = r.provider("live", max, true)
	return r
}

func (r *liveRig) insert(table, q string, args ...any) (id int64) {
	r.t.Helper()
	if err := r.st.Pool().QueryRow(r.ctx, q, args...).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM `+table+` WHERE id = $1`, id) })
	return id
}

func (r *liveRig) provider(name string, max int, enforce bool) int64 {
	return r.insert("providers", `INSERT INTO providers (name, url_enc, max_connections, enforce_limit) VALUES ($1, '', $2, $3) RETURNING id`,
		fmt.Sprintf("%s%d", name, r.stamp), max, enforce)
}

func (r *liveRig) channel(name string, prov int64, live bool) int64 {
	return r.insert("streams", `INSERT INTO streams (name, stream_slug, source_url, provider_id, engine_options) VALUES ($1, $1, $2, $3, $4) RETURNING id`,
		fmt.Sprintf("%s-%d", name, r.stamp), r.src.URL+"/"+name, prov, fmt.Sprintf(`{"keep_running":%v}`, live))
}

func (r *liveRig) stop(id int64, stop bool) {
	r.t.Helper()
	if _, err := r.st.SetStreamStopped(r.ctx, []int64{id}, 0, stop); err != nil {
		r.t.Fatal(err)
	}
	r.e.Replan(r.ctx)
}

// is waits until channel id is in the state, and says how long it took.
func (r *liveRig) is(what string, id int64, state string, d time.Duration) {
	r.t.Helper()
	at := time.Now()
	defer func() {
		if r.t.Failed() {
			r.t.Logf("%s: %+v", what, r.e.RunStates()[id])
		}
	}()
	waitUntil(r.t, what, d, func() bool { return r.e.RunStates()[id].State == state })
	r.t.Logf("%s: after %v", what, time.Since(at).Round(10*time.Millisecond))
}

// readsOn: l is the source server of channel id, and the agent that runs there
// now says that the channel plays.
func (r *liveRig) readsOn(l *testLB, id int64) bool {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	lv := r.e.live[l.id]
	if lv == nil || !lv.connected || !lv.repAt.After(lv.upSince) || r.e.sources[chanID(id)] != l.id {
		return false
	}
	for _, cs := range lv.rep.ChannelStates {
		if cs.ID == chanID(id) && cs.State == uplink.ChannelRunning {
			return true
		}
	}
	return false
}

// TestLiveChannels: Live channels start on their server without a viewer,
// however many connections their provider allows; a viewer of another channel
// is refused and ends none of them. Stop holds over restarts, and a start
// brings the channel back beside a viewer's. A provider that refuses is a
// source that is down, and the channel comes back when it gives again.
func TestLiveChannels(t *testing.T) {
	r := newLiveRig(t, 1)
	first, second, other := r.channel("first", r.prov, true), r.channel("second", r.prov, true), r.channel("other", r.prov, false)
	loose := r.channel("loose", r.provider("loose", 3, false), true)
	lb := r.addServer("live")
	r.is("the first Live channel", first, RunRunning, 20*time.Second)
	r.is("a Live channel where the limit is not handed out", loose, RunRunning, 10*time.Second)
	r.is("the second, over the limit", second, RunRunning, 10*time.Second)
	waitUntil(t, "both count", 10*time.Second, func() bool { p := r.e.ProviderPool(r.prov); return len(p) == 1 && p[0].InUse == 2 })
	r.is("a channel on demand", other, RunIdle, 10*time.Second)
	if k := r.e.KeptRunning(); !k[first] || !k[loose] || !k[second] || k[other] {
		t.Fatalf("kept running: %v", k)
	}
	if _, done := r.e.CheckIdle(r.ctx, second); done {
		t.Fatal("a Live channel was checked like one nobody watches")
	}

	u := r.line("liveline", "live-pass", 1)
	if code, _ := r.panelPlay(u.Username, "live-pass", other, "127.0.0.1"); code == http.StatusFound {
		t.Fatal("a viewer of another channel got the connection of a Live one")
	}
	if s := r.e.RunStates(); s[first].State != RunRunning || s[second].State != RunRunning {
		t.Fatalf("the Live channels: %+v, %+v", s[first], s[second])
	}

	r.stop(first, true)
	r.is("stopped", first, RunStopped, 5*time.Second)
	r.is("the second goes on", second, RunRunning, 5*time.Second)
	if code, _ := r.panelPlay(u.Username, "live-pass", first, "127.0.0.1"); code == http.StatusFound {
		t.Fatal("a stopped channel starts for a viewer")
	}
	// the agent and the panel start anew: stopped stays stopped, live is live
	lb.kill()
	r.is("its server is away", second, RunDown, 20*time.Second)
	lb.restart()
	at := time.Now()
	waitUntil(t, "live after a restart of its server", 60*time.Second, func() bool { return r.readsOn(lb, second) })
	t.Logf("live after a restart of its server: after %v", time.Since(at).Round(10*time.Millisecond))
	e2, err := New(r.e.o)
	if err != nil {
		t.Fatal(err)
	}
	if err := e2.Build(r.ctx); err != nil {
		t.Fatal(err)
	}
	if s := e2.RunStates()[first]; s.State != RunStopped || e2.chanInfo[chanID(first)].ID != 0 {
		t.Fatalf("stopped, after a restart of the panel: %+v", s)
	}
	for _, c := range lb.a.Status().Channels {
		if c.ID == chanID(first) {
			t.Fatal("a stopped channel is on the server")
		}
	}

	// a viewer's channel keeps its connection while it is watched
	r.stop(second, true)
	waitUntil(t, "the connection is free", 20*time.Second, func() bool { n, ok := r.e.PoolRoom(r.prov, other); return ok && n == 1 })
	code, loc := r.panelPlay(u.Username, "live-pass", other, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("the viewer: %d", code)
	}
	v := r.play(loc, false)
	v.playing(t)
	r.stop(first, false)
	r.is("started again, beside the viewer's", first, RunRunning, 20*time.Second)
	v.playing(t)

	r.deny.Store(true)
	r.src.CloseClientConnections()
	r.is("the provider refuses", first, RunDown, 40*time.Second)
	if s := r.e.RunStates()[first]; s.Reason == "" {
		t.Fatalf("down without a reason: %+v", s)
	}
	r.deny.Store(false)
	r.is("the provider gives again", first, RunRunning, 60*time.Second)
}

// TestLiveChannelMovesWithItsServer: when the server of a Live channel is
// away the next one of its list runs it, also where the provider has one
// connection only, and when it is back the channel goes back.
func TestLiveChannelMovesWithItsServer(t *testing.T) {
	r := newLiveRig(t, 1)
	ch := r.channel("moves", r.prov, true)
	a, b := r.addServer("live-a"), r.addServer("live-b")
	on := func(l *testLB) func() bool { return func() bool { return r.readsOn(l, ch) } }
	waitUntil(t, "it runs on the first server", 20*time.Second, on(a))
	at := time.Now()
	a.kill()
	waitUntil(t, "it runs on the second server", 60*time.Second, on(b))
	t.Logf("on the next server after %v", time.Since(at).Round(10*time.Millisecond))
	at = time.Now()
	a.restart()
	waitUntil(t, "it runs on the first server again", 60*time.Second, on(a))
	t.Logf("back after %v", time.Since(at).Round(10*time.Millisecond))
	waitUntil(t, "one connection", 40*time.Second, func() bool { p := r.e.ProviderPool(r.prov); return len(p) == 1 && p[0].InUse == 1 })
}

// TestFullServer: a server with room for two channels keeps one Live channel
// and leaves the other place to viewers. The second Live channel, and the
// viewer who finds no place, go to the next server of the list.
func TestFullServer(t *testing.T) {
	r := newLiveRig(t, 20)
	first, second := r.channel("f1", r.prov, true), r.channel("f2", r.prov, true)
	od := []int64{r.channel("o1", r.prov, false), r.channel("o2", r.prov, false)}
	r.maxChannels = 2
	a := r.addServer("full-a")
	r.maxChannels = 0
	waitUntil(t, "one Live channel runs", 20*time.Second, func() bool {
		s := r.e.RunStates()
		if s[second].State == RunRunning { // either may have the first turn
			first, second = second, first
		}
		return s[first].State == RunRunning || s[second].State == RunRunning
	})
	r.is("no room for the second", second, RunDown, 20*time.Second)
	if s := r.e.RunStates()[second]; s.Reason != ReasonServerFull {
		t.Fatalf("the second: %+v", s)
	}
	b := r.addServer("full-b")
	waitUntil(t, "the second runs on the next server", 40*time.Second, func() bool { return r.readsOn(b, second) })
	if !r.readsOn(a, first) {
		t.Fatal("the first Live channel left its server")
	}
	u := r.line("fullline", "full-pass", 5)
	var players []*viewer
	for i, ch := range od {
		code, loc := r.panelPlay(u.Username, "full-pass", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("viewer %d: %d", i, code)
		}
		v := r.play(loc, false)
		v.playing(t)
		players = append(players, v)
		waitUntil(t, "the report", 10*time.Second, func() bool {
			r.e.mu.Lock()
			defer r.e.mu.Unlock()
			return i == 1 || r.e.live[a.id].rep.Full
		})
	}
	for _, v := range players {
		v.playing(t)
	}
	if !r.readsOn(a, first) || !r.readsOn(b, second) {
		t.Fatal("a Live channel ended for a viewer")
	}
}

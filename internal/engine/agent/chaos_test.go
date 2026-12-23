package agent

// Chaos tests that need the agent's internals (#32); the process-level ones
// are in internal/engine/chaos.

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// flowing waits until v got more bytes, within d.
func flowing(t *testing.T, v *viewer, d time.Duration) {
	t.Helper()
	n := v.bytes.Load()
	waitUntil(t, "viewer data", d, func() bool { return v.bytes.Load() > n })
	v.stillPlaying(t)
}

// TestChaosMainAwayAndBack: Main goes away while viewers play and comes
// back within the bridge (a panel restart, K-251). Viewers play on without a
// gap, nobody new gets in while it is away, and after its return tokens work
// again and reports carry the sessions.
func TestChaosMainAwayAndBack(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 21, uplink.Policy{Unreachable: 400 * time.Millisecond})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	base := r.srv.URL
	v1 := play(t, base+"/live/101.ts?t="+m.token(21, 1, testNum, "127.0.0.1"))
	v2 := play(t, base+"/live/101.ts?t="+m.token(21, 2, testNum, "127.0.0.1"))

	m.goAway(21)
	waitUntil(t, "away", 3*time.Second, func() bool { return r.lb.decide().Bridging })
	away := time.Now()
	for time.Since(away) < 2*time.Second { // no gap for the viewers while Main is away
		flowing(t, v1, time.Second)
	}
	if c := status(t, base+"/live/101.ts?t="+m.token(21, 3, testNum, "127.0.0.1")); c != http.StatusServiceUnavailable {
		t.Fatalf("new viewer while Main is away: %d", c)
	}

	m.down.Store(false)
	back := time.Now()
	waitUntil(t, "Main reached again", 20*time.Second, connected(r)) // the link's backoff is at most 15 s
	took := time.Since(back)
	v3 := play(t, base+"/live/101.ts?t="+m.token(21, 1, testNum, "127.0.0.1"))
	flowing(t, v1, time.Second)
	flowing(t, v2, time.Second)
	flowing(t, v3, time.Second)
	waitUntil(t, "report with the sessions", 5*time.Second, func() bool {
		rep, ok := m.lastReport(21)
		return ok && len(rep.Sessions) == 3 && rep.Protocol == uplink.ProtocolVersion && !rep.Draining
	})
	t.Logf("Main away 2 s and back: viewers played on, link up again %s after Main returned", took.Round(time.Millisecond))
}

// TestChaosRecordingDiskFull fills the recording disk (its measurement)
// while a channel is recorded and watched: recording stops, the live
// viewer plays on, and recording starts again when there is room.
func TestChaosRecordingDiskFull(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close) // last: after the agent stopped reading it
	var free atomic.Uint64
	free.Store(1 << 39)
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, Channels: []channel.Config{
		{ID: "rec", Sources: []source.Spec{{URL: src.URL}}, Settings: record.Settings{Record: true, TimeshiftDays: 1}},
	}}, channel.Timing{}, nil)
	tu := recTuning()
	tu.Options.Disk.Usage = func(string) (record.Usage, error) { return record.Usage{Total: 1 << 40, Free: free.Load()}, nil }
	a.RecordTuning = tu
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir(), Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close) // after the viewer's cleanup (it is registered later)
	state := func() string {
		rv := a.recordView()
		if rv == nil || len(rv.Channels) != 1 {
			return ""
		}
		return rv.Channels[0].State
	}
	waitUntil(t, "recording", 5*time.Second, func() bool { return state() == "recording" })
	v := play(t, srv.URL+"/live/rec.ts")

	free.Store(0) // full: below the floor, nothing left to prune
	full := time.Now()
	waitUntil(t, "recording stopped", 5*time.Second, func() bool { return state() == "stopped: disk full" })
	stopped := time.Since(full)
	for time.Since(full) < time.Second {
		flowing(t, v, time.Second)
	}
	if r, _ := get(t, http.DefaultClient, srv.URL+"/healthz"); r.StatusCode != 200 {
		t.Fatal("agent unhealthy with a full recording disk")
	}
	free.Store(1 << 39)
	room := time.Now()
	waitUntil(t, "recording again", 10*time.Second, func() bool { return state() == "recording" })
	t.Logf("disk full: recording stopped after %s, live viewer played on, recording again %s after there was room",
		stopped.Round(time.Millisecond), time.Since(room).Round(time.Millisecond))
	flowing(t, v, time.Second)
}

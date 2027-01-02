package agent

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// A planned recording on a channel without catch-up: the recording is kept
// for minutes, not days; one that yields pauses on Main's yield, so the
// channel stops for a viewer's, and records again afterwards.
func TestPlannedRecording(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	a := New(Config{BufferBudgetMB: 256, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	a.RecordTuning = recTuning()
	a.keep.yield = 300 * time.Millisecond
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir(), Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	state := func() string {
		c := a.recr().recorded("c1")
		if c == nil {
			return ""
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.state
	}
	runs := func() bool { return a.runningChannel("c1") != nil }

	ch := uplink.Channel{ID: "c1", Num: 1, Sources: []uplink.Source{{URL: src.URL}}, Record: true, TimeshiftDays: 1, RecordMinutes: 90}
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	waitUntil(t, "recording", 10*time.Second, func() bool { return state() == "recording" })
	if got, want := a.recr().archive("c1").Retention(), 90*recTuning().Minute.Milliseconds(); got != want {
		t.Fatalf("retention %d, want %d (minutes, not the day)", got, want)
	}

	// it keeps its connection: a yield changes nothing
	a.Control("c1", uplink.ControlYield)
	time.Sleep(100 * time.Millisecond)
	if state() != "recording" || !runs() {
		t.Fatalf("a recording that does not yield was paused: %q, running %v", state(), runs())
	}

	// viewers first: the recording pauses, the next yield finds a channel nobody holds
	ch.RecordYields = true
	a.ApplyChannels(fromUplink([]uplink.Channel{ch}))
	a.Control("c1", uplink.ControlYield)
	waitUntil(t, "paused", 5*time.Second, func() bool { return state() == "stopped" })
	waitUntil(t, "stopped for the viewer's channel", 5*time.Second, func() bool {
		a.Control("c1", uplink.ControlYield)
		return !runs()
	})
	// and goes on by itself
	waitUntil(t, "recording again", 10*time.Second, func() bool { return state() == "recording" && runs() })
}

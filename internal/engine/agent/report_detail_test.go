package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

func TestChannelStateRules(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		st            channel.Status
		state, reason string
	}{
		{channel.Status{ActiveSource: 1, Failures: 3, BreakerOpen: []bool{true, false}}, uplink.ChannelRunning, ""},
		{channel.Status{ActiveSource: -1, BreakerOpen: []bool{false}}, uplink.ChannelStarting, ""},
		{channel.Status{ActiveSource: -1, Failures: 1, LastFailedAt: now.Add(-time.Second), BreakerOpen: []bool{false, true}}, uplink.ChannelDown, uplink.ReasonSourceFailed},
		// an old failure: an ordinary reconnect is starting, not down
		{channel.Status{ActiveSource: -1, Failures: 1, LastFailedAt: now.Add(-time.Hour), BreakerOpen: []bool{false}}, uplink.ChannelStarting, ""},
		{channel.Status{ActiveSource: -1, Failures: 4, BreakerOpen: []bool{true, true}}, uplink.ChannelDown, uplink.ReasonBreakerOpen},
	} {
		if s, r := channelState(c.st, now); s != c.state || r != c.reason {
			t.Errorf("%+v: %s/%s, want %s/%s", c.st, s, r, c.state, c.reason)
		}
	}
}

// A live HLS player asks once a piece: on a channel with long pieces it has
// not left yet when it would have on one with short ones.
func TestMarkAway(t *testing.T) {
	list := []uplink.ReportSession{{Channel: 4, QuietMS: 11000}, {Channel: 4, QuietMS: 13000}, {Channel: 10, QuietMS: 13000}, {Channel: 10, QuietMS: 21000}, {Channel: 0, QuietMS: 13000}}
	markAway(list, func(ch uint64) int { return int(ch) })
	for i, want := range []bool{false, true, false, true, true} {
		if list[i].Away != want {
			t.Errorf("%d: pieces of %d s, quiet for %d ms: away %v", i, list[i].Channel, list[i].QuietMS, list[i].Away)
		}
	}
}

func TestRedactURLs(t *testing.T) {
	got := redactURLs(`Get "http://p.example:8080/live/user/secret/1.ts": EOF`)
	if got != `Get "http://p.example:8080": EOF` {
		t.Fatal(got)
	}
}

func TestBpsAndMarks(t *testing.T) {
	if got := bps(1000, 2000, time.Second); got != 8000 {
		t.Fatalf("bps %d", got)
	}
	if got := bps(5000, 1000, 2*time.Second); got != 4000 { // restarted counter: from zero
		t.Fatalf("bps after restart %d", got)
	}
	if bps(0, 100, 0) != 0 {
		t.Fatal("bps without time")
	}
	now := time.Now()
	m := keepMarks([]time.Time{now.Add(-25 * time.Hour), now.Add(-23 * time.Hour), now}, now)
	if len(m) != 2 {
		t.Fatalf("marks %v", m)
	}
}

// A channel whose primary is dead plays from its backup: the report says
// running on source 1, one restart, a rate, and lists the agent's process.
func TestDetailReport(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	live := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer live.Close()
	a := New(Config{BufferBudgetMB: 512, Channels: []channel.Config{
		{ID: "demo", Sources: []source.Spec{{URL: dead.URL + "/1.ts"}, {URL: live.URL + "/x.ts"}}},
		{ID: "idle", Sources: []source.Spec{{URL: live.URL + "/y.ts"}}},
	}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/live/demo.ts")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	go io.Copy(io.Discard, resp.Body)

	var rep uplink.Report
	a.detailReport(&rep, time.Now())
	time.Sleep(300 * time.Millisecond)
	rep = uplink.Report{}
	a.detailReport(&rep, time.Now())
	if len(rep.ChannelStates) != 1 {
		t.Fatalf("channel states %+v (the idle channel is left out)", rep.ChannelStates)
	}
	cs := rep.ChannelStates[0]
	if cs.ID != "demo" || cs.State != uplink.ChannelRunning || cs.Source != 1 || cs.Sources != 2 || cs.Viewers != 1 ||
		cs.Restarts24h != 1 || cs.InBps <= 0 || cs.LastFailure == "" || cs.Failures != 1 || cs.FailedSource != 0 {
		t.Fatalf("channel state %+v", cs)
	}
	// protocol 7: the output's tracks (the test pattern has no parameter
	// sets: the codecs, no size)
	if tr := cs.Tracks; tr == nil || tr.Video == nil || tr.Video.Codec != "h264" || tr.Video.Width != 0 || len(tr.Audio) != 1 || tr.Audio[0].Codec != "aac" {
		t.Fatalf("tracks %+v", cs.Tracks)
	}
	if rep.InBps != cs.InBps || rep.OutBps != cs.OutBps {
		t.Fatalf("totals %d/%d, channel %d/%d", rep.InBps, rep.OutBps, cs.InBps, cs.OutBps)
	}
	if len(rep.Processes) == 0 || rep.Processes[0].Kind != "agent" || rep.Processes[0].PID != os.Getpid() || rep.Processes[0].Channels != 1 {
		t.Fatalf("processes %+v", rep.Processes)
	}
	// the failure is counted once, not again on the next report
	rep = uplink.Report{}
	a.detailReport(&rep, time.Now())
	if rep.ChannelStates[0].Restarts24h != 1 {
		t.Fatalf("restarts counted again: %+v", rep.ChannelStates[0])
	}
}

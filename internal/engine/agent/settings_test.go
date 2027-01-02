package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The channel settings of plan §8 (#102) the agent applies.

// fixedSource serves b in chunks (then holds the connection) and counts
// its requests.
func fixedSource(t *testing.T, b []byte) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "video/mp2t")
		rc := http.NewResponseController(w)
		for i := 0; i < len(b); i += 20 * ts.PacketSize {
			if _, err := w.Write(b[i:min(i+20*ts.PacketSize, len(b))]); err != nil {
				return
			}
			_ = rc.Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

// readN reads n bytes of u.
func readN(t *testing.T, u string, n int) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "video/mp2t" {
		t.Fatalf("%s: %d", u, resp.StatusCode)
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(resp.Body, b); err != nil {
		t.Fatal(err)
	}
	return b
}

// TestDirectStreamPassesBytes: with Direct Stream every viewer gets the
// first source's bytes exactly as it sends them, over a source connection
// of its own; no channel runs, the backup is never read and HLS is refused.
func TestDirectStreamPassesBytes(t *testing.T) {
	src := (&tstest.Gen{Base: 3_000_000}).Frames(1200)
	s, hits := fixedSource(t, src)
	backup, backupHits := fixedSource(t, src)
	a := New(Config{BufferBudgetMB: 64, Channels: []channel.Config{{ID: "d", Sources: []source.Spec{{URL: s.URL}, {URL: backup.URL}},
		Options: channel.Options{DirectStream: true}}}}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()

	n := 3000 * ts.PacketSize
	outs := make(chan []byte, 2)
	for range 2 {
		go func() { outs <- readN(t, srv.URL+"/live/d.ts", n) }()
	}
	for range 2 {
		if out := <-outs; !bytes.Equal(out, src[:n]) {
			t.Fatal("a viewer did not get the source's bytes unchanged")
		}
	}
	if h := hits.Load(); h != 2 {
		t.Fatalf("source requests %d, want one per viewer", h)
	}
	if backupHits.Load() != 0 || a.runningChannel("d") != nil {
		t.Fatal("a direct stream used its backup or ran as a channel")
	}
	if c := status(t, srv.URL+"/live/d.m3u8"); c != http.StatusNotFound {
		t.Fatalf("HLS of a direct stream: %d, want 404", c)
	}
	if got := a.tab().bytesOut["d"].Load(); got < uint64(2*n) {
		t.Fatalf("bytes counted %d", got)
	}
}

// TestDirectStreamCountsAsSession: in LB mode a Direct Stream viewer is
// admitted with a token like any other and reported as a session (Main
// counts it against the line).
func TestDirectStreamCountsAsSession(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 11, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	// PIDs as the normalizer's, so play's check of the first packets holds
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{PMTPID: 0x1000, VideoPID: 0x100, AudioPID: 0x101}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	if !m.hub.Send(11, uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{
		{ID: "c301", Num: 301, Sources: []uplink.Source{{URL: src.URL}}, DirectStream: true}}}) {
		t.Fatal("not sent")
	}
	waitUntil(t, "list applied", 5*time.Second, func() bool { return r.a.tab().configs["c301"].DirectStream })
	if c := status(t, r.srv.URL+"/live/301.ts"); c == http.StatusOK {
		t.Fatal("a direct stream without a token played")
	}
	v := play(t, r.srv.URL+"/live/301.ts?t="+m.token(11, 5, 301, "127.0.0.1"))
	waitUntil(t, "the session reported", 5*time.Second, func() bool {
		rep, ok := m.lastReport(11)
		return ok && len(rep.Sessions) == 1 && rep.Sessions[0].Line == 5 && rep.Sessions[0].Channel == 301 && rep.Sessions[0].Bytes > 0
	})
	v.stillPlaying(t)
	if left := r.a.WaitDrained(100 * time.Millisecond); left != 1 { // a drain waits for it
		t.Fatalf("a drain with a direct stream viewer: %d left", left)
	}
}

// TestRestartOnEdit: a change of a running channel's settings without
// Restart on Edit leaves it playing (its viewer stays) until a restart
// rebuilds it with them; with Restart on Edit it is rebuilt at once; a
// change of its sources always applies at once.
func TestRestartOnEdit(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	src2 := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src2.Close()
	base := channel.Config{ID: "e", Num: 7, Sources: []source.Spec{{URL: src.URL}}}
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	a.ApplyChannels([]channel.Config{base})
	c1, err := a.channel("e")
	if err != nil {
		t.Fatal(err)
	}

	edited := base
	edited.FPSRestart, edited.FPSThreshold = true, 70
	a.ApplyChannels([]channel.Config{edited})
	if a.runningChannel("e") != c1 || !a.stale(c1) {
		t.Fatal("without Restart on Edit the channel must keep playing, stale")
	}
	a.Control("e", uplink.ControlRestart)
	c2 := a.runningChannel("e")
	if c2 == nil || c2 == c1 || c2.Config().FPSThreshold != 70 || a.stale(c2) {
		t.Fatal("the restart did not rebuild the channel with its new settings")
	}

	again := edited
	again.RestartOnEdit, again.GenPTS = true, true
	a.ApplyChannels([]channel.Config{again})
	if a.runningChannel("e") != nil {
		t.Fatal("with Restart on Edit the change must stop the running channel")
	}
	c3, _ := a.channel("e")

	moved := again
	moved.RestartOnEdit = false
	moved.Sources = []source.Spec{{URL: src2.URL}}
	a.ApplyChannels([]channel.Config{moved})
	if a.runningChannel("e") == c3 {
		t.Fatal("a source change must apply at once")
	}
}

// TestAutoRestart: a running channel is restarted at its time of day (the
// server's local clock), once; at another time, or without a time, not.
func TestAutoRestart(t *testing.T) {
	var hits atomic.Int32
	gen := tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond)
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); gen(w, r) }))
	defer src.Close()
	// a time 12 h from now: the agent's own loop never fires during the test
	due := time.Now().Add(12 * time.Hour).Truncate(time.Minute)
	clock := due.Format("15:04")
	now := due.Add(30 * time.Second)
	a := New(Config{BufferBudgetMB: 64, Channels: []channel.Config{
		{ID: "ar", Sources: []source.Spec{{URL: src.URL}}, Options: channel.Options{AutoRestart: clock}}}}, channel.Timing{}, nil)
	defer a.Close()
	c, err := a.channel("ar")
	if err != nil {
		t.Fatal(err)
	}
	if _, release, err := c.Attach(context.Background(), 3*time.Second); err != nil {
		t.Fatal(err)
	} else {
		defer release()
	}
	a.autoRestart(now.Add(-time.Minute)) // 05:59:30: not yet
	time.Sleep(200 * time.Millisecond)
	if h := hits.Load(); h != 1 {
		t.Fatalf("restarted before its time: %d requests", h)
	}
	a.autoRestart(now)
	waitUntil(t, "the restart reads the source again", 3*time.Second, func() bool { return hits.Load() == 2 })
	a.autoRestart(now.Add(30 * time.Second)) // the same due time: once
	time.Sleep(200 * time.Millisecond)
	if h := hits.Load(); h != 2 || a.runningChannel("ar") != c {
		t.Fatalf("restarted twice (%d requests) or rebuilt", h)
	}
	// the time changed (without Restart on Edit: the channel keeps running): the new time counts
	moved := a.tab().configs["ar"]
	moved.AutoRestart = due.Add(time.Hour).Format("15:04")
	a.ApplyChannels([]channel.Config{moved})
	if a.runningChannel("ar") != c || a.stale(c) {
		t.Fatal("a new restart time alone must neither rebuild the channel nor make it stale")
	}
	a.autoRestart(now.Add(24 * time.Hour)) // the old time, the next day
	time.Sleep(200 * time.Millisecond)
	if h := hits.Load(); h != 2 {
		t.Fatalf("restarted at the old time: %d requests", h)
	}
	a.autoRestart(now.Add(25 * time.Hour))
	waitUntil(t, "the restart at the new time", 3*time.Second, func() bool { return hits.Load() == 3 })
	at6 := time.Date(2026, 12, 13, 6, 0, 30, 0, time.Local)
	for _, tc := range []struct {
		clock string
		at    time.Time
		due   bool
	}{{"06:00", at6, true}, {"06:00", at6.Add(3 * time.Minute), false}, {"", at6, false}, {"23:59", time.Date(2026, 12, 13, 23, 59, 59, 0, time.Local), true}} {
		if _, due := autoRestartDue(tc.clock, tc.at); due != tc.due {
			t.Errorf("%q at %v: due %v", tc.clock, tc.at, due)
		}
	}
}

// TestDirectSourceWithBackupsNotStale: a Direct Source channel plays its
// first source only, yet the same list again neither rebuilds it nor makes
// it stale (a restart reads its source again, viewers staying).
func TestDirectSourceWithBackupsNotStale(t *testing.T) {
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	cfg := channel.Config{ID: "ds", Num: 3, Sources: []source.Spec{{URL: src.URL}, {URL: src.URL + "/b"}}, Options: channel.Options{DirectSource: true}}
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	a.ApplyChannels([]channel.Config{cfg})
	c, err := a.channel("ds")
	if err != nil {
		t.Fatal(err)
	}
	a.ApplyChannels([]channel.Config{cfg})
	if a.runningChannel("ds") != c || a.stale(c) {
		t.Fatal("the same list rebuilt the channel or made it stale")
	}
	a.Control("ds", uplink.ControlRestart)
	if a.runningChannel("ds") != c {
		t.Fatal("a restart rebuilt it")
	}
}

// TestSettingsFromMain: the channels message's settings reach the channel
// config; a direct channel with recording is left out.
func TestSettingsFromMain(t *testing.T) {
	cfgs := fromUplink([]uplink.Channel{{ID: "c1", Num: 1, Sources: []uplink.Source{{URL: "http://h/a.ts"}}, GenPTS: true, NativeFrames: true,
		Probesize: 512000, DirectSource: true, FPSRestart: true, FPSThreshold: 80, AutoRestart: "05:30", LLOD: "v3", RestartOnEdit: true}})
	want := channel.Options{GenPTS: true, NativeFrames: true, Probesize: 512000, DirectSource: true, FPSRestart: true, FPSThreshold: 80,
		AutoRestart: "05:30", LLOD: "v3", RestartOnEdit: true}
	if !reflect.DeepEqual(cfgs[0].Options, want) {
		t.Fatalf("options %+v", cfgs[0].Options)
	}
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	bad := cfgs[0]
	bad.Record, bad.TimeshiftDays = true, 1
	if n := a.ApplyChannels([]channel.Config{bad, {ID: "c2", Num: 2, Sources: cfgs[0].Sources, Options: channel.Options{LLOD: "v9"}}}); n != 0 {
		t.Fatalf("%d channels kept: a recorded direct source and a bad LLOD must be left out", n)
	}
}

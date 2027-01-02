package agent

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// countedSource serves the test pattern and counts its requests.
func countedSource(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	return countedEvery(t, 4*time.Millisecond)
}

// countedEvery sends a picture (40 ms) every so often. One that stays more
// than 30 s ahead is slowed down to real time (source/quiet.go).
func countedEvery(t *testing.T, every time.Duration) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	h := tstest.Serve(&tstest.Gen{}, -1, every)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); h(w, r) }))
	t.Cleanup(s.Close)
	return s, &hits
}

// TestBackupChangeKeepsChannel: Main's list with other backups is taken over
// by a running channel (its viewer, its recording and its Minute Delay go
// on, also with Restart on Edit); its playing source changed stops it.
func TestBackupChangeKeepsChannel(t *testing.T) {
	src, hits := countedSource(t)
	b1, b1Hits := countedSource(t)
	b2, _ := countedSource(t)
	a := New(Config{BufferBudgetMB: 256, HLS: HLSConfig{Dir: t.TempDir()}}, channel.Timing{}, nil)
	a.RecordTuning = recTuning()
	if err := a.StartRecording(RecordConfig{Dir: t.TempDir(), Node: "n1"}); err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	apply := func(edit bool, urls ...string) {
		ch := uplink.Channel{ID: "c1", Num: 1, Record: true, TimeshiftDays: 1, MinuteDelay: 3, RestartOnEdit: edit}
		for _, u := range urls {
			ch.Sources = append(ch.Sources, uplink.Source{URL: u})
		}
		if n := a.ApplyChannels(fromUplink([]uplink.Channel{ch})); n != 1 {
			t.Fatalf("%d channels", n)
		}
	}
	apply(false, src.URL)
	waitUntil(t, "recording", 10*time.Second, func() bool {
		rep := a.recordReport()
		return len(rep.Channels) == 1 && rep.Channels[0].State == "recording" && a.recr().delayed("c1") != nil
	})
	v := watchURL(t, srv.URL+"/live/c1.ts")
	eventually(t, "viewer data", 10*time.Second, func() bool { return v.videoFrames() > 20 })
	running := a.runningChannel("c1")
	for _, list := range [][]string{{src.URL, b1.URL}, {src.URL, b2.URL, b1.URL}, {src.URL, b2.URL}} {
		apply(false, list...)
		apply(true, list...) // Restart on Edit restarts for a setting, not for a backup
	}
	frames := v.videoFrames()
	eventually(t, "the viewer goes on", 10*time.Second, func() bool { return v.videoFrames() > frames+50 })
	if c := a.runningChannel("c1"); c == nil || c != running || a.stale(c) || hits.Load() != 1 || b1Hits.Load() != 0 {
		t.Fatalf("a backup change restarted the channel (%d source requests)", hits.Load())
	}
	if n := len(running.Status().BreakerOpen); n != 2 {
		t.Fatalf("the channel knows %d sources, want the 2 of the last list", n)
	}
	if rep := a.recordReport(); rep.Channels[0].State != "recording" {
		t.Fatalf("the recording: %+v", rep.Channels)
	}
	if err := v.ended(); err != nil {
		t.Fatalf("the viewer's connection ended: %v", err)
	}
	if _, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("the viewer's stream: %v", err)
	}
	apply(false, b1.URL, src.URL) // the playing source is the backup now: still in the list
	if a.runningChannel("c1") != running {
		t.Fatal("the playing source moved down in the list: the channel must stay")
	}
	apply(false, b1.URL, b2.URL)
	if a.runningChannel("c1") == running {
		t.Fatal("the playing source is gone: the channel must stop at once")
	}
}

// TestBackupChangeThenHandover: the list taken over while a channel plays is
// the one an agent upgrade hands on, and the viewer stays through it.
func TestBackupChangeThenHandover(t *testing.T) {
	src, _ := countedSource(t)
	backup, _ := countedSource(t)
	m := newTestMain(t)
	r := newLBRig(t, m, 21, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	send := func(urls ...string) {
		ch := uplink.Channel{ID: "c501", Num: 501}
		for _, u := range urls {
			ch.Sources = append(ch.Sources, uplink.Source{URL: u})
		}
		if !m.hub.Send(21, uplink.Message{Type: uplink.MsgChannels, Channels: []uplink.Channel{ch}}) {
			t.Fatal("not sent")
		}
		waitUntil(t, "list applied", 5*time.Second, func() bool { return len(r.a.tab().configs["c501"].Sources) == len(urls) })
	}
	send(src.URL)
	v := watchURL(t, r.srv.URL+"/live/501.ts?t="+m.token(21, 5, 501, "127.0.0.1"))
	eventually(t, "viewer data", 10*time.Second, func() bool { return v.videoFrames() > 20 })
	send(src.URL, backup.URL)

	r.srv.Listener.Close()
	res, err := r.a.Freeze(Freezing{Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Viewers != 1 || len(res.Conns) != 2 {
		t.Fatalf("handed %d viewers, %d connections; want the viewer's and the source's", res.Viewers, len(res.Conns))
	}
	a2 := New(Config{BufferBudgetMB: 256}, channel.Timing{}, nil)
	defer a2.Close()
	var st handoverState
	if err := json.Unmarshal(res.State, &st); err != nil || len(st.Channels) != 1 || len(st.Channels[0].Sources) != 2 {
		t.Fatalf("handed list %+v %v", st.Channels, err)
	}
	a2.ApplyChannels(st.Channels) // as ResumeFrom does in LB mode
	frames := v.videoFrames()
	if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	eventually(t, "viewer data from the new agent", 10*time.Second, func() bool { return v.videoFrames() > frames+50 })
	if _, err := tstest.Check(v.bytes(), norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("the viewer's stream across the upgrade: %v", err)
	}
	c := a2.runningChannel("c501")
	if c == nil || len(c.Status().BreakerOpen) != 2 {
		t.Fatal("the new agent's channel does not have the new list")
	}
	a2.ApplyChannels(st.Channels[:1]) // Main sends the same list again
	if a2.runningChannel("c501") != c {
		t.Fatal("the same list restarted the channel")
	}
}

// TestDirectBackupChange: a Direct Stream viewer reads the first source; a
// change of the backups leaves it alone.
func TestDirectBackupChange(t *testing.T) {
	src, hits := countedSource(t)
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	cfg := func(edit bool, urls ...string) channel.Config {
		c := channel.Config{ID: "d", Num: 9, Options: channel.Options{DirectStream: true, RestartOnEdit: edit}}
		for _, u := range urls {
			c.Sources = append(c.Sources, source.Spec{URL: u})
		}
		return c
	}
	a.ApplyChannels([]channel.Config{cfg(false, src.URL)})
	v := watchURL(t, srv.URL+"/live/d.ts")
	eventually(t, "viewer data", 10*time.Second, func() bool { return len(v.bytes()) > 0 })
	a.ApplyChannels([]channel.Config{cfg(false, src.URL, "http://backup.example/1.ts")})
	a.ApplyChannels([]channel.Config{cfg(true, src.URL, "http://backup.example/2.ts")})
	n := len(v.bytes())
	eventually(t, "the viewer goes on", 10*time.Second, func() bool { return len(v.bytes()) > n+100*188 })
	if hits.Load() != 1 || v.ended() != nil {
		t.Fatalf("a backup change ended the Direct Stream viewer (%d requests)", hits.Load())
	}
	a.ApplyChannels([]channel.Config{cfg(false, "http://other.example/1.ts", src.URL)})
	eventually(t, "the viewer ends with its source", 5*time.Second, func() bool { return v.ended() != nil })
}

// uaList is one channel as Main sends it to agents before protocol 26
// (old: one user agent and referer for every source, the disabled
// provider's sources in it) and as it sends it since (each source with its
// provider's, without the disabled provider's).
func uaList(old bool, main, disabled, backup string) []uplink.Channel {
	ch := uplink.Channel{ID: "c501", Num: 501}
	if old {
		ref := map[string]string{"Referer": "http://ref.example/"}
		ch.Sources = []uplink.Source{{URL: main, UserAgent: "own/1", Headers: ref}, {URL: disabled, UserAgent: "own/1", Headers: ref}, {URL: backup, UserAgent: "own/1", Headers: ref}}
	} else {
		ch.Sources = []uplink.Source{{URL: main, UserAgent: "provider/1"}, {URL: backup, UserAgent: "provider/2"}}
	}
	return []uplink.Channel{ch}
}

// TestOldListThenHandover: an agent of an older protocol runs channels from a
// list by the older rules; its update hands that list to the new process,
// which then gets the list by the present rules. No viewer is cut, neither
// of a channel whose sources only got other headers nor of one that plays a
// source the new list leaves out.
func TestOldListThenHandover(t *testing.T) {
	for _, onDisabled := range []bool{false, true} {
		src, _ := countedSource(t)
		off, _ := countedSource(t)
		backup, backupHits := countedSource(t)
		main := src.URL
		if onDisabled {
			dead := httptest.NewServer(http.NotFoundHandler())
			defer dead.Close()
			main = dead.URL
		}
		m := newTestMain(t)
		r := newLBRig(t, m, 21, uplink.Policy{})
		waitUntil(t, "connected", 5*time.Second, connected(r))
		if !m.hub.Send(21, uplink.Message{Type: uplink.MsgChannels, Channels: uaList(true, main, off.URL, backup.URL)}) {
			t.Fatal("not sent")
		}
		waitUntil(t, "list applied", 5*time.Second, func() bool { return len(r.a.tab().configs["c501"].Sources) == 3 })
		v := watchURL(t, r.srv.URL+"/live/501.ts?t="+m.token(21, 5, 501, "127.0.0.1"))
		eventually(t, "viewer data", 10*time.Second, func() bool { return v.videoFrames() > 20 })

		r.srv.Listener.Close()
		res, err := r.a.Freeze(Freezing{Sources: true})
		if err != nil {
			t.Fatal(err)
		}
		a2 := New(Config{BufferBudgetMB: 256}, channel.Timing{}, nil)
		defer a2.Close()
		var st handoverState
		if err := json.Unmarshal(res.State, &st); err != nil || len(st.Channels) != 1 {
			t.Fatalf("handed list %+v %v", st.Channels, err)
		}
		a2.ApplyChannels(st.Channels) // as ResumeFrom does in LB mode
		frames := v.videoFrames()
		if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
			t.Fatal(err)
		}
		eventually(t, "viewer data from the new agent", 10*time.Second, func() bool { return v.videoFrames() > frames+50 })
		c := a2.runningChannel("c501")
		a2.ApplyChannels(fromUplink(uaList(false, main, off.URL, backup.URL)))
		if a2.runningChannel("c501") != c || c == nil {
			t.Fatalf("the list by the present rules stopped the channel (on the disabled provider's source: %v)", onDisabled)
		}
		frames = v.videoFrames()
		eventually(t, "the viewer goes on", 10*time.Second, func() bool { return v.videoFrames() > frames+50 })
		if err := v.ended(); err != nil {
			t.Fatalf("the viewer's connection ended: %v", err)
		}
		if got := backupHits.Load() > 0; got != onDisabled {
			t.Fatalf("the backup was read: %v", got)
		}
	}
}

// TestDirectHeadersChange: another user agent of a Direct Stream channel's
// source is for the next viewer; the one that watches stays, also with
// Restart on Edit.
func TestDirectHeadersChange(t *testing.T) {
	src, hits := countedSource(t)
	a := New(Config{BufferBudgetMB: 64}, channel.Timing{}, nil)
	defer a.Close()
	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	cfg := func(ua string) []channel.Config {
		return []channel.Config{{ID: "d", Num: 9, Options: channel.Options{DirectStream: true, RestartOnEdit: true}, Sources: []source.Spec{{URL: src.URL, UserAgent: ua}}}}
	}
	a.ApplyChannels(cfg("a/1"))
	v := watchURL(t, srv.URL+"/live/d.ts")
	defer v.stop()
	eventually(t, "viewer data", 10*time.Second, func() bool { return len(v.bytes()) > 0 })
	a.ApplyChannels(cfg("a/2"))
	n := len(v.bytes())
	eventually(t, "the viewer goes on", 10*time.Second, func() bool { return len(v.bytes()) > n+100*188 })
	if hits.Load() != 1 || v.ended() != nil {
		t.Fatalf("another user agent ended the Direct Stream viewer (%d requests)", hits.Load())
	}
}

// TestRelayTakesEveryList: a relay reads the source node, none of the
// sources of its list, so a new main source leaves its viewers alone while
// the source node plays a backup.
func TestRelayTakesEveryList(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	defer dead.Close()
	backup, hits := countedSource(t)
	ca, err := uplink.NewCA("test link CA")
	if err != nil {
		t.Fatal(err)
	}
	seedLB, relayLB := startLB(t, ca, 1, dead.URL), startLB(t, ca, 2, dead.URL)
	list := func(urls ...string) {
		c := channel.Config{ID: "ch"}
		for _, u := range urls {
			c.Sources = append(c.Sources, source.Spec{URL: u})
		}
		seedLB.a.ApplyChannels([]channel.Config{c})
		relayLB.a.ApplyChannels([]channel.Config{c})
	}
	list(dead.URL+"/old", backup.URL)
	seedLB.a.AssignSeed("ch")
	relayLB.a.AssignParent("ch", seedLB.up())
	v := watchTS(t, relayLB.view.URL)
	defer v.stop()
	eventually(t, "frames at the relay", 10*time.Second, func() bool { return v.videoFrames() >= 50 })
	onSeed, onRelay := seedLB.a.runningChannel("ch"), relayLB.a.runningChannel("ch")
	list(dead.URL+"/new", backup.URL)
	list(dead.URL + "/newest")
	if relayLB.a.runningChannel("ch") != onRelay || onRelay == nil {
		t.Fatal("a new main source stopped the relay")
	}
	if got := onRelay.Config().Sources; len(got) != 1 || got[0].URL != dead.URL+"/newest" {
		t.Fatalf("the relay's list: %+v", got)
	}
	if seedLB.a.runningChannel("ch") == onSeed {
		t.Fatal("the source node's playing source is gone from the list: its channel stops")
	}
	list(dead.URL+"/newest", backup.URL)
	frames := v.videoFrames()
	eventually(t, "the relay's viewer goes on", 10*time.Second, func() bool { return v.videoFrames() > frames+50 })
	if hits.Load() != 2 {
		t.Fatalf("%d connections to the backup, want the source node's two", hits.Load())
	}
}

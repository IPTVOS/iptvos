package streamlink

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// tempChannel adds a live channel that plays src, with days of catch-up.
func (r *rig) tempChannel(name, src string, days int) int64 {
	r.t.Helper()
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url, archive_days) VALUES ($1, $1, $2, $3) RETURNING id`,
		fmt.Sprintf("%s-%d", name, time.Now().UnixNano()%1e9), src, days).Scan(&ch); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	return ch
}

// A server that sends at its Max bandwidth takes no new viewer of a library
// title either; who watches the title there already may seek.
func TestMaxBandwidthHoldsForLibraryTitles(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ch := r.tempChannel("busy", src.URL, 0)
	u := r.line("busyviewer", "busypass", 0)
	l1 := r.addServer("busy-one")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET max_mbps = 10 WHERE id = $1`, int32(l1.id)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a live viewer sent", 15*time.Second, func() bool {
		_, _, err := r.e.PlayURL(r.ctx, u.ID, 0, "127.0.0.1", ch, false)
		return err == nil
	})
	const item = 4242
	num := uint64(vodMovieOffset + item)
	home := l1.id
	movie := func(watching bool) error { // the server reports 50 Mbit/s sent, and holds the movie
		r.e.vod.mu.Lock()
		r.e.vod.byNum = map[uint64]VODFile{num: {Home: &home}}
		r.e.vod.mu.Unlock()
		r.e.mu.Lock()
		l := r.e.live[l1.id]
		l.rep.OutBps, l.rep.VOD, l.rep.Sessions = 50_000_000, &uplink.VODStatus{Library: true}, nil
		if watching {
			l.rep.Sessions = []uplink.ReportSession{{Session: "film", Line: uint64(u.ID), Channel: uplink.VODChannel(num), IP: "127.0.0.1", Started: time.Now()}}
		}
		r.e.mu.Unlock()
		_, _, _, err := r.e.VODPlayURL(r.ctx, u.ID, 0, "127.0.0.1", item, 0, false)
		return err
	}
	// a report of the agent may come in between: a few tries
	try := func(what string, watching bool, want error) {
		t.Helper()
		waitUntil(t, what, 3*time.Second, func() bool { return errors.Is(movie(watching), want) })
	}
	try("a new viewer refused", false, ErrNoServer)
	try("a seek allowed", true, nil)
}

// recorder has the rig's servers record (a minute of the recording is 100 ms).
func (r *rig) recorder() {
	r.setup = func(l *testLB, a *agent.Agent) {
		a.RecordTuning = agent.RecordTuning{Minute: 100 * time.Millisecond, Retry: 100 * time.Millisecond,
			Options: record.Options{ChunkSpan: 2 * time.Second, HoleMin: time.Second, MaxGOP: time.Second,
				Disk: record.DiskOptions{Every: 50 * time.Millisecond, FloorBytes: 1, Usage: func(string) (record.Usage, error) {
					return record.Usage{Total: 1 << 40, Free: 1 << 39}, nil
				}}}}
		if err := a.StartRecording(agent.RecordConfig{Dir: r.t.TempDir()}); err != nil {
			r.t.Fatal(err)
		}
	}
}

// recorded waits for 3 s of channel ch on l and returns a start inside.
func recorded(t *testing.T, l *testLB, ch int64) (from time.Time) {
	t.Helper()
	waitUntil(t, "3 s recorded", 20*time.Second, func() bool {
		c := recordedOn(l, ch)
		if c == nil || c.ArchiveFirstUTC == nil || c.ArchiveSeconds < 3 {
			return false
		}
		from = c.ArchiveFirstUTC.Truncate(time.Second).Add(time.Second)
		return true
	})
	return from
}

// Catch-up viewers take a server's places (Max viewers) like live ones; one
// of them who asks again is not in his own way.
func TestMaxViewersCountsCatchup(t *testing.T) {
	r := newRig(t)
	r.recorder()
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ch := r.tempChannel("places", src.URL, 1)
	for i := range 3 {
		r.line(fmt.Sprintf("places%d", i), "placespass", 0)
	}
	l1 := r.addServer("places-one")
	if _, err := r.st.Pool().Exec(r.ctx, `UPDATE engine_servers SET capacity = 2 WHERE id = $1`, int32(l1.id)); err != nil {
		t.Fatal(err)
	}
	recorded(t, l1, ch)
	catchup := func(i int) (int, string) {
		return r.panelGet(fmt.Sprintf("/timeshift/places%d/placespass/60/%d/%d.ts", i, time.Now().Add(-30*time.Second).Unix(), ch), "127.0.0.1")
	}
	for i := range 2 {
		var to string
		waitUntil(t, "a catch-up viewer sent", 10*time.Second, func() bool {
			var c int
			c, to = catchup(i)
			return c == http.StatusFound
		})
		r.play(to, false)
	}
	waitUntil(t, "two viewers reported", 10*time.Second, func() bool { return r.servers()[l1.id].Viewers == 2 })
	if c, _ := r.panelGet(fmt.Sprintf("/live/places2/placespass/%d.ts", ch), "127.0.0.1"); c != http.StatusServiceUnavailable {
		t.Fatalf("a third viewer on a server with Max viewers 2: %d", c)
	}
	if c, _ := catchup(0); c != http.StatusFound {
		t.Fatalf("a seek of one of the two: %d", c)
	}
}

func TestViewersCountedOnce(t *testing.T) {
	e, now := poolEngine(), time.Now()
	e.snapshot = map[int64]lineInfo{1: {maxConn: 2}, 2: {maxConn: 1}}
	l := e.live[5]
	addr := func(s string) netip.Addr { return netip.MustParseAddr(s) }
	live := func(sid string, line, ch uint64, ip string) uplink.ReportSession {
		return uplink.ReportSession{Session: sid, Line: line, Channel: ch, IP: ip, Started: now.Add(-time.Minute)}
	}
	set := func(list ...uplink.ReportSession) {
		l.rep = uplink.Report{LB: 5, Protocol: idleProtocol, Viewers: 99, Sessions: list}
		l.rep.Viewers = reportViewers(l.rep)
	}
	beside := func(what string, want int, line uint64, ip string, ch int64, old ...sessionRef) {
		t.Helper()
		if n := e.viewersBeside(5, viewerFor(line, addr(ip), ch), old, now); n != want {
			t.Fatalf("%s: %d viewers, want %d", what, n, want)
		}
	}
	left := live("left", 3, 9, "192.0.2.3")
	left.Idle = true
	film := func(sid string) uplink.ReportSession { return titleSession(sid, 4, 100_000_001, "192.0.2.4", now) }
	set(live("a", 1, 7, "192.0.2.1"), live("b", 1, 8, "192.0.2.1"), live("c", 2, 7, "192.0.2.2"), left,
		live("staff", PreviewLine, 7, "192.0.2.9"), film("f1"), film("f2"))
	if l.rep.Viewers != 4 { // a, b, c and the film
		t.Fatalf("%d viewers reported", l.rep.Viewers)
	}
	beside("a new viewer", 4, 5, "192.0.2.5", 7)
	beside("a reconnect", 3, 1, "192.0.2.1", 7)
	beside("another channel, two connections", 4, 1, "192.0.2.1", 9)
	beside("in place of another session", 3, 1, "192.0.2.1", 9, sessionRef{lb: 5, sid: "b"})
	beside("another channel, one connection", 3, 2, "192.0.2.2", 9)
	beside("a staff preview", 4, PreviewLine, "192.0.2.9", 7)
	beside("a seek", 3, 4, "192.0.2.4", int64(uplink.VODChannel(100_000_001)))

	// catch-up: each seek is a session of its own
	seek := func(sid string) uplink.ReportSession {
		s := live(sid, 5, 7, "192.0.2.5")
		s.Archive = true
		return s
	}
	list := l.rep.Sessions
	set(append([]uplink.ReportSession{seek("s1"), seek("s2"), seek("s3")}, list...)...)
	beside("next to catch-up", 5, 6, "192.0.2.6", 7)
	beside("the next seek", 4, 5, "192.0.2.5", 7)
	set(list...)

	// tokens on their way: each viewer once, also with a session there already
	token := func(line, ch uint64, ip string) {
		e.tokens = append(e.tokens, issued{nonce: uint64(len(e.tokens) + 1), line: line, ch: ch, lb: 5, ip: addr(ip), at: now})
	}
	token(6, 7, "192.0.2.6")
	token(6, 7, "192.0.2.6")
	token(1, 7, "192.0.2.1")
	token(PreviewLine, 7, "192.0.2.9")
	beside("tokens on their way", 5, 5, "192.0.2.5", 7)
	beside("asked again before the session opened", 4, 6, "192.0.2.6", 7)
	e.tokens[0].spent, e.tokens[1].spent = true, true
	beside("tokens used", 4, 5, "192.0.2.5", 7)

	// an agent that does not say what is read: its own count
	e.tokens = nil
	l.rep.Protocol, l.rep.Viewers = idleProtocol-1, 2
	if n := reportViewers(l.rep); n != 2 {
		t.Fatalf("an older agent: %d", n)
	}
	beside("an older agent", 2, 1, "192.0.2.1", 7)
}

// Stop ends a channel's live viewers; what was recorded of it goes on
// playing, also for new viewers. A disabled channel is gone: 404, and its
// catch-up viewers end.
func TestCatchupOfStoppedChannel(t *testing.T) {
	r := newRig(t)
	r.recorder()
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	t.Cleanup(src.Close)
	ch := r.tempChannel("halted", src.URL, 1)
	r.line("haltedlive", "haltedpass", 0)
	r.line("haltedshift", "haltedpass", 0)
	l1 := r.addServer("halted-one")
	from := recorded(t, l1, ch)
	catchup := func() (int, string) {
		return r.panelGet(fmt.Sprintf("/timeshift/haltedshift/haltedpass/1/%d/%d.m3u8", from.Unix(), ch), "127.0.0.1")
	}
	open := func() string { // a catch-up player over HLS; its playlist's address, with its session
		t.Helper()
		var to string
		waitUntil(t, "catch-up sent", 10*time.Second, func() bool {
			var c int
			c, to = catchup()
			return c == http.StatusFound
		})
		resp, err := http.Get(to)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("catch-up playlist: %d", resp.StatusCode)
		}
		return resp.Request.URL.String()
	}
	plays := func(u string) bool {
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
	var to string
	waitUntil(t, "a live viewer sent", 10*time.Second, func() bool {
		var c int
		c, to = r.panelPlay("haltedlive", "haltedpass", ch, "127.0.0.1")
		return c == http.StatusFound
	})
	live, before := r.play(to, false), open()
	waitUntil(t, "both reported", 10*time.Second, func() bool { return r.servers()[l1.id].Viewers == 2 })

	if _, err := r.st.SetStreamStopped(r.ctx, []int64{ch}, 0, true); err != nil {
		t.Fatal(err)
	}
	if n := r.e.StopChannels(r.ctx, []int64{ch}); n != 1 {
		t.Fatalf("%d viewers disconnected, want the live one", n)
	}
	live.waitEnded(t, 5*time.Second)
	after := open()
	for range 3 { // several builds and reports
		r.e.Replan(r.ctx)
		time.Sleep(500 * time.Millisecond)
		if !plays(before) || !plays(after) {
			t.Fatal("a catch-up viewer of the stopped channel was cut off")
		}
	}
	if c, _ := r.panelPlay("haltedlive", "haltedpass", ch, "127.0.0.1"); c == http.StatusFound {
		t.Fatal("the stopped channel plays live")
	}

	off := false
	if _, err := r.st.UpdateStream(r.ctx, ch, store.StreamPatch{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	if c, _ := catchup(); c != http.StatusNotFound {
		t.Fatalf("catch-up of a disabled channel: %d", c)
	}
	waitUntil(t, "its catch-up viewers ended", 10*time.Second, func() bool {
		r.e.Replan(r.ctx)
		return !plays(before) && !plays(after)
	})
}

// The panel knows a catch-up session by the token it issued, so an agent
// that does not mark it works too; the mark stays over reports. A live
// session is never taken for one.
func TestCatchupSessionsKnownByToken(t *testing.T) {
	e, now := poolEngine(), time.Now()
	l := e.live[5]
	ip := netip.MustParseAddr("192.0.2.1")
	e.tokens = []issued{{nonce: 1, line: 1, ch: 7, lb: 5, ip: ip, at: now, archive: true}, {nonce: 2, line: 1, ch: 7, lb: 5, ip: ip, at: now}}
	rep := uplink.Report{LB: 5, Protocol: archiveProtocol, Sessions: []uplink.ReportSession{
		{Session: "shift", Nonce: 1, Line: 1, Channel: 7, IP: "192.0.2.1", Started: now.Add(-time.Minute)},
		{Session: "live", Nonce: 2, Line: 1, Channel: 7, IP: "192.0.2.1", Started: now.Add(-time.Minute)}}}
	for range 2 {
		l.rep.Sessions = e.grantedSessions(l, rep, now)
		if s := l.rep.Sessions; len(s) != 2 || !s[0].Archive || s[1].Archive {
			t.Fatalf("sessions %+v", s)
		}
	}
	deny := func(a *chanAccess) (out []string) {
		clear(e.closing)
		for _, c := range e.deniedSessions(now, map[int64]line{1: {HideAdult: true}}, a)[5] {
			out = append(out, c.Session)
		}
		return out
	}
	e.closing = map[string]time.Time{}
	stopped := map[int64]bool{7: true}
	if got := deny(&chanAccess{stopped: stopped}); fmt.Sprint(got) != "[live]" {
		t.Fatalf("stopped: closed %v", got)
	}
	if got := deny(&chanAccess{stopped: stopped, adult: stopped}); len(got) != 2 {
		t.Fatalf("stopped, and adult for a line that hides it: closed %v", got)
	}
	if got := deny(&chanAccess{}); len(got) != 2 {
		t.Fatalf("disabled: closed %v", got)
	}
}

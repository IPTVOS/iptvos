package streamlink

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// healthRec records the failures the engine passes to the stream health.
type healthRec struct {
	mu   sync.Mutex
	list []string
}

func (h *healthRec) ChannelPlays(int64, int) {}

func (h *healthRec) SourceFailures(id int64, source, n int, _, down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.list = append(h.list, fmt.Sprintf("%d/%d/%v", id, source, down))
}

func (h *healthRec) has(id int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.list {
		if strings.HasPrefix(s, fmt.Sprintf("%d/0/", id)) {
			return true
		}
	}
	return false
}

// TestAdminViews runs the admin views on 2.0 end to end (#82) with two
// stream servers: a viewer's session in the list (line, channel, address,
// server, start, bytes, user agent) and in its line's connection count, the
// channel's live state and probed tracks, the statistics' minute, a restart
// that keeps the viewer, the start history (a channel started for the
// panel, one whose source is gone with the reason and the stream health
// told), a kick that ends the viewer's connection at once, and a stop.
func TestAdminViews(t *testing.T) {
	r := newRig(t, func(o *Options) { o.StatEvery = 100 * time.Millisecond })
	health := &healthRec{}
	r.e.SetHealth(health)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	gone := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(gone.Close)
	stamp := time.Now().UnixNano() % 1e9
	channel := func(name, url string) int64 {
		var id int64
		if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
			fmt.Sprintf("%s-%d", name, stamp), url).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	ch, spare, dead := channel("views", src.URL), channel("spare", src.URL), channel("dead", gone.URL)

	lb1, lb2 := r.addServer("one"), r.addServer("two")
	waitUntil(t, "both servers connected", 10*time.Second, func() bool {
		s := r.servers()
		return s[lb1.id].Connected && s[lb2.id].Connected
	})
	waitUntil(t, "channel list on the servers", 10*time.Second, func() bool {
		for _, l := range r.lbs {
			n := 0
			for _, c := range l.a.Status().Channels {
				if c.ID == chanID(ch) || c.ID == chanID(spare) || c.ID == chanID(dead) {
					n++
				}
			}
			if n < 3 {
				return false
			}
		}
		return true
	})
	u := r.line("viewsline", "views-pass", 2)
	code, loc := r.panelPlay(u.Username, "views-pass", ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("panel: %d", code)
	}
	v := r.play(loc, false)

	// the session in the list and in the line's count
	var sess LiveSession
	waitUntil(t, "the session with its bytes", 10*time.Second, func() bool {
		for _, s := range r.e.Sessions() {
			if s.Line == u.ID {
				sess = s
				return s.Bytes > 0
			}
		}
		return false
	})
	if sess.Channel != ch || sess.IP != "127.0.0.1" || sess.Server != v.lb.id || sess.ServerName == "" || sess.UserAgent != "Go-http-client/1.1" ||
		time.Since(sess.Started) > time.Minute {
		t.Fatalf("session %+v", sess)
	}
	if n := r.e.LineConnections()[u.ID]; n != 1 {
		t.Fatalf("the line's connections: %d", n)
	}

	// the channel's live state and its tracks (the test pattern: codecs, no size)
	waitUntil(t, "the channel's tracks", 10*time.Second, func() bool {
		c := r.e.LiveChannels()[ch]
		return c.Online && c.Tracks != nil
	})
	live := r.e.LiveChannels()[ch]
	if live.Viewers != 1 || live.Since == nil || live.Tracks.Video == nil || live.Tracks.Video.Codec != "h264" ||
		len(live.Tracks.Audio) != 1 || live.Tracks.Audio[0].Codec != "aac" || live.Tracks.Audio[0].Channels != 2 || live.TracksName == "" {
		t.Fatalf("live %+v tracks %+v", live, live.Tracks)
	}
	if running := r.e.RunningChannels(); running[ch] != 0 {
		t.Fatalf("running %v", running)
	}

	// the statistics' minute: the 100 ms samples of the reports (the minute
	// before it has the start; this one the viewer the whole time)
	started := 0
	waitUntil(t, "the session's start sampled", 5*time.Second, func() bool {
		started += r.e.StatMinute().Channels[ch].Starts
		return started > 0
	})
	if started != 1 {
		t.Fatalf("the session started %d times", started)
	}
	time.Sleep(500 * time.Millisecond)
	m := r.e.StatMinute()
	cm := m.Channels[ch]
	if m.Samples < 2 || m.Viewers != 1 || m.Lines != 1 || cm.Peak != 1 || cm.Starts != 0 || cm.ViewerMinutes != 1 || len(cm.Lines) != 1 || cm.Lines[0] != u.ID {
		t.Fatalf("minute %+v channel %+v", m, cm)
	}
	out := 0
	for _, s := range m.Servers {
		if s.ID == v.lb.id {
			out = s.OutKbps
		}
	}
	if out <= 0 {
		t.Fatalf("the viewer's server reports no rate: %+v", m.Servers)
	}

	// restart: its servers read the source again, the viewer plays on, and
	// the start history has the start that worked on the viewer's server
	restarted, failed := r.e.RestartChannel(r.ctx, ch)
	if !restarted || len(failed) != 0 {
		t.Fatalf("restart: %v %+v", restarted, failed)
	}
	time.Sleep(500 * time.Millisecond)
	v.playing(t)
	starts, err := r.e.StartsOf(r.ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	if len(starts) == 0 || !starts[0].OK || starts[0].ServerName == "" || starts[0].Server <= 0 {
		t.Fatalf("start history %+v", starts)
	}

	// a start for the panel: the channel runs with nobody watching; a
	// second start finds it running at once (no new outcome to wait for)
	a := r.e.StartChannel(r.ctx, spare, true)
	if !a.OK || a.ServerName == "" {
		t.Fatalf("start: %+v", a)
	}
	began := time.Now()
	if a := r.e.StartChannel(r.ctx, spare, true); !a.OK || time.Since(began) > 5*time.Second {
		t.Fatalf("start of a running channel: %+v after %v", a, time.Since(began))
	}
	waitUntil(t, "the started channel in the states", 5*time.Second, func() bool { return r.e.LiveChannels()[spare].Online })

	// a channel whose source is gone: the start fails with the reason, the
	// stream health hears of the failures
	a = r.e.StartChannel(r.ctx, dead, true)
	if a.OK || a.Reason != store.StartSourceGone || !strings.Contains(a.Detail, "404") {
		t.Fatalf("start of a gone source: %+v", a)
	}
	waitUntil(t, "the health told", 5*time.Second, func() bool { return health.has(dead) })
	waitUntil(t, "the failed start in the list", 5*time.Second, func() bool {
		list, err := r.e.FailedStarts(r.ctx, time.Now().Add(-time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			if x.StreamID == dead && x.Reason == store.StartSourceGone {
				return true
			}
		}
		return false
	})

	// kick: the viewer's connection ends at once and the session leaves the list
	if err := r.e.Kick(sess.Server, sess.Session); err != nil {
		t.Fatal(err)
	}
	v.waitEnded(t, 3*time.Second)
	for _, s := range r.e.Sessions() {
		if s.Session == sess.Session {
			t.Fatalf("kicked session still listed: %+v", s)
		}
	}
	if err := r.e.Kick(sess.Server, "nosuchsession"); err != ErrNoSession {
		t.Fatalf("kick of an unknown session: %v", err)
	}

	// stop: marked stopped, out of the list, stopped on its servers, its viewers closed
	code, loc = r.panelPlay(u.Username, "views-pass", ch, "127.0.0.1")
	if code != http.StatusFound {
		t.Fatalf("panel again: %d", code)
	}
	v = r.play(loc, false)
	waitUntil(t, "the new session reported", 5*time.Second, func() bool { return r.e.LineConnections()[u.ID] == 1 })
	if _, err := r.st.SetStreamStopped(r.ctx, []int64{ch}, 0, true); err != nil {
		t.Fatal(err)
	}
	if n := r.e.StopChannels(r.ctx, []int64{ch}); n != 1 {
		t.Fatalf("stop closed %d sessions", n)
	}
	v.waitEnded(t, 5*time.Second)
	waitUntil(t, "stopped everywhere", 5*time.Second, func() bool { return !r.e.LiveChannels()[ch].Online })
	if code, _ := r.panelPlay(u.Username, "views-pass", ch, "127.0.0.1"); code == http.StatusFound {
		t.Fatal("a stopped channel is played")
	}

	// start after the stop: back in the servers' list at once, started there
	if _, err := r.st.SetStreamStopped(r.ctx, []int64{ch}, 0, false); err != nil {
		t.Fatal(err)
	}
	if a := r.e.StartChannel(r.ctx, ch, true); !a.OK {
		t.Fatalf("start after a stop: %+v", a)
	}
}

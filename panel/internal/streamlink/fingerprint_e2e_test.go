package streamlink

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// recordLB reads an LB's MPEG-TS URL for d.
func recordLB(t *testing.T, u string, d time.Duration) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d", u, resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return b[:len(b)/ts.PacketSize*ts.PacketSize]
}

// TestFingerprint runs the fingerprint end to end (#108): the channel's
// mark goes on, two lines' viewers each carry their own line signed with
// the panel's key (and only that key verifies it), a visible fingerprint
// reaches the server where its line watches and comes back in the
// reports, and both end again.
func TestFingerprint(t *testing.T) {
	r := newRig(t)
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 100, ADTS: true}, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	stamp := time.Now().UnixNano() % 1e9
	var ch int64
	if err := r.st.Pool().QueryRow(r.ctx, `INSERT INTO streams (name, stream_slug, source_url) VALUES ($1, $1, $2) RETURNING id`,
		fmt.Sprintf("fp-%d", stamp), src.URL).Scan(&ch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.st.Pool().Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, ch) })
	lb := r.addServer("fp")
	waitUntil(t, "server connected", 10*time.Second, func() bool { return r.servers()[lb.id].Connected })
	waitUntil(t, "channel list on the server", 10*time.Second, func() bool {
		for _, c := range lb.a.Status().Channels {
			if c.ID == chanID(ch) {
				return true
			}
		}
		return false
	})
	u1, u2 := r.line(fmt.Sprintf("fpone%d", stamp), "fp-pass", 2), r.line(fmt.Sprintf("fptwo%d", stamp), "fp-pass", 2)
	play := func(u string) string {
		code, loc := r.panelPlay(u, "fp-pass", ch, "127.0.0.1")
		if code != http.StatusFound {
			t.Fatalf("panel: %d", code)
		}
		return loc
	}
	scan := func(b []byte, key []byte) fpmark.Result {
		s := &fpmark.Scanner{Key: key}
		s.Write(b)
		return s.Close()
	}

	// off: nothing marked
	if res := scan(recordLB(t, play(u1.Username), time.Second), r.e.MarkKey()); len(res.Groups) != 0 {
		t.Fatalf("marked while off: %+v", res)
	}
	if on, _ := r.e.Marked(r.ctx, ch); on {
		t.Fatal("marked at the start")
	}
	if err := r.e.SetMarked(r.ctx, ch, true, "tester"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the server marks", 10*time.Second, func() bool {
		return len(scan(recordLB(t, play(u1.Username), 700*time.Millisecond), r.e.MarkKey()).Groups) > 0
	})
	for _, u := range []struct {
		name string
		id   int64
	}{{u1.Username, u1.ID}, {u2.Username, u2.ID}} {
		b := recordLB(t, play(u.name), 2*time.Second)
		res := scan(b, r.e.MarkKey())
		if len(res.Groups) != 1 || res.Invalid != 0 {
			t.Fatalf("line %d: %+v", u.id, res)
		}
		g := res.Groups[0]
		if !g.Valid || g.Line != uint64(u.id) || g.Channel != uint64(ch) || g.LB != lb.id || g.Count < 2 {
			t.Fatalf("line %d: %+v", u.id, g)
		}
		if other := scan(b, fpmark.PanelKey([]byte("another panel"))); len(other.Groups) != 0 || other.Invalid == 0 {
			t.Fatalf("another panel's key: %+v", other)
		}
	}

	// a visible fingerprint for line 1: the server gets it and reports it
	// once the line watches (running, or failed where FFmpeg cannot encode
	// the synthetic test pattern)
	if err := r.e.SetOverlay(r.ctx, Overlay{LineID: u1.ID, StreamID: ch, Text: "line one", Size: "large", Position: "center",
		Opacity: 80, Period: 12, Visible: 5, Until: time.Now().Add(time.Minute), By: "tester"}); err != nil {
		t.Fatal(err)
	}
	if ovs, err := r.e.Overlays(r.ctx, ch); err != nil || len(ovs) != 1 || ovs[0].Text != "line one" {
		t.Fatalf("overlays %+v %v", ovs, err)
	}
	time.Sleep(300 * time.Millisecond) // the message on its way
	v := r.play(play(u1.Username), false)
	var run OverlayRun
	waitUntil(t, "the server reports the visible fingerprint", 15*time.Second, func() bool {
		runs := r.e.OverlayRuns()[[2]int64{u1.ID, ch}]
		if len(runs) == 1 && runs[0].Server == lb.id {
			run = runs[0]
			return true
		}
		return false
	})
	if run.State != uplink.OverlayRunning && run.State != uplink.OverlayFailed {
		t.Fatalf("visible fingerprint: %+v", run)
	}
	v.playing(t) // the line plays (the encode, or the channel without the text)
	if n, err := r.e.RemoveOverlays(r.ctx, ch, 0); err != nil || n != 1 {
		t.Fatalf("remove: %d %v", n, err)
	}
	if run.State == uplink.OverlayRunning { // its session ends: the player comes back without the text
		v.waitEnded(t, 10*time.Second)
	}
	waitUntil(t, "the report without it", 15*time.Second, func() bool {
		return len(r.e.OverlayRuns()[[2]int64{u1.ID, ch}]) == 0 || run.State == uplink.OverlayFailed
	})

	// the limit of visible fingerprints in force
	for i := 0; i < MaxOverlays; i++ {
		u := r.line(fmt.Sprintf("fpmany%d-%d", stamp, i), "fp-pass", 1)
		if err := r.e.SetOverlay(r.ctx, Overlay{LineID: u.ID, StreamID: ch, Text: "x", Size: "medium", Position: "moving",
			Opacity: 80, Period: 12, Visible: 5, Until: time.Now().Add(time.Minute)}); err != nil {
			t.Fatal(i, err)
		}
	}
	if err := r.e.SetOverlay(r.ctx, Overlay{LineID: u2.ID, StreamID: ch, Text: "x", Size: "medium", Position: "moving",
		Opacity: 80, Period: 12, Visible: 5, Until: time.Now().Add(time.Minute)}); err != ErrTooManyOverlays {
		t.Fatalf("one over the limit: %v", err)
	}
	if _, err := r.e.RemoveOverlays(r.ctx, ch, 0); err != nil {
		t.Fatal(err)
	}

	// off again: new viewers are not marked
	if err := r.e.SetMarked(r.ctx, ch, false, "tester"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the server stops marking", 10*time.Second, func() bool {
		return len(scan(recordLB(t, play(u2.Username), 700*time.Millisecond), r.e.MarkKey()).Groups) == 0
	})
}

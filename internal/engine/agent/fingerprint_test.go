package agent

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/fpmark"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

var fpPanelKey = fpmark.PanelKey([]byte("agent test panel secret"))

// setFingerprint turns the demo channel's option on or off (Main's list)
// and sends the server its key and overlays.
func (r *lbRig) setFingerprint(t *testing.T, on bool, overlays ...uplink.Overlay) {
	t.Helper()
	chs := []channel.Config{}
	for _, c := range r.a.tab().configs {
		c.Fingerprint = on
		chs = append(chs, c)
	}
	r.a.ApplyChannels(chs)
	key := fpmark.LBKey(fpPanelKey, r.id)
	msg := uplink.Message{Type: uplink.MsgFingerprint, Fingerprint: &uplink.Fingerprints{Key: key, Overlays: overlays}}
	if !r.m.hub.Send(r.id, msg) {
		t.Fatal("fingerprint message not sent")
	}
	waitUntil(t, "fingerprint applied", 5*time.Second, func() bool {
		st := r.lb.fp.Load()
		return st != nil && bytes.Equal(st.key, key) && len(st.overlays) == len(overlays)
	})
}

// recordTS opens an MPEG-TS viewer of the demo channel for line and
// returns d of its bytes.
func recordTS(t *testing.T, r *lbRig, line uint64, d time.Duration) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, r.srv.URL+"/live/101.ts?t="+r.m.token(r.id, line, testNum, "127.0.0.1"), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("line %d: %d", line, resp.StatusCode)
	}
	b, _ := io.ReadAll(resp.Body)
	return b[:len(b)/ts.PacketSize*ts.PacketSize]
}

func scanMarks(b []byte) fpmark.Result {
	s := &fpmark.Scanner{Key: fpPanelKey}
	s.Write(b)
	return s.Close()
}

func onlyLine(t *testing.T, what string, r fpmark.Result, lb uint32, line uint64) {
	t.Helper()
	if len(r.Groups) != 1 || r.Invalid != 0 {
		t.Fatalf("%s: %+v", what, r)
	}
	g := r.Groups[0]
	if !g.Valid || g.LB != lb || g.Line != line || g.Channel != testNum || g.Count == 0 {
		t.Fatalf("%s: %+v", what, g)
	}
}

func TestFingerprintMarksEachViewer(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{})
	waitUntil(t, "connected", 5*time.Second, connected(r))

	// the option off: nothing is marked
	plain := recordTS(t, r, 5, time.Second)
	if res := scanMarks(plain); len(res.Groups) != 0 {
		t.Fatalf("marked without the option: %+v", res)
	}

	r.setFingerprint(t, true)
	type rec struct {
		line uint64
		b    []byte
	}
	got := make(chan rec, 2)
	for _, line := range []uint64{5, 6} {
		go func() { got <- rec{line, recordTS(t, r, line, 2*time.Second)} }()
	}
	for range 2 {
		v := <-got
		if _, err := tstest.Check(v.b, norm.OutFirstPID, 0x1B); err != nil {
			t.Fatalf("line %d: %v", v.line, err)
		}
		onlyLine(t, "MPEG-TS viewer", scanMarks(v.b), 7, v.line)
	}
	if r.a.fpMarks.Load() == 0 {
		t.Fatal("no marks counted")
	}

	// HLS: each session's segments carry its own line, the same bytes for
	// every request of a segment (Range included), the counters go on
	// from segment to segment
	hlsSegs := func(line uint64) (string, []string) {
		_, body := get(t, noRedirect, r.srv.URL+"/live/101.m3u8?t="+m.token(7, line, testNum, "127.0.0.1"))
		variants, _, _ := uris(body)
		if len(variants) != 1 {
			t.Fatalf("master:\n%s", body)
		}
		media := resolve(t, r.srv.URL+"/live/101.m3u8", variants[0])
		var segs []string
		waitUntil(t, "segments", 10*time.Second, func() bool {
			_, body := get(t, noRedirect, media)
			segs, _, _ = uris(body)
			return len(segs) >= 3
		})
		return media, segs
	}
	media8, segs8 := hlsSegs(8)
	var joined []byte
	for _, s := range segs8[len(segs8)-3:] {
		u := resolve(t, media8, s)
		resp, a := get(t, noRedirect, u)
		if resp.StatusCode != 200 {
			t.Fatalf("segment: %d", resp.StatusCode)
		}
		onlyLine(t, "HLS segment", scanMarks(a), 7, 8)
		if res := scanMarks(a); res.Groups[0].Count != 1 {
			t.Fatalf("%d marks in one segment, want 1", res.Groups[0].Count)
		}
		_, again := get(t, noRedirect, u)
		if !bytes.Equal(a, again) {
			t.Fatal("a segment's bytes differ between two requests")
		}
		resp, part := get(t, noRedirect, u, "Range", "bytes=188-4999")
		if resp.StatusCode != http.StatusPartialContent || !bytes.Equal(part, a[188:5000]) {
			t.Fatalf("range: %d, equal %v", resp.StatusCode, bytes.Equal(part, a[188:min(5000, len(a))]))
		}
		joined = append(joined, a...)
	}
	if _, err := tstest.Check(joined, norm.OutFirstPID, 0x1B); err != nil {
		t.Fatalf("three segments in a row: %v", err)
	}
	media9, segs9 := hlsSegs(9)
	_, b9 := get(t, noRedirect, resolve(t, media9, segs9[len(segs9)-1]))
	onlyLine(t, "the other HLS session", scanMarks(b9), 7, 9)

	// the option off again: new output is not marked
	r.setFingerprint(t, false)
	if res := scanMarks(recordTS(t, r, 5, time.Second)); len(res.Groups) != 0 {
		t.Fatalf("marked after the option went off: %+v", res)
	}
}

// fakeFFmpeg writes a script that stands in for FFmpeg: it passes its
// stdin to stdout (or fails).
func fakeFFmpeg(t *testing.T, fail bool) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ffmpeg")
	body := "#!/bin/sh\nexec cat\n"
	if fail {
		body = "#!/bin/sh\necho 'no such encoder' >&2\nexit 1\n"
	}
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func overlayState(r *lbRig, line uint64) string {
	for _, s := range r.a.ov.states() {
		if s.Line == line && s.Channel == testNum {
			return s.State
		}
	}
	return ""
}

func TestOverlayLifecycleAndLimits(t *testing.T) {
	linger, retry := OverlayLinger, OverlayRetry
	OverlayLinger, OverlayRetry = 300*time.Millisecond, time.Hour
	t.Cleanup(func() { OverlayLinger, OverlayRetry = linger, retry })
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) { a.ff.FFmpeg, a.ff.Dir = fakeFFmpeg(t, false), t.TempDir() })
	r.a.ov.max = 1
	waitUntil(t, "connected", 5*time.Second, connected(r))
	ov := func(line uint64) uplink.Overlay {
		return uplink.Overlay{Line: line, Channel: testNum, Text: "line " + string(rune('0'+line))}
	}
	r.setFingerprint(t, false, ov(5), ov(6))

	// the first viewer of line 5 starts the encode; a second one shares it
	v1 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 5, testNum, "127.0.0.1"))
	if overlayState(r, 5) != uplink.OverlayRunning || r.a.ff.Procs() != 1 {
		t.Fatalf("after line 5's viewer: %+v, %d FFmpeg", r.a.ov.states(), r.a.ff.Procs())
	}
	v2 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 5, testNum, "127.0.0.1"))
	if r.a.ff.Procs() != 1 {
		t.Fatalf("a second viewer of the line: %d FFmpeg", r.a.ff.Procs())
	}
	// line 6 is over the limit: the channel without the text, reported
	v3 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 6, testNum, "127.0.0.1"))
	if overlayState(r, 6) != uplink.OverlayRefused || r.a.ff.Procs() != 1 {
		t.Fatalf("line 6 over the limit: %+v", r.a.ov.states())
	}
	waitUntil(t, "the report shows the overlays", 5*time.Second, func() bool {
		rep, ok := m.lastReport(7)
		return ok && len(rep.Overlays) == 2
	})
	v3.cancel()
	waitUntil(t, "refused line left", 5*time.Second, func() bool { return overlayState(r, 6) == "" })

	// the encode outlives its last viewer by the linger, then stops
	v1.cancel()
	time.Sleep(100 * time.Millisecond)
	if r.a.ff.Procs() != 1 {
		t.Fatal("the encode stopped while a viewer watches")
	}
	v2.cancel()
	waitUntil(t, "the encode stops after its last viewer", 5*time.Second, func() bool { return r.a.ff.Procs() == 0 })

	// Main ends the overlay while the line watches: its session ends, the
	// encode stops, and the line comes back without the text
	v4 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 5, testNum, "127.0.0.1"))
	if r.a.ff.Procs() != 1 {
		t.Fatal("the encode did not start again")
	}
	r.setFingerprint(t, false, ov(6))
	v4.waitEnded(t, 5*time.Second)
	waitUntil(t, "the encode stops with its overlay", 5*time.Second, func() bool { return r.a.ff.Procs() == 0 })
	v5 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 5, testNum, "127.0.0.1"))
	if r.a.ff.Procs() != 0 {
		t.Fatal("an encode for a line without an overlay")
	}
	v5.cancel()

	// a failing FFmpeg: reported, the line plays the channel without the
	// text, and the encode is not started again within the retry time
	if err := os.Rename(fakeFFmpeg(t, true), r.a.ff.FFmpeg); err != nil { // the program, not the running agent's setting
		t.Fatal(err)
	}
	v6 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 6, testNum, "127.0.0.1"))
	defer v6.cancel()
	waitUntil(t, "the failure is reported", 5*time.Second, func() bool { return overlayState(r, 6) == uplink.OverlayFailed })
	v7 := play(t, r.srv.URL+"/live/101.ts?t="+m.token(7, 6, testNum, "127.0.0.1"))
	defer v7.cancel()
	time.Sleep(200 * time.Millisecond)
	v6.stillPlaying(t)
	v7.stillPlaying(t)
	if s := r.a.ov.states(); len(s) != 1 || s[0].State != uplink.OverlayFailed || !strings.Contains(s[0].Error, "no such encoder") || r.a.ff.Procs() != 0 {
		t.Fatalf("after the failure: %+v, %d FFmpeg", s, r.a.ff.Procs())
	}
}

// A cancelled encode (its linger ran out, Main ended its overlay) runs on
// until FFmpeg has stopped; a viewer arriving then gets a new encode, not
// the one about to close (#157: the viewer read its buffer and was cut off
// with EOF).
func TestOverlayCancelledJobNotJoined(t *testing.T) {
	linger := OverlayLinger
	OverlayLinger = 300 * time.Millisecond
	t.Cleanup(func() { OverlayLinger = linger })
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) { a.ff.FFmpeg, a.ff.Dir = fakeFFmpeg(t, false), t.TempDir() })
	waitUntil(t, "connected", 5*time.Second, connected(r))
	r.setFingerprint(t, false, uplink.Overlay{Line: 5, Channel: testNum, Text: "line five"})
	id := ""
	for cid, c := range r.a.tab().configs {
		if c.Num == testNum {
			id = cid
		}
	}
	k := ovKey{5, testNum}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stale := &ovJob{m: r.a.ov, key: k, id: id, spec: r.a.fingerprint().overlays[k],
		buf: buffer.New(time.Second, 1<<20), ctx: ctx, cancel: cancel, done: make(chan struct{})}
	defer close(stale.done)
	r.a.ov.mu.Lock()
	r.a.ov.jobs[k] = stale
	r.a.ov.max = 1 // the stopping encode does not count against the limit
	r.a.ov.mu.Unlock()
	if j := r.a.ov.job(k); j != nil || r.a.ov.running() != 0 || len(r.a.ov.states()) != 0 {
		t.Fatalf("a cancelled encode listed as running: %+v", r.a.ov.states())
	}
	j, rel, err := r.a.ov.acquire(id, 5)
	if err != nil || j == nil || j == stale {
		t.Fatalf("acquire after the cancel: %v, stale job %v", err, j == stale)
	}
	rel()
}

func TestOverlayHLS(t *testing.T) {
	linger := OverlayLinger
	OverlayLinger = 300 * time.Millisecond
	t.Cleanup(func() { OverlayLinger = linger })
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) { a.ff.FFmpeg, a.ff.Dir = fakeFFmpeg(t, false), t.TempDir() })
	waitUntil(t, "connected", 5*time.Second, connected(r))
	r.setFingerprint(t, true, uplink.Overlay{Line: 5, Channel: testNum, Text: "line five"})

	_, body := get(t, noRedirect, r.srv.URL+"/live/101.m3u8?t="+m.token(7, 5, testNum, "127.0.0.1"))
	variants, _, _ := uris(body)
	media := resolve(t, r.srv.URL+"/live/101.m3u8", variants[0])
	var segs []string
	waitUntil(t, "segments of the encode", 15*time.Second, func() bool {
		resp, body := get(t, noRedirect, media)
		if resp.StatusCode != 200 {
			t.Fatalf("playlist: %d %s", resp.StatusCode, body)
		}
		segs, _, _ = uris(body)
		return len(segs) >= 2
	})
	if r.a.ff.Procs() != 1 || overlayState(r, 5) != uplink.OverlayRunning {
		t.Fatalf("HLS viewer of the line: %d FFmpeg, %+v", r.a.ff.Procs(), r.a.ov.states())
	}
	resp, seg := get(t, noRedirect, resolve(t, media, segs[len(segs)-1]))
	if resp.StatusCode != 200 {
		t.Fatalf("segment: %d", resp.StatusCode)
	}
	onlyLine(t, "the encode's segment", scanMarks(seg), 7, 5)
	// the session ends: the encode follows after the linger
	r.lb.endSession(strings.SplitN(variants[0], "?s=", 2)[1])
	waitUntil(t, "the encode stops", 5*time.Second+OverlayLinger, func() bool { return r.a.ff.Procs() == 0 })

	// over the server's limit: the line's HLS session plays the channel
	// without the text (its segments, no redirect loop)
	r.a.ov.mu.Lock()
	r.a.ov.max = 0
	r.a.ov.mu.Unlock()
	_, body = get(t, noRedirect, r.srv.URL+"/live/101.m3u8?t="+m.token(7, 5, testNum, "127.0.0.1"))
	variants, _, _ = uris(body)
	media = resolve(t, r.srv.URL+"/live/101.m3u8", variants[0])
	waitUntil(t, "the channel's segments", 15*time.Second, func() bool {
		_, body := get(t, noRedirect, media)
		segs, _, _ = uris(body)
		return len(segs) >= 2
	})
	resp, seg = get(t, noRedirect, resolve(t, media, segs[len(segs)-1]))
	if resp.StatusCode != 200 || r.a.ff.Procs() != 0 {
		t.Fatalf("refused line's segment: %d, %d FFmpeg", resp.StatusCode, r.a.ff.Procs())
	}
	onlyLine(t, "the channel's segment of the refused line", scanMarks(seg), 7, 5)
}

package agent

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/internal/engine/worker"
)

// ladderAgent runs the test-pattern channel with lower qualities; program
// stands for FFmpeg ("exec cat": a conversion that changes nothing).
func ladderAgent(t *testing.T, program string, o channel.Options) (*Agent, *httptest.Server) {
	t.Helper()
	return ladderAgentOf(t, &tstest.Gen{FPS: 100, ADTS: true}, program, o)
}

func ladderAgentOf(t *testing.T, g *tstest.Gen, program string, o channel.Options) (*Agent, *httptest.Server) {
	t.Helper()
	src := httptest.NewServer(tstest.Serve(g, -1, 10*time.Millisecond))
	t.Cleanup(src.Close)
	f := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(f, []byte("#!/bin/sh\n"+program+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := New(Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, FFmpeg: ffsrc.Config{FFmpeg: f, RuntimeDir: t.TempDir(), RlimitASMB: -1},
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.URL}}, Options: o}}}, channel.Timing{}, nil)
	a.HLSOptions.MinSegment = 250 * time.Millisecond
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(func() { srv.Close(); a.Close() })
	return a, srv
}

var plainMaster = regexp.MustCompile(`^#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-INDEPENDENT-SEGMENTS\n#EXT-X-STREAM-INF:BANDWIDTH=[0-9]+\ndemo/index\.m3u8\?s=[0-9a-f]{16}\n$`)

func TestSplitQuality(t *testing.T) {
	for in, want := range map[string][2]string{
		"720p.m3u8": {"720p", "index.m3u8"}, "p12.m3u8": {"p12", "index.m3u8"}, "720p-5.ts": {"720p", "5.ts"}, "p12-1700000000.ts": {"p12", "1700000000.ts"},
		"index.m3u8": {"", "index.m3u8"}, "5.ts": {"", "5.ts"}, "d5.ts": {"", "d5.ts"}, "delay.m3u8": {"", "delay.m3u8"},
		"720p.ts": {"", "720p.ts"}, "720p-5.m3u8": {"", "720p-5.m3u8"}, "p0.m3u8": {"", "p0.m3u8"}, "12.m3u8": {"", "12.m3u8"}, "..-5.ts": {"", "..-5.ts"},
	} {
		if k, p := splitQuality(in); k != want[0] || p != want[1] {
			t.Errorf("%s: %q %q", in, k, p)
		}
	}
}

// A channel without the option answers as it did before there was one.
func TestNoQualities(t *testing.T) {
	a, srv := ladderAgent(t, "exit 1", channel.Options{})
	_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
	if !plainMaster.Match(b) {
		t.Errorf("master\n%s", b)
	}
	a.tendLadders(time.Now())
	if a.hls.running("demo").current() != nil {
		t.Error("a ladder runs")
	}
}

func TestQualitiesOverHTTP(t *testing.T) {
	a, srv := ladderAgent(t, "exec cat", channel.Options{Qualities: []string{"480p", "nope", "720p"}})
	began := time.Now()
	_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
	t.Logf("the master after %s", time.Since(began))
	list, _, _ := uris(b)
	if len(list) != 3 || !strings.HasPrefix(list[0], "demo/index.m3u8?s=") || !strings.HasPrefix(list[1], "demo/720p.m3u8?s=") || !strings.HasPrefix(list[2], "demo/480p.m3u8?s=") {
		t.Fatalf("master\n%s", b)
	}
	// the first list of a quality is as long as the channel's own
	_, own := get(t, http.DefaultClient, srv.URL+"/live/"+list[0])
	_, q := get(t, http.DefaultClient, srv.URL+"/live/"+list[1])
	ownSegs, _, _ := uris(own)
	segs, _, _ := uris(q)
	if len(segs) < len(ownSegs)-1 || len(segs) == 0 {
		t.Errorf("the quality's list\n%s\nthe channel's\n%s", q, own)
	}
	for _, s := range segs {
		if resp, body := get(t, http.DefaultClient, srv.URL+"/live/demo/"+s); resp.StatusCode != 200 || len(body) == 0 || !strings.HasPrefix(s, "720p-") {
			t.Errorf("segment %s: %d", s, resp.StatusCode)
		}
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		rep := uplink.Report{}
		a.detailReport(&rep, time.Now())
		a.transcodeReport(&rep, time.Now())
		if cs := rep.ChannelStates; len(cs) == 1 && len(cs[0].Qualities) == 2 && cs[0].Qualities[0].Kbps > 0 && cs[0].Qualities[1].Kbps > 0 {
			if cs[0].Viewers != 1 || cs[0].Transcode != nil || rep.Transcode.Running != 0 || rep.Transcode.Qualities != 2 {
				t.Errorf("the report %+v %+v", cs[0], rep.Transcode)
			}
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the qualities do not run: %+v", rep.ChannelStates)
		}
	}
	if n := a.hls.sessions("demo"); n != 1 {
		t.Errorf("%d sessions for one player", n)
	}

	// a setting goes: the other one goes on, and who watched it gets the channel
	cfg := a.tab().configs["demo"]
	cfg.Qualities = []string{"480p"}
	a.ApplyChannels([]channel.Config{cfg})
	ch := a.runningChannel("demo")
	a.tendLadders(time.Now())
	if l := a.hls.running("demo").current(); l == nil || l.Variant("720p") != nil || l.Variant("480p") == nil {
		t.Error("the ladder did not follow the setting")
	}
	if a.runningChannel("demo") != ch || ch == nil {
		t.Error("the channel was started again")
	}
	_, q = get(t, http.DefaultClient, srv.URL+"/live/"+list[1])
	if segs, _, _ = uris(q); len(segs) == 0 || !strings.HasPrefix(segs[0], "720p-") { // the player knows its segments by these names
		t.Fatalf("a quality that is gone\n%s", q)
	}
	_, own = get(t, http.DefaultClient, srv.URL+"/live/demo/"+strings.TrimPrefix(segs[0], "720p-"))
	if r, seg := get(t, http.DefaultClient, srv.URL+"/live/demo/"+segs[0]); r.StatusCode != http.StatusOK || len(seg) == 0 || !bytes.Equal(seg, own) {
		t.Errorf("its segment: %d, %d bytes", r.StatusCode, len(seg))
	}
	// nobody asks any more
	a.tendLadders(time.Now().Add(ladderIdle + 20*time.Second))
	if a.hls.running("demo").current() != nil || len(a.ff.State(time.Now()).Jobs) != 0 {
		t.Error("the qualities go on without a viewer")
	}
	// off: the list is the old one again
	cfg.Qualities = nil
	a.ApplyChannels([]channel.Config{cfg})
	if _, b = get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8"); !plainMaster.Match(b) {
		t.Errorf("master\n%s", b)
	}
}

func TestQualitiesWithoutRoomOrFFmpeg(t *testing.T) {
	a, srv := ladderAgent(t, "echo broken >&2; exit 1", channel.Options{Qualities: []string{"720p", "480p"}})
	a.ff.SetLimits(ffsrc.Limits{Channels: 1})
	_, b := get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8")
	list, _, _ := uris(b)
	if len(list) != 2 || !strings.HasPrefix(list[1], "demo/480p.m3u8") { // one conversion has room: the smallest
		t.Fatalf("master\n%s", b)
	}
	for end := time.Now().Add(5 * time.Second); a.hls.running("demo").current().States()[1].On; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still offered")
		}
	}
	// who plays it goes on
	_, q := get(t, http.DefaultClient, srv.URL+"/live/"+list[1])
	segs, _, _ := uris(q)
	if len(segs) == 0 {
		t.Fatalf("list\n%s", q)
	}
	if resp, body := get(t, http.DefaultClient, srv.URL+"/live/demo/"+segs[len(segs)-1]); resp.StatusCode != 200 || len(body) == 0 {
		t.Errorf("segment: %d", resp.StatusCode)
	}
	if _, b = get(t, http.DefaultClient, srv.URL+"/live/demo.m3u8"); strings.Contains(string(b), "480p") {
		t.Errorf("a new player gets\n%s", b)
	}
}

func TestQualitiesAlwaysReady(t *testing.T) {
	a, _ := ladderAgent(t, "exec cat", channel.Options{Qualities: []string{"720p"}, QualitiesReady: true})
	a.tendLadders(time.Now())
	if a.runningChannel("demo") != nil {
		t.Fatal("the setting started the channel")
	}
	if _, err := a.channel("demo"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		a.tendLadders(time.Now())
		if o := a.hls.running("demo"); o != nil && o.current() != nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the quality does not run without an HLS viewer")
		}
	}
}

// A line's viewer is one session whatever quality his player fetches, and
// the report names the one he gets.
func TestQualityOfAViewer(t *testing.T) {
	f := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(f, []byte("#!/bin/sh\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, func(a *Agent) {
		a.ff.FFmpeg, a.ff.Dir, a.ff.RlimitAS = f, t.TempDir(), 0
		cfg := a.tab().configs["demo"]
		cfg.Qualities = []string{"480p"}
		a.ApplyChannels([]channel.Config{cfg})
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	base := r.srv.URL + "/live/101.m3u8"
	_, b := get(t, noRedirect, base+"?t="+m.token(7, 6, testNum, "127.0.0.1"))
	list, _, _ := uris(b)
	if len(list) != 2 {
		t.Fatalf("master\n%s", b)
	}
	fetch := func(variant string) {
		media := resolve(t, base, variant)
		_, b := get(t, noRedirect, media)
		segs, _, _ := uris(b)
		if len(segs) == 0 {
			t.Fatalf("list\n%s", b)
		}
		if c := status(t, resolve(t, media, segs[len(segs)-1])); c != http.StatusOK {
			t.Fatalf("segment: %d", c)
		}
	}
	gets := func(q string) func() bool {
		return func() bool {
			fetch(list[map[string]int{"": 0, "480p": 1}[q]])
			rep, _ := m.lastReport(7)
			if len(rep.Sessions) > 1 {
				t.Fatalf("one viewer, %d sessions", len(rep.Sessions))
			}
			return len(rep.Sessions) == 1 && rep.Sessions[0].Line == 6 && rep.Sessions[0].Quality == q
		}
	}
	waitUntil(t, "the channel itself", 10*time.Second, gets(""))
	waitUntil(t, "the lower quality", 10*time.Second, gets("480p"))
	waitUntil(t, "the channel again", 10*time.Second, gets(""))
}

// An agent update: a viewer of a lower quality goes on at the same address
// with the same numbers, first with stand-ins, then with the quality again.
func TestQualitiesHandover(t *testing.T) {
	bin := buildWorker(t)
	src := newHTTPSSource(t)
	rt, err := os.MkdirTemp("", "iw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(rt)
	f := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(f, []byte("#!/bin/sh\nexec cat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Config{BufferBudgetMB: 512, HLS: HLSConfig{Dir: t.TempDir()}, FFmpeg: ffsrc.Config{FFmpeg: f, RuntimeDir: t.TempDir(), RlimitASMB: -1},
		Channels: []channel.Config{{ID: "demo", Sources: []source.Spec{{URL: src.srv.URL + "/ch/1.ts"}}, Options: channel.Options{Qualities: []string{"480p"}}}},
		Workers:  worker.Config{Binary: bin, RuntimeDir: rt, CAFile: src.ca}}
	a1 := New(cfg, channel.Timing{}, nil)
	a1.HLSOptions.MinSegment = 250 * time.Millisecond
	s1 := httptest.NewServer(a1.Handler())
	_, body := get(t, http.DefaultClient, s1.URL+"/live/demo.m3u8")
	list, _, _ := uris(body)
	if len(list) != 2 {
		t.Fatalf("master\n%s", body)
	}
	own := func(a *Agent) bool {
		l := a.hls.running("demo").current()
		return l != nil && len(l.States()) == 1 && l.States()[0].Measured
	}
	media := resolve(t, s1.URL+"/live/demo.m3u8", list[1])
	eventually(t, "the quality's own segments", 10*time.Second, func() bool { get(t, http.DefaultClient, media); return own(a1) })
	_, before := get(t, http.DefaultClient, media)
	oldSegs, oldSeq, _ := uris(before)

	s1.Listener.Close()
	res, err := a1.Freeze(everything)
	if err != nil {
		t.Fatal(err)
	}
	a2 := New(cfg, channel.Timing{}, nil)
	a2.HLSOptions.MinSegment = 250 * time.Millisecond
	defer a2.StopWorkers()
	defer a2.Close()
	if err := a2.ResumeFrom(res.State, res.Conns); err != nil {
		t.Fatal(err)
	}
	a1.HandedOver()
	s2 := httptest.NewServer(a2.Handler())
	defer s2.Close()
	s1.Close()
	defer a1.Close() // it stays for viewers over HTTPS

	media = strings.Replace(media, s1.URL, s2.URL, 1)
	r, after := get(t, http.DefaultClient, media)
	segs, seq, _ := uris(after)
	if r.StatusCode != http.StatusOK || len(segs) == 0 || seq < oldSeq || !strings.HasPrefix(segs[0], "480p-") {
		t.Fatalf("the quality's list after the update: %d, %d → %d\n%s", r.StatusCode, oldSeq, seq, after)
	}
	if r, seg := get(t, http.DefaultClient, resolve(t, media, oldSegs[len(oldSegs)-1])); r.StatusCode != http.StatusOK || len(seg) == 0 || seg[0] != 0x47 {
		t.Errorf("a segment from before the update: %d, %d bytes", r.StatusCode, len(seg))
	}
	eventually(t, "the old process to make none any more", 10*time.Second, func() bool {
		a1.hls.mu.Lock()
		defer a1.hls.mu.Unlock()
		for _, o := range a1.hls.outs {
			if o.current() != nil {
				return false
			}
		}
		return true
	})
	eventually(t, "the quality again", 10*time.Second, func() bool { get(t, http.DefaultClient, media); return own(a2) })
	if n := src.conns.Load(); n != 1 {
		t.Errorf("%d connections to the source", n)
	}
}

// The fingerprint with lower qualities: the invisible mark is in a quality's
// segments, and a line with the visible text gets the one picture it is in.
func TestQualitiesAndFingerprint(t *testing.T) {
	m := newTestMain(t)
	r := newLBRig(t, m, 7, uplink.Policy{}, shortOverlays(t), func(a *Agent) {
		cfg := a.tab().configs["demo"]
		cfg.Qualities = []string{"480p"}
		a.ApplyChannels([]channel.Config{cfg})
	})
	waitUntil(t, "connected", 5*time.Second, connected(r))
	r.setFingerprint(t, true)
	base := r.srv.URL + "/live/101.m3u8"
	master := func() []string {
		_, b := get(t, noRedirect, base+"?t="+m.token(7, 6, testNum, "127.0.0.1"))
		list, _, _ := uris(b)
		return list
	}
	list := master()
	if len(list) != 2 {
		t.Fatalf("master %v", list)
	}
	media := resolve(t, base, list[1])
	_, b := get(t, noRedirect, media)
	segs, _, _ := uris(b)
	if len(segs) == 0 || !strings.HasPrefix(segs[0], "480p-") {
		t.Fatalf("the quality's list\n%s", b)
	}
	_, seg := get(t, noRedirect, resolve(t, media, segs[len(segs)-1]))
	onlyLine(t, "a quality's segment", scanMarks(seg), 7, 6)

	r.setFingerprint(t, true, uplink.Overlay{Line: 6, Channel: testNum, Text: "line six"})
	if list = master(); len(list) != 1 { // its session ended: the player comes anew
		t.Fatalf("the line's master names %v", list)
	}
	media = resolve(t, base, strings.Replace(list[0], "index.m3u8", "480p.m3u8", 1))
	waitUntil(t, "the line's own picture, at a quality's address too", 15*time.Second, func() bool {
		_, b := get(t, noRedirect, media)
		segs, _, _ := uris(b)
		return len(segs) > 0 && !strings.HasPrefix(segs[0], "480p-") && overlayState(r, 6) == uplink.OverlayRunning
	})
}

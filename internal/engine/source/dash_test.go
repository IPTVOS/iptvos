package source

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// dashFrame is one picture or audio frame as a player gets it.
type dashFrame struct {
	mark     uint64        // when it is shown, by the source (tstest.DASHMark)
	pts, dts int64         //
	at       time.Duration // when it arrived
	joint    int           // joints before it
}

// dashPlayer is a player's view of a session: what arrived when, whether
// the packets are whole, and how far picture and sound are apart.
type dashPlayer struct {
	mu           sync.Mutex
	began        time.Time
	joints       int
	cc           map[uint16]uint8
	video, audio []dashFrame
	faults       []string
	err          error
	took         time.Duration
}

func (p *dashPlayer) sink(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer PutBatch(b)
	if len(b) == 0 {
		p.joints++
		p.cc = map[uint16]uint8{}
		return
	}
	at := time.Since(p.began)
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		pkt := b[:ts.PacketSize]
		pid := ts.PID(pkt)
		if pkt[0] != ts.SyncByte {
			p.faults = append(p.faults, "a packet without its sync byte")
			continue
		}
		if ts.HasPayload(pkt) && pid != ts.PIDNull {
			if last, ok := p.cc[pid]; ok && ts.CC(pkt) != (last+1)&0x0F {
				p.faults = append(p.faults, fmt.Sprintf("PID %#x: counter %d after %d", pid, ts.CC(pkt), last))
			}
			p.cc[pid] = ts.CC(pkt)
		}
		if !ts.PUSI(pkt) {
			continue
		}
		pts, dts, ok := ts.PESTimes(pkt)
		if !ok {
			continue
		}
		mark, ok := tstest.ReadDASHMark(ts.PESData(pkt))
		if !ok {
			p.faults = append(p.faults, fmt.Sprintf("PID %#x: a frame without its mark", pid))
			continue
		}
		f := dashFrame{mark: mark, pts: pts, dts: dts, at: at, joint: p.joints}
		if ts.Payload(pkt)[3]&0xF0 == 0xE0 {
			p.video = append(p.video, f)
		} else {
			p.audio = append(p.audio, f)
		}
	}
}

// playDASH reads a source for d like a player.
func playDASH(t testing.TB, rd *Reader, spec Spec, d time.Duration) *dashPlayer {
	t.Helper()
	if rd == nil {
		rd = NewReader()
	}
	p := &dashPlayer{began: time.Now(), cc: map[uint16]uint8{}}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	p.err = rd.Run(ctx, spec, func() time.Duration { return 2500 * time.Millisecond }, p.sink)
	p.took = time.Since(p.began)
	return p
}

// check is what a viewer would notice: a damaged packet, a picture or audio
// frame missing or twice, time going back, the stream falling behind real
// time by more than late, and picture and sound more than 50 ms apart.
func (p *dashPlayer) check(t testing.TB, late time.Duration) {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.faults {
		t.Error(f)
	}
	if len(p.video) == 0 || len(p.audio) == 0 {
		t.Fatalf("%d pictures and %d audio frames (ended %v)", len(p.video), len(p.audio), p.err)
	}
	step := func(name string, fs []dashFrame, ticks uint64) {
		for i := 1; i < len(fs); i++ {
			a, b := fs[i-1], fs[i]
			switch {
			case b.mark == a.mark+ticks:
			case name == "audio" && b.joint != a.joint && b.mark > a.mark && b.mark <= a.mark+2*ticks: // frames are whole: a period's last one may reach into the next
			default:
				t.Errorf("%s: the frame shown at %d follows the one at %d (%d joints before it)", name, b.mark, a.mark, b.joint)
				return
			}
			if b.joint == a.joint && ts.Diff(b.dts, a.dts) <= 0 {
				t.Errorf("%s: DTS %d after %d", name, b.dts, a.dts)
				return
			}
		}
	}
	step("video", p.video, 3600)
	step("audio", p.audio, 1920)
	v0 := p.video[0]
	worst := time.Duration(0)
	for _, f := range p.video {
		behind := f.at - v0.at - time.Duration(f.mark-v0.mark)*time.Second/90000
		worst = max(worst, behind)
	}
	if worst > late {
		t.Errorf("the picture fell %v behind real time", worst)
	}
	off := (v0.pts - int64(v0.mark)) & ts.TimeMask
	apart := int64(0)
	for _, fs := range [][]dashFrame{p.video, p.audio} {
		for _, f := range fs {
			d := ts.Diff((f.pts-int64(f.mark))&ts.TimeMask, off)
			apart = max(apart, d, -d)
		}
	}
	if apart >= 4500 {
		t.Errorf("picture and sound are %d ms apart", apart/90)
	}
}

func dashServer(t testing.TB, d *tstest.DASH, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	if d.SegDur == 0 {
		d.SegDur = time.Second
	}
	mux := http.NewServeMux()
	d.Register(mux)
	var h http.Handler = mux
	if wrap != nil {
		h = wrap(mux)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// TestDASHLive: the ways a live manifest names its segments, each through
// the whole reader: nothing missing, nothing twice, in real time, in sync.
func TestDASHLive(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		mode   string
		d      time.Duration
		joints bool
	}{{"number", 6 * time.Second, false}, {"time", 6 * time.Second, false}, {"periods", 13 * time.Second, true}} {
		t.Run(c.mode, func(t *testing.T) {
			t.Parallel()
			d := &tstest.DASH{}
			srv := dashServer(t, d, nil)
			p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/" + c.mode + "/1/manifest.mpd"}, c.d)
			if KindOf(p.err) != KindStopped {
				t.Fatalf("ended %v after %v", p.err, p.took)
			}
			if c.joints != (p.joints > 0) || p.joints > 3 {
				t.Fatalf("%d joints", p.joints)
			}
			p.check(t, time.Second)
			// three segments behind the edge at the start, at most a second ahead
			if n := len(p.video); n < int(c.d/time.Second-1)*25 || n > int(c.d/time.Second+5)*25 {
				t.Fatalf("%d pictures in %v", n, c.d)
			}
			if c.mode == "number" && d.Hits[0].Load() > 2 {
				t.Fatalf("a manifest whose segments the clock counts was read %d times in %v", d.Hits[0].Load(), c.d)
			}
			if d.Hits[1].Load() != int64(2*(p.joints+1)) {
				t.Fatalf("%d initialization sections read, %d joints", d.Hits[1].Load(), p.joints)
			}
		})
	}
}

// TestDASHChoice: the quality by the source's bandwidth limit, the main
// audio, and a manifest that only its Content-Type names.
func TestDASHChoice(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	asked := map[string]int{}
	d := &tstest.DASH{}
	srv := dashServer(t, d, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.Split(r.URL.Path, "/")
			mu.Lock()
			asked[parts[3]+"/"+parts[min(4, len(parts)-1)]]++
			mu.Unlock()
			if strings.HasSuffix(r.URL.Path, "/live") { // no .mpd in the address
				w.Header().Set("Content-Type", "application/dash+xml")
				_, _ = w.Write([]byte(d.Manifest("time")))
				return
			}
			if r.Header.Get("X-Key") != "k1" || r.Header.Get("User-Agent") != "dash-ua" {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	head := map[string]string{"X-Key": "k1"}
	for _, c := range []struct {
		path  string
		limit int64
		want  string
	}{{"/dash/time/1/manifest.mpd", 0, "v2"}, {"/dash/time/2/manifest.mpd", 1_000_000, "v1"}, {"/dash/time/3/manifest.mpd", 1000, "v1"}, {"/dash/time/4/live", 0, "v2"}} {
		p := playDASH(t, nil, Spec{URL: srv.URL + c.path, HLSMaxBandwidth: c.limit, UserAgent: "dash-ua", Headers: head}, 1500*time.Millisecond)
		if KindOf(p.err) != KindStopped || len(p.video) == 0 || len(p.audio) == 0 {
			t.Fatalf("%s: ended %v with %d pictures, %d audio frames", c.path, p.err, len(p.video), len(p.audio))
		}
		n := strings.Split(c.path, "/")[3]
		mu.Lock()
		for _, rep := range []string{"v1", "v2", "a1", "a2"} {
			if want := rep == c.want || rep == "a1"; want != (asked[n+"/"+rep] > 0) {
				t.Errorf("%s with limit %d: %s asked %d times", c.path, c.limit, rep, asked[n+"/"+rep])
			}
		}
		mu.Unlock()
	}
}

// TestDASHEdge: segments that are not there yet when the clock says so are
// waited for, and the clock's distance grows, so the wait comes once.
func TestDASHEdge(t *testing.T) {
	t.Parallel()
	var missing atomic.Int64
	d := &tstest.DASH{} // its clock says 1.5 s too early that a segment is there
	srv := dashServer(t, d, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code == http.StatusNotFound {
				missing.Add(1)
			}
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
		})
	})
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/edge/1/manifest.mpd"}, 9*time.Second)
	if KindOf(p.err) != KindStopped || p.joints != 0 {
		t.Fatalf("ended %v after %v, %d joints", p.err, p.took, p.joints)
	}
	p.check(t, time.Second)
	if n := missing.Load(); n == 0 || n > 40 {
		t.Fatalf("%d requests answered 404", n)
	}
}

// TestDASHToken: a manifest behind a redirect to an address with a token:
// when the token ran out the manifest is asked again at the source's own
// address, and the segments that were queued are read by their new
// addresses, without a joint.
func TestDASHToken(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{TokenTTL: 4 * time.Second} // (a track asks again at most every 10 s)
	var refused atomic.Int64
	srv := dashServer(t, d, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code == http.StatusForbidden {
				refused.Add(1)
			}
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			w.WriteHeader(rec.Code)
			_, _ = w.Write(rec.Body.Bytes())
		})
	})
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/token/1/manifest.mpd"}, 7*time.Second)
	if KindOf(p.err) != KindStopped || p.joints != 0 {
		t.Fatalf("ended %v after %v, %d joints", p.err, p.took, p.joints)
	}
	p.check(t, time.Second)
	if refused.Load() == 0 || d.Hits[0].Load() < 2 {
		t.Fatalf("%d refusals, the manifest read %d times", refused.Load(), d.Hits[0].Load())
	}
}

// TestDASHClock: the source's clock is an hour from ours. UTCTiming tells
// it; without one the Date of the manifest's answer does.
func TestDASHClock(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"number", "edge"} {
		d := &tstest.DASH{Skew: time.Hour, Ahead: time.Millisecond}
		srv := dashServer(t, d, nil)
		p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/" + mode + "/1/manifest.mpd"}, 3*time.Second)
		if KindOf(p.err) != KindStopped || p.joints != 0 {
			t.Fatalf("%s: ended %v after %v, %d joints", mode, p.err, p.took, p.joints)
		}
		p.check(t, 1500*time.Millisecond) // (the Date counts in whole seconds)
	}
}

// TestDASHRefusals: what is not read ends the session with its reason.
func TestDASHRefusals(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{}
	bodies := map[string]string{
		"/empty.mpd":   "",
		"/none.mpd":    `<MPD type="dynamic"></MPD>`,
		"/html.mpd":    `<html><body>sign in</body></html>`,
		"/doctype.mpd": `<!DOCTYPE MPD [<!ENTITY x SYSTEM "file:///etc/hostname">]><MPD type="dynamic"><Period><BaseURL>&x;</BaseURL></Period></MPD>`,
		"/webm.mpd":    `<MPD type="static" mediaPresentationDuration="PT10S"><Period><AdaptationSet mimeType="video/webm" codecs="vp9"><Representation id="1" bandwidth="1"><SegmentTemplate media="$Number$.webm" duration="2"/></Representation></AdaptationSet></Period></MPD>`,
		"/mute.mpd": `<MPD type="static" mediaPresentationDuration="PT10S"><Period><AdaptationSet mimeType="video/mp4" codecs="avc1.42001e"><Representation id="1" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="2"/></Representation></AdaptationSet>
			<AdaptationSet mimeType="audio/mp4" codecs="opus"><Representation id="2" bandwidth="1"/></AdaptationSet></Period></MPD>`,
		"/file.mpd": `<MPD type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z"><Period start="PT0S"><AdaptationSet mimeType="video/mp4"><Representation id="1" bandwidth="1"><BaseURL>a.mp4</BaseURL><SegmentBase indexRange="0-99"/></Representation></AdaptationSet></Period></MPD>`,
	}
	srv := dashServer(t, d, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if body, ok := bodies[r.URL.Path]; ok {
				_, _ = w.Write([]byte(body))
				return
			}
			h.ServeHTTP(w, r)
		})
	})
	for _, c := range []struct {
		path string
		kind Kind
		say  string
	}{
		{"/dash/drm/1/manifest.mpd", KindDead, "encrypted"},
		{"/empty.mpd", KindTransient, "without any data"},
		{"/none.mpd", KindTransient, "no period"},
		{"/html.mpd", KindTransient, "not a DASH manifest"},
		{"/doctype.mpd", KindTransient, "document type"},
		{"/webm.mpd", KindDead, "video/webm"},
		{"/mute.mpd", KindDead, `codec "opus"`},
		{"/file.mpd", KindDead, "SegmentBase"},
		{"/gone.mpd", KindDead, "404"},
	} {
		p := playDASH(t, nil, Spec{URL: srv.URL + c.path}, 3*time.Second)
		if KindOf(p.err) != c.kind || !strings.Contains(p.err.Error(), c.say) || len(p.video)+len(p.audio) > 0 {
			t.Errorf("%s: ended %v (%v), want %v with %q", c.path, p.err, KindOf(p.err), c.kind, c.say)
		}
		if c.path == "/empty.mpd" && !Empty(p.err) {
			t.Errorf("an empty manifest is %v", p.err)
		}
	}
	if d.Hits[1].Load()+d.Hits[2].Load() != 0 {
		t.Fatal("segments of an encrypted stream were asked for")
	}
}

// TestDASHStatic: an ended presentation plays from its start to its end.
func TestDASHStatic(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{}
	srv := dashServer(t, d, nil)
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/static/1/manifest.mpd"}, 15*time.Second)
	if KindOf(p.err) != KindTransient || !strings.Contains(p.err.Error(), "ended") || p.joints != 0 {
		t.Fatalf("ended %v after %v, %d joints", p.err, p.took, p.joints)
	}
	p.check(t, time.Second)
	if len(p.video) != 5*25 || p.video[0].mark != 0 || p.took < 3*time.Second {
		t.Fatalf("%d pictures from %d in %v", len(p.video), p.video[0].mark, p.took)
	}
}

// faulty answers chosen segment requests in its own way.
func faulty(fault func(w http.ResponseWriter, r *http.Request, nth int) bool) func(http.Handler) http.Handler {
	var mu sync.Mutex
	seen := map[string]int{}
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen[r.URL.Path]++
			nth := seen[r.URL.Path]
			mu.Unlock()
			if strings.HasSuffix(r.URL.Path, ".m4s") && fault(w, r, nth) {
				return
			}
			h.ServeHTTP(w, r)
		})
	}
}

// segIndex is the time in a segment's address on the time route, in
// segments since the first one asked for.
func segIndex(first *atomic.Int64, path string, scale int64) int64 {
	name := path[strings.LastIndex(path, "/t")+2 : len(path)-len(".m4s")]
	var at int64
	fmt.Sscan(name, &at)
	at /= scale
	first.CompareAndSwap(0, at)
	return at - first.Load()
}

// TestDASHStuck: a download that stops is replaced before the picture does.
func TestDASHStuck(t *testing.T) {
	t.Parallel()
	var first, stuck atomic.Int64
	d := &tstest.DASH{}
	srv := dashServer(t, d, faulty(func(w http.ResponseWriter, r *http.Request, nth int) bool {
		if !strings.Contains(r.URL.Path, "/v2/") || segIndex(&first, r.URL.Path, 12800) != 4 || nth > 1 {
			return false
		}
		stuck.Add(1)
		w.Header().Set("Content-Length", "100000")
		_, _ = w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}
		return true
	}))
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/time/1/manifest.mpd"}, 8*time.Second)
	if KindOf(p.err) != KindStopped || p.joints != 0 || stuck.Load() != 1 {
		t.Fatalf("ended %v after %v, %d joints, %d stuck", p.err, p.took, p.joints, stuck.Load())
	}
	p.check(t, time.Second)
}

// TestDASHMissing: a segment that never comes is left out with a joint; when
// nothing comes any more the session ends as a stall, not as a dead source.
func TestDASHMissing(t *testing.T) {
	t.Parallel()
	for _, all := range []bool{false, true} {
		var first atomic.Int64
		d := &tstest.DASH{}
		srv := dashServer(t, d, faulty(func(w http.ResponseWriter, r *http.Request, _ int) bool {
			if !strings.Contains(r.URL.Path, "/v2/") {
				return false
			}
			if i := segIndex(&first, r.URL.Path, 12800); i == 4 || all && i > 4 {
				http.NotFound(w, r)
				return true
			}
			return false
		}))
		p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/time/1/manifest.mpd"}, 11*time.Second)
		if all {
			var e *Error
			if KindOf(p.err) != KindStall || !errors.As(p.err, &e) || e.Status != http.StatusNotFound || p.took > 11*time.Second {
				t.Fatalf("ended %v after %v", p.err, p.took)
			}
			continue
		}
		if KindOf(p.err) != KindStopped || p.joints != 1 {
			t.Fatalf("ended %v after %v, %d joints", p.err, p.took, p.joints)
		}
		gaps := 0
		for i := 1; i < len(p.video); i++ {
			if p.video[i].mark != p.video[i-1].mark+3600 {
				gaps++
				if step := p.video[i].mark - p.video[i-1].mark; step != 90000+3600 || p.video[i].joint != 1 || p.video[i-1].joint != 0 {
					t.Fatalf("a step of %d ms in the picture, joints %d and %d", step/90, p.video[i-1].joint, p.video[i].joint)
				}
			}
		}
		if gaps != 1 {
			t.Fatalf("%d gaps in the picture", gaps)
		}
	}
}

// TestDASHFrozen: a manifest that stops listing new segments is a stall.
func TestDASHFrozen(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{}
	srv := dashServer(t, d, nil)
	time.AfterFunc(3*time.Second, d.Freeze)
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/time/1/manifest.mpd"}, 15*time.Second)
	if KindOf(p.err) != KindStall || !strings.Contains(p.err.Error(), "the manifest did not advance") || p.took > 9*time.Second {
		t.Fatalf("ended %v after %v", p.err, p.took)
	}
	p.check(t, time.Second)
}

// TestDASHRetry: a session that starts soon after another one of the same
// source goes on after the last segment that one began, also where the
// segments have no numbers of their own.
func TestDASHRetry(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"time", "number"} {
		d := &tstest.DASH{}
		srv := dashServer(t, d, nil)
		rd := NewReader()
		spec := Spec{URL: srv.URL + "/dash/" + mode + "/1/manifest.mpd"}
		a := playDASH(t, rd, spec, 2500*time.Millisecond)
		b := playDASH(t, rd, spec, 2500*time.Millisecond)
		if len(a.video) == 0 || len(b.video) == 0 {
			t.Fatalf("%s: %d and %d pictures (%v, %v)", mode, len(a.video), len(b.video), a.err, b.err)
		}
		last := a.video[len(a.video)-1].mark
		if got := b.video[0].mark; got <= last || got > last+2*90000 {
			t.Fatalf("%s: the second session starts at %d, the first one ended at %d", mode, got, last)
		}
	}
}

// TestDASHFirstPicture measures the time to the first picture against the
// same segments read as HLS (a master playlist with an audio rendition).
func TestDASHFirstPicture(t *testing.T) {
	d := &tstest.DASH{OneTimeline: true} // (HLS renditions share one)
	srv := dashServer(t, d, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			name, ok := strings.CutPrefix(r.URL.Path, "/hls/")
			if !ok {
				h.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			if name == "master.m3u8" {
				fmt.Fprint(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"main\",DEFAULT=YES,URI=\"a1.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=2400000,AUDIO=\"a\"\nv2.m3u8\n")
				return
			}
			rep := strings.TrimSuffix(name, ".m3u8")
			edge := int64(time.Since(dashBegan(t, d)) / time.Second)
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n#EXT-X-MAP:URI=\"/dash/number/1/%s/init.mp4\"\n", edge-7, rep)
			for g := edge - 8; g < edge; g++ {
				fmt.Fprintf(w, "#EXTINF:1.000,\n/dash/number/1/%s/%05d.m4s\n", rep, g+1)
			}
		})
	})
	measure := func(path string) time.Duration {
		best := time.Hour
		for range 5 {
			p := playDASH(t, nil, Spec{URL: srv.URL + path}, 500*time.Millisecond)
			if len(p.video) == 0 {
				t.Fatalf("%s: no picture (%v)", path, p.err)
			}
			best = min(best, p.video[0].at)
		}
		return best
	}
	hls := measure("/hls/master.m3u8")
	for _, mode := range []string{"time", "number"} {
		dash := measure("/dash/" + mode + "/1/manifest.mpd")
		t.Logf("first picture: DASH (%s) %v, HLS %v", mode, dash, hls)
		if dash > hls+100*time.Millisecond {
			t.Errorf("DASH (%s) shows its first picture after %v, HLS after %v", mode, dash, hls)
		}
	}
}

// dashBegan is the test stream's availabilityStartTime.
func dashBegan(t testing.TB, d *tstest.DASH) time.Time {
	t.Helper()
	u, _ := url.Parse("http://source.example/")
	v, err := parseMPD([]byte(d.Manifest("time")), u)
	if err != nil {
		t.Fatal(err)
	}
	return v.start
}

// TestDASHLong is the long run with the player model: IPTVOS_DASH_RUN=10m
// (any duration) and optionally IPTVOS_DASH_MODE (default periods).
func TestDASHLong(t *testing.T) {
	run, err := time.ParseDuration(os.Getenv("IPTVOS_DASH_RUN"))
	if err != nil {
		t.Skip("IPTVOS_DASH_RUN is not set")
	}
	mode := os.Getenv("IPTVOS_DASH_MODE")
	if mode == "" {
		mode = "periods"
	}
	d := &tstest.DASH{SegDur: 2 * time.Second, Frame: 4000}
	srv := dashServer(t, d, nil)
	p := playDASH(t, nil, Spec{URL: srv.URL + "/dash/" + mode + "/1/manifest.mpd"}, run)
	if KindOf(p.err) != KindStopped {
		t.Fatalf("ended %v after %v", p.err, p.took)
	}
	p.check(t, time.Second)
	v0, vn := p.video[0], p.video[len(p.video)-1]
	t.Logf("%s, %v: %d pictures, %d audio frames, %d joints, first picture after %v, %v behind the live edge at the end; manifest read %d times, %d segments",
		mode, p.took.Round(time.Second), len(p.video), len(p.audio), p.joints, v0.at.Round(time.Millisecond),
		(10*time.Minute + p.took - time.Duration(vn.mark)*time.Second/90000).Round(100*time.Millisecond), d.Hits[0].Load(), d.Hits[2].Load())
}

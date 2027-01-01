package source

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestParseMasterAndChooseVariant(t *testing.T) {
	base, _ := url.Parse("http://h/a/master.m3u8?tok=1")
	body := "\xEF\xBB\xBF#EXTM3U\n#EXT-X-VERSION:3\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.4d401e,mp4a.40.2\"\nlow/index.m3u8\n" +
		"#EXT-X-STREAM-INF:CODECS=\"avc1.640028,mp4a.40.2\",BANDWIDTH=5000000\nhttp://other/hi.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=2000000\n/mid.m3u8\n" +
		"#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=90000,URI=\"iframe.m3u8\"\n"
	vs, m, err := parsePlaylist([]byte(body), base)
	if err != nil || m != nil || len(vs) != 3 {
		t.Fatalf("variants %v media %v err %v", vs, m, err)
	}
	if vs[0].uri.String() != "http://h/a/low/index.m3u8" || vs[2].uri.String() != "http://h/mid.m3u8" {
		t.Fatalf("relative URIs: %s %s", vs[0].uri, vs[2].uri)
	}
	for _, c := range []struct {
		max  int64
		want int64
	}{{0, 5000000}, {3000000, 2000000}, {2000000, 2000000}, {1, 800000}} {
		if got := chooseVariant(vs, c.max).bandwidth; got != c.want {
			t.Errorf("max %d: chose %d, want %d", c.max, got, c.want)
		}
	}
}

func TestParseMedia(t *testing.T) {
	base, _ := url.Parse("https://cdn/live/chan.m3u8")
	body := `#EXTM3U
#EXT-X-TARGETDURATION:4
#EXT-X-MEDIA-SEQUENCE:100
#EXTINF:4.000,
s100.ts
#EXT-X-KEY:METHOD=AES-128,URI="key?id=1,2",IV=0x0000000000000000000000000000ABCD
#EXTINF:3.5,title, with comma
s101.ts
#EXT-X-DISCONTINUITY
#EXT-X-KEY:METHOD=NONE
#EXT-X-BYTERANGE:1000@0
#EXTINF:4,
all.ts
#EXT-X-BYTERANGE:500
#EXTINF:4,
all.ts
#EXT-X-ENDLIST
`
	vs, m, err := parsePlaylist([]byte(body), base)
	if err != nil || vs != nil {
		t.Fatal(err)
	}
	if m.target != 4*time.Second || m.seq != 100 || !m.ended || m.refuse != "" || len(m.segs) != 4 {
		t.Fatalf("%+v", m)
	}
	s := m.segs
	if s[0].seq != 100 || s[0].key != nil || s[0].disc || s[0].size != -1 {
		t.Fatalf("seg 0: %+v", s[0])
	}
	if s[1].seq != 101 || s[1].dur != 3500*time.Millisecond || s[1].key == nil || s[1].key.uri.String() != "https://cdn/live/key?id=1,2" ||
		binary.BigEndian.Uint16(s[1].key.iv[14:]) != 0xABCD {
		t.Fatalf("seg 1: %+v %+v", s[1], s[1].key)
	}
	if !s[2].disc || s[2].key != nil || s[2].off != 0 || s[2].size != 1000 {
		t.Fatalf("seg 2: %+v", s[2])
	}
	if s[3].off != 1000 || s[3].size != 500 || s[3].disc {
		t.Fatalf("seg 3 continues the byte range: %+v", s[3])
	}

	for _, c := range []struct{ body, want string }{
		{"#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES-CTR,URI=\"k\"\n#EXT-X-MAP:URI=\"i.mp4\"\n#EXTINF:2,\na.m4s\n", "SAMPLE-AES-CTR"},
		{"#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"k\"\n#EXTINF:2,\na.ts\n", "SAMPLE-AES"},
	} {
		_, m, err := parsePlaylist([]byte(c.body), base)
		if err != nil || !strings.Contains(m.refuse, c.want) {
			t.Errorf("%q: refuse %q, err %v", c.body, m.refuse, err)
		}
	}
	_, m, err = parsePlaylist([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nold.ts\n#EXT-X-MAP:URI=\"init.mp4\",BYTERANGE=\"700@20\"\n#EXTINF:2,\na.m4s\n#EXTINF:2,\nb.m4s\n"), base)
	if err != nil || m.refuse != "" || m.segs[0].init != nil || m.segs[1].init == nil || m.segs[2].init != m.segs[1].init ||
		m.segs[1].init.id() != "https://cdn/live/init.mp4 20 700" {
		t.Fatalf("EXT-X-MAP: %+v, %v", m, err)
	}
	if _, _, err := parsePlaylist([]byte("#EXTM3U\n#EXT-X-MAP:BYTERANGE=\"1@0\"\n"), base); err == nil {
		t.Fatal("EXT-X-MAP without URI: no error")
	}
	if _, _, err := parsePlaylist([]byte("<html>"), base); err != errNotPlaylist {
		t.Fatalf("not a playlist: %v", err)
	}
	if !IsHLS("https://h/x/live.M3U8?t=1") || IsHLS("https://h/x/live.ts") || IsHLS("rtsp://h/a.m3u8") {
		t.Fatal("IsHLS")
	}
}

// slowReader returns at most n bytes per read.
type slowReader struct {
	r io.Reader
	n int
}

func (s slowReader) Read(p []byte) (int, error) { return s.r.Read(p[:min(len(p), s.n)]) }

func TestCBCReader(t *testing.T) {
	key, iv := bytes.Repeat([]byte{7}, 16), bytes.Repeat([]byte{9}, 16)
	for _, n := range []int{0, 1, 15, 16, 17, 188 * 7, 100000} {
		plain := make([]byte, n)
		for i := range plain {
			plain[i] = byte(i * 31)
		}
		b, _ := aes.NewCipher(key)
		got, err := io.ReadAll(&cbcReader{r: slowReader{bytes.NewReader(tstest.EncryptCBC(key, iv, plain)), 13}, mode: cipher.NewCBCDecrypter(b, iv)})
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes: err %v, equal %v", n, err, bytes.Equal(got, plain))
		}
	}
}

func TestPacer(t *testing.T) {
	var p hlsPacer
	now := time.Unix(1000, 0)
	if w := p.wait(1, 0, now); w != 0 {
		t.Fatal(w)
	}
	if w := p.wait(1, ts.ClockHz/2, now); w != 0 {
		t.Fatalf("within the lead: %v", w)
	}
	if w := p.wait(1, 3*ts.ClockHz, now); w != 2*time.Second {
		t.Fatalf("3 s of media at once: wait %v, want 2 s", w)
	}
	if w := p.wait(2, 9*ts.ClockHz, now); w != 0 {
		t.Fatalf("another PID is not timed: %v", w)
	}
	if w := p.wait(1, 30*ts.ClockHz, now.Add(3*time.Second)); w != 0 {
		t.Fatalf("a PCR jump starts over: %v", w)
	}
	if w := p.wait(1, 32*ts.ClockHz, now.Add(3*time.Second)); w != time.Second {
		t.Fatalf("after the jump: %v", w)
	}
	if w := p.wait(1, 33*ts.ClockHz, now.Add(10*time.Second)); w != 0 || p.base != 33*ts.ClockHz {
		t.Fatalf("far behind starts over: %v base %d", w, p.base)
	}
}

func genSegs(g *tstest.Gen, n int) []tstest.HLSSegment { return tstest.HLSSegments(g, n, 25) }

// runHLSFor reads spec from srv for at most d and returns the batches
// (an empty one is a joint) and how the session ended.
func runHLSFor(t *testing.T, rd *Reader, spec Spec, d, stall time.Duration) ([][]byte, error, time.Duration) {
	t.Helper()
	if rd == nil {
		rd = NewReader()
	}
	var mu sync.Mutex
	var got [][]byte
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	began := time.Now()
	err := rd.Run(ctx, spec, func() time.Duration { return stall }, func(b []byte) {
		mu.Lock()
		got = append(got, append([]byte(nil), b...))
		mu.Unlock()
		PutBatch(b)
	})
	mu.Lock()
	defer mu.Unlock()
	return got, err, time.Since(began)
}

func joined(bs [][]byte) (data []byte, joints int) {
	for _, b := range bs {
		if len(b) == 0 {
			joints++
		}
		data = append(data, b...)
	}
	return data, joints
}

func TestHLSLiveReadsInRealTime(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	h := &tstest.HLS{Segs: genSegs(g, 30), Window: 5, Initial: 5, Target: 1, Start: time.Now(), Cookie: true}
	srv := httptest.NewServer(h)
	defer srv.Close()
	bs, err, took := runHLSFor(t, nil, Spec{URL: srv.URL + "/redirect.m3u8", UserAgent: "hls-ua", Cookie: "a=b",
		Headers: map[string]string{"X-Token": "t1"}}, 4*time.Second, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatalf("ended %v after %v", err, took)
	}
	data, joints := joined(bs)
	if joints != 0 {
		t.Fatalf("%d joints", joints)
	}
	rep, err := tstest.Check(data, 0x101, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	// started 3 segments before the live edge (segment 2), paced: about the
	// lead plus 4 s of media, not the 3 s burst of everything there is
	secs := float64(rep.LastDTS-rep.FirstDTS) / ts.ClockHz
	if rep.FirstDTS != g.Base+2*25*g.FrameTicks() {
		t.Fatalf("first DTS %d: not 3 segments before the live edge", rep.FirstDTS)
	}
	if secs < 3.5 || secs > 5.5 {
		t.Fatalf("%.2f s of media in 4 s", secs)
	}
	hd := h.LastHeaders()
	if hd.Get("User-Agent") != "hls-ua" || hd.Get("X-Token") != "t1" || !strings.Contains(hd.Get("Cookie"), "a=b") {
		t.Fatalf("headers %v", hd)
	}
	if n := h.Hits("/redirect.m3u8"); n < 3 {
		t.Fatalf("playlist loaded %d times (reloads go to the configured URL)", n)
	}
}

func TestHLSStallWhenPlaylistStops(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		stall time.Duration
		max   time.Duration // after the last segment appeared
	}{{"hot", 1500 * time.Millisecond, 2300 * time.Millisecond}, {"normal", 2500 * time.Millisecond, 3300 * time.Millisecond}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := &tstest.Gen{}
			h := &tstest.HLS{Segs: genSegs(g, 30), Window: 5, Initial: 3, Target: 1, Start: time.Now()}
			h.FreezeAt.Store(5) // the playlist stops advancing at 2 s
			srv := httptest.NewServer(h)
			defer srv.Close()
			rd := NewReader()
			_, err, took := runHLSFor(t, rd, Spec{URL: srv.URL + "/live/index.m3u8"}, 10*time.Second, c.stall)
			if KindOf(err) != KindStall {
				t.Fatalf("ended %v, want a stall", err)
			}
			if after := took - 2*time.Second; after < 1400*time.Millisecond || after > c.max {
				t.Fatalf("stall after %v of a frozen playlist", after)
			}
			// the retry continues after what was read: nothing new, no
			// repeated segments, a stall again
			bs, err, _ := runHLSFor(t, rd, Spec{URL: srv.URL + "/live/index.m3u8"}, 10*time.Second, c.stall)
			if data, _ := joined(bs); KindOf(err) != KindStall || len(data) != 0 {
				t.Fatalf("retry: %v with %d bytes, want a stall without data", err, len(data))
			}
		})
	}
}

func TestHLSDeadAndFailures(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	key := bytes.Repeat([]byte{3}, 16)
	t.Run("playlist 404", func(t *testing.T) {
		h := &tstest.HLS{Segs: genSegs(g, 3), Window: 3, Initial: 3, Target: 1, Start: time.Now()}
		srv := httptest.NewServer(h)
		defer srv.Close()
		_, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/gone.m3u8"}, 5*time.Second, time.Second)
		var e *Error
		if KindOf(err) != KindDead || !asError(err, &e) || e.Status != 404 {
			t.Fatalf("%v, want dead 404", err)
		}
	})
	t.Run("segment 404 is a stall", func(t *testing.T) {
		h := &tstest.HLS{Segs: genSegs(g, 30), Window: 5, Initial: 5, Target: 1, Start: time.Now()}
		h.Missing.Store(6, true)
		srv := httptest.NewServer(h)
		defer srv.Close()
		bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 10*time.Second, time.Second)
		if KindOf(err) != KindStall || !strings.Contains(err.(*Error).Err.Error(), "segment 6") {
			t.Fatalf("%v, want a stall at segment 6", err)
		}
		if n := h.Hits("/live/seg/6.ts"); n != 2 {
			t.Fatalf("segment 6 asked %d times, want 2", n)
		}
		if data, _ := joined(bs); len(data) == 0 {
			t.Fatal("no data before the missing segment")
		}
	})
	t.Run("key 404 is dead", func(t *testing.T) {
		h := &tstest.HLS{Segs: genSegs(g, 3), Window: 3, Initial: 3, Target: 1, Start: time.Now(), Key: key}
		h.KeyGone.Store(true)
		srv := httptest.NewServer(h)
		defer srv.Close()
		_, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 5*time.Second, time.Second)
		if KindOf(err) != KindDead {
			t.Fatalf("%v, want dead", err)
		}
	})
	t.Run("fmp4 without map", func(t *testing.T) {
		segs := genSegs(g, 3)
		segs[0].Data = avSeg(0)
		h := &tstest.HLS{Segs: segs, Window: 3, Initial: 3, Target: 1, Start: time.Now(), Ended: true}
		srv := httptest.NewServer(h)
		defer srv.Close()
		_, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 5*time.Second, time.Second)
		if KindOf(err) != KindDead || !strings.Contains(err.Error(), "fMP4") {
			t.Fatalf("%v, want dead (fMP4)", err)
		}
	})
	t.Run("ended playlist plays through", func(t *testing.T) {
		h := &tstest.HLS{Segs: genSegs(g, 2), Window: 3, Initial: 2, Target: 1, Start: time.Now(), Ended: true, Key: key}
		srv := httptest.NewServer(h)
		defer srv.Close()
		bs, err, took := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 8*time.Second, time.Second)
		if KindOf(err) != KindTransient || !strings.Contains(err.Error(), "ENDLIST") {
			t.Fatalf("%v", err)
		}
		data, _ := joined(bs)
		want := append(append([]byte(nil), h.Segs[0].Data...), h.Segs[1].Data...)
		if !bytes.Equal(data, want) {
			t.Fatalf("got %d bytes, want the %d decrypted ones", len(data), len(want))
		}
		if took < 900*time.Millisecond {
			t.Fatalf("2 s of media went out in %v: not paced", took)
		}
	})
	t.Run("content type without .m3u8", func(t *testing.T) {
		h := &tstest.HLS{Segs: genSegs(g, 2), Window: 3, Initial: 2, Target: 1, Start: time.Now(), Ended: true}
		srv := httptest.NewServer(h)
		defer srv.Close()
		bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/noext"}, 8*time.Second, time.Second)
		if data, _ := joined(bs); KindOf(err) != KindTransient || len(data) != len(h.Segs[0].Data)*2 {
			t.Fatalf("%v, %d bytes", err, len(data))
		}
	})
}

func asError(err error, e **Error) bool {
	v, ok := err.(*Error)
	*e = v
	return ok
}

func TestHLSDiscontinuityAndGapAreJoints(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	segs := genSegs(g, 12)
	g2 := &tstest.Gen{Base: 50 * ts.ClockHz}
	more := genSegs(g2, 10)
	more[0].Disc = true
	segs = append(segs, more...)
	h := &tstest.HLS{Segs: segs, Window: 4, Initial: 10, Target: 1, Start: time.Now()}
	srv := httptest.NewServer(h)
	defer srv.Close()
	bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 5500*time.Millisecond, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatal(err)
	}
	_, joints := joined(bs)
	if joints != 1 {
		t.Fatalf("%d joints, want 1 (the discontinuity)", joints)
	}

	// a reader that falls behind the window: the skipped segments are a joint
	h2 := &tstest.HLS{Segs: genSegs(&tstest.Gen{}, 40), Window: 2, Initial: 3, Target: 1, Start: time.Now()}
	var held atomic.Bool
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live/seg/2.ts" && !held.Swap(true) {
			time.Sleep(3500 * time.Millisecond) // the window moves past 3 and 4
		}
		h2.ServeHTTP(w, r)
	}))
	defer srv2.Close()
	bs, err, _ = runHLSFor(t, nil, Spec{URL: srv2.URL + "/live/index.m3u8"}, 7*time.Second, 10*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatal(err)
	}
	if _, joints := joined(bs); joints != 1 {
		t.Fatalf("%d joints after falling behind, want 1", joints)
	}
	if h2.Hits("/live/seg/3.ts") != 0 {
		t.Fatal("a segment that left the playlist was asked for")
	}
}

func TestHLSJointCrossesWorkerByteStream(t *testing.T) {
	m := JoinMark()
	if len(m) != ts.PacketSize || !IsJoinMark(m) || ts.PID(m) != ts.PIDNull {
		t.Fatal("join mark")
	}
	g := &tstest.Gen{}
	if p := g.Frames(1); IsJoinMark(p) {
		t.Fatal("a normal packet is not a joint")
	}
}

// TestHLSHungReloadEnds: a playlist body that stops after its headers is
// bounded, so the stall rule still ends the session.
func TestHLSHungReloadEnds(t *testing.T) {
	t.Parallel()
	h := &tstest.HLS{Segs: genSegs(&tstest.Gen{}, 60), Window: 5, Initial: 5, Target: 1, Start: time.Now()}
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/live/index.m3u8" && n.Add(1) > 1 {
			w.Header().Set("Content-Length", "1000")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	_, err, took := runHLSFor(t, nil, Spec{URL: srv.URL + "/live/index.m3u8"}, 40*time.Second, 2500*time.Millisecond)
	if k := KindOf(err); k != KindTransient && k != KindStall {
		t.Fatalf("ended %v after %v", err, took)
	}
	if took > 20*time.Second {
		t.Fatalf("took %v", took)
	}
}

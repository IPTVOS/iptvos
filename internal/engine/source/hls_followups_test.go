package source

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

func TestParseAudioRenditions(t *testing.T) {
	base, _ := url.Parse("http://h/m/master.m3u8")
	body := `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="English",LANGUAGE="eng",URI="a/en.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="Deutsch",LANGUAGE="deu",DEFAULT=YES,AUTOSELECT=YES,URI="a/de.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="first",NAME="One",URI="one.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="first",NAME="Two",URI="two.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="inband",NAME="Main",DEFAULT=YES
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="subs",NAME="English",URI="subs.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=3000000,AUDIO="aac",SUBTITLES="subs"
v/hi.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2000000,AUDIO="first"
v/mid.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=1000000,AUDIO="inband"
v/lo.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=500000
v/min.m3u8
`
	vs, m, err := parsePlaylist([]byte(body), base)
	if err != nil || m != nil || len(vs) != 4 {
		t.Fatalf("variants %v media %v err %v", vs, m, err)
	}
	if a := vs[0].audio; a == nil || a.uri.String() != "http://h/m/a/de.m3u8" || a.language != "deu" || !a.def {
		t.Fatalf("the DEFAULT=YES rendition: %+v", a)
	}
	if a := vs[1].audio; a == nil || a.uri.String() != "http://h/m/one.m3u8" {
		t.Fatalf("without a default, the group's first: %+v", a)
	}
	if a := vs[2].audio; a == nil || a.uri != nil {
		t.Fatalf("a rendition without URI (audio in the variant): %+v", a)
	}
	if vs[3].audio != nil {
		t.Fatalf("no group: %+v", vs[3].audio)
	}

	_, m, err = parsePlaylist([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXTINF:2,\nseg0.aac\n"), base)
	if err != nil || !strings.Contains(m.refuse, "packed audio") {
		t.Fatalf("packed audio segments: %v %q", err, m.refuse)
	}
}

// TestHLSAudioRenditionRefused: an audio rendition with packed audio or
// fMP4 segments ends the session as dead with the reason, before any
// segment is read.
func TestHLSAudioRenditionRefused(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	seg := g.Frames(25)
	for _, c := range []struct{ name, audio, want string }{
		{"packed", "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\na0.aac\n", "packed audio"},
		{"fmp4", "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:1,\na0.m4s\n", "fMP4"},
	} {
		var segHits atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/master.m3u8":
				io.WriteString(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"x\",DEFAULT=YES,URI=\"audio.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=1,AUDIO=\"a\"\nvideo.m3u8\n")
			case "/audio.m3u8":
				io.WriteString(w, c.audio)
			case "/video.m3u8":
				io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nv0.ts\n")
			default:
				segHits.Add(1)
				w.Write(seg)
			}
		}))
		_, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/master.m3u8"}, 5*time.Second, 3*time.Second)
		srv.Close()
		if KindOf(err) != KindDead || !strings.Contains(err.Error(), "audio rendition") || !strings.Contains(err.Error(), c.want) || segHits.Load() != 0 {
			t.Errorf("%s: ended %v after %d segment requests", c.name, err, segHits.Load())
		}
	}
}

// resetHLS serves a live window of segments a<seq>.ts from media sequence
// 10; after resetAt its media sequence starts again at 9 (a restarted
// packager: a step back by less than the window, onto numbers seen
// before) with segments b<seq>.ts. With lag, every other reload before the reset is a copy one
// segment older (a second server behind the first).
type resetHLS struct {
	seg     []byte
	start   time.Time
	resetAt time.Duration
	lag     bool
	same    bool  // the restarted packager names its segments as before (a<seq>.ts)
	resetTo int64 // its first media sequence number (default 9)
	n       atomic.Int64
}

func (h *resetHLS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, ".ts") {
		w.Write(h.seg)
		return
	}
	el := time.Since(h.start)
	name, first, n := "a", int64(10), 4+int64(el/time.Second)
	if el >= h.resetAt {
		name, first, n = "b", max(h.resetTo, 9), 3+int64((el-h.resetAt)/time.Second)
		if h.same {
			name = "a"
		}
	} else if h.lag && h.n.Add(1)%2 == 0 {
		first-- // the window one segment older
		n--
	}
	if n > 5 {
		first, n = first+n-5, 5
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
	for i := range n {
		fmt.Fprintf(&sb, "#EXTINF:1.000,\n%s%d.ts\n", name, first+i)
	}
	io.WriteString(w, sb.String())
}

// TestHLSSmallSequenceResetIsJoint: a media sequence that goes back by
// less than the window is a restarted packager (another segment at a
// sequence number seen before): the session joins its new segments at once
// instead of waiting for them to pass the old numbers (which stalled). A
// playlist copy one segment older is not a reset: no joint.
func TestHLSSmallSequenceResetIsJoint(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	seg := g.Frames(25)
	reset := &resetHLS{seg: seg, start: time.Now(), resetAt: 2500 * time.Millisecond}
	srv := httptest.NewServer(reset)
	defer srv.Close()
	bs, err, _ := runHLSFor(t, nil, Spec{URL: srv.URL + "/live.m3u8"}, 7*time.Second, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatalf("the session ended %v; a small reset must not stall", err)
	}
	data, joints := joined(bs)
	if joints != 1 || len(data) < 6*len(seg) {
		t.Fatalf("%d joints, %d bytes (%d segments)", joints, len(data), len(data)/len(seg))
	}

	// a restart that names and cuts its segments as before looks like an
	// older copy once; the second reload like that is a restart
	same := &resetHLS{seg: seg, start: time.Now(), resetAt: 2500 * time.Millisecond, same: true}
	srv3 := httptest.NewServer(same)
	defer srv3.Close()
	bs, err, _ = runHLSFor(t, nil, Spec{URL: srv3.URL + "/live.m3u8"}, 7*time.Second, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatalf("a restart with the same segment names: the session ended %v", err)
	}
	if _, joints := joined(bs); joints != 1 {
		t.Fatalf("a restart with the same segment names: %d joints", joints)
	}

	// a restart a little behind the last number: the window starts after
	// the last one's start but ends before its end
	behind := &resetHLS{seg: seg, start: time.Now(), resetAt: 2500 * time.Millisecond, resetTo: 12}
	srv4 := httptest.NewServer(behind)
	defer srv4.Close()
	bs, err, _ = runHLSFor(t, nil, Spec{URL: srv4.URL + "/live.m3u8"}, 7*time.Second, 2500*time.Millisecond)
	if _, joints := joined(bs); KindOf(err) != KindStopped || joints != 1 {
		t.Fatalf("a restart a little behind: ended %v, %d joints", err, joints)
	}

	lag := &resetHLS{seg: seg, start: time.Now(), resetAt: time.Hour, lag: true}
	srv2 := httptest.NewServer(lag)
	defer srv2.Close()
	bs, err, _ = runHLSFor(t, nil, Spec{URL: srv2.URL + "/live.m3u8"}, 5*time.Second, 2500*time.Millisecond)
	if KindOf(err) != KindStopped {
		t.Fatalf("lagging copies: the session ended %v", err)
	}
	if data, joints := joined(bs); joints != 0 || len(data) < 4*len(seg) {
		t.Fatalf("lagging copies: %d joints, %d segments", joints, len(data)/len(seg))
	}
}

// TestHLSNeedsWorker: with HLSTLSInWorker an HTTP playlist that leads to
// HTTPS (a variant, a segment, a redirect) ends at once with
// ErrNeedsWorker, without asking the HTTPS address, and the reader
// remembers it.
func TestHLSNeedsWorker(t *testing.T) {
	t.Parallel()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nhttps://tls.invalid/v.m3u8\n")
		case "/media.m3u8":
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nhttps://tls.invalid/s0.ts\n")
		case "/moved.m3u8":
			http.Redirect(w, r, "https://tls.invalid/live.m3u8", http.StatusFound)
		}
	}))
	defer srv.Close()
	for _, p := range []string{"/master.m3u8", "/media.m3u8", "/moved.m3u8"} {
		rd := NewReader()
		rd.HLSTLSInWorker = true
		spec := Spec{URL: srv.URL + p}
		_, err, took := runHLSFor(t, rd, spec, 5*time.Second, 3*time.Second)
		if !errors.Is(err, ErrNeedsWorker) || !rd.NeedsWorker(spec) || took > 2*time.Second {
			t.Errorf("%s: ended %v after %v, remembered %v", p, err, took, rd.NeedsWorker(spec))
		}
		if rd.NeedsWorker(Spec{URL: srv.URL + "/other.m3u8"}) {
			t.Error("another source was marked")
		}
	}
	rd := NewReader() // without the flag the reader asks the HTTPS address itself
	_, err, _ := runHLSFor(t, rd, Spec{URL: srv.URL + "/master.m3u8"}, 5*time.Second, 3*time.Second)
	if errors.Is(err, ErrNeedsWorker) {
		t.Fatalf("without HLSTLSInWorker: %v", err)
	}
}

// TestHLSLongerWindowIsNoRestart: a playlist whose window starts earlier
// but also moved on (an edge with more DVR) adds its new segments without
// a joint and without repeating any.
func TestHLSLongerWindowIsNoRestart(t *testing.T) {
	base, _ := url.Parse("http://h/live.m3u8")
	pl := func(first, last int) *hlsMedia {
		var sb strings.Builder
		fmt.Fprintf(&sb, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
		for i := first; i <= last; i++ {
			fmt.Fprintf(&sb, "#EXTINF:1,\ns%d.ts\n", i)
		}
		_, m, err := parsePlaylist([]byte(sb.String()), base)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	s := &hlsSession{r: NewReader(), resume: "x"}
	tr := s.track(base, false)
	tr.start(pl(100, 105))
	tr.queue = nil // played
	if n := tr.add(pl(95, 106)); n != 1 || len(tr.queue) != 1 || tr.queue[0].seq != 106 || tr.queue[0].disc {
		t.Fatalf("added %d, queue %+v", n, tr.queue)
	}
	if n := tr.add(pl(95, 107)); n != 1 || tr.queue[1].seq != 107 || tr.queue[1].disc {
		t.Fatalf("added %d, queue %+v", n, tr.queue)
	}
}

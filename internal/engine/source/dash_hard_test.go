package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestDASHLiveEnds: a live presentation ends (its manifest becomes static
// and names what was really written). The session plays what is left and
// ends as ended; the next one does not play the recording.
func TestDASHLiveEnds(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"number", "time"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			d := &tstest.DASH{}
			srv := dashServer(t, d, nil)
			go func() {
				time.Sleep(6 * time.Second)
				d.End()
			}()
			rd := NewReader()
			spec := Spec{URL: srv.URL + "/dash/" + mode + "/1/manifest.mpd"}
			p := playDASH(t, rd, spec, 40*time.Second)
			if KindOf(p.err) != KindEnded || p.took > 25*time.Second || len(p.video) < 50 {
				t.Fatalf("ended %v after %v with %d pictures, want ended within 25 s", p.err, p.took, len(p.video))
			}
			p.check(t, 0)
			for range 2 {
				again := playDASH(t, rd, spec, 10*time.Second)
				if KindOf(again.err) != KindEnded || len(again.video)+len(again.audio) != 0 || again.took > 2*time.Second {
					t.Fatalf("the session after the end: %v after %v with %d pictures, want ended at once with none", again.err, again.took, len(again.video))
				}
			}
			// a presentation that was over from the start is the operator's
			// choice: it plays, from its beginning, every time
			spec.URL = srv.URL + "/dash/static/1/manifest.mpd"
			for range 2 {
				whole := playDASH(t, rd, spec, 20*time.Second)
				if KindOf(whole.err) != KindEnded || len(whole.video) == 0 || whole.video[0].mark != 0 {
					t.Fatalf("a static presentation: %v with %d pictures", whole.err, len(whole.video))
				}
			}
		})
	}
}

// TestDASHPause: a source that stands still and is asked again and again
// sends nothing twice.
func TestDASHPause(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{}
	srv := dashServer(t, d, nil)
	rd := NewReader()
	spec := Spec{URL: srv.URL + "/dash/time/1/manifest.mpd"}
	go func() {
		time.Sleep(5 * time.Second)
		d.Freeze()
	}()
	seen := map[uint64]bool{}
	began := time.Now()
	sessions := 0
	for time.Since(began) < 22*time.Second {
		p := playDASH(t, rd, spec, 22*time.Second-time.Since(began))
		sessions++
		for _, f := range p.video {
			if seen[f.mark] {
				t.Fatalf("session %d sent the picture of %d again", sessions, f.mark)
			}
			seen[f.mark] = true
		}
		if sessions > 1 && len(p.video) != 0 && KindOf(p.err) != KindStopped {
			t.Fatalf("session %d: %d pictures from a source that stands still (%v)", sessions, len(p.video), p.err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if sessions < 2 || len(seen) < 50 {
		t.Fatalf("%d sessions, %d pictures", sessions, len(seen))
	}
}

func allocated(f func()) (mb float64) {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return float64(b.TotalAlloc-a.TotalAlloc) / (1 << 20)
}

// TestDASHHostileManifest: what a manifest can make of little text: long
// addresses from a template, lists over many periods, many representations.
// Refused, or built within bounds.
func TestDASHHostileManifest(t *testing.T) {
	base, _ := url.Parse("http://source.example/a/b.mpd")
	now := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	build := func(t *testing.T, body string) (segs int, mb float64, err error) {
		mb = allocated(func() {
			var v *dashView
			if v, err = parseMPD([]byte(body), base); err != nil {
				return
			}
			d := &dashState{s: &hlsSession{spec: Spec{}}, view: v, base: base, anchors: map[string]time.Duration{}}
			main, audio, why := d.layout(v.periods[len(v.periods)-1])
			if main == nil {
				err = errors.New(why)
				return
			}
			d.sound, d.split = main.audio, audio != nil
			var m *hlsMedia
			if m, err = d.build(0, now); err == nil {
				segs = len(m.segs)
			}
		})
		if err != nil && len(err.Error()) > 300 {
			t.Fatalf("a reason of %d bytes", len(err.Error()))
		}
		return segs, mb, err
	}
	period := `<AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="1"/></Representation></AdaptationSet></Period>`
	t.Run("template", func(t *testing.T) {
		for _, c := range []struct{ id, times int }{{200, 100}, {2000, 500}, {4000, 1000}} {
			body := `<MPD type="dynamic" availabilityStartTime="2027-01-01T00:00:00Z"><Period start="PT0S"><AdaptationSet contentType="video"><Representation id="` + strings.Repeat("x", c.id) + `" bandwidth="1" codecs="avc1.64001f" mimeType="video/mp4">
<SegmentTemplate media="` + strings.Repeat("$RepresentationID$", c.times) + `$Number$.m4s" initialization="i.mp4" duration="2" timescale="1"/></Representation></AdaptationSet></Period></MPD>`
			n, mb, err := build(t, body)
			if err == nil || mb > 8 {
				t.Fatalf("an id of %d bytes %d times in the template: %d segments, %.1f MB, %v; want a refusal that costs little", c.id, c.times, n, mb, err)
			}
		}
		// static: the whole presentation is listed, so the text of all
		// addresses together is bounded
		body := `<MPD type="static" mediaPresentationDuration="PT40000S"><Period><AdaptationSet mimeType="video/mp4"><Representation id="` + strings.Repeat("x", 250) + `" bandwidth="1"><SegmentTemplate media="` + strings.Repeat("$RepresentationID$", 30) + `$Number$.m4s" duration="1"/></Representation></AdaptationSet></Period></MPD>`
		if n, mb, err := build(t, body); err == nil || mb > 64 {
			t.Fatalf("40,000 addresses of 7.5 KB: %d segments, %.1f MB, %v", n, mb, err)
		}
	})
	t.Run("periods", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`<MPD type="dynamic" availabilityStartTime="2026-12-01T00:00:00Z">`)
		for i := range 1000 {
			fmt.Fprintf(&sb, `<Period id="%d" start="PT%dS">`+period, i, i*64)
		}
		sb.WriteString(`</MPD>`)
		n, mb, err := build(t, sb.String())
		if err != nil || n != dashWindow || mb > 16 {
			t.Fatalf("live with 1000 periods: %d segments, %.1f MB, %v", n, mb, err)
		}
		again := strings.Replace(sb.String(), `</MPD>`, strings.Repeat(`<Period>`+period, 100)+`</MPD>`, 1)
		if _, mb, err := build(t, again); err == nil || mb > 16 {
			t.Fatalf("1100 periods: %.1f MB, %v, want a refusal", mb, err)
		}
		for _, periods := range []int{2, 20} {
			sb.Reset()
			sb.WriteString(`<MPD type="static">`)
			for i := range periods {
				fmt.Fprintf(&sb, `<Period id="%d" duration="PT30000S">`+period, i)
			}
			sb.WriteString(`</MPD>`)
			if n, mb, err := build(t, sb.String()); err == nil || mb > 64 {
				t.Fatalf("static, %d periods of 30,000 segments: %d segments, %.1f MB, %v; want too long", periods, n, mb, err)
			}
		}
	})
	t.Run("representations", func(t *testing.T) {
		var sb strings.Builder
		sb.WriteString(`<MPD type="dynamic" availabilityStartTime="2026-12-01T00:00:00Z"><Period start="PT0S"><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="$RepresentationID$-$Number$.m4s" duration="1"/>`)
		for i := range 150000 {
			fmt.Fprintf(&sb, `<Representation id="%d" bandwidth="%d"/>`, i, i)
		}
		sb.WriteString(`</AdaptationSet></Period></MPD>`)
		if _, mb, err := build(t, sb.String()); err == nil || mb > 16 {
			t.Fatalf("150,000 representations: %.1f MB, %v, want a refusal that costs little", mb, err)
		}
	})
	t.Run("words", func(t *testing.T) {
		for _, body := range []string{
			`<MPD type="dynamic" availabilityStartTime="2026-12-01T00:00:00Z"><Period start="PT0S"><AdaptationSet mimeType="video/` + strings.Repeat("A", 1<<20) + `"><Representation id="v" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`,
			`<MPD type="dynamic" availabilityStartTime="2026-12-01T00:00:00Z"><Period start="PT0S"><AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1" codecs="` + strings.Repeat("B", 1<<20) + `"><SegmentTemplate media="$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`,
			`<MPD><` + strings.Repeat("C", 1<<20) + `></MPD>`,
		} {
			_, err := DescribeDASH([]byte(body), base, 0, now)
			if err == nil || len(err.Error()) > 300 {
				t.Fatalf("a name of 1 MB: a reason of %d bytes", len(fmt.Sprint(err)))
			}
		}
	})
}

// heads records what requests to a host carried.
type heads struct {
	mu    sync.Mutex
	asked int
	got   map[string]string
}

func (h *heads) note(r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	if h.got == nil {
		h.got = map[string]string{}
	}
	for _, k := range []string{"Cookie", "Authorization", "X-Token", "User-Agent", "Referer"} {
		if v := r.Header.Get(k); v != "" {
			h.got[k] = v
		}
	}
}

func (h *heads) has(k string) bool { h.mu.Lock(); defer h.mu.Unlock(); return h.got[k] != "" }
func (h *heads) count() int        { h.mu.Lock(); defer h.mu.Unlock(); return h.asked }

var secretSpec = Spec{UserAgent: "player/1", Cookie: "session=SECRET", Headers: map[string]string{"Authorization": "Bearer SECRET", "X-Token": "SECRET", "Referer": "http://portal.example/"}}

// TestDASHTiming: the manifest's time servers get the user agent and nothing
// else of the source's, only the first three are asked, and all of them
// together hold the start up for 3 s at most.
func TestDASHTiming(t *testing.T) {
	t.Parallel()
	var h heads
	clock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.note(r)
		if strings.HasPrefix(r.URL.Path, "/hang") {
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
			}
			return
		}
		io.WriteString(w, "not a time")
	}))
	defer clock.Close()
	d := &tstest.DASH{}
	var timing atomic.Value
	srv := dashServer(t, d, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/manifest.mpd") {
				next.ServeHTTP(w, r)
				return
			}
			body := d.Manifest("number")
			i := strings.Index(body, "<UTCTiming")
			body = body[:i] + timing.Load().(string) + body[i:]
			// (without the entry of its own that answers)
			if a := strings.LastIndex(body, "<UTCTiming schemeIdUri=\"urn:mpeg:dash:utc:http-iso"); a >= 0 {
				b := a + strings.Index(body[a:], "/>") + 2
				body = body[:a] + body[b:]
			}
			w.Header().Set("Content-Type", "application/dash+xml")
			io.WriteString(w, body)
		})
	})
	entries := func(n int, path string) string {
		var sb strings.Builder
		for i := range n {
			fmt.Fprintf(&sb, `<UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-xsdate:2014" value="%s%s%d"/>`, clock.URL, path, i)
		}
		return sb.String()
	}
	spec := secretSpec
	spec.URL = srv.URL + "/dash/number/1/manifest.mpd"
	timing.Store(entries(300, "/t"))
	p := playDASH(t, nil, spec, 4*time.Second)
	if KindOf(p.err) != KindStopped || len(p.video) == 0 {
		t.Fatalf("ended %v with %d pictures", p.err, len(p.video))
	}
	if n := h.count(); n != 3 {
		t.Fatalf("%d time servers asked, want the first 3", n)
	}
	for _, k := range []string{"Cookie", "Authorization", "X-Token", "Referer"} {
		if h.has(k) {
			t.Fatalf("the time server got the source's %s", k)
		}
	}
	if !h.has("User-Agent") {
		t.Fatal("the time server got no user agent")
	}
	timing.Store(entries(6, "/hang"))
	p = playDASH(t, nil, spec, 8*time.Second)
	if len(p.video) == 0 || p.video[0].at > 5*time.Second {
		t.Fatalf("time servers that do not answer: %d pictures (%v)", len(p.video), p.err)
	}
}

// TestDASHOtherHost: a BaseURL on another host than the channel's gets the
// user agent and the referer, not the cookie or the operator's headers; the
// channel's own host gets them.
func TestDASHOtherHost(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{}
	var own, other heads
	var cdn string
	srv := dashServer(t, d, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host, _, _ := net.SplitHostPort(r.Host)
			if host == "localhost" {
				other.note(r)
			} else {
				own.note(r)
			}
			if !strings.HasSuffix(r.URL.Path, "/manifest.mpd") {
				next.ServeHTTP(w, r)
				return
			}
			body := d.Manifest("number")
			i := strings.Index(body, "<Period")
			w.Header().Set("Content-Type", "application/dash+xml")
			io.WriteString(w, body[:i]+"<BaseURL>"+cdn+"/dash/number/1/</BaseURL>"+body[i:])
		})
	})
	cdn = strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	spec := secretSpec
	spec.URL = srv.URL + "/dash/number/1/manifest.mpd"
	p := playDASH(t, nil, spec, 4*time.Second)
	if KindOf(p.err) != KindStopped || len(p.video) == 0 || other.count() == 0 {
		t.Fatalf("ended %v with %d pictures, %d requests to the other host", p.err, len(p.video), other.count())
	}
	for _, k := range []string{"Cookie", "Authorization", "X-Token"} {
		if other.has(k) {
			t.Fatalf("the other host got the source's %s", k)
		}
		if !own.has(k) {
			t.Fatalf("the channel's own host got no %s", k)
		}
	}
	if !other.has("User-Agent") || !other.has("Referer") {
		t.Fatal("the other host got no user agent or referer")
	}
}

// TestDASHLateSource: segments that are there much later than the
// manifest's clock says: the distance is learned at the edge, and the next
// session starts with it.
func TestDASHLateSource(t *testing.T) {
	t.Parallel()
	for _, ahead := range []time.Duration{9 * time.Second, 13 * time.Second, 45 * time.Second} {
		t.Run(ahead.String(), func(t *testing.T) {
			t.Parallel()
			d := &tstest.DASH{SegDur: 2 * time.Second, Ahead: ahead}
			srv := dashServer(t, d, nil)
			rd := NewReader()
			spec := Spec{URL: srv.URL + "/dash/edge/1/manifest.mpd"}
			began := time.Now()
			pictures, sessions := 0, 0
			for time.Since(began) < 40*time.Second {
				p := playDASH(t, rd, spec, 40*time.Second-time.Since(began))
				pictures += len(p.video)
				sessions++
			}
			if pictures < 15*25 || sessions > 4 {
				t.Fatalf("segments %v late: %d pictures in 40 s over %d sessions", ahead, pictures, sessions)
			}
			p := playDASH(t, rd, spec, 6*time.Second)
			if KindOf(p.err) != KindStopped || len(p.video) < 2*25 {
				t.Fatalf("the session after: %v with %d pictures in 6 s", p.err, len(p.video))
			}
			p.check(t, time.Second)
		})
	}
}

// TestDASHMovingPeriod: a packager that moves the start of its one period
// along with the window, while the times of its samples go on: a segment
// keeps its place in time from one manifest to the next.
func TestDASHMovingPeriod(t *testing.T) {
	base, _ := url.Parse("http://source.example/a/b.mpd")
	manifest := func(start, first int) string {
		var sb strings.Builder
		fmt.Fprintf(&sb, `<MPD type="dynamic" availabilityStartTime="2027-01-01T00:00:00Z" minimumUpdatePeriod="PT2S"><Period id="0" start="PT%dS"><AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1" codecs="avc1.64001f"><SegmentList timescale="1000" duration="2000" startNumber="%d"><Initialization sourceURL="init.mp4"/>`, start, first)
		for i := range 5 {
			fmt.Fprintf(&sb, `<SegmentURL media="s%d.m4s"/>`, first+i)
		}
		sb.WriteString(`</SegmentList></Representation></AdaptationSet></Period></MPD>`)
		return sb.String()
	}
	d := &dashState{s: &hlsSession{spec: Spec{}}, base: base, anchors: map[string]time.Duration{}}
	shifts := map[string]int64{}
	seqs := map[string]int64{}
	for step := range 6 {
		v, err := parseMPD([]byte(manifest(50+2*step, 26+step)), base)
		if err != nil {
			t.Fatal(err)
		}
		d.view = v
		d.reads++
		m, err := d.build(0, time.Date(2027, 1, 1, 0, 2, 0, 0, time.UTC))
		if err != nil || len(m.segs) != 5 {
			t.Fatalf("step %d: %v, %d segments", step, err, len(m.segs))
		}
		for _, s := range m.segs {
			name := s.uri.Path
			if was, ok := shifts[name]; ok && (was != s.shift || seqs[name] != s.seq) {
				t.Fatalf("step %d: %s moved from %d to %d in time (number %d, then %d)", step, name, was, s.shift, seqs[name], s.seq)
			}
			shifts[name], seqs[name] = s.shift, s.seq
			if s.shift != m.segs[0].shift {
				t.Fatalf("step %d: two segments of one period moved differently", step)
			}
		}
	}
	if len(shifts) != 10 {
		t.Fatalf("%d segments seen, want 10", len(shifts))
	}
}

// TestDASHReloadFloor: a large manifest is read less often.
func TestDASHReloadFloor(t *testing.T) {
	for _, c := range []struct {
		size int
		age  time.Duration
		due  bool
	}{
		{10 << 10, 900 * time.Millisecond, true},
		{1 << 20, 1500 * time.Millisecond, false},
		{1 << 20, 2100 * time.Millisecond, true},
		{8 << 20, 10 * time.Second, false},
		{8 << 20, 17 * time.Second, true},
	} {
		d := &dashState{view: &dashView{update: 500 * time.Millisecond}, target: time.Second, size: c.size, at: time.Now().Add(-c.age)}
		if got := d.due(false); got != c.due {
			t.Errorf("a manifest of %d KB read %v ago: due %v, want %v", c.size>>10, c.age, got, c.due)
		}
	}
}

// FuzzMPDSession goes where FuzzMPD does not: the list a session builds over
// all periods of a manifest, the size of what one list holds, how long it
// takes, and the reason a refusal gives.
func FuzzMPDSession(f *testing.F) {
	d := &tstest.DASH{}
	for _, mode := range []string{"number", "time", "periods", "drm", "static"} {
		f.Add([]byte(d.Manifest(mode)), int64(0))
	}
	f.Add([]byte(`<MPD type="dynamic" availabilityStartTime="2025-12-31T00:00:00Z"><Period start="PT0S"><AdaptationSet contentType="video"><Representation id="`+strings.Repeat("x", 200)+`" bandwidth="1"><SegmentTemplate media="`+strings.Repeat("$RepresentationID$", 20)+`$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`), int64(0))
	var sb strings.Builder
	sb.WriteString(`<MPD type="static">`)
	for range 40 {
		sb.WriteString(`<Period duration="PT50000S"><AdaptationSet mimeType="video/mp4"><Representation id="v" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="1"/></Representation></AdaptationSet></Period>`)
	}
	sb.WriteString(`</MPD>`)
	f.Add([]byte(sb.String()), int64(0))
	f.Add([]byte(`<MPD><Period><AdaptationSet mimeType="video/`+strings.Repeat("A", 5000)+`"><Representation id="v" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="2"/></Representation></AdaptationSet></Period></MPD>`), int64(0))
	base, _ := url.Parse("http://source.example/a/b.mpd")
	f.Fuzz(func(t *testing.T, body []byte, limit int64) {
		if len(body) > 64<<10 {
			return // the bounds below are for small manifests
		}
		v, err := parseMPD(body, base)
		if err != nil {
			if len(err.Error()) > 400 {
				t.Fatalf("an error of %d bytes", len(err.Error()))
			}
			return
		}
		if len(v.periods) == 0 {
			return
		}
		now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
		st := &dashState{s: &hlsSession{spec: Spec{HLSMaxBandwidth: limit}}, view: v, base: base, anchors: map[string]time.Duration{}}
		main, audio, why := st.layout(v.periods[len(v.periods)-1])
		if len(why) > 400 {
			t.Fatalf("a reason of %d bytes", len(why))
		}
		if main == nil {
			return
		}
		st.sound, st.split = main.audio, audio != nil
		began := time.Now()
		m, err := st.build(0, now)
		if took := time.Since(began); took > 2*time.Second {
			t.Fatalf("a list took %v", took)
		}
		if err != nil {
			if len(err.Error()) > 400 {
				t.Fatalf("an error of %d bytes", len(err.Error()))
			}
			return
		}
		if !v.static && len(m.segs) > dashWindow || len(m.segs) > dashMaxStatic {
			t.Fatalf("a list of %d segments (static %v)", len(m.segs), v.static)
		}
		total := 0
		for _, s := range m.segs {
			if len(s.uri.String()) > 2*mpdMaxAddress {
				t.Fatalf("an address of %d bytes", len(s.uri.String()))
			}
			total += len(s.uri.String())
		}
		if total > 2*mpdMaxText+len(m.segs)*(len(base.String())+16) {
			t.Fatalf("a manifest of %d bytes made addresses of %d bytes for %d segments", len(body), total, len(m.segs))
		}
	})
}

// TestDASHMemory: manifests of nearly 8 MB, each made to cost as much as one
// element or attribute can: what parsing and listing them keeps at its
// highest, the 8 MB of the manifest itself not counted.
func TestDASHMemory(t *testing.T) {
	const size = 8<<20 - 4096
	fill := func(head, unit, tail string, most int) string {
		n := min((size-len(head)-len(tail))/len(unit), most)
		return head + strings.Repeat(unit, n) + tail
	}
	live := `<MPD type="dynamic" availabilityStartTime="2026-12-01T00:00:00Z">`
	rep := `<Representation id="v" bandwidth="1"><SegmentTemplate media="$Number$.m4s" duration="1"/></Representation>`
	video := `<Period start="PT0S"><AdaptationSet mimeType="video/mp4">`
	end := `</AdaptationSet></Period></MPD>`
	long := strings.Repeat("a", 2000)
	deep := strings.Repeat("$Number$", 900)
	now := time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC)
	base, _ := url.Parse("http://source.example/a/b.mpd")
	for name, body := range map[string]string{
		"attributes":          fill(live[:len(live)-1], ` a=""`, `>`+video+rep+end, 1<<30),
		"attributes, many":    fill(live, `<a`+strings.Repeat(` a=""`, 4000)+`/>`, video+rep+end, 1<<30),
		"adaptation sets":     fill(live+`<Period start="PT0S">`, `<AdaptationSet/>`, rep+`</Period></MPD>`, 1<<30),
		"sets at the limit":   fill(live+`<Period start="PT0S">`, `<AdaptationSet>`+strings.Repeat(`<Role value="a"/>`, 40)+`</AdaptationSet>`, `<AdaptationSet mimeType="video/mp4">`+rep+end, 4000),
		"timeline":            fill(live+video+`<Representation id="v" bandwidth="1"><SegmentTemplate media="$Time$.m4s"><SegmentTimeline>`, `<S t="1" d="1"/>`, `</SegmentTimeline></SegmentTemplate></Representation>`+end, mpdMaxElements-100),
		"list":                fill(`<MPD type="static">`+video+`<Representation id="v" bandwidth="1"><SegmentList duration="1">`, `<SegmentURL media="`+strings.Repeat("a", 130)+`"/>`, `</SegmentList></Representation>`+end, dashMaxStatic),
		"representations":     fill(live+`<BaseURL>/`+long+`/</BaseURL>`+video, `<Representation id="v" bandwidth="1"><BaseURL>`+long[:1900]+`</BaseURL><SegmentTemplate media="$Number$.m4s" duration="1"/></Representation>`, end, mpdMaxReps),
		"relative addresses":  fill(live+`<BaseURL>/`+long[:1900]+`/</BaseURL>`+video, `<Representation id="v" bandwidth="1"><BaseURL>a</BaseURL><SegmentTemplate media="$Number$.m4s" duration="1"/></Representation>`, end, mpdMaxReps),
		"static, long base":   `<MPD type="static" mediaPresentationDuration="PT49000S"><BaseURL>/` + long[:1900] + `/</BaseURL>` + video + rep + end,
		"static, two tracks":  `<MPD type="static" mediaPresentationDuration="PT49000S"><BaseURL>/` + long[:120] + `/</BaseURL>` + video + rep + `</AdaptationSet><AdaptationSet mimeType="audio/mp4">` + rep + end,
		"static, long name":   `<MPD type="static" mediaPresentationDuration="PT49000S">` + video + `<Representation id="v" bandwidth="1"><SegmentTemplate media="` + long[:320] + `$Number$.m4s" duration="1"/></Representation>` + end,
		"escaped":             `<MPD type="static" mediaPresentationDuration="PT49000S">` + video + `<Representation id="v" bandwidth="1"><SegmentTemplate media="` + strings.Repeat("%41", 100) + `$Number$.m4s" duration="1"/></Representation>` + end,
		"templates":           fill(live+video, `<Representation id="v" bandwidth="1"><SegmentTemplate media="`+deep[:1900]+`" duration="1"/></Representation>`, end, mpdMaxReps),
		"names of 4 MB":       live + `<Period start="PT0S"><AdaptationSet mimeType="` + strings.Repeat("V", 4<<20) + `" codecs="` + strings.Repeat("C", 3<<20) + `">` + strings.Repeat(`<Representation id="v" bandwidth="1"/>`, 4000) + end,
		"properties and reps": live + video + strings.Repeat(`<EssentialProperty schemeIdUri="x"/>`, 100000) + strings.Repeat(rep, 4000) + end,
		"time servers":        fill(live, `<UTCTiming schemeIdUri="urn:mpeg:dash:utc:direct:2014" value="x"/>`, video+rep+end, 1<<30),
		"periods":             strings.Repeat(" ", 10) + live + strings.Repeat(`<Period id="`+long[:250]+`" start="PT1S"><AdaptationSet mimeType="video/mp4">`+rep+`</AdaptationSet></Period>`, 1000) + `</MPD>`,
	} {
		t.Run(name, func(t *testing.T) {
			defer debug.SetGCPercent(debug.SetGCPercent(5))
			var a runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&a)
			var top atomic.Uint64
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				for {
					var m runtime.MemStats
					runtime.ReadMemStats(&m)
					top.Store(max(top.Load(), m.HeapAlloc))
					select {
					case <-stop:
						return
					case <-time.After(2 * time.Millisecond):
					}
				}
			}()
			began := time.Now()
			segs := 0
			v, err := parseMPD([]byte(body), base)
			if err == nil {
				d := &dashState{s: &hlsSession{spec: Spec{}}, view: v, base: base, anchors: map[string]time.Duration{}}
				if main, audio, _ := d.layout(v.periods[len(v.periods)-1]); main != nil {
					d.sound, d.split = main.audio, audio != nil
					var m *hlsMedia
					if m, err = d.build(0, now); err == nil {
						segs = len(m.segs)
					}
					if d.split && err == nil {
						var am *hlsMedia
						am, err = d.build(1, now)
						runtime.KeepAlive(am)
					}
					runtime.KeepAlive(m)
				}
				runtime.KeepAlive(d)
			}
			took := time.Since(began)
			close(stop)
			<-stopped
			mb := (float64(top.Load()) - float64(a.HeapAlloc)) / (1 << 20)
			t.Logf("%.1f MB manifest: %.0f MB at the highest, %v, %d segments, %.120v", float64(len(body))/(1<<20), mb, took.Round(time.Millisecond), segs, err)
			// half a second at most in the stream server; with -race, the
			// garbage collector at its busiest and a loaded machine 10 s
			if mb > 72 || took > 40*time.Second {
				t.Errorf("%.0f MB at the highest in %v, want 72 MB and 40 s at most", mb, took)
			}
		})
	}
}

// TestDASHPeriodCodecs: a period with other codecs (an advertisement) begins
// after a joint, and no program map names a stream of the one period beside
// a stream of the other, whichever track is read faster.
func TestDASHPeriodCodecs(t *testing.T) {
	const vPID, aPID, pmtPID = 0x100, 0x101, 0x1000
	track := func(pid uint16, period int, typ byte) hlsChunk {
		b := make([]byte, 0, 27*ts.PacketSize)
		table := make([]byte, ts.PacketSize)
		ts.BuildPAT(table, 1, pmtPID, 0, 0)
		b = append(b, table...)
		if !ts.BuildPMT(table, pmtPID, ts.PMT{Program: 1, PCRPID: pid, Streams: []ts.Stream{{Type: typ, PID: pid}}}, 0, 0) {
			t.Fatal("no PMT")
		}
		b = append(b, table...)
		id := byte(0xE0)
		if pid == aPID {
			id = 0xC0
		}
		for i := range 25 { // a second of PES packets, one in each packet
			at := int64(period)*90000 + int64(i)*3600
			pes := []byte{0x47, 0x40 | byte(pid>>8), byte(pid), 0x10 | byte(i&0x0F), 0, 0, 1, id, 0, 0, 0x80, 0x80, 5,
				0x21 | byte(at>>29)&0x0E, byte(at >> 22), 0x01 | byte(at>>14), byte(at >> 7), 0x01 | byte(at<<1)}
			b = append(b, append(pes, make([]byte, ts.PacketSize-len(pes))...)...)
		}
		return hlsChunk{b: append(GetBatch(64), b...)}
	}
	kinds := [][2]byte{{0x1B, 0x0F}, {0x24, 0x81}, {0x1B, 0x0F}, {0x24, 0x0F}, {0x24, 0x81}}
	for name, slow := range map[string]uint16{"picture behind": vPID, "sound behind": aPID} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			s := &hlsSession{r: NewReader(), ctx: ctx, end: cancel, batchN: 64}
			s.dash = &dashState{s: s}
			v, a, out := make(chan hlsChunk, 1), make(chan hlsChunk, 1), make(chan hlsChunk, 1)
			feed := func(ch chan<- hlsChunk, pid uint16, which int) {
				defer close(ch)
				for i, k := range kinds {
					if pid == slow {
						time.Sleep(20 * time.Millisecond)
					}
					if i > 0 {
						ch <- hlsChunk{joint: true}
					}
					ch <- track(pid, i, k[which])
				}
			}
			go feed(v, vPID, 0)
			go feed(a, aPID, 1)
			go s.mux(v, a, out, func() time.Duration { return time.Second }, "")
			period, maps, frames := 0, 0, 0
			for c := range out {
				if c.joint {
					if maps == 0 || frames < 40 {
						t.Fatalf("period %d: %d program maps and %d frames before its end", period, maps, frames)
					}
					period, maps, frames = period+1, 0, 0
					continue
				}
				for p := c.b; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
					pkt := p[:ts.PacketSize]
					if ts.PID(pkt) != pmtPID {
						if _, _, ok := ts.PESTimes(pkt); ok {
							frames++
						}
						continue
					}
					var sec ts.Section
					b, _ := sec.Write(pkt)
					pm, ok := ts.ParsePMT(b)
					if !ok || len(pm.Streams) != 2 || pm.Streams[0].Type != kinds[period][0] || pm.Streams[1].Type != kinds[period][1] {
						t.Fatalf("period %d: a program map with %+v, want %#x", period, pm.Streams, kinds[period])
					}
					maps++
				}
			}
			if period != len(kinds)-1 || maps == 0 {
				t.Fatalf("%d joints, %d program maps after the last, want %d joints", period, maps, len(kinds)-1)
			}
		})
	}
}

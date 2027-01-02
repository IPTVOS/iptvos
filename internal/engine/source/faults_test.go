package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// faultSource serves the test sources' fault routes, fast.
func faultSource(t *testing.T, f *tstest.Faults, wrap func(http.Handler) http.Handler) *httptest.Server {
	t.Helper()
	if f.Pace == 0 {
		f.Pace = 2 * time.Millisecond
	}
	mux := http.NewServeMux()
	f.Register(mux)
	var h http.Handler = mux
	if wrap != nil {
		h = wrap(mux)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// readCounted reads spec for d and returns the packets, the counts and how
// the session ended.
func readCounted(t *testing.T, spec Spec, d time.Duration) ([][]byte, ts.Faults, error) {
	t.Helper()
	var c Counters
	ctx, cancel := context.WithTimeout(WithCounters(context.Background(), &c), d)
	defer cancel()
	var mu sync.Mutex
	var got [][]byte
	err := NewReader().Run(ctx, spec, func() time.Duration { return 2 * time.Second }, func(b []byte) {
		mu.Lock()
		got = append(got, append([]byte(nil), b...))
		mu.Unlock()
		PutBatch(b)
	})
	mu.Lock()
	defer mu.Unlock()
	return got, c.Load(), err
}

// sent is every packet the pattern of channel n has in its first frames.
func sent(n, frames int) map[string]bool {
	gen := &tstest.Gen{Base: int64(n) * 1_000_000}
	out := map[string]bool{}
	b := gen.Frames(frames)
	for i := 0; i < len(b); i += ts.PacketSize {
		out[string(b[i:i+ts.PacketSize])] = true
	}
	return out
}

// A packet that is missing whole leaves nothing but a gap in a counter: it
// is counted once the picture's PID has shown that its counter can be
// believed, and is proof of nothing.
func TestLostPacketsAreCounted(t *testing.T) {
	t.Parallel()
	srv := faultSource(t, &tstest.Faults{Every: 300}, nil)
	_, f, err := readCounted(t, Spec{URL: srv.URL + "/lose/4.ts"}, 5*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("ended %v", err)
	}
	if f.Lost < 2 || f.Proven() != 0 || f.Realigned != 0 {
		t.Fatalf("counted %+v, want gaps and nothing else", f)
	}
}

// TestDamagedSourcesStayOnTheGrid: whatever a source does to its packets,
// what is handed on is whole packets that the source sent, and the session's
// counters say what was wrong.
func TestDamagedSourcesStayOnTheGrid(t *testing.T) {
	t.Parallel()
	srv := faultSource(t, &tstest.Faults{Every: 10}, nil)
	for _, c := range []struct {
		route string
		check func(f ts.Faults) bool
		want  string
	}{
		{"torn", func(f ts.Faults) bool { return f.Dropped >= 5 && f.Realigned >= 5 && f.Flagged == 0 }, "dropped packets and realignments"},
		{"flip", func(f ts.Faults) bool { return f.Dropped >= 5 && f.Realigned == 0 }, "dropped packets, no realignment"},
		{"wide192", func(f ts.Faults) bool { return f == ts.Faults{} }, "nothing"},
		{"wide204", func(f ts.Faults) bool { return f == ts.Faults{} }, "nothing"},
	} {
		t.Run(c.route, func(t *testing.T) {
			t.Parallel()
			got, f, err := readCounted(t, Spec{URL: srv.URL + "/" + c.route + "/3.ts"}, 1500*time.Millisecond)
			if KindOf(err) != KindStopped {
				t.Fatalf("ended %v", err)
			}
			data, _ := joined(got)
			if len(data) < 200*ts.PacketSize || len(data)%ts.PacketSize != 0 {
				t.Fatalf("%d bytes", len(data))
			}
			real := sent(3, 2000)
			strange := 0
			for i := 0; i < len(data); i += ts.PacketSize {
				if !real[string(data[i:i+ts.PacketSize])] {
					strange++
				}
			}
			// a packet cut short exactly at the end of a read is filled up
			// from the next one (ts.Aligner); nothing else may be made up
			if strange > 0 && c.route != "torn" || strange > int(f.Realigned) {
				t.Fatalf("%d of %d packets were never sent (%+v)", strange, len(data)/ts.PacketSize, f)
			}
			if !c.check(f) {
				t.Fatalf("counted %+v, want %s", f, c.want)
			}
			if strings.HasPrefix(c.route, "wide") {
				if _, err := tstest.Check(data, 0x101, 0x1B); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// TestCookieOfARedirectIsKept: the MPEG-TS reader keeps the cookie an answer
// on the way sets, and sends the source's own cookie as before.
func TestCookieOfARedirectIsKept(t *testing.T) {
	t.Parallel()
	var seen atomic.Value
	srv := faultSource(t, &tstest.Faults{}, func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/cookied/") {
				seen.Store(r.Header.Get("Cookie"))
			}
			h.ServeHTTP(w, r)
		})
	})
	got, _, err := readCounted(t, Spec{URL: srv.URL + "/cookie/7.ts", Cookie: "own=1"}, 500*time.Millisecond)
	if data, _ := joined(got); KindOf(err) != KindStopped || len(data) == 0 {
		t.Fatalf("ended %v after %d bytes", err, len(data))
	}
	if c, _ := seen.Load().(string); !strings.Contains(c, "own=1") || !strings.Contains(c, "pass=7") {
		t.Fatalf("the stream was asked with the cookies %q", c)
	}
	// a second session starts without the first one's cookie
	seen.Store("")
	if _, _, err := readCounted(t, Spec{URL: srv.URL + "/cookied/7.ts"}, 500*time.Millisecond); KindOf(err) != KindTransient {
		t.Fatalf("without the cookie: %v", err)
	}
}

// TestCookiesStayWithTheirHost: a redirect to another host gets neither the
// source's own cookie nor the one the first host set.
func TestCookiesStayWithTheirHost(t *testing.T) {
	t.Parallel()
	var other atomic.Value
	g := &tstest.Gen{}
	far := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		other.Store(r.Header.Get("Cookie") + "|" + r.Header.Get("X-Token"))
		w.Write(g.Frames(50))
	}))
	defer far.Close()
	near := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "pass", Value: "1", Path: "/"})
		// the same server by another name: another host to the client
		http.Redirect(w, r, strings.Replace(far.URL, "127.0.0.1", "localhost", 1)+"/x.ts", http.StatusFound)
	}))
	defer near.Close()
	got, _, _ := readCounted(t, Spec{URL: near.URL + "/a.ts", Cookie: "own=1", Headers: map[string]string{"X-Token": "t"}}, 2*time.Second)
	if data, _ := joined(got); len(data) == 0 {
		t.Fatal("nothing read")
	}
	// (a custom header goes along as it always did: only cookies and logins
	// are held back by the standard library)
	if c, _ := other.Load().(string); c != "|t" {
		t.Fatalf("the other host got %q", c)
	}
}

func TestEmptyAnswer(t *testing.T) {
	t.Parallel()
	srv := faultSource(t, &tstest.Faults{}, nil)
	_, _, err := readCounted(t, Spec{URL: srv.URL + "/empty/1.ts"}, 2*time.Second)
	if !Empty(err) || KindOf(err) != KindTransient || !strings.Contains(err.Error(), "without any data") {
		t.Fatalf("ended %v", err)
	}
	for _, other := range []error{nil, &Error{Kind: KindTransient, Status: 503}, &Error{Kind: KindDead, Status: 404}, &Error{Kind: KindTransient}} {
		if Empty(other) {
			t.Errorf("%v is no empty answer", other)
		}
	}
}

// counted counts the requests per path.
type counted struct {
	mu      sync.Mutex
	hits    map[string]int
	refused []string                 // the paths answered 403, in order
	hook    func(path string, n int) // after the n-th answer of a path
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (c *counted) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		c.mu.Lock()
		if c.hits == nil {
			c.hits = map[string]int{}
		}
		if sw.status == http.StatusForbidden {
			c.refused = append(c.refused, r.URL.Path)
		}
		c.hits[r.URL.Path]++
		n := c.hits[r.URL.Path]
		c.mu.Unlock()
		if c.hook != nil {
			c.hook(r.URL.Path, n)
		}
	})
}

func (c *counted) n(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits[path]
}

// continuous checks that a session's output is one stream without a joint:
// every video frame of the pattern, in order, none twice and none missing.
func continuous(t *testing.T, got [][]byte, video uint16) int {
	t.Helper()
	data, joints := joined(got)
	if joints != 0 {
		t.Fatalf("%d joints", joints)
	}
	rep, err := tstest.Check(data, video, 0x1B)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(rep.DTS); i++ {
		if d := ts.Diff(rep.DTS[i], rep.DTS[i-1]); d != 3600 {
			t.Fatalf("frame %d is %d ticks after the one before: a gap or a repeat", i, d)
		}
	}
	return len(rep.DTS)
}

// TestHLSTokenRunsOut: when the addresses a master playlist issued run out,
// the session asks the master again and goes on with the same segments: no
// joint, no frame missing. A second refusal right after ends it.
func TestHLSTokenRunsOut(t *testing.T) {
	t.Parallel()
	for _, audio := range []bool{false, true} {
		name, query := "picture and sound together", ""
		if audio {
			name, query = "the sound as a rendition", "?audio=1"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := &tstest.Faults{Frames: 25, Pace: 40 * time.Millisecond, TokenTTL: time.Hour}
			var hits counted
			srv := faultSource(t, f, hits.wrap)
			time.AfterFunc(2500*time.Millisecond, f.Revoke)
			got, _, err := readCounted(t, Spec{URL: srv.URL + "/token/1/master.m3u8" + query}, 7*time.Second)
			if KindOf(err) != KindStopped {
				t.Fatalf("the session ended: %v", err)
			}
			if frames := continuous(t, got, 0x101); frames < 175 { // it began three segments behind
				t.Fatalf("%d frames in 7 s", frames)
			}
			want := 2
			if audio { // each track asks for itself
				want = 3
			}
			hits.mu.Lock()
			refused := len(hits.refused)
			hits.mu.Unlock()
			if refused < 1 || refused > 2*want {
				t.Fatalf("%d requests were refused", refused)
			}
			if n := hits.n("/token/1/master.m3u8"); n != want {
				t.Fatalf("the master playlist was asked %d times, want %d", n, want)
			}
			if audio {
				data, _ := joined(got)
				pids := map[uint16]int{}
				for i := 0; i < len(data); i += ts.PacketSize {
					pids[ts.PID(data[i:])]++
				}
				if pids[hlsAudioMovePID] < 100 {
					t.Fatalf("the rendition's sound is missing: %v", pids)
				}
			}
		})
	}
	// the master playlist has a better variant when it is read again: the
	// one that plays stays
	t.Run("the variant stays", func(t *testing.T) {
		t.Parallel()
		f := &tstest.Faults{Frames: 25, Pace: 40 * time.Millisecond, TokenTTL: time.Hour}
		var hits counted
		var masters atomic.Int32
		srv := faultSource(t, f, func(h http.Handler) http.Handler {
			return hits.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/token/5/master.m3u8" || masters.Add(1) == 1 {
					h.ServeHTTP(w, r)
					return
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				body := strings.Replace(rec.Body.String(), "#EXTM3U\n", "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=9000000\nhigh.m3u8\n", 1)
				w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
				_, _ = w.Write([]byte(body))
			}))
		})
		time.AfterFunc(2500*time.Millisecond, f.Revoke)
		got, _, err := readCounted(t, Spec{URL: srv.URL + "/token/5/master.m3u8"}, 7*time.Second)
		if KindOf(err) != KindStopped {
			t.Fatalf("the session ended: %v", err)
		}
		if frames := continuous(t, got, 0x101); frames < 175 {
			t.Fatalf("%d frames in 7 s", frames)
		}
		if hits.n("/token/5/master.m3u8") != 2 || hits.n("/token/5/high.m3u8") != 0 {
			t.Fatalf("master asked %d times, the new variant %d times", hits.n("/token/5/master.m3u8"), hits.n("/token/5/high.m3u8"))
		}
	})
	// one reload that is refused goes on by itself, as it always did: the
	// source is not asked for anything more
	t.Run("one refused reload", func(t *testing.T) {
		t.Parallel()
		f := &tstest.Faults{Frames: 25, Pace: 40 * time.Millisecond, TokenTTL: time.Hour}
		var hits counted
		var reloads atomic.Int32
		srv := faultSource(t, f, func(h http.Handler) http.Handler {
			return hits.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/token/6/video.m3u8" && reloads.Add(1) == 3 {
					http.Error(w, "busy", http.StatusForbidden)
					return
				}
				h.ServeHTTP(w, r)
			}))
		})
		got, _, err := readCounted(t, Spec{URL: srv.URL + "/token/6/master.m3u8"}, 6*time.Second)
		if KindOf(err) != KindStopped {
			t.Fatalf("the session ended: %v", err)
		}
		if frames := continuous(t, got, 0x101); frames < 150 {
			t.Fatalf("%d frames in 6 s", frames)
		}
		if n := hits.n("/token/6/master.m3u8"); n != 1 || reloads.Load() < 4 {
			t.Fatalf("the master playlist was asked %d times after one refused reload of %d", n, reloads.Load())
		}
	})
	t.Run("refused again", func(t *testing.T) {
		t.Parallel()
		f := &tstest.Faults{Frames: 25, Pace: 40 * time.Millisecond, TokenTTL: time.Hour}
		var hits counted
		srv := faultSource(t, f, hits.wrap)
		time.AfterFunc(2*time.Second, f.Revoke)
		time.AfterFunc(4*time.Second, f.Revoke)
		_, _, err := readCounted(t, Spec{URL: srv.URL + "/token/2/master.m3u8"}, 15*time.Second)
		var e *Error
		if !asError(err, &e) || e.Status != http.StatusForbidden || e.Kind == KindStopped {
			t.Fatalf("ended %v, want the refusal", err)
		}
		if n := hits.n("/token/2/master.m3u8"); n != 2 {
			t.Fatalf("the master playlist was asked %d times: a source that refuses is not asked again and again", n)
		}
	})
}

// TestHLSSegmentTokenRunsOut: the segments' addresses run out before they
// are read (a media playlist without a master): the playlist is read again
// and the same segments are read by their new addresses.
func TestHLSSegmentTokenRunsOut(t *testing.T) {
	t.Parallel()
	f := &tstest.Faults{Frames: 25, Pace: 40 * time.Millisecond, TokenTTL: time.Hour}
	var hits counted
	hits.hook = func(path string, n int) {
		if path == "/token/1/index.m3u8" && n == 4 {
			f.Revoke() // the playlist just answered: its segments are refused
		}
	}
	srv := faultSource(t, f, hits.wrap)
	got, _, err := readCounted(t, Spec{URL: srv.URL + "/token/1/index.m3u8"}, 7*time.Second)
	if KindOf(err) != KindStopped {
		t.Fatalf("the session ended: %v", err)
	}
	if frames := continuous(t, got, 0x101); frames < 175 {
		t.Fatalf("%d frames in 7 s", frames)
	}
	hits.mu.Lock()
	refused := append([]string(nil), hits.refused...)
	hits.mu.Unlock()
	if len(refused) != 2 || refused[0] != refused[1] || !strings.HasPrefix(refused[0], "/token/1/v/") {
		t.Fatalf("refused requests: %v, want one segment twice", refused)
	}
	if n := hits.n("/token/1/index.m3u8"); n < 6 || n > 9 { // one reload a second, and one more for the new addresses
		t.Fatalf("the playlist was asked %d times in 7 s", n)
	}
}

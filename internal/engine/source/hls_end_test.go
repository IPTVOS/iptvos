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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// TestEndedListWakes: a list that says the source ended and adds nothing (an
// older copy, a shorter one) still tells the reader of the queue that no
// more comes: without it the session waits for ever.
func TestEndedListWakes(t *testing.T) {
	list := func(from, to int64, ended bool) *hlsMedia {
		m := &hlsMedia{target: 2 * time.Second, seq: from, ended: ended}
		for i := from; i <= to; i++ {
			u, _ := url.Parse(fmt.Sprintf("http://source.example/%d.ts", i))
			m.segs = append(m.segs, hlsSegment{uri: u, seq: i, dur: 2 * time.Second, size: -1})
		}
		return m
	}
	for _, c := range []struct {
		name string
		dash bool
		last *hlsMedia
		left int // segments the reader still gets
	}{
		{"hls older copy", false, list(10, 17, true), 7},
		{"hls empty", false, list(20, 19, true), 7},
		{"dash shorter than the clock counted", true, list(10, 14, true), 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			s := &hlsSession{r: NewReader(), ctx: ctx, end: cancel, stall: func() time.Duration { return time.Second }}
			if c.dash {
				s.dash = &dashState{s: s}
			}
			u, _ := url.Parse("http://source.example/list")
			tr := s.track(u, false)
			tr.start(list(10, 19, false))
			got := make(chan int, 1)
			go func() {
				n := 0
				for {
					if _, ok := tr.next(); !ok {
						got <- n
						return
					}
					n++
				}
			}()
			time.Sleep(200 * time.Millisecond) // the reader took what was queued (the last 3) and waits
			tr.add(c.last)
			select {
			case n := <-got:
				if want := 3; !c.dash && n != want {
					t.Fatalf("the reader got %d segments, want %d", n, want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the reader of the queue still waits 3 s after the list ended")
			}
		})
	}
}

// TestHLSEndsWithOlderList: a live playlist whose last answer has ENDLIST
// and fewer segments than the one before: the session ends.
func TestHLSEndsWithOlderList(t *testing.T) {
	t.Parallel()
	g := &tstest.Gen{}
	segs := genSegs(g, 12)
	began := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".ts") {
			var i int
			fmt.Sscanf(r.URL.Path, "/%d.ts", &i)
			_, _ = w.Write(segs[i%len(segs)].Data)
			return
		}
		age := time.Since(began)
		last, ended := 3+int(age/time.Second), false
		if age > 4*time.Second {
			last, ended = 5, true // what was really written
		}
		fmt.Fprintf(w, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", max(0, last-4))
		for i := max(0, last-4); i <= last; i++ {
			fmt.Fprintf(w, "#EXTINF:1,\n%d.ts\n", i)
		}
		if ended {
			io.WriteString(w, "#EXT-X-ENDLIST\n")
		}
	}))
	defer srv.Close()
	_, err, took := runHLSFor(t, nil, Spec{URL: srv.URL + "/index.m3u8"}, 40*time.Second, 30*time.Second)
	if KindOf(err) != KindTransient || !strings.Contains(fmt.Sprint(err), "ENDLIST") || took > 12*time.Second {
		t.Fatalf("ended %v after %v, want the ended playlist within 12 s", err, took)
	}
}

// TestQuietSessionEnds: a session that asks the source for nothing and hands
// nothing on ends by itself, whatever it waits for.
func TestQuietSessionEnds(t *testing.T) {
	t.Parallel()
	rd := NewReader()
	rd.quiet = 1500 * time.Millisecond
	s, done, err := rd.newHLSSession(context.Background(), Spec{URL: "http://source.example/a.m3u8"}, func() time.Duration { return time.Second }, 64, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	began := time.Now()
	go s.watch()
	select {
	case <-s.ctx.Done():
	case <-time.After(6 * time.Second):
		t.Fatal("a session in which nothing happens goes on")
	}
	var e *Error
	if !errors.As(context.Cause(s.ctx), &e) || e.Kind != KindStall || time.Since(began) < time.Second {
		t.Fatalf("ended %v after %v, want a stall", context.Cause(s.ctx), time.Since(began))
	}
}

// TestStopClosesConnections: a stopped session leaves no connection open at
// the source (a provider counts them).
func TestStopClosesConnections(t *testing.T) {
	t.Parallel()
	d := &tstest.DASH{SegDur: time.Second}
	mux := http.NewServeMux()
	d.Register(mux)
	g := &tstest.Gen{}
	mux.Handle("/live/", &tstest.HLS{Segs: genSegs(g, 30), Window: 5, Initial: 3, Target: 1, Start: time.Now()})
	var mu sync.Mutex
	open := map[net.Conn]bool{}
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ConnState = func(c net.Conn, s http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		switch s {
		case http.StateNew:
			open[c] = true
		case http.StateClosed, http.StateHijacked:
			delete(open, c)
		}
	}
	srv.Start()
	defer srv.Close()
	rd := NewReader()
	for _, path := range []string{"/dash/number/1/manifest.mpd", "/dash/periods/1/manifest.mpd", "/live/index.m3u8"} {
		p := playDASH(t, rd, Spec{URL: srv.URL + path}, 4*time.Second)
		if KindOf(p.err) != KindStopped {
			t.Fatalf("%s: %v", path, p.err)
		}
		left := -1
		for wait := time.Now(); time.Since(wait) < 2*time.Second && left != 0; time.Sleep(50 * time.Millisecond) {
			mu.Lock()
			left = len(open)
			mu.Unlock()
		}
		if left != 0 {
			t.Fatalf("%s: %d connections still open 2 s after the stop", path, left)
		}
	}
}

package source

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/srcproxy"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// gathered is a sink that keeps the packets and counts the joints.
type gathered struct {
	mu     sync.Mutex
	b      []byte
	joints int
}

func (c *gathered) sink(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(b) == 0 {
		c.joints++
	}
	c.b = append(c.b, b...)
	PutBatch(b)
}

func (c *gathered) len() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.b) }

func (c *gathered) state() ([]byte, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.b), c.joints
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

// throughJSON is what becomes of a handed source on its way to a process.
func throughJSON(t *testing.T, h *Handed) *Handed {
	t.Helper()
	b, err := json.Marshal(h.State)
	if err != nil {
		t.Fatal(err)
	}
	out := &Handed{File: h.File}
	if err := json.Unmarshal(b, &out.State); err != nil {
		t.Fatal(err)
	}
	return out
}

func longStall() time.Duration { return 5 * time.Second }

// session runs spec in a reader of its own.
type session struct {
	h    *Handoff
	done chan error
	stop context.CancelFunc
}

func begin(t *testing.T, spec Spec, from *Handed, c *gathered) *session {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &session{h: &Handoff{From: from}, done: make(chan error, 1), stop: cancel}
	go func() { s.done <- NewReader().Run(WithHandoff(ctx, s.h), spec, longStall, c.sink) }()
	return s
}

func (s *session) handOver(t *testing.T) *Handed {
	t.Helper()
	if !s.h.Ask() {
		select {
		case err := <-s.done:
			t.Fatalf("the session ended before: %v", err)
		default:
			t.Fatal("the session cannot be handed over")
		}
	}
	select {
	case err := <-s.done:
		if !errors.Is(err, ErrHanded) {
			t.Fatalf("session ended: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the session did not end")
	}
	return throughJSON(t, s.h.Handed())
}

// TestHandoffKeepsConnection hands a source on again and again, in every
// framing and with packets of every size: the provider sees one connection,
// and not one byte is missing or repeated.
func TestHandoffKeepsConnection(t *testing.T) {
	want := (&tstest.Gen{FPS: 25, FrameSize: 3000}).Frames(600)
	wide := func(extra int) []byte {
		var out []byte
		for i := 0; i < len(want); i += ts.PacketSize {
			out = append(append(out, want[i:i+ts.PacketSize]...), make([]byte, extra)...)
		}
		return out
	}
	for name, tc := range map[string]struct {
		body []byte
		mode string
	}{
		"chunked":     {want, byChunks},
		"length":      {want, byLength},
		"until close": {want, untilClose},
		"204 bytes":   {wide(16), byChunks},
		"ICY answer":  {want, "icy"},
	} {
		t.Run(name, func(t *testing.T) {
			var conns atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conns.Add(1)
				var out io.Writer = w
				flush := func() { _ = http.NewResponseController(w).Flush() }
				switch tc.mode {
				case byLength:
					w.Header().Set("Content-Length", fmt.Sprint(len(tc.body)))
				case untilClose, "icy":
					c, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						return
					}
					defer c.Close()
					line := "HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 200 OK\r\nConnection: close"
					if tc.mode == "icy" {
						line = "ICY 200 OK"
					}
					fmt.Fprintf(c, "%s\r\nContent-Type: video/mp2t\r\n\r\n", line)
					out, flush = c, func() {}
				}
				for i, n := 0, 0; i < len(tc.body); i += n { // pieces that fit nothing
					n = min(1+(i*7919)%9973, len(tc.body)-i)
					if _, err := out.Write(tc.body[i : i+n]); err != nil {
						return
					}
					flush()
					time.Sleep(500 * time.Microsecond)
				}
			}))
			t.Cleanup(srv.Close)
			spec := Spec{URL: srv.URL + "/ch.ts"}
			var c gathered
			var from *Handed
			hops := 0
			for ; hops < 8; hops++ {
				s := begin(t, spec, from, &c)
				n := c.len()
				waitFor(t, "data", func() bool { return c.len() > n+50_000 })
				from = s.handOver(t)
			}
			last := begin(t, spec, from, &c)
			if err := <-last.done; KindOf(err) != KindTransient {
				t.Fatal(err)
			}
			got, _ := c.state()
			if n := len(want) - len(got); n < 0 || n > 3*ts.PacketSize || !bytes.Equal(got, want[:len(got)]) {
				t.Fatalf("got %d bytes of %d, the same: %v", len(got), len(want), bytes.Equal(got, want[:min(len(got), len(want))]))
			}
			if n := conns.Load(); n != 1 {
				t.Fatalf("%d connections over %d handoffs", n, hops)
			}
		})
	}
}

// TestHandoffOfAnotherSource: a source that is no longer the one that was
// read is closed, and the new one is opened.
func TestHandoffOfAnotherSource(t *testing.T) {
	var open atomic.Int32
	serve := tstest.Serve(&tstest.Gen{FPS: 25}, -1, 5*time.Millisecond)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		open.Add(1)
		defer open.Add(-1)
		serve(w, r)
	}))
	t.Cleanup(srv.Close)
	var c gathered
	s := begin(t, Spec{URL: srv.URL + "/a.ts"}, nil, &c)
	waitFor(t, "data", func() bool { return c.len() > 20_000 })
	from := s.handOver(t)
	time.Sleep(50 * time.Millisecond)
	if open.Load() != 1 {
		t.Fatal("the connection ended with its session")
	}
	begin(t, Spec{URL: srv.URL + "/b.ts"}, from, &c)
	n := c.len()
	waitFor(t, "data of the other source", func() bool { return c.len() > n+20_000 })
	waitFor(t, "the old connection's end", func() bool { return open.Load() == 1 })
}

// lateDetach is a source whose reader sees the deadline well before detach
// returns.
type lateDetach struct{ cut chan struct{} }

func (l *lateDetach) Read([]byte) (int, error) { <-l.cut; return 0, os.ErrDeadlineExceeded }
func (l *lateDetach) Close() error             { return nil }
func (l *lateDetach) detach() (*os.File, error) {
	close(l.cut)
	time.Sleep(50 * time.Millisecond)
	return os.Open(os.DevNull)
}
func (l *lateDetach) rest(int64) ([]byte, framing, bool) { return nil, framing{}, true }

// TestHandoffReaderFirst: the read ends by the deadline before the session
// knows why. It is handed over all the same, not taken for a broken source.
func TestHandoffReaderFirst(t *testing.T) {
	h := &Handoff{}
	ctx, cancel := context.WithCancelCause(WithHandoff(context.Background(), h))
	defer cancel(nil)
	end := make(chan error, 1)
	go func() {
		end <- (&Reader{}).stream(ctx, cancel, longStall, PutBatch, &answer{body: &lateDetach{cut: make(chan struct{})}, status: http.StatusOK})
	}()
	waitFor(t, "the handover", h.Ask)
	if err := <-end; !errors.Is(err, ErrHanded) {
		t.Fatalf("ended with %v", err)
	}
	h.Handed().Close()
}

// TestHandoffNotOffered: what cannot go to another process says so and plays
// on.
func TestHandoffNotOffered(t *testing.T) {
	serve := tstest.Serve(&tstest.Gen{FPS: 25}, -1, 5*time.Millisecond)
	srv := httptest.NewTLSServer(serve)
	t.Cleanup(srv.Close)
	var c gathered
	rd := NewReader()
	rd.Client.Transport.(*http.Transport).TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig
	h := &Handoff{}
	ctx, cancel := context.WithCancel(WithHandoff(context.Background(), h))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- rd.Run(ctx, Spec{URL: srv.URL + "/ch.ts"}, longStall, c.sink) }()
	waitFor(t, "data", func() bool { return c.len() > 20_000 })
	if h.Ask() {
		t.Fatal("a TLS connection was offered")
	}
	n := c.len()
	waitFor(t, "data after the question", func() bool { return c.len() > n+20_000 })
	cancel()
	<-done
}

// slowHLS serves h's segments slowly and counts how many are read at once.
type slowHLS struct {
	*tstest.HLS
	now, most atomic.Int32
}

func (s *slowHLS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !bytes.HasPrefix([]byte(r.URL.Path), []byte("/live/seg/")) {
		s.HLS.ServeHTTP(w, r)
		return
	}
	if n := s.now.Add(1); n > s.most.Load() {
		s.most.Store(n)
	}
	defer s.now.Add(-1)
	rec := httptest.NewRecorder()
	s.HLS.ServeHTTP(rec, r)
	w.WriteHeader(rec.Code)
	for b := rec.Body.Bytes(); len(b) > 0; {
		n := min(len(b), 4000)
		if _, err := w.Write(b[:n]); err != nil {
			return
		}
		_ = http.NewResponseController(w).Flush()
		b = b[n:]
		time.Sleep(10 * time.Millisecond)
	}
}

// TestHLSHandoffKeepsPosition: an HLS source goes on in the next process
// without a segment read or played twice, a joint or a second request.
func TestHLSHandoffKeepsPosition(t *testing.T) {
	const frames = 25
	segs := tstest.HLSSegments(&tstest.Gen{FPS: 25, GOP: 25}, 14, frames)
	h := &slowHLS{HLS: &tstest.HLS{Segs: segs, Window: 6, Initial: 6, Target: 1, Start: time.Now(), Cookie: true, Key: bytes.Repeat([]byte{7}, 16)}}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	spec := Spec{URL: srv.URL + "/live/index.m3u8"}
	var c gathered
	var from *Handed
	for range 3 {
		s := begin(t, spec, from, &c)
		n := c.len()
		waitFor(t, "data", func() bool { return c.len() > n+40_000 })
		time.Sleep(700 * time.Millisecond)
		from = s.handOver(t)
	}
	last := begin(t, spec, from, &c)
	var want []byte
	for _, s := range segs[3:] {
		want = append(want, s.Data...)
	}
	waitFor(t, "every segment", func() bool { return c.len() >= len(want) })
	last.stop()
	<-last.done
	got, joints := c.state()
	if !bytes.Equal(got, want) || joints != 0 {
		t.Fatalf("got %d bytes of %d, %d joints", len(got), len(want), joints)
	}
	var twice []int
	for i := range segs {
		if h.Hits(fmt.Sprintf("/live/seg/%d.ts", i)) > 1 {
			twice = append(twice, i)
		}
	}
	if len(twice) > 0 || h.most.Load() != 1 {
		t.Fatalf("segments read twice %v; %d at once", twice, h.most.Load())
	}
}

// TestHLSHandoffCut: the process before dies with what it still had: the
// next one goes on after a joint, and repeats nothing.
func TestHLSHandoffCut(t *testing.T) {
	segs := tstest.HLSSegments(&tstest.Gen{FPS: 25, GOP: 25}, 14, 25)
	h := &slowHLS{HLS: &tstest.HLS{Segs: segs, Window: 6, Initial: 6, Target: 1, Start: time.Now()}}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	spec := Spec{URL: srv.URL + "/live/index.m3u8"}
	var c gathered
	s := begin(t, spec, nil, &c)
	waitFor(t, "data", func() bool { return c.len() > 30_000 })
	from := s.handOver(t)
	old := s.h.Handed()
	old.Stop()
	<-old.Tail
	s = begin(t, spec, from, &c)
	n := c.len()
	waitFor(t, "data", func() bool { return c.len() > n+2*len(segs[0].Data) })
	s.stop()
	<-s.done
	got, joints := c.state()
	if joints != 1 {
		t.Fatalf("%d joints", joints)
	}
	var at []int // the segments in the order they begin
	for i := range segs {
		if p := bytes.Index(got, segs[i].Data[:2*ts.PacketSize]); p >= 0 {
			at = append(at, p)
		}
	}
	if !slices.IsSorted(at) {
		t.Fatalf("segments begin at %v", at)
	}
}

// TestHandoffNotThroughProxies: the operator's proxies count their
// connections in each process, so a source that goes out through one stays
// with this process. What the process before handed over is closed.
func TestHandoffNotThroughProxies(t *testing.T) {
	srv := httptest.NewServer(tstest.Serve(&tstest.Gen{FPS: 25}, -1, 5*time.Millisecond))
	t.Cleanup(srv.Close)
	g := newRig(t, srv, "http")
	var c gathered
	stopped := make(chan struct{})
	h := &Handoff{From: &Handed{State: HandedState{Kind: kindTS}, Stop: func() { close(stopped) }}}
	ctx, cancel := context.WithCancel(WithHandoff(context.Background(), h))
	defer cancel()
	done := make(chan error, 1)
	spec := Spec{URL: srv.URL + "/ch.ts", Route: &srcproxy.Route{Proxies: []int64{1}}}
	go func() { done <- g.rd.Run(ctx, spec, longStall, c.sink) }()
	waitFor(t, "data", func() bool { return c.len() > 20_000 })
	<-stopped
	if g.all[0].Open() != 1 {
		t.Fatalf("%d connections through the proxy", g.all[0].Open())
	}
	if h.Ask() || h.Continued() {
		t.Fatal("a connection through a proxy was offered or taken over")
	}
	n := c.len()
	waitFor(t, "data after the question", func() bool { return c.len() > n+20_000 })
	cancel()
	<-done
}

package worker

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// startServer runs a worker server in this process.
func startServer(t *testing.T, rd *source.Reader, orphan time.Duration) (*Server, <-chan struct{}) {
	t.Helper()
	s := &Server{Dir: filepath.Join(shortDir(t), "w1"), ID: "w1", Orphan: orphan, Reader: rd}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		if err := s.Run(ctx); err != nil {
			t.Error(err)
		}
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	waitFor(t, 3*time.Second, "pid file", func() bool {
		_, err := os.Stat(filepath.Join(s.Dir, pidName))
		return err == nil
	})
	return s, done
}

func dialCtl(t *testing.T, s *Server) *Conn {
	t.Helper()
	c, err := net.Dial("unix", filepath.Join(s.Dir, ctlName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return NewConn(c)
}

func recvOp(t *testing.T, c *Conn, op string) Msg {
	t.Helper()
	for {
		m, err := c.Recv()
		if err != nil {
			t.Fatalf("waiting for %s: %v", op, err)
		}
		if m.Op == op {
			return m
		}
	}
}

func hello(t *testing.T, c *Conn) Msg {
	t.Helper()
	if err := c.Send(Msg{Op: OpHello}); err != nil {
		t.Fatal(err)
	}
	return recvOp(t, c, OpHello)
}

// readTS reads at least n bytes from a data connection.
func readTS(t *testing.T, c net.Conn, n int) []byte {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b := make([]byte, n)
	if _, err := io.ReadFull(c, b); err != nil {
		t.Fatal(err)
	}
	return b
}

const sid = "00112233aabbccdd"

func TestServerSessionDetachReattachClose(t *testing.T) {
	src := patternSource(t)
	s, _ := startServer(t, readerFor(src), time.Minute)
	ctl := dialCtl(t, s)
	if h := hello(t, ctl); h.Version != Version || h.PID != os.Getpid() || len(h.Sessions) != 0 {
		t.Fatalf("hello %+v", h)
	}
	spec := source.Spec{URL: src.URL + "/ch/1.ts"}
	if err := ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &spec, StallMS: 2000}); err != nil {
		t.Fatal(err)
	}
	recvOp(t, ctl, OpOpened)
	if src.conns.Load() != 0 {
		t.Fatal("the source is read before the first data connection")
	}
	d1, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	got := readTS(t, d1, 400*ts.PacketSize)
	if _, err := tstest.Check(got, 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}
	d1.Close() // the agent goes away: the worker keeps reading and drops
	waitFor(t, 3*time.Second, "data dropped while detached", func() bool {
		h := hello(t, ctl)
		return len(h.Sessions) == 1 && !h.Sessions[0].Attached && h.Sessions[0].Dropped > 0 &&
			h.Sessions[0].Channel == "ch1" && h.Sessions[0].SpecHash == SpecHash(spec)
	})
	d2, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	got = readTS(t, d2, 400*ts.PacketSize)
	if got[0] != ts.SyncByte {
		t.Fatal("a re-attached connection must start at a packet")
	}
	if _, err := tstest.Check(got, 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}
	if n := src.conns.Load(); n != 1 {
		t.Fatalf("source connections %d, want 1", n)
	}
	if err := ctl.Send(Msg{Op: OpClose, ID: sid}); err != nil {
		t.Fatal(err)
	}
	if m := recvOp(t, ctl, OpEnded); m.ID != sid || m.Kind != "stopped" {
		t.Fatalf("ended %+v", m)
	}
	_ = d2.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.Copy(io.Discard, d2); err != nil {
		t.Fatalf("data connection not closed at the end: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir, sid+".sock")); !os.IsNotExist(err) {
		t.Fatal("data socket left behind")
	}
}

func TestServerReportsDeadAndRefusesBadOpen(t *testing.T) {
	src := newTLSSource(t, http.NotFoundHandler())
	s, _ := startServer(t, readerFor(src), time.Minute)
	ctl := dialCtl(t, s)
	ctl.Send(Msg{Op: OpOpen, ID: "../x", Channel: "ch1", Spec: &source.Spec{URL: src.URL}})
	if m := recvOp(t, ctl, OpEnded); m.Kind != "dead" {
		t.Fatalf("bad id: %+v", m)
	}
	ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &source.Spec{URL: src.URL, Headers: map[string]string{"Host": "x"}}})
	if m := recvOp(t, ctl, OpEnded); m.Kind != "dead" {
		t.Fatalf("bad header: %+v", m)
	}
	ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &source.Spec{URL: src.URL + "/gone.ts"}})
	recvOp(t, ctl, OpOpened)
	d, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if m := recvOp(t, ctl, OpEnded); m.Kind != "dead" || m.Status != 404 {
		t.Fatalf("404: %+v", m)
	}
	ctl.Send(Msg{Op: OpClose, ID: "ffffffffffffffff"})
	if m := recvOp(t, ctl, OpEnded); m.Kind != "stopped" {
		t.Fatalf("close of an unknown session: %+v", m)
	}
}

func TestServerStallEndsSession(t *testing.T) {
	g := &tstest.Gen{}
	src := newTLSSource(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(g.Frames(10))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	s, _ := startServer(t, readerFor(src), time.Minute)
	ctl := dialCtl(t, s)
	ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &source.Spec{URL: src.URL}, StallMS: 5000})
	recvOp(t, ctl, OpOpened)
	ctl.Send(Msg{Op: OpStall, ID: sid, StallMS: 300}) // the agent got a viewer: stricter
	d, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	go io.Copy(io.Discard, d)
	start := time.Now()
	if m := recvOp(t, ctl, OpEnded); m.Kind != "stall" {
		t.Fatalf("ended %+v", m)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("stall time update not used")
	}
}

func TestServerExitsWithoutAgent(t *testing.T) {
	src := patternSource(t)
	s, done := startServer(t, readerFor(src), 400*time.Millisecond)
	ctl := dialCtl(t, s)
	spec := source.Spec{URL: src.URL}
	ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &spec})
	recvOp(t, ctl, OpOpened)
	select {
	case <-done:
		t.Fatal("exited while an agent is connected")
	case <-time.After(time.Second):
	}
	ctl.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("did not exit after the orphan timeout")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, pidName)); !os.IsNotExist(err) {
		t.Fatal("pid file left behind")
	}
}

// TestReattachGetsNoStaleBatches: batches queued for a data connection that
// went away are not sent to the next one, which would get them followed by
// the gap (a hole in the GOP the next agent starts on).
func TestReattachGetsNoStaleBatches(t *testing.T) {
	src := patternSource(t)
	s, _ := startServer(t, readerFor(src), time.Minute)
	ctl := dialCtl(t, s)
	hello(t, ctl)
	spec := source.Spec{URL: src.URL + "/ch/1.ts"}
	if err := ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &spec, StallMS: 2000}); err != nil {
		t.Fatal(err)
	}
	recvOp(t, ctl, OpOpened)
	d1, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	readTS(t, d1, 10*ts.PacketSize)
	time.Sleep(500 * time.Millisecond) // not reading: the socket and the queue fill up
	d1.Close()
	time.Sleep(300 * time.Millisecond) // detached: the worker drops
	d2, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	got := readTS(t, d2, 2000*ts.PacketSize)
	if _, err := tstest.Check(got, 0x101, 0x1B); err != nil {
		t.Fatalf("data after a reattach is not contiguous: %v", err)
	}
}

// TestKeyframeBurstNotDropped: a keyframe bigger than the queue arrives in
// one read; the worker waits for the writer instead of cutting it.
func TestKeyframeBurstNotDropped(t *testing.T) {
	src := newTLSSource(t, tstest.Serve(&tstest.Gen{KeySize: 300_000, FrameSize: 2000}, -1, 4*time.Millisecond))
	s, _ := startServer(t, readerFor(src), time.Minute)
	ctl := dialCtl(t, s)
	hello(t, ctl)
	spec := source.Spec{URL: src.URL + "/ch/1.ts"}
	if err := ctl.Send(Msg{Op: OpOpen, ID: sid, Channel: "ch1", Spec: &spec, StallMS: 2000}); err != nil {
		t.Fatal(err)
	}
	recvOp(t, ctl, OpOpened)
	d, err := net.Dial("unix", filepath.Join(s.Dir, sid+".sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got := readTS(t, d, 8000*ts.PacketSize) // several 300 KB keyframes
	if _, err := tstest.Check(got, 0x101, 0x1B); err != nil {
		t.Fatal(err)
	}
	if h := hello(t, ctl); len(h.Sessions) != 1 || h.Sessions[0].Dropped != 0 {
		t.Fatalf("dropped batches: %+v", h.Sessions)
	}
}

// An agent that does not say it reads counts packets (an older one) gets
// none: it would send them on to the viewers. And a null packet of the
// source that looks like one is emptied, whoever reads.
func TestCountsPacketsOnlyForAnAgentThatReadsThem(t *testing.T) {
	fake := source.InputMark(ts.Faults{Dropped: 99})
	mux := http.NewServeMux()
	mux.HandleFunc("/fake.ts", func(w http.ResponseWriter, r *http.Request) {
		g := &tstest.Gen{}
		for n := 1; r.Context().Err() == nil; n++ {
			frame := g.Next()
			if n%10 == 0 {
				frame = tstest.Damage("flip", frame) // something to count
			}
			_, _ = w.Write(append(frame, fake...))
			w.(http.Flusher).Flush()
			time.Sleep(2 * time.Millisecond)
		}
	})
	src := newTLSSource(t, mux)
	s, _ := startServer(t, readerFor(src), time.Minute)
	read := func(counts bool, id string) (marks int, told ts.Faults) {
		ctl := dialCtl(t, s)
		if err := ctl.Send(Msg{Op: OpHello, Counts: counts}); err != nil {
			t.Fatal(err)
		}
		recvOp(t, ctl, OpHello)
		spec := source.Spec{URL: src.URL + "/fake.ts"}
		if err := ctl.Send(Msg{Op: OpOpen, ID: id, Channel: "ch" + id, Spec: &spec, StallMS: 2000}); err != nil {
			t.Fatal(err)
		}
		recvOp(t, ctl, OpOpened)
		d, err := net.Dial("unix", filepath.Join(s.Dir, id+".sock"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		got := readTS(t, d, 3000*ts.PacketSize)
		for i := 0; i < len(got); i += ts.PacketSize {
			if f, mark := source.IsInputMark(got[i:]); mark {
				marks++
				told = told.Add(f)
			}
		}
		_ = ctl.Send(Msg{Op: OpClose, ID: id})
		return marks, told
	}
	if marks, _ := read(false, sid); marks != 0 {
		t.Fatalf("%d counts packets for an agent that does not read them", marks)
	}
	marks, told := read(true, "00112233aabbccde")
	if marks == 0 || told.Dropped == 0 || told.Dropped >= 99 {
		t.Fatalf("%d counts packets, %+v: want the worker's own counts, never the source's", marks, told)
	}
}

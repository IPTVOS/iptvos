package ingest

import (
	"io"
	"net"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// TestHandoff: the ports stay open from one process to the next, and come
// back when the next one fails. An encoder is cut off and let in again.
func TestHandoff(t *testing.T) {
	rtmp, srt := rtmpEntry(), srtEntry(source.Ingest{Key: testKey})
	srt.Channel = "c2"
	old := testServer(t, rtmp, srt)
	was := map[string]string{SRT: old.Addr(SRT), RTMP: old.Addr(RTMP)}
	send := func(s *Server) {
		t.Helper()
		if _, err := dialSRT(t, was[SRT], callOpts{streamID: testKey}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the SRT encoder", func() bool { return stateOf(s, "c2").Receiving })
	}
	send(old)

	back := old.Pause()
	if len(back) != 2 || stateOf(old, "c2").Receiving {
		t.Fatalf("%d ports, still receiving: %v", len(back), stateOf(old, "c2").Receiving)
	}
	conn, err := net.Dial("tcp", was[RTMP]) // nobody serves now: it waits
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write(append([]byte{3}, make([]byte, 1536)...))
	for _, p := range back {
		p.File.Close() // the next process failed
	}
	old.Resume()
	waitFor(t, "the ports again", func() bool { return old.Addr(SRT) == was[SRT] && old.Addr(RTMP) == was[RTMP] })
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.ReadFull(conn, make([]byte, 1+1536+1536)); err != nil {
		t.Fatalf("the one that waited: %v", err)
	}
	send(old)

	next := New(old.cfg, discardLog())
	t.Cleanup(next.Close)
	for _, p := range old.Pause() {
		next.Adopt(p.Proto, p.Addr, p.File)
	}
	next.Set([]Entry{srt}) // no channel with RTMP any more
	next.Settle()
	old.Close()
	waitFor(t, "the SRT port", func() bool { return next.Addr(SRT) == was[SRT] })
	began := time.Now()
	send(next)
	if d := time.Since(began); d > time.Second {
		t.Errorf("the encoder was let in after %s", d)
	}
	if next.Addr(RTMP) != "" {
		t.Error("the RTMP port is open")
	}
	waitFor(t, "the port nobody needs closed", func() bool { next.mu.Lock(); defer next.mu.Unlock(); return len(next.ports) == 0 })

	// another address in the settings: the old port is not taken
	for _, p := range next.Pause() {
		next.Adopt(p.Proto, ":1", p.File)
	}
}

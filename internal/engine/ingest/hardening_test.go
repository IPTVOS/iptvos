package ingest

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/netip"
	"runtime"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// R1: sound-only start, then pictures.
func TestAudioThenVideo(t *testing.T) {
	var out []byte
	p := barePublisher(func(b []byte) { out = append(out, b...); source.PutBatch(b) })
	m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
	m.audio(0, []byte{0xAF, 0, 0x11, 0x90})
	m.audio(20, []byte{0xAF, 1, 1, 2, 3})
	m.audio(40, []byte{0xAF, 1, 1, 2, 3})
	if !m.started {
		t.Fatal("sound only did not start")
	}
	m.video(60, avcConfig())
	m.video(80, frame(true, 0, 64))
	m.video(120, frame(false, 0, 64))
	t.Logf("no panic; %d bytes, vTrack=%v", len(out), m.vTrack != nil)
}

// R2: the first timestamp is beyond 2^31 ms (a relay that has run for 25 days).
func TestBigFirstTimestamp(t *testing.T) {
	for _, t0 := range []uint32{0x80000010, 0xFFFFFF00, 100} {
		var out []byte
		p := barePublisher(func(b []byte) { out = append(out, b...); source.PutBatch(b) })
		m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
		m.video(t0, avcConfig())
		m.audio(t0, []byte{0xAF, 0, 0x11, 0x90})
		for i := uint32(0); i < 50; i++ {
			m.video(t0+i*40, frame(i%10 == 0, 80, 300))
			m.audio(t0+i*40, []byte{0xAF, 1, 1, 2, 3})
		}
		p.flush()
		pts, dts := times(out, 256)
		if len(pts) == 0 {
			t.Errorf("t0=%#x: no pictures out (wide=%d)", t0, m.wide)
			continue
		}
		t.Logf("t0=%#x wide=%d first pts=%d dts=%d last pts=%d n=%d", t0, m.wide, pts[0], dts[0], pts[len(pts)-1], len(pts))
		for i := 1; i < len(dts); i++ {
			if d := dts[i] - dts[i-1]; d != 3600 {
				t.Errorf("t0=%#x: dts step %d at %d", t0, d, i)
				break
			}
		}
	}
}

// R3: 33-bit wrap of the clock after 26.5 h, and 32-bit ms wrap after 49.7 days.
func TestLongRun(t *testing.T) {
	for _, startMS := range []int64{(1<<33)/90 - 10000 - 2000, 1<<32 - 2000} {
		var out []byte
		p := barePublisher(func(b []byte) { out = append(out, b...); source.PutBatch(b) })
		m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
		m.wide, m.last = startMS, uint32(startMS)
		t0 := uint32(startMS)
		m.video(t0, avcConfig())
		m.audio(t0, []byte{0xAF, 0, 0x11, 0x90})
		for i := uint32(0); i < 100; i++ {
			m.video(t0+i*40, frame(i%10 == 0, 0, 300))
		}
		p.flush()
		_, dts := times(out, 256)
		bad := 0
		for i := 1; i < len(dts); i++ {
			d := (dts[i] - dts[i-1]) & (1<<33 - 1)
			if d != 3600 {
				bad++
				if bad < 3 {
					t.Errorf("start %d ms: dts step %d at %d (%d -> %d)", startMS, d, i, dts[i-1], dts[i])
				}
			}
		}
		t.Logf("start %d ms: %d pictures, %d bad steps", startMS, len(dts), bad)
	}
}

// R4: memory a connection can make the server set aside before it showed a key.
func TestPreAuthMemory(t *testing.T) {
	var in []byte
	for id := uint8(2); id < 34; id++ {
		// a 12-byte header that announces a 64 KiB message, and one byte of it
		in = append(in, id, 0, 0, 0, 0, 0xFF, 0xFF, 20, 0, 0, 0, 0)
		in = append(in, 0)
	}
	// chunk size 1 first, so that every stream stays unfinished
	pre := chunked(0, 2, 128, 1, 0, 0, []byte{0, 0, 0, 1})
	in = append(pre, in...)
	c := fedConn(in, nil)
	c.pub, c.mux, c.maxMsg = nil, nil, rtmpCommandMax
	for c.readChunk() == nil {
	}
	total := 0
	for _, cs := range c.streams {
		total += cap(cs.buf)
	}
	if total > rtmpCommandMax || len(c.streams) > rtmpStreamsPre {
		t.Errorf("before the key: %d bytes set aside in %d chunk streams", total, len(c.streams))
	}
	t.Logf("pre-auth: %d bytes sent, %d bytes set aside in %d chunk streams, assembled=%d; x%d pending = %d MiB", len(in), total, len(c.streams), c.assembled, maxPending, total*maxPending>>20)
	// and after the key
	in = in[:0]
	in = append(in, pre...)
	for id := uint8(2); id < 34; id++ {
		in = append(in, id, 0, 0, 0, 0x7F, 0xFF, 0xFF, 9, 1, 0, 0, 0)
		in = append(in, 0)
	}
	c = fedConn(in, nil)
	for c.readChunk() == nil {
	}
	total = 0
	for _, cs := range c.streams {
		total += cap(cs.buf)
	}
	if total > rtmpAssembleMax {
		t.Errorf("with a key: %d bytes set aside for %d sent", total, len(in))
	}
	t.Logf("with a key: %d bytes sent, %d MiB set aside, assembled=%d", len(in), total>>20, c.assembled)
}

// R5: the table of addresses is full: what happens to a new address.
func TestLimiterFull(t *testing.T) {
	var l limiter
	for i := 0; i < maxAddrs; i++ {
		a := netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, byte(i >> 8), byte(i), 0, 1})
		if !l.open(a) {
			t.Fatalf("address %d refused", i)
		}
		l.shut(a) // connected and gone again
	}
	enc := netip.MustParseAddr("192.0.2.77")
	if !l.open(enc) {
		t.Errorf("with %d addresses seen in the last minute (each connected once and left), a new address is refused", maxAddrs)
	}
}

// R6: pending full: a new sender is refused whoever holds the slots.
func TestPendingFull(t *testing.T) {
	old := handshakeTime
	handshakeTime = 3 * time.Second
	defer func() { handshakeTime = old }()
	s := testServer(t, rtmpEntry())
	addr := s.Addr(RTMP)
	// one address may hold 8; count how many silent connections stay open
	var held []net.Conn
	for i := 0; i < 12; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		held = append(held, c)
	}
	time.Sleep(300 * time.Millisecond)
	open := 0
	for _, c := range held {
		_ = c.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		var b [1]byte
		if _, err := c.Read(b[:]); err != nil && isTimeout(err) {
			open++
		}
	}
	t.Logf("%d of 12 silent connections of one address are held for handshakeTime", open)
	// the encoder of the same address (same NAT) with the right key
	k, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	_ = k.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	hello := make([]byte, 1537)
	hello[0] = 3
	_, _ = k.Write(hello)
	var b [1]byte
	if _, err := k.Read(b[:]); err != nil {
		t.Errorf("the encoder behind the same address cannot connect while 8 silent connections are open: %v", err)
	}
}

// R7: a reader that attaches in the middle of a long GOP.
func TestLongGOPStall(t *testing.T) {
	s := testServer(t, rtmpEntry())
	k := rtmpDial(t, s.Addr(RTMP))
	if code := k.publish("live", testKey); code != "NetStream.Publish.Start" {
		t.Fatal(code)
	}
	send := func(ms uint32, key bool) {
		_, _ = k.c.Write(chunked(0, 4, 4096, 9, 1, ms, frame(key, 0, 300)))
		_, _ = k.c.Write(chunked(0, 5, 4096, 8, 1, ms, []byte{0xAF, 1, 1, 2, 3}))
	}
	_, _ = k.c.Write(chunked(0, 2, 128, 1, 0, 0, []byte{0, 0, 0x10, 0}))
	_, _ = k.c.Write(chunked(0, 4, 4096, 9, 1, 0, avcConfig()))
	_, _ = k.c.Write(chunked(0, 5, 4096, 8, 1, 0, []byte{0xAF, 0, 0x11, 0x90}))
	stop := make(chan struct{})
	defer close(stop)
	go func() { // 25 pictures a second, a keyframe every 8 s
		tk := time.NewTicker(40 * time.Millisecond)
		defer tk.Stop()
		for i := uint32(0); ; i++ {
			select {
			case <-stop:
				return
			case <-tk.C:
				_ = k.c.SetDeadline(time.Now().Add(5 * time.Second))
				send(i*40, i%200 == 0)
			}
		}
	}()
	waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
	pb := pubOf(s, "c1")
	pb.mu.Lock()
	pb.probed, pb.probe = true, nil // as after a real encoder's first seconds
	pb.mu.Unlock()
	time.Sleep(1500 * time.Millisecond) // a viewer comes 1.5 s after a keyframe
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	n := 0
	start := time.Now()
	first := time.Duration(-1)
	err := s.Run(ctx, "c1", func() time.Duration { return 1500 * time.Millisecond }, func(b []byte) {
		if n += len(b); first < 0 {
			first = time.Since(start)
		}
		source.PutBatch(b)
	})
	var se *source.Error
	errors.As(err, &se)
	t.Logf("Run ended after %v with kind %v (%v), %d bytes", time.Since(start).Round(100*time.Millisecond), se.Kind, err, n)
	if se.Kind == source.KindStall {
		t.Errorf("the encoder sends 25 pictures a second, and the source is called stalled")
	}
	if first < 0 || first > time.Second {
		t.Errorf("a viewer in the middle of 8 s between keyframes got its first bytes after %v", first)
	}
}

// R8: sequence numbers over the 31-bit wrap, with loss and reordering.
func TestSRTSeqWrap(t *testing.T) {
	pc, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer pc.Close()
	to := pc.LocalAddr().(*net.UDPAddr).AddrPort()
	l := &srtListener{pc: pc, conns: map[uint32]*srtConn{}, peers: map[srtPeer]*srtConn{}}
	var out []byte
	p := barePublisher(func(b []byte) { out = append(out, b...); source.PutBatch(b) })
	const isn = 0x7FFFFFF0
	c := &srtConn{l: l, addr: to, peer: 1, sock: 7, pub: p, start: time.Now(), next: isn, high: isn, latency: DefaultLatency, stop: make(chan struct{})}
	c.heard, c.sent, c.rateAt, c.rtt, c.dev = time.Now(), time.Now(), time.Now(), time.Millisecond, time.Millisecond
	k := &caller{peer: 7}
	data := stream(64)
	order := make([]int, 0, 64)
	for i := 0; i < 64; i += 4 { // 3,2,1,0 7,6,5,4 …
		order = append(order, i+3, i+2, i+1, i)
	}
	var want []byte
	for _, d := range data {
		want = append(want, d...)
	}
	for _, i := range order {
		bp := srtBufs.Get().(*[]byte)
		pkt := k.packet((isn+uint32(i))&0x7FFFFFFF, data[i])
		copy(*bp, pkt)
		c.packet(bp, len(pkt))
	}
	c.tick(time.Now())
	p.flush()
	if !bytes.Equal(out, want[:len(out)]) || len(out) < len(want)-batchN*ts.PacketSize {
		t.Errorf("over the wrap: %d of %d bytes, in order: %v; next=%#x held=%d dropped=%d", len(out), len(want), bytes.Equal(out, want[:min(len(out), len(want))]), c.next, c.held, p.dropped.Load())
	}
	t.Logf("next=%#x high=%#x held=%d lost=%d dropped=%d out=%d want=%d", c.next, c.high, c.held, p.lost.Load(), p.dropped.Load(), len(out), len(want))
}

// R9: goroutines after many half-open and refused connections.
func TestLeaks(t *testing.T) {
	old := handshakeTime
	handshakeTime = 500 * time.Millisecond
	defer func() { handshakeTime = old }()
	s := testServer(t, rtmpEntry(), Entry{Channel: "c2", Proto: SRT, Ingest: source.Ingest{Key: testKey}})
	before := runtime.NumGoroutine()
	for i := 0; i < 3000; i++ {
		c, err := net.Dial("tcp", s.Addr(RTMP))
		if err != nil {
			continue
		}
		if i%3 == 0 {
			_, _ = c.Write([]byte{3, 1, 2})
		}
		if i%2 == 0 {
			c.Close()
		} else {
			defer c.Close()
		}
	}
	ua, _ := net.ResolveUDPAddr("udp", s.Addr(SRT))
	for i := 0; i < 3000; i++ {
		u, _ := net.DialUDP("udp", nil, ua)
		b := make([]byte, 64)
		b[0] = 0x80
		b[srtHeader+23] = 1
		_, _ = u.Write(b)
		b[srtHeader+20], b[srtHeader+21], b[srtHeader+22], b[srtHeader+23] = 0xFF, 0xFF, 0xFF, 0xFF
		_, _ = u.Write(b)
		u.Close()
	}
	time.Sleep(1500 * time.Millisecond)
	after := runtime.NumGoroutine()
	s.lim.mu.Lock()
	pend := 0
	for _, st := range s.lim.m {
		pend += st.pending
	}
	s.lim.mu.Unlock()
	t.Logf("goroutines %d -> %d; pending counted %d", before, after, pend)
	if after > before+5 || pend != 0 {
		t.Errorf("left behind: goroutines %d -> %d, pending %d", before, after, pend)
	}
}

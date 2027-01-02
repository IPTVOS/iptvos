package ingest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// rtmpClient is a publisher's side of RTMP, as far as the tests need it.
type rtmpClient struct {
	t  *testing.T
	c  net.Conn
	br *bufio.Reader
}

func rtmpDial(t *testing.T, addr string) *rtmpClient {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	k := &rtmpClient{t: t, c: c, br: bufio.NewReader(c)}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	hello := make([]byte, 1537)
	hello[0] = 3
	_, _ = c.Write(hello)
	back := make([]byte, 1+1536+1536)
	if _, err := io.ReadFull(k.br, back); err != nil || back[0] != 3 {
		t.Fatalf("handshake: %v", err)
	}
	_, _ = c.Write(back[1:1537])
	return k
}

// chunked is a message as chunks of size n on chunk stream id, with a
// header of the given format (0 to 2) and continuation chunks.
func chunked(format, id uint8, n int, typ uint8, stream, field uint32, payload []byte) []byte {
	b := []byte{format<<6 | id}
	ext := field >= 0xFFFFFF
	f := min(field, 0xFFFFFF)
	b = append(b, byte(f>>16), byte(f>>8), byte(f))
	if format < 2 {
		b = append(b, byte(len(payload)>>16), byte(len(payload)>>8), byte(len(payload)), typ)
	}
	if format == 0 {
		b = binary.LittleEndian.AppendUint32(b, stream)
	}
	for first := true; first || len(payload) > 0; first = false {
		if !first {
			b = append(b, 0xC0|id)
		}
		if ext {
			b = binary.BigEndian.AppendUint32(b, field)
		}
		k := min(n, len(payload))
		b = append(b, payload[:k]...)
		payload = payload[k:]
	}
	return b
}

func (k *rtmpClient) command(stream uint32, vals ...any) {
	_, _ = k.c.Write(chunked(0, 3, 128, 20, stream, 0, amfEncode(vals...)))
}

// answer reads the server's messages up to the next command and returns
// its values; nil when the connection ended.
func (k *rtmpClient) answer() []any {
	for {
		var h [12]byte
		if _, err := io.ReadFull(k.br, h[:]); err != nil {
			return nil
		}
		n := int(h[4])<<16 | int(h[5])<<8 | int(h[6])
		msg := make([]byte, 0, n)
		for len(msg) < n {
			part := make([]byte, min(128, n-len(msg)))
			if _, err := io.ReadFull(k.br, part); err != nil {
				return nil
			}
			if msg = append(msg, part...); len(msg) < n {
				_, _ = k.br.ReadByte()
			}
		}
		if h[7] == 20 {
			vals, _ := amfDecode(msg)
			return vals
		}
	}
}

// publish goes through connect, createStream and publish and returns the
// status code of the answer ("": the connection ended).
func (k *rtmpClient) publish(app, name string) string {
	k.command(0, "connect", 1.0, amfPairs{"app", app, "tcUrl", "rtmp://example/" + app})
	if v := k.answer(); len(v) < 1 || v[0] != "_result" {
		k.t.Fatalf("connect: %v", v)
	}
	k.command(0, "createStream", 2.0, nil)
	if v := k.answer(); len(v) < 4 || v[3] != 1.0 {
		k.t.Fatalf("createStream: %v", v)
	}
	k.command(1, "publish", 3.0, nil, name, "live")
	v := k.answer()
	if len(v) < 4 {
		return ""
	}
	code, _ := v[3].(amfObject)["code"].(string)
	return code
}

func (k *rtmpClient) closed() bool {
	_ = k.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err := k.br.ReadByte()
	return err == io.EOF || err != nil && !isTimeout(err)
}

func isTimeout(err error) bool {
	ne, ok := err.(net.Error)
	return ok && ne.Timeout()
}

func rtmpEntry() Entry { return Entry{Channel: "c1", Proto: RTMP, Ingest: source.Ingest{Key: testKey}} }

// The stream key is the published name (or the application, for an address
// without one); every refusal gets the same answer and ends the connection.
func TestRTMPKey(t *testing.T) {
	s := testServer(t, rtmpEntry(), Entry{Channel: "c2", Proto: RTMP, Ingest: source.Ingest{Key: "second-0123456789abcdef", Allow: []string{"2001:db8::/32"}}})
	addr := s.Addr(RTMP)
	for name, why := range map[string]string{"": WhyKey, testKey + "x": WhyKey, "second-0123456789abcdef": WhyAddress} {
		k := rtmpDial(t, addr)
		if code := k.publish("live", name); code != "NetStream.Publish.Denied" || !k.closed() {
			t.Errorf("key %q: %q", name, code)
		}
		r := s.Status().Refused
		if why != WhyKey {
			r = stateOf(s, "c2").Refused
		}
		if r == nil || r.Why != why || r.Proto != RTMP {
			t.Errorf("key %q: the operator is told %+v", name, r)
		}
	}
	first := rtmpDial(t, addr)
	if code := first.publish("live", testKey+"?a=b"); code != "NetStream.Publish.Start" {
		t.Fatalf("the channel's key: %q", code)
	}
	if !stateOf(s, "c1").Receiving {
		t.Error("not receiving")
	}
	if code := rtmpDial(t, addr).publish("live", testKey); code != "NetStream.Publish.Denied" {
		t.Errorf("a second encoder: %q", code)
	}
	if r := stateOf(s, "c1").Refused; r == nil || r.Why != WhyBusy {
		t.Errorf("a second encoder: the operator is told %+v", r)
	}
	first.c.Close()
	waitFor(t, "the encoder to be gone", func() bool { return !stateOf(s, "c1").Receiving })
	if code := rtmpDial(t, addr).publish(testKey, ""); code != "NetStream.Publish.Start" {
		t.Errorf("the key as the application, at once after the first went: %q", code)
	}
}

// Before its key is accepted a sender has little time, may not send much,
// and has few connections.
func TestRTMPLimitsBeforeTheKey(t *testing.T) {
	old := handshakeTime
	handshakeTime = 400 * time.Millisecond
	t.Cleanup(func() { handshakeTime = old }) // after the server has closed
	s := testServer(t, rtmpEntry())
	addr := s.Addr(RTMP)

	big := rtmpDial(t, addr)
	_, _ = big.c.Write(chunked(0, 3, 128, 20, 0, 0, make([]byte, rtmpCommandMax+1))[:4096])
	if !big.closed() {
		t.Error("a command larger than the limit was read")
	}
	media := rtmpDial(t, addr)
	_, _ = media.c.Write(chunked(0, 4, 128, 9, 1, 0, []byte{0x17, 1, 0, 0, 0}))
	if !media.closed() {
		t.Error("a picture before the key was read")
	}

	var open []net.Conn
	for range maxPerAddr {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		open = append(open, c)
	}
	pending := func() int {
		l := s.lis[RTMP].(*rtmpListener)
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.pend)
	}
	waitFor(t, "the connections to be counted", func() bool { return pending() == maxPerAddr })
	extra, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	// the address's oldest gives way to it: a place is not held by saying nothing
	_ = open[0].SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := open[0].Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Errorf("the oldest of %d connections of an address stayed when one more came", maxPerAddr)
	}
	if n := pending(); n != maxPerAddr {
		t.Errorf("%d pending connections of one address", n)
	}
	// silent ones are closed when their time is over
	_ = open[1].SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := open[1].Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Error("a connection that sends nothing stayed open")
	}
	waitFor(t, "the counts to go back", func() bool { return pending() == 0 })
	if code := rtmpDial(t, addr).publish("live", testKey); code != "NetStream.Publish.Start" {
		t.Errorf("after the others went: %q", code)
	}
}

// fakeConn is a connection that reads from a buffer and drops what is
// written.
type fakeConn struct {
	net.Conn
	r io.Reader
}

func (f fakeConn) Read(b []byte) (int, error)     { return f.r.Read(b) }
func (fakeConn) Write(b []byte) (int, error)      { return len(b), nil }
func (fakeConn) Close() error                     { return nil }
func (fakeConn) SetDeadline(time.Time) error      { return nil }
func (fakeConn) SetReadDeadline(time.Time) error  { return nil }
func (fakeConn) SetWriteDeadline(time.Time) error { return nil }
func (fakeConn) RemoteAddr() net.Addr             { return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 1} }
func discardLog() *slog.Logger                    { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
func bareServer() *Server {
	return &Server{log: discardLog(), byKey: map[string]*chanState{}, byChan: map[string]*chanState{}}
}
func barePublisher(sink func([]byte)) *publisher {
	p := &publisher{s: bareServer(), channel: "c1", gone: make(chan struct{}), since: time.Now()}
	if sink != nil {
		p.attach(&reader{sink: sink})
	}
	return p
}

// fedConn is an admitted publisher's connection that reads in.
func fedConn(in []byte, sink func([]byte)) *rtmpConn {
	p := barePublisher(sink)
	return &rtmpConn{s: p.s, c: fakeConn{r: bytes.NewReader(in)}, br: bufio.NewReader(bytes.NewReader(in)), chunkIn: 128,
		maxMsg: rtmpMessageMax, streams: map[uint32]*chunkStream{}, pub: p, mux: &flvMux{p: p}, settled: func() {}}
}

func avcConfig() []byte {
	c := []byte{0x17, 0, 0, 0, 0, 1, 0x42, 0, 0x1E, 0xFF, 0xE1, 0, byte(len(tstest.SPS))}
	c = append(append(c, tstest.SPS...), 1, 0, byte(len(tstest.PPS)))
	return append(c, tstest.PPS...)
}

// frame is an AVC picture message: a keyframe or not, with its composition
// time in milliseconds.
func frame(key bool, cts int, size int) []byte {
	b := []byte{0x27, 1, byte(cts >> 16), byte(cts >> 8), byte(cts)}
	nal := bytes.Repeat([]byte{0x33}, size)
	nal[0] = 0x41
	if key {
		b[0], nal[0] = 0x17, 0x65
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(nal)))
	return append(b, nal...)
}

// times are the PTS and DTS of the PES packets on pid.
func times(out []byte, pid uint16) (pts, dts []int64) {
	for ; len(out) >= ts.PacketSize; out = out[ts.PacketSize:] {
		p := out[:ts.PacketSize]
		if ts.PID(p) == pid && ts.PUSI(p) {
			if a, b, ok := ts.PESTimes(p); ok {
				pts, dts = append(pts, a), append(dts, b)
			}
		}
	}
	return pts, dts
}

// Messages in chunks of every header format, interleaved on two chunk
// streams, with a changed chunk size and timestamps beyond 24 bits, become
// MPEG-TS that starts at the first keyframe with the right times.
func TestRTMPChunksToMPEGTS(t *testing.T) {
	const t0 = 0x1000000 // needs the extended timestamp
	var in []byte
	in = append(in, chunked(0, 2, 128, 1, 0, 0, []byte{0, 0, 1, 0})...) // chunk size 256
	in = append(in, chunked(0, 4, 256, 9, 1, 0, avcConfig())...)
	in = append(in, chunked(0, 5, 256, 8, 1, 0, []byte{0xAF, 0, 0x11, 0x90})...)
	in = append(in, chunked(0, 4, 256, 9, 1, t0-40, frame(false, 0, 700))...) // before the first keyframe: left out
	video := chunked(1, 4, 256, 9, 1, 40, frame(true, 80, 1000))
	audio := chunked(0, 5, 256, 8, 1, t0, append([]byte{0xAF, 1}, bytes.Repeat([]byte{7}, 300)...))
	// the two messages' chunks, one after the other
	cut := 1 + 7 + 256
	in = append(in, video[:cut]...)
	in = append(in, audio[:1+11+4+256]...)
	in = append(in, video[cut:]...)
	in = append(in, audio[1+11+4+256:]...)
	in = append(in, chunked(2, 4, 256, 9, 1, 40, frame(false, 0, 1000))...) // +40 ms, same size and type
	in = append(in, append([]byte{0xC0 | 4}, frame(false, 40, 1000)[:256]...)...)
	rest := frame(false, 40, 1000)[256:]
	for len(rest) > 0 { // a message that begins with a continuation header: +40 ms again
		n := min(256, len(rest))
		in = append(append(in, 0xC0|4), rest[:n]...)
		rest = rest[n:]
	}
	var out []byte
	c := fedConn(in, func(b []byte) { out = append(out, b...); source.PutBatch(b) })
	for {
		if err := c.readChunk(); err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
	}
	c.pub.flush()
	if _, err := tstest.Check(out, 0x100, 0x1B); err != nil {
		t.Fatal(err)
	}
	pts, dts := times(out, 0x100)
	base := int64(t0)*90 + flvBase
	want := [][2]int64{{base + 80*90, base}, {base + 40*90, base + 40*90}, {base + 120*90, base + 80*90}}
	if len(pts) != len(want) {
		t.Fatalf("%d pictures, want %d", len(pts), len(want))
	}
	for i, w := range want {
		if pts[i] != w[0]&ts.TimeMask || dts[i] != w[1]&ts.TimeMask {
			t.Errorf("picture %d: PTS %d DTS %d, want %d %d", i, pts[i], dts[i], w[0]&ts.TimeMask, w[1]&ts.TimeMask)
		}
	}
	if a, _ := times(out, 0x101); len(a) != 1 || a[0] != base&ts.TimeMask {
		t.Errorf("the sound's times: %v, want %d", a, base&ts.TimeMask)
	}
}

// While nobody needs the stream nothing is written; writing begins again at
// a keyframe.
func TestRTMPIdleWritesNothing(t *testing.T) {
	var out []byte
	p := barePublisher(nil)
	p.probed = true
	m := &flvMux{p: p}
	m.video(0, avcConfig())
	m.video(0, frame(true, 0, 500))
	m.video(40, frame(false, 0, 500))
	if p.bytes.Load() == 0 || p.batch != nil || m.w != nil {
		t.Fatalf("idle: %d bytes counted, batch %v, writer %v", p.bytes.Load(), p.batch != nil, m.w != nil)
	}
	p.attach(&reader{sink: func(b []byte) { out = append(out, b...); source.PutBatch(b) }})
	m.video(80, frame(false, 0, 500))
	if len(out) != 0 {
		t.Fatal("output began in the middle of a group of pictures")
	}
	m.since = time.Now().Add(-time.Minute) // no sound will come
	m.video(120, frame(true, 0, 500))
	if pts, _ := times(out, 0x100); len(pts) != 1 || pts[0] != 120*90+flvBase {
		t.Fatalf("after the keyframe: %v", pts)
	}
}

// HEVC in the enhanced form (the codec named "hvc1") becomes an H.265 stream
// that starts at a random access picture with its parameter sets.
func TestRTMPEnhancedHEVC(t *testing.T) {
	vps, sps, pps := []byte{0x40, 0x01, 0x0C}, []byte{0x42, 0x01, 0x01}, []byte{0x44, 0x01, 0xC1}
	conf := append([]byte{0x90, 'h', 'v', 'c', '1'}, make([]byte, 23)...)
	conf[5], conf[5+21], conf[5+22] = 1, 0xFF, 3 // four-byte NAL lengths, three arrays
	for _, set := range [][]byte{vps, sps, pps} {
		conf = append(conf, set[0]>>1&0x3F, 0, 1, 0, byte(len(set)))
		conf = append(conf, set...)
	}
	picture := func(kind byte, first byte) []byte { // kind 1: with a composition time, 3: without
		b := []byte{0x90 | kind, 'h', 'v', 'c', '1'}
		if kind == 1 {
			b = append(b, 0, 0, 40)
		}
		nal := append([]byte{first, 0x01}, bytes.Repeat([]byte{0x55}, 400)...)
		return append(binary.BigEndian.AppendUint32(b, uint32(len(nal))), nal...)
	}
	var out []byte
	p := barePublisher(func(b []byte) { out = append(out, b...); source.PutBatch(b) })
	m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
	m.video(0, conf)
	m.video(0, picture(3, 0x02))  // a trailing picture before the first keyframe: left out
	m.video(40, picture(1, 0x26)) // IDR_W_RADL
	m.video(80, picture(3, 0x02))
	p.flush()
	r, err := tstest.Check(out, 0x100, 0x24)
	if err != nil || r.Keyframes != 1 {
		t.Fatalf("the output: %v, %d keyframes", err, r.Keyframes)
	}
	pts, dts := times(out, 0x100)
	if len(pts) != 2 || pts[0]-dts[0] != 40*90 || dts[1]-dts[0] != 40*90 || pts[1] != dts[1] {
		t.Errorf("times: PTS %v DTS %v", pts, dts)
	}
	for _, set := range [][]byte{vps, sps, pps} {
		if !bytes.Contains(out, append([]byte{0, 0, 1}, set...)) {
			t.Errorf("parameter set %x is not in the output", set)
		}
	}
}

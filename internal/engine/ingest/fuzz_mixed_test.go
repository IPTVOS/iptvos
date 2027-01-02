package ingest

import (
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// FuzzFLVMixed: sound and pictures in any order, with any times, on a
// muxer whose waits are over.
func FuzzFLVMixed(f *testing.F) {
	msg := func(kind byte, t uint32, b []byte) []byte {
		out := []byte{kind}
		out = binary.BigEndian.AppendUint32(out, t)
		out = binary.BigEndian.AppendUint16(out, uint16(len(b)))
		return append(out, b...)
	}
	var seed []byte
	seed = append(seed, msg(0, 0, []byte{0xAF, 0, 0x11, 0x90})...)
	seed = append(seed, msg(0, 20, []byte{0xAF, 1, 1, 2, 3})...)
	seed = append(seed, msg(1, 40, avcConfig())...)
	seed = append(seed, msg(1, 40, frame(true, 80, 64))...)
	seed = append(seed, msg(1, 80, frame(false, 0, 64))...)
	f.Add(seed, true)
	var s2 []byte
	s2 = append(s2, msg(1, 0, avcConfig())...)
	s2 = append(s2, msg(1, 0, frame(true, 0, 64))...)
	s2 = append(s2, msg(0, 0, []byte{0xAF, 0, 0x11, 0x90})...)
	s2 = append(s2, msg(0, 20, []byte{0xAF, 1, 1, 2, 3})...)
	s2 = append(s2, msg(2, 0, nil)...)
	s2 = append(s2, msg(1, 0xFFFFFFF0, frame(true, 0x7FFFFF, 64))...)
	f.Add(s2, false)
	f.Fuzz(func(t *testing.T, b []byte, late bool) {
		var r *reader
		p := barePublisher(nil)
		r = &reader{sink: func(out []byte) {
			if len(out)%ts.PacketSize != 0 {
				t.Fatalf("a batch of %d bytes", len(out))
			}
			source.PutBatch(out)
		}}
		p.attach(r)
		m := &flvMux{p: p}
		if late {
			m.since = time.Now().Add(-time.Minute)
		}
		for len(b) >= 7 {
			kind, at, n := b[0], binary.BigEndian.Uint32(b[1:]), int(binary.BigEndian.Uint16(b[5:]))
			b = b[7:]
			if n > len(b) {
				break
			}
			switch kind % 4 {
			case 0:
				m.audio(at, b[:n])
			case 1:
				m.video(at, b[:n])
			case 2: // the reader goes and comes
				p.reader.Store(nil)
				p.mu.Lock()
				p.probed = true
				p.mu.Unlock()
			case 3:
				p.attach(r)
			}
			b = b[n:]
		}
		p.flush()
		p.dropBatch()
	})
}

// FuzzSRTHandshake: any handshake datagram with a valid cookie, at a
// listener with one channel with and one without a passphrase.
func FuzzSRTHandshake(f *testing.F) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { pc.Close() })
	s := bareServer()
	s.wake, s.done = make(chan struct{}, 1), make(chan struct{})
	for _, e := range []Entry{{Channel: "c1", Proto: SRT, Ingest: source.Ingest{Key: testKey}},
		{Channel: "c2", Proto: SRT, Ingest: source.Ingest{Key: testKey + "2", Passphrase: "a passphrase!"}}} {
		c := &chanState{Entry: e}
		s.byKey[SRT+" "+e.Key], s.byChan[e.Channel] = c, c
	}
	l := &srtListener{s: s, pc: pc, secret: make([]byte, 32), conns: map[uint32]*srtConn{}, peers: map[srtPeer]*srtConn{}}
	from := netip.MustParseAddrPort("127.0.0.1:9")
	hs := func(ext []byte) []byte {
		b := make([]byte, srtHeader+srtHandshake)
		b[0] = 0x80
		h := b[srtHeader:]
		binary.BigEndian.PutUint32(h, 5)
		binary.BigEndian.PutUint32(h[8:], 1000)
		binary.BigEndian.PutUint32(h[12:], 1500)
		binary.BigEndian.PutUint32(h[20:], hsConclusion)
		binary.BigEndian.PutUint32(h[24:], 77)
		return append(b, ext...)
	}
	req := func(key, pass string) []byte {
		e := binary.BigEndian.AppendUint16(nil, extHSReq)
		e = binary.BigEndian.AppendUint16(e, 3)
		e = binary.BigEndian.AppendUint32(e, 0x00010504)
		e = binary.BigEndian.AppendUint32(e, 0xBF)
		e = binary.BigEndian.AppendUint32(e, 0x00780078)
		if pass != "" {
			var salt [16]byte
			km := kmMessage(pass, salt, make([]byte, 16))
			e = binary.BigEndian.AppendUint16(e, extKMReq)
			e = binary.BigEndian.AppendUint16(e, uint16(len(km)/4))
			e = append(e, km...)
		}
		sid := reversed(key)
		e = binary.BigEndian.AppendUint16(e, extStreamID)
		e = binary.BigEndian.AppendUint16(e, uint16(len(sid)/4))
		return append(e, sid...)
	}
	f.Add(hs(req(testKey, "")))
	f.Add(hs(req(testKey+"2", "a passphrase!")))
	f.Add(hs(req(testKey+"2", "")))
	f.Add(hs(req(testKey, "a passphrase!")))
	f.Add(hs(req(testKey+"2", "another passphrase")))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < srtHeader+srtHandshake || len(b) > srtMaxPacket {
			return
		}
		b = append([]byte(nil), b...)
		binary.BigEndian.PutUint32(b[srtHeader+28:], l.cookie(from, time.Now().Unix()/60))
		s.lim = limiter{}
		l.handshake(b, from)
		l.mu.Lock()
		conns := make([]*srtConn, 0, len(l.conns))
		for _, c := range l.conns {
			conns = append(conns, c)
		}
		l.mu.Unlock()
		for _, c := range conns {
			// what was let in showed the right channel's secrets
			want := ""
			if c.pub.channel == "c2" {
				want = "a passphrase!"
			}
			if (c.keys != nil) != (want != "") || c.passphrase != want {
				t.Fatalf("channel %s let in with keys=%v", c.pub.channel, c.keys != nil)
			}
			if len(c.answer) > len(b) {
				t.Fatalf("an answer of %d bytes to %d", len(c.answer), len(b))
			}
			c.end()
		}
		for range 200 {
			l.mu.Lock()
			n := len(l.conns)
			l.mu.Unlock()
			if n == 0 {
				break
			}
			time.Sleep(time.Millisecond)
		}
		s.mu.Lock()
		for _, c := range s.byChan {
			c.pub = nil
		}
		s.mu.Unlock()
	})
}

// FuzzRTMPLate: like FuzzRTMP, with a muxer whose waits are over.
func FuzzRTMPLate(f *testing.F) {
	var ok []byte
	ok = append(ok, chunked(0, 5, 128, 8, 1, 0, []byte{0xAF, 0, 0x11, 0x90})...)
	ok = append(ok, chunked(0, 5, 128, 8, 1, 40, []byte{0xAF, 1, 1, 2, 3})...)
	ok = append(ok, chunked(0, 4, 128, 9, 1, 0, avcConfig())...)
	ok = append(ok, chunked(1, 4, 128, 9, 1, 40, frame(true, 80, 300))...)
	ok = append(ok, chunked(0, 2, 128, 2, 0, 0, []byte{0, 0, 0, 4})...)
	ok = append(ok, chunked(0, 2, 128, 1, 0, 0, []byte{0, 0, 0, 7})...)
	f.Add(ok)
	f.Fuzz(func(t *testing.T, b []byte) {
		c := fedConn(b, func(out []byte) {
			if len(out)%ts.PacketSize != 0 {
				t.Fatalf("a batch of %d bytes", len(out))
			}
			source.PutBatch(out)
		})
		c.mux.since = time.Now().Add(-time.Minute)
		for c.readChunk() == nil {
			total := 0
			for _, cs := range c.streams {
				total += len(cs.buf)
			}
			if c.assembled != total || c.assembled > rtmpAssembleMax || len(c.streams) > rtmpStreams {
				t.Fatalf("%d bytes counted, %d kept, %d chunk streams", c.assembled, total, len(c.streams))
			}
		}
	})
}

package ingest

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// What a sender writes is never trusted: none of the parsers may panic,
// read outside its input or keep more than its limits.

func FuzzAMF(f *testing.F) {
	f.Add(amfEncode("connect", 1.0, amfPairs{"app", "live", "n", 2.0}, nil))
	f.Add([]byte{0x0A, 0xFF, 0xFF, 0xFF, 0xFF})
	f.Add([]byte{0x08, 0, 0, 0, 1, 0, 1, 'a', 0x03, 0, 1, 'b', 0x03})
	f.Fuzz(func(t *testing.T, b []byte) {
		vals, _ := amfDecode(b)
		if len(vals) > amfItems {
			t.Fatalf("%d values", len(vals))
		}
	})
}

// FuzzRTMP feeds a connection's bytes after the handshake: chunk headers,
// commands, and for an admitted publisher the pictures and the sound.
func FuzzRTMP(f *testing.F) {
	var ok []byte
	ok = append(ok, chunked(0, 4, 128, 9, 1, 0, avcConfig())...)
	ok = append(ok, chunked(0, 5, 128, 8, 1, 0, []byte{0xAF, 0, 0x11, 0x90})...)
	ok = append(ok, chunked(1, 4, 128, 9, 1, 40, frame(true, 80, 300))...)
	ok = append(ok, chunked(0, 5, 128, 8, 1, 40, []byte{0xAF, 1, 1, 2, 3})...)
	f.Add(true, ok)
	f.Add(false, chunked(0, 3, 128, 20, 0, 0, amfEncode("connect", 1.0, amfPairs{"app", "live"})))
	f.Add(false, chunked(0, 3, 128, 20, 1, 0, amfEncode("publish", 3.0, nil, testKey, "live")))
	f.Add(true, chunked(0, 4, 128, 9, 1, 0xFFFFFF+5, append([]byte{0x90, 'h', 'v', 'c', '1'}, make([]byte, 40)...)))
	f.Add(true, []byte{0x00, 0x10, 0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 9, 1, 0, 0, 0})
	f.Fuzz(func(t *testing.T, admitted bool, b []byte) {
		c := fedConn(b, func(out []byte) {
			if len(out)%ts.PacketSize != 0 {
				t.Fatalf("a batch of %d bytes", len(out))
			}
			source.PutBatch(out)
		})
		if !admitted {
			c.pub, c.mux, c.maxMsg = nil, nil, rtmpCommandMax
		}
		for c.readChunk() == nil {
			if c.assembled > rtmpAssembleMax || len(c.streams) > rtmpStreams {
				t.Fatalf("%d bytes and %d chunk streams kept", c.assembled, len(c.streams))
			}
		}
	})
}

func FuzzFLV(f *testing.F) {
	f.Add(true, avcConfig(), frame(true, 0, 64))
	f.Add(true, []byte{0x90, 'h', 'v', 'c', '1', 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 3, 1, 0x20, 0, 1, 0, 2, 0x40, 1}, []byte{0x91, 'h', 'v', 'c', '1', 0, 0, 0, 0, 0, 0, 2, 0x26, 1})
	f.Add(false, []byte{0xAF, 0, 0x11, 0x90}, []byte{0xAF, 1, 9, 9})
	f.Fuzz(func(t *testing.T, video bool, first, second []byte) {
		p := barePublisher(func(out []byte) { source.PutBatch(out) })
		m := &flvMux{p: p, since: time.Now().Add(-time.Minute)}
		for i, b := range [][]byte{first, second, second} {
			if video {
				m.video(uint32(i*40), b)
			} else {
				m.audio(uint32(i*20), b)
			}
		}
	})
}

// FuzzSRTConclusion reads a handshake's extensions: the stream id and the
// key material.
func FuzzSRTConclusion(f *testing.F) {
	var salt [16]byte
	km := kmMessage("a passphrase!", salt, make([]byte, 16))
	ext := binary.BigEndian.AppendUint16(nil, extKMReq)
	ext = binary.BigEndian.AppendUint16(ext, uint16(len(km)/4))
	ext = append(ext, km...)
	sid := reversed("#!::r=" + testKey + ",m=publish")
	ext = binary.BigEndian.AppendUint16(ext, extStreamID)
	ext = binary.BigEndian.AppendUint16(ext, uint16(len(sid)/4))
	f.Add(append(ext, sid...))
	f.Add([]byte{0, 1, 0, 3, 0, 1, 5, 4, 0, 0, 0, 0xBF, 0, 120, 0, 120})
	f.Add([]byte{0, 5, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, b []byte) {
		var h srtHello
		if h.parseExtensions(b) != nil {
			return
		}
		if len(h.streamID) > srtStreamID {
			t.Fatalf("a stream id of %d bytes", len(h.streamID))
		}
		_ = StreamKey(h.streamID)
		if h.km != nil {
			_, _ = readKM(h.km, "a passphrase!", nil)
		}
	})
}

// FuzzSRTPackets feeds an admitted sender's datagrams (each with its length
// before it) to its connection, encrypted or not.
func FuzzSRTPackets(f *testing.F) {
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		f.Fatal(err)
	}
	f.Cleanup(func() { pc.Close() })
	to := pc.LocalAddr().(*net.UDPAddr).AddrPort()
	l := &srtListener{pc: pc, conns: map[uint32]*srtConn{}, peers: map[srtPeer]*srtConn{}}
	var salt [16]byte
	key := bytes.Repeat([]byte{0x5A}, 16)
	km := kmMessage("a passphrase!", salt, key)
	k := &caller{key: key, peer: 7}
	dgram := func(b []byte) []byte { return append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...) }
	var in []byte
	for i, d := range stream(6) {
		if i != 2 {
			in = append(in, dgram(k.packet(uint32(100+i), d))...)
		}
	}
	f.Add(true, in)
	ctl := func(typ uint16, sub uint16, info uint32, cif []byte) []byte {
		b := make([]byte, srtHeader, srtHeader+len(cif))
		binary.BigEndian.PutUint16(b, 0x8000|typ)
		binary.BigEndian.PutUint16(b[2:], sub)
		binary.BigEndian.PutUint32(b[4:], info)
		return dgram(append(b, cif...))
	}
	f.Add(true, append(ctl(srtCtlUser, extKMReq, 0, km), ctl(srtCtlDropReq, 0, 0, []byte{0, 0, 0, 100, 0, 0, 0, 110})...))
	f.Add(false, append(ctl(srtCtlACKACK, 0, 1, nil), ctl(srtCtlShutdown, 0, 0, nil)...))
	f.Fuzz(func(t *testing.T, encrypted bool, b []byte) {
		p := barePublisher(func(out []byte) {
			if len(out)%ts.PacketSize != 0 {
				t.Fatalf("a batch of %d bytes", len(out))
			}
			source.PutBatch(out)
		})
		c := &srtConn{l: l, addr: netip.AddrPortFrom(to.Addr(), to.Port()), peer: 1, sock: 7, pub: p, start: time.Now(), next: 100, high: 100,
			latency: DefaultLatency, passphrase: "a passphrase!", stop: make(chan struct{})}
		if encrypted {
			c.keys, _ = readKM(km, c.passphrase, nil)
		}
		c.heard, c.sent, c.rateAt, c.rtt, c.dev = time.Now(), time.Now(), time.Now(), time.Millisecond, time.Millisecond
		now := time.Now()
		for len(b) >= 2 {
			n := int(binary.BigEndian.Uint16(b))
			b = b[2:]
			if n > len(b) || n > srtMaxPacket {
				break
			}
			if n >= srtHeader {
				bp := srtBufs.Get().(*[]byte)
				copy(*bp, b[:n])
				if !c.packet(bp, n) {
					break
				}
				now = now.Add(150 * time.Millisecond) // every packet a tick, some of them late ones
				c.tick(now)
			}
			b = b[n:]
			held := 0
			for i := range c.ring {
				if c.ring[i].b != nil {
					held++
				}
			}
			if held != c.held || seqDiff(c.high, c.next) < 0 || seqDiff(c.high, c.next) > srtRing {
				t.Fatalf("%d packets kept, counted %d; next %d, high %d", held, c.held, c.next, c.high)
			}
		}
		c.release()
	})
}

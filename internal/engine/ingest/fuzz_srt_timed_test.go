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

func FuzzSRTPacketsTimed(f *testing.F) {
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
		began, size, pkts := time.Now(), len(b), 0
		defer func() {
			if d := time.Since(began); d > 3*time.Second {
				t.Fatalf("%v for %d bytes in %d datagrams", d, size, pkts)
			}
		}()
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
				pkts++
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

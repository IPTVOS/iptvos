package ts

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// stream makes n packets on three PIDs with running continuity counters; no
// payload byte is a sync byte, so a test decides where sync bytes are.
func stream(n int) []byte {
	out := make([]byte, 0, n*PacketSize)
	var cc [3]uint8
	for i := range n {
		p := make([]byte, PacketSize)
		k := i % 3
		p[0], p[1], p[2], p[3] = SyncByte, 0x01, byte(k), 0x10|cc[k]
		cc[k] = (cc[k] + 1) & 0x0F
		for j := 4; j < PacketSize; j++ {
			p[j] = byte(i*7+j)%0x40 + 1
		}
		out = append(out, p...)
	}
	return out
}

// widen puts lead bytes before and trail bytes after every packet.
func widen(in []byte, lead, trail int) []byte {
	var out []byte
	for i := 0; i < len(in); i += PacketSize {
		out = append(out, make([]byte, lead)...)
		out = append(out, in[i:i+PacketSize]...)
		out = append(out, make([]byte, trail)...)
	}
	return out
}

// feed gives in to an aligner in reads of the given sizes (the last size
// repeats) through a buffer of size buf, as the readers do.
func feed(a *Aligner, in []byte, buf int, reads ...int) []byte {
	b := make([]byte, buf)
	have, at := 0, 0
	var out []byte
	for i := 0; at < len(in); i++ {
		n := min(reads[min(i, len(reads)-1)], len(in)-at, len(b)-have)
		copy(b[have:], in[at:at+n])
		have, at = have+n, at+n
		pkts, used := a.Align(b[:have])
		out = append(out, pkts...)
		have = copy(b, b[used:have])
	}
	return append(out, a.End(b[:have])...)
}

func TestAlignCleanStreamAnyReadSize(t *testing.T) {
	in := stream(200)
	for _, reads := range [][]int{{64 << 10}, {1}, {187}, {188}, {189}, {1000}, {3, 700, 41}} {
		var a Aligner
		if got := feed(&a, in, 4096, reads...); !bytes.Equal(got, in) {
			t.Fatalf("reads of %v: %d bytes out, want %d", reads, len(got), len(in))
		}
		if a.Faults != (Faults{}) {
			t.Fatalf("reads of %v: a clean stream counted %+v", reads, a.Faults)
		}
	}
}

func TestAlignStartsInsideAPacket(t *testing.T) {
	in := stream(50)
	var a Aligner
	got := feed(&a, in[100:], 4096, 4096)
	if !bytes.Equal(got, in[PacketSize:]) {
		t.Fatalf("%d bytes out, want the %d after the cut packet", len(got), len(in)-PacketSize)
	}
	if a.Faults != (Faults{}) {
		t.Fatalf("joining inside a packet is no fault: %+v", a.Faults)
	}
}

func TestAlignDropsOneBadPacketInPlace(t *testing.T) {
	in := stream(60)
	bad := append([]byte(nil), in...)
	bad[20*PacketSize] = 0x00 // a flipped sync byte
	want := append(append([]byte(nil), in[:20*PacketSize]...), in[21*PacketSize:]...)
	for _, reads := range [][]int{{64 << 10}, {188}, {100}, {1}} {
		var a Aligner
		if got := feed(&a, bad, 4096, reads...); !bytes.Equal(got, want) {
			t.Fatalf("reads of %v: the packets around the bad one moved (%d bytes, want %d)", reads, len(got), len(want))
		}
		if a.Dropped != 1 || a.Realigned != 0 || a.Lost != 1 {
			t.Fatalf("reads of %v: %+v, want one dropped packet, one gap and no realignment", reads, a.Faults)
		}
	}
}

func TestAlignRealignsAfterATornPacket(t *testing.T) {
	in := stream(60)
	for _, cut := range []int{1, 88, 187} { // bytes missing from packet 20
		torn := append(append([]byte(nil), in[:21*PacketSize-cut]...), in[21*PacketSize:]...)
		want := append(append([]byte(nil), in[:20*PacketSize]...), in[21*PacketSize:]...)
		for _, reads := range [][]int{{64 << 10}, {189}, {333}, {500}} {
			var a Aligner
			got := feed(&a, torn, 4096, reads...)
			if !bytes.Equal(got, want) {
				t.Fatalf("cut %d, reads of %v: %d bytes out, want %d (the torn packet left out, nothing else)", cut, reads, len(got), len(want))
			}
			if a.Dropped != 1 || a.Realigned != 1 {
				t.Fatalf("cut %d, reads of %v: %+v, want one dropped packet and one realignment", cut, reads, a.Faults)
			}
		}
	}
	// cut exactly where a read ends: the packet is filled up from the next
	// read and passed on (nothing waits for the packet after it), then the
	// grid is found again
	torn := append(append([]byte(nil), in[:21*PacketSize-88]...), in[21*PacketSize:]...)
	var b Aligner
	got := feed(&b, torn, 4096, 1)
	if len(got)%PacketSize != 0 || !bytes.HasSuffix(got, in[23*PacketSize:]) || b.Realigned != 1 {
		t.Fatalf("cut at the end of a read: %d bytes out, %+v", len(got), b.Faults)
	}
	// bytes too many between two packets
	long := append(append(append([]byte(nil), in[:20*PacketSize]...), 1, 2, 3, 4, 5), in[20*PacketSize:]...)
	var a Aligner
	if got := feed(&a, long, 4096, 500); !bytes.Equal(got, append(append([]byte(nil), in[:19*PacketSize]...), in[20*PacketSize:]...)) {
		t.Fatalf("extra bytes: %d bytes out", len(got))
	}
	if a.Realigned != 1 {
		t.Fatalf("extra bytes: %+v", a.Faults)
	}
}

func TestAlignReducesLongPackets(t *testing.T) {
	in := stream(90)
	for _, c := range []struct{ lead, trail int }{{4, 0}, {0, 16}} {
		wide := widen(in, c.lead, c.trail)
		for _, reads := range [][]int{{64 << 10}, {c.lead + c.trail + PacketSize}, {188}, {7}, {1}} {
			var a Aligner
			got := feed(&a, wide, 4096, reads...)
			if !bytes.Equal(got, in) {
				t.Fatalf("%d-byte packets, reads of %v: %d bytes out, want %d", PacketSize+c.lead+c.trail, reads, len(got), len(in))
			}
			if a.Faults != (Faults{}) {
				t.Fatalf("%d-byte packets, reads of %v: counted %+v", PacketSize+c.lead+c.trail, reads, a.Faults)
			}
		}
		// a bad one among them is left out like a 188-byte one
		wide[30*(PacketSize+c.lead+c.trail)+c.lead] = 0
		var a Aligner
		got := feed(&a, wide, 4096, 1000)
		want := append(append([]byte(nil), in[:30*PacketSize]...), in[31*PacketSize:]...)
		if !bytes.Equal(got, want) || a.Dropped != 1 || a.Realigned != 0 {
			t.Fatalf("%d-byte packets with a bad one: %d bytes out (want %d), %+v", PacketSize+c.lead+c.trail, len(got), len(want), a.Faults)
		}
	}
}

func TestAlignCountsContinuity(t *testing.T) {
	pkt := func(pid uint16, cc uint8, afc byte, mod func(p []byte)) []byte {
		p := make([]byte, PacketSize)
		p[0], p[1], p[2], p[3] = SyncByte, byte(pid>>8), byte(pid), afc<<4|cc
		if mod != nil {
			mod(p)
		}
		return p
	}
	var in []byte
	add := func(p []byte) { in = append(in, p...) }
	add(pkt(0x100, 5, 1, nil))
	add(pkt(0x100, 6, 1, nil))
	add(pkt(0x100, 6, 1, nil))                                     // a duplicate: allowed
	add(pkt(0x100, 7, 1, nil))                                     //
	add(pkt(0x100, 7, 2, nil))                                     // no payload: the counter stands
	add(pkt(0x100, 8, 1, nil))                                     //
	add(pkt(0x100, 10, 1, nil))                                    // 9 is missing: lost
	add(pkt(0x100, 3, 3, func(p []byte) { p[4], p[5] = 1, 0x80 })) // announced
	add(pkt(0x100, 4, 1, nil))                                     //
	add(pkt(0x100, 4, 1, nil))                                     // a duplicate
	add(pkt(0x100, 4, 1, nil))                                     // a third time: lost
	add(pkt(0x1FFF, 0, 1, nil))                                    // null packets do not count
	add(pkt(0x1FFF, 9, 1, nil))                                    //
	add(pkt(0x200, 0, 1, nil))                                     // another PID has its own counter
	add(pkt(0x200, 15, 1, func(p []byte) { p[1] |= 0x80 }))        // marked broken: counted as that, passed on
	add(pkt(0x200, 1, 1, nil))                                     //
	add(pkt(0x100, 5, 1, nil))                                     //
	var a Aligner
	if got := feed(&a, in, 4096, 4096); !bytes.Equal(got, in) {
		t.Fatalf("%d bytes out, want all %d", len(got), len(in))
	}
	if want := (Faults{Lost: 2, Flagged: 1}); a.Faults != want {
		t.Fatalf("%+v, want %+v", a.Faults, want)
	}
	a.Reset()
	feed(&a, pkt(0x100, 9, 1, nil), 4096, 4096)
	if a.Lost != 2 {
		t.Fatalf("a new stream starts its counters again: %+v", a.Faults)
	}
}

// Random damage never breaks the output's grid, and the reader always gets
// on: nothing is kept back for more than two strides.
func TestAlignRandomDamage(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	in := stream(4000)
	for round := range 50 {
		bad := append([]byte(nil), in...)
		for range 1 + rng.IntN(8) {
			at := rng.IntN(len(bad) - 2000)
			switch rng.IntN(3) {
			case 0:
				bad[at] ^= 0xFF
			case 1:
				bad = append(bad[:at], bad[at+1+rng.IntN(400):]...)
			default:
				junk := make([]byte, 1+rng.IntN(400))
				for i := range junk {
					junk[i] = byte(rng.IntN(256))
				}
				bad = append(bad[:at], append(junk, bad[at:]...)...)
			}
		}
		var a Aligner
		got := feed(&a, bad, 1024, 1+rng.IntN(900))
		if len(got)%PacketSize != 0 {
			t.Fatalf("round %d: %d bytes out", round, len(got))
		}
		wrong := 0
		for i := 0; i < len(got); i += PacketSize {
			if got[i] != SyncByte {
				t.Fatalf("round %d: packet %d has no sync byte", round, i/PacketSize)
			}
			if !bytes.Contains(in, got[i:i+PacketSize]) {
				wrong++
			}
		}
		// a payload byte changed stays unseen; a packet made of two halves
		// can only pass where the damage put a sync byte in its place
		if wrong > 8 || len(got) < len(in)*9/10 {
			t.Fatalf("round %d: %d packets that were never sent, %d of %d bytes out (%+v)", round, wrong, len(got), len(in), a.Faults)
		}
	}
}

func TestAlignAllocatesNothing(t *testing.T) {
	in := stream(64)
	buf := make([]byte, len(in))
	var a Aligner
	if n := testing.AllocsPerRun(100, func() {
		copy(buf, in)
		a.Align(buf)
	}); n != 0 {
		t.Fatalf("%v allocations per read", n)
	}
}

// alignOnce is how the readers aligned before: the grid was looked for at
// the start of a read only (the baseline of the benchmark).
func alignOnce(buf []byte) (pkts []byte, used int) {
	have, start := len(buf), 0
	for start < have && !(buf[start] == SyncByte && (start+PacketSize >= have || buf[start+PacketSize] == SyncByte)) {
		start++
	}
	whole := (have - start) / PacketSize
	return buf[start : start+whole*PacketSize], start + whole*PacketSize
}

var benchSink int

func benchAlign(b *testing.B, in []byte, align func([]byte) ([]byte, int)) {
	buf := make([]byte, 64<<10)
	b.SetBytes(int64(len(in)))
	b.ReportAllocs()
	for b.Loop() {
		have := 0
		for at := 0; at < len(in); {
			n := copy(buf[have:], in[at:])
			at, have = at+n, have+n
			pkts, used := align(buf[:have])
			benchSink += len(pkts)
			have = copy(buf, buf[used:have])
		}
	}
}

// The read loop's alignment, per megabyte of input read in 64 KB pieces
// (both copy the input into the read buffer first, as a read does).
func BenchmarkAlign(b *testing.B) {
	in := stream(1 << 20 / PacketSize)
	b.Run("before/188", func(b *testing.B) { benchAlign(b, in, alignOnce) })
	b.Run("after/188", func(b *testing.B) { var a Aligner; benchAlign(b, in, a.Align) })
	b.Run("after/192", func(b *testing.B) { var a Aligner; benchAlign(b, widen(in, 4, 0), a.Align) })
	b.Run("after/204", func(b *testing.B) { var a Aligner; benchAlign(b, widen(in, 0, 16), a.Align) })
	damaged := append([]byte(nil), in...)
	for i := 500; i < len(damaged)/PacketSize; i += 500 {
		damaged[i*PacketSize] = 0
	}
	b.Run("after/188-damaged", func(b *testing.B) { var a Aligner; benchAlign(b, damaged, a.Align) })
}

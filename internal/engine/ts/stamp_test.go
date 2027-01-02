package ts

import (
	"bytes"
	"testing"
)

// picturePacket is the first packet of a picture with a PTS alone, its
// adaptation field af bytes long with a PCR's room in it, and the payload's
// elementary stream.
func picturePacket(pts int64, af int, es []byte, length int) []byte {
	p := bytes.Repeat([]byte{0xFF}, PacketSize)
	p[0], p[1], p[2], p[3], p[4], p[5] = SyncByte, 0x41, 0, 0x30, byte(af), 0x40
	pes := []byte{0, 0, 1, 0xE0, byte(length >> 8), byte(length), 0x80, 0x80, 5, 0x21, 0, 1, 0, 1}
	pesSetTime(pes[9:], pts)
	copy(p[5+af:], pes)
	copy(p[5+af+len(pes):], es)
	return p
}

func TestAddDTS(t *testing.T) {
	es := bytes.Repeat([]byte{0xAB, 0xCD, 3}, 60)
	for _, tc := range []struct {
		af, length, want int
		more             bool
	}{
		{7, 0, 0, false}, {7, 500, 505, false}, {20, 0xFFFD, 0, false}, {5, 0, 0, true}, {1, 300, 305, true}, {-1, 0, 0, true},
	} {
		for _, pts := range []int64{0, 7200, 1<<33 - 1} {
			p := picturePacket(pts, max(tc.af, 0), es, tc.length)
			if tc.af < 0 { // no adaptation field at all
				q := picturePacket(pts, 0, es, tc.length)
				p[3], p = 0x10, append(append(p[:3:3], 0x10), q[5:]...)
				p = append(p, 0x77)
			}
			data := bytes.Clone(PESData(p))
			rai := RAI(p)
			more := AddDTS(p, Add(pts, -3600))
			if (more != nil) != tc.more || len(p) != PacketSize {
				t.Fatalf("room %d: a second packet %v", tc.af, more != nil)
			}
			gp, gd, ok := PESTimes(p)
			if !ok || gp != pts || Diff(pts, gd) != 3600 {
				t.Fatalf("PTS %d: now %d and %d", pts, gp, gd)
			}
			got := bytes.Clone(PESData(p))
			if more != nil {
				if PUSI(more) || PID(more) != PID(p) || RAI(more) || len(Payload(more)) != 5 {
					t.Fatalf("the second packet: % x", more[:8])
				}
				got = append(got, Payload(more)...)
			}
			if !bytes.Equal(got, data) || RAI(p) != rai || !PUSI(p) {
				t.Fatalf("room %d: the picture itself or the packet's flags changed", tc.af)
			}
			if n := int(Payload(p)[4])<<8 | int(Payload(p)[5]); n != tc.want {
				t.Fatalf("length %d, want %d", n, tc.want)
			}
			was := bytes.Clone(p)
			if AddDTS(p, 0) != nil || !bytes.Equal(p, was) {
				t.Fatal("a second DTS")
			}
			StampPES(p, 90000, 86400)
			if gp, gd, _ = PESTimes(p); gp != 90000 || gd != 86400 {
				t.Fatalf("stamped: %d and %d", gp, gd)
			}
		}
	}
	p := picturePacket(5, 7, es, 0)
	StampPES(p, 90000, 86400)
	if gp, gd, _ := PESTimes(p); gp != 86400 || gd != 86400 { // shown when decoded
		t.Fatalf("stamped without a DTS: %d and %d", gp, gd)
	}
}

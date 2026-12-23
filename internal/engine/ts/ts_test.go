package ts

import "testing"

func TestDiffAndAdd(t *testing.T) {
	if got := Diff(5, TimeMask-4); got != 10 {
		t.Fatalf("Diff across wrap = %d, want 10", got)
	}
	if got := Diff(TimeMask-4, 5); got != -10 {
		t.Fatalf("Diff back across wrap = %d, want -10", got)
	}
	if got := Add(TimeMask, 2); got != 1 {
		t.Fatalf("Add wrap = %d, want 1", got)
	}
	if got := Add(1, -2); got != TimeMask {
		t.Fatalf("Add negative = %d, want %d", got, TimeMask)
	}
}

func TestPATPMTRoundTrip(t *testing.T) {
	var pkt [PacketSize]byte
	BuildPAT(pkt[:], 7, 0x1234, 3, 5)
	var s Section
	sec, ok := s.Write(pkt[:])
	if !ok {
		t.Fatal("PAT section not complete or bad CRC")
	}
	prog, pid, ok := ParsePAT(sec)
	if !ok || prog != 7 || pid != 0x1234 {
		t.Fatalf("PAT = %d %#x %v", prog, pid, ok)
	}
	m := PMT{Program: 1, PCRPID: 0x100, Streams: []Stream{
		{Type: 0x1B, PID: 0x100},
		{Type: 0x06, PID: 0x101, Info: []byte{0x6A, 0x01, 0x00, 0x0A, 0x04, 'd', 'e', 'u', 0}},
	}}
	if !BuildPMT(pkt[:], 0x1000, m, 9, 0) {
		t.Fatal("PMT does not fit")
	}
	var s2 Section
	sec, ok = s2.Write(pkt[:])
	if !ok {
		t.Fatal("PMT section incomplete or bad CRC")
	}
	if v := sec[5] >> 1 & 0x1F; v != 9 {
		t.Fatalf("version %d", v)
	}
	got, ok := ParsePMT(sec)
	if !ok || got.PCRPID != 0x100 || len(got.Streams) != 2 || got.Streams[1].PID != 0x101 {
		t.Fatalf("PMT = %+v %v", got, ok)
	}
	if IsVideo(got.Streams[1].Type) || !IsAudio(got.Streams[1]) || !IsVideo(got.Streams[0].Type) {
		t.Fatal("stream kinds")
	}
	// a corrupted section is rejected
	pkt[20] ^= 0xFF
	var s3 Section
	if _, ok := s3.Write(pkt[:]); ok {
		t.Fatal("bad CRC accepted")
	}
}

func TestSectionAcrossPackets(t *testing.T) {
	m := PMT{Program: 1, PCRPID: 0x100}
	for i := 0; i < 30; i++ {
		m.Streams = append(m.Streams, Stream{Type: 0x0F, PID: uint16(0x200 + i), Info: []byte{0x0A, 0x04, 'e', 'n', 'g', 0}})
	}
	sec := []byte{0x02, 0xB0, 0, 0, 1, 0xC1, 0, 0, 0xE1, 0x00, 0xF0, 0}
	for _, s := range m.Streams {
		sec = append(sec, s.Type, 0xE0|byte(s.PID>>8), byte(s.PID), 0xF0, byte(len(s.Info)))
		sec = append(sec, s.Info...)
	}
	sec = finishSection(sec)
	if len(sec) < 200 {
		t.Fatalf("section too small for the test: %d", len(sec))
	}
	data := append([]byte{0}, sec...) // pointer field
	var s Section
	var got []byte
	first := true
	cc := uint8(0)
	for len(data) > 0 {
		p := make([]byte, PacketSize)
		p[0], p[2], p[3] = SyncByte, 0x00, 0x10|cc
		cc = (cc + 1) & 0x0F
		p[1] = 0x10
		if first {
			p[1] |= 0x40
		}
		n := copy(p[4:], data)
		for i := 4 + n; i < PacketSize; i++ {
			p[i] = 0xFF
		}
		data = data[n:]
		first = false
		if sec, ok := s.Write(p); ok {
			got = append([]byte(nil), sec...)
		}
	}
	pm, ok := ParsePMT(got)
	if !ok || len(pm.Streams) != 30 {
		t.Fatalf("multi-packet PMT: %v %d", ok, len(pm.Streams))
	}
}

func TestPCRAndPESShift(t *testing.T) {
	p := make([]byte, PacketSize)
	p[0], p[1], p[3] = SyncByte, 0x41, 0x30
	p[4] = 7
	p[5] = 0x10
	base := int64(TimeMask - 100)
	p[6], p[7], p[8], p[9], p[10], p[11] = byte(base>>25), byte(base>>17), byte(base>>9), byte(base>>1), byte(base<<7)|0x7E, 0x55
	pes := []byte{0, 0, 1, 0xE0, 0, 0, 0x80, 0xC0, 10}
	pes = append(pes, 0x31, 0, 1, 0, 1, 0x11, 0, 1, 0, 1)
	copy(p[12:], pes)
	ShiftPCR(p, 200)
	if got, _ := PCR(p); got != 99 {
		t.Fatalf("PCR after wrap = %d, want 99", got)
	}
	if p[11] != 0x55 || p[10]&0x7E != 0x7E {
		t.Fatal("PCR extension or reserved bits changed")
	}
	pts, dts, ok := PESTimes(p)
	if !ok {
		t.Fatal("no PES times")
	}
	ShiftPES(p, -10)
	p2, d2, _ := PESTimes(p)
	if Diff(p2, pts) != -10 || Diff(d2, dts) != -10 {
		t.Fatalf("PES shift: %d %d -> %d %d", pts, dts, p2, d2)
	}
}

func TestKeyStart(t *testing.T) {
	cases := []struct {
		name    string
		typ     uint8
		es      []byte
		decided bool
		key     bool
	}{
		{"h264 idr", 0x1B, []byte{0, 0, 0, 1, 9, 0xF0, 0, 0, 0, 1, 0x67, 1, 0, 0, 1, 0x65, 0x88}, true, true},
		{"h264 p", 0x1B, []byte{0, 0, 0, 1, 9, 0xF0, 0, 0, 0, 1, 0x41, 0x9A}, true, false},
		{"h264 recovery sei", 0x1B, []byte{0, 0, 1, 0x06, 6, 1, 0xC4, 0x80, 0, 0, 1, 0x41}, true, true},
		{"h264 only aud", 0x1B, []byte{0, 0, 0, 1, 9, 0xF0}, false, false},
		{"hevc idr", 0x24, []byte{0, 0, 0, 1, 0x46, 1, 0x50, 0, 0, 0, 1, 0x26, 1, 0xAF}, true, true},
		{"hevc cra", 0x24, []byte{0, 0, 1, 0x2A, 1, 0xAF}, true, true},
		{"hevc trail", 0x24, []byte{0, 0, 1, 0x02, 1, 0xD0}, true, false},
		{"mpeg2 i", 0x02, []byte{0, 0, 1, 0xB3, 1, 2, 3, 0, 0, 1, 0x00, 0x00, 0x08}, true, true},
		{"mpeg2 p", 0x02, []byte{0, 0, 1, 0x00, 0x00, 0x10}, true, false},
		{"unknown codec", 0x42, []byte{1, 2, 3}, true, false},
	}
	for _, c := range cases {
		d, k := KeyStart(c.typ, c.es)
		if d != c.decided || k != c.key {
			t.Errorf("%s: decided=%v key=%v, want %v %v", c.name, d, k, c.decided, c.key)
		}
	}
}

// packed: a section ends in the packet where the next one starts
func TestSectionPacked(t *testing.T) {
	m := PMT{Program: 1, PCRPID: 0x100}
	for i := 0; i < 20; i++ {
		m.Streams = append(m.Streams, Stream{Type: 0x0F, PID: uint16(0x200 + i), Info: []byte{0x0A, 0x04, 'e', 'n', 'g', 0}})
	}
	build := func(v uint8) []byte {
		sec := []byte{0x02, 0xB0, 0, 0, 1, 0xC1 | v<<1, 0, 0, 0xE1, 0x00, 0xF0, 0}
		for _, s := range m.Streams {
			sec = append(sec, s.Type, 0xE0|byte(s.PID>>8), byte(s.PID), 0xF0, byte(len(s.Info)))
			sec = append(sec, s.Info...)
		}
		return finishSection(sec)
	}
	a, b := build(1), build(2)
	// packet 1: pointer 0, start of a; packet 2: rest of a then b starts (pointer = rest of a)
	p1 := make([]byte, PacketSize)
	p1[0], p1[1], p1[3] = SyncByte, 0x40, 0x10
	p1[4] = 0
	n1 := copy(p1[5:], a)
	rest := a[n1:]
	p2 := make([]byte, PacketSize)
	p2[0], p2[1], p2[3] = SyncByte, 0x40, 0x11
	p2[4] = byte(len(rest))
	copy(p2[5:], rest)
	n2 := copy(p2[5+len(rest):], b)
	p3 := make([]byte, PacketSize)
	p3[0], p3[1], p3[3] = SyncByte, 0x00, 0x12
	n3 := copy(p3[4:], b[n2:])
	for i := 4 + n3; i < PacketSize; i++ {
		p3[i] = 0xFF
	}
	var s Section
	if _, ok := s.Write(p1); ok {
		t.Fatal("complete after one packet")
	}
	got, ok := s.Write(p2)
	if !ok || got[5]>>1&0x1F != 1 {
		t.Fatalf("first packed section: %v", ok)
	}
	got, ok = s.Write(p3)
	if !ok || got[5]>>1&0x1F != 2 {
		t.Fatalf("second packed section: %v", ok)
	}
	// a lost continuation packet drops the section
	var s2 Section
	s2.Write(p1)
	p3[3] = 0x15
	if _, ok := s2.Write(p3); ok {
		t.Fatal("section completed across a CC gap")
	}
}

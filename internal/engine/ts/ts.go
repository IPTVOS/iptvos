// Package ts holds the MPEG-TS helpers of the stream engine: packet fields,
// PES timestamps, PSI sections and keyframe detection. All functions work on
// one 188-byte packet in place and never allocate.
package ts

const (
	// PacketSize is the size of one MPEG-TS packet.
	PacketSize = 188
	// SyncByte starts every packet.
	SyncByte = 0x47
	// PIDPAT is the PID of the program association table.
	PIDPAT = 0x0000
	// PIDNull is the null packet PID.
	PIDNull = 0x1FFF
	// TimeMask keeps a 33-bit PTS/DTS/PCR base.
	TimeMask = 1<<33 - 1
	// ClockHz is the PTS/DTS clock.
	ClockHz = 90000
)

// PID returns the packet's PID.
func PID(p []byte) uint16 { return uint16(p[1]&0x1F)<<8 | uint16(p[2]) }

// SetPID rewrites the packet's PID.
func SetPID(p []byte, pid uint16) {
	p[1] = p[1]&0xE0 | byte(pid>>8)&0x1F
	p[2] = byte(pid)
}

// PUSI reports that a PES packet or PSI section starts in this packet.
func PUSI(p []byte) bool { return p[1]&0x40 != 0 }

// CC returns the continuity counter.
func CC(p []byte) uint8 { return p[3] & 0x0F }

// SetCC rewrites the continuity counter.
func SetCC(p []byte, cc uint8) { p[3] = p[3]&0xF0 | cc&0x0F }

// HasPayload reports whether the packet carries a payload.
func HasPayload(p []byte) bool { return p[3]&0x10 != 0 }

// AdaptationField returns the adaptation field after its length byte, nil
// when there is none.
func AdaptationField(p []byte) []byte {
	if p[3]&0x20 == 0 {
		return nil
	}
	n := int(p[4])
	if n == 0 || 5+n > PacketSize {
		return nil
	}
	return p[5 : 5+n]
}

// Payload returns the packet's payload, nil when it has none.
func Payload(p []byte) []byte {
	if !HasPayload(p) {
		return nil
	}
	start := 4
	if p[3]&0x20 != 0 {
		start += 1 + int(p[4])
	}
	if start >= PacketSize {
		return nil
	}
	return p[start:]
}

// RAI reports the random_access_indicator.
func RAI(p []byte) bool {
	af := AdaptationField(p)
	return len(af) > 0 && af[0]&0x40 != 0
}

// PCR returns the packet's PCR base (90 kHz).
func PCR(p []byte) (int64, bool) {
	af := AdaptationField(p)
	if len(af) < 7 || af[0]&0x10 == 0 {
		return 0, false
	}
	b := af[1:7]
	return int64(b[0])<<25 | int64(b[1])<<17 | int64(b[2])<<9 | int64(b[3])<<1 | int64(b[4]>>7), true
}

// ShiftPCR adds off (90 kHz) to the packet's PCR base, if it has one. The
// 27 MHz extension is kept.
func ShiftPCR(p []byte, off int64) {
	af := AdaptationField(p)
	if len(af) < 7 || af[0]&0x10 == 0 {
		return
	}
	b := af[1:7]
	base := int64(b[0])<<25 | int64(b[1])<<17 | int64(b[2])<<9 | int64(b[3])<<1 | int64(b[4]>>7)
	base = Add(base, off)
	b[0] = byte(base >> 25)
	b[1] = byte(base >> 17)
	b[2] = byte(base >> 9)
	b[3] = byte(base >> 1)
	b[4] = b[4]&0x7F | byte(base<<7)
}

// Add adds off to a 33-bit time and wraps (off may be negative).
func Add(t, off int64) int64 { return (t + off) & TimeMask }

// Diff returns a - b for 33-bit times, taking the shorter way around the
// wrap: the result is in [-2^32, 2^32).
func Diff(a, b int64) int64 {
	d := (a - b) & TimeMask
	if d >= 1<<32 {
		d -= 1 << 33
	}
	return d
}

// pesHeader finds the PTS and DTS of a PES packet starting in pay (the
// payload of a PUSI packet) and where its elementary stream bytes start; -1
// when absent.
func pesHeader(pay []byte) (ptsAt, dtsAt, esAt int) {
	ptsAt, dtsAt, esAt = -1, -1, -1
	if len(pay) < 9 || pay[0] != 0 || pay[1] != 0 || pay[2] != 1 {
		return
	}
	switch sid := pay[3]; sid {
	case 0xBC, 0xBE, 0xBF, 0xF0, 0xF1, 0xF2, 0xF8, 0xFF:
		return // no optional PES header
	}
	if pay[6]&0xC0 != 0x80 {
		return
	}
	esAt = 9 + int(pay[8])
	if esAt > len(pay) {
		esAt = -1
	}
	switch pay[7] >> 6 {
	case 2:
		if len(pay) >= 14 {
			ptsAt = 9
		}
	case 3:
		if len(pay) >= 19 {
			ptsAt, dtsAt = 9, 14
		}
	}
	return
}

func pesTime(b []byte) int64 {
	return int64(b[0]>>1&0x07)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

func pesSetTime(b []byte, t int64) {
	t &= TimeMask
	b[0] = b[0]&0xF1 | byte(t>>29)&0x0E
	b[1] = byte(t >> 22)
	b[2] = byte(t>>14)&0xFE | b[2]&0x01
	b[3] = byte(t >> 7)
	b[4] = byte(t<<1)&0xFE | b[4]&0x01
}

// PESTimes reads the timestamps of the PES packet starting in p (a PUSI
// packet). dts equals pts when the packet has no DTS.
func PESTimes(p []byte) (pts, dts int64, ok bool) {
	pay := Payload(p)
	pa, da, _ := pesHeader(pay)
	if pa < 0 {
		return 0, 0, false
	}
	pts = pesTime(pay[pa:])
	dts = pts
	if da >= 0 {
		dts = pesTime(pay[da:])
	}
	return pts, dts, true
}

// ShiftPES adds off to the PTS and DTS of the PES packet starting in p.
func ShiftPES(p []byte, off int64) {
	pay := Payload(p)
	pa, da, _ := pesHeader(pay)
	if pa >= 0 {
		pesSetTime(pay[pa:], pesTime(pay[pa:])+off)
	}
	if da >= 0 {
		pesSetTime(pay[da:], pesTime(pay[da:])+off)
	}
}

// StampPES sets the PTS and DTS of the PES packet starting in p. One without a
// DTS, whose picture is shown when it is decoded, gets dts as its PTS: the
// order of decoding is the one that counts.
func StampPES(p []byte, pts, dts int64) {
	pay := Payload(p)
	pa, da, _ := pesHeader(pay)
	switch {
	case da >= 0:
		pesSetTime(pay[pa:], pts)
		pesSetTime(pay[da:], dts)
	case pa >= 0:
		pesSetTime(pay[pa:], dts)
	}
}

// AddDTS gives the PES packet starting in p, which has a PTS alone, the DTS
// dts. Its header grows by five bytes: they take the place of stuffing in p's
// adaptation field, or push the payload's last five into another packet, which
// is returned and belongs behind p (its counter is p's; the caller numbers the
// packets). Any other packet stays as it is.
func AddDTS(p []byte, dts int64) (more []byte) {
	pay := Payload(p)
	if pa, da, _ := pesHeader(pay); pa != 9 || da >= 0 || len(pay) < 32 {
		return nil
	}
	if af := AdaptationField(p); len(af) >= 6 && af[0]&0x1F == 0 { // flags, and nothing behind them but stuffing
		p[4] -= 5
		at := PacketSize - len(pay)
		pay = p[at-5:]
		copy(pay, p[at:at+14])
	} else {
		more = make([]byte, PacketSize)
		for i := range more {
			more[i] = 0xFF
		}
		copy(more, p[:4])
		more[1] &^= 0x40 // nothing starts here
		more[3] |= 0x30
		more[4], more[5] = PacketSize-5-5, 0
		copy(more[PacketSize-5:], pay[len(pay)-5:])
		copy(pay[19:], pay[14:len(pay)-5])
	}
	pay[7] |= 0xC0
	pay[8] += 5
	pay[9] = pay[9]&0x0F | 0x30
	pay[14] = 0x11
	pay[16], pay[18] = 1, 1 // marker bits
	pesSetTime(pay[14:], dts)
	if n := int(pay[4])<<8 | int(pay[5]); n > 0 {
		if n += 5; n > 0xFFFF {
			n = 0 // a picture's length may be left open
		}
		pay[4], pay[5] = byte(n>>8), byte(n)
	}
	return more
}

// PESData returns the elementary stream bytes in the PUSI packet p (after
// the PES header), nil when the header is incomplete.
func PESData(p []byte) []byte {
	pay := Payload(p)
	_, _, es := pesHeader(pay)
	if es < 0 {
		return nil
	}
	return pay[es:]
}

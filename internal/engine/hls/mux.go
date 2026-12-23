package hls

import (
	"io"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// muxer writes the slate's MPEG-TS packets.
type muxer struct {
	w   io.Writer
	cc  map[uint16]uint8
	p   [ts.PacketSize]byte
	af  []byte
	hdr []byte
	err error
}

func newMuxer() *muxer { return &muxer{cc: map[uint16]uint8{}} }

func (m *muxer) write(p []byte) {
	if m.err == nil {
		_, m.err = m.w.Write(p)
	}
}

func (m *muxer) nextCC(pid uint16) uint8 {
	c := m.cc[pid]
	m.cc[pid] = (c + 1) & 0x0F
	return c
}

// psi writes a copy of a one-packet PSI table with the muxer's counter.
func (m *muxer) psi(pkt []byte) {
	copy(m.p[:], pkt)
	ts.SetCC(m.p[:], m.nextCC(ts.PID(pkt)))
	m.write(m.p[:])
}

func pcrBytes(dst []byte, pcr int64) []byte {
	b := pcr & ts.TimeMask
	return append(dst, byte(b>>25), byte(b>>17), byte(b>>9), byte(b>>1), byte(b<<7)|0x7E, 0x00)
}

// pcrOnly writes an adaptation-field-only packet carrying a PCR.
func (m *muxer) pcrOnly(pid uint16, pcr int64) {
	p := m.p[:]
	p[0], p[1], p[2] = ts.SyncByte, byte(pid>>8)&0x1F, byte(pid)
	p[3] = 0x20 | (m.cc[pid]-1)&0x0F // no payload: the counter does not move
	p[4] = ts.PacketSize - 5
	p[5] = 0x10
	pcrBytes(p[6:6], pcr)
	for i := 12; i < ts.PacketSize; i++ {
		p[i] = 0xFF
	}
	m.write(p)
}

func timeField(dst []byte, prefix byte, t int64) []byte {
	t &= ts.TimeMask
	return append(dst, prefix<<4|byte(t>>29)&0x0E|1, byte(t>>22), byte(t>>14)|1, byte(t>>7), byte(t<<1)|1)
}

// pes writes one PES packet. pcr >= 0 puts a PCR on its first packet; key
// sets the random access indicator. A video PES gets length 0 (unbounded).
func (m *muxer) pes(pid uint16, sid byte, pts, dts int64, pcr int64, key bool, data []byte) {
	h := append(m.hdr[:0], 0, 0, 1, sid, 0, 0, 0x84) // data_alignment_indicator
	if dts != pts {
		h = append(h, 0xC0, 10)
		h = timeField(h, 3, pts)
		h = timeField(h, 1, dts)
	} else {
		h = append(h, 0x80, 5)
		h = timeField(h, 2, pts)
	}
	if l := len(h) - 6 + len(data); sid&0xF0 != 0xE0 && l <= 0xFFFF {
		h[4], h[5] = byte(l>>8), byte(l)
	}
	m.hdr = h
	first := true
	for len(h) > 0 || len(data) > 0 {
		af := m.af[:0]
		hasAF := false
		if first && (pcr >= 0 || key) {
			hasAF = true
			flags := byte(0)
			if key {
				flags |= 0x40
			}
			if pcr >= 0 {
				flags |= 0x10
			}
			af = append(af, flags)
			if pcr >= 0 {
				af = pcrBytes(af, pcr)
			}
		}
		room := ts.PacketSize - 4
		if hasAF {
			room -= 1 + len(af)
		}
		if left := len(h) + len(data); left < room {
			s := room - left
			if !hasAF {
				hasAF = true
				s-- // the length byte
				if s > 0 {
					af = append(af, 0x00)
					s--
				}
			}
			for ; s > 0; s-- {
				af = append(af, 0xFF)
			}
			room = left
		}
		m.af = af
		p := m.p[:]
		p[0] = ts.SyncByte
		p[1] = byte(pid>>8) & 0x1F
		if first {
			p[1] |= 0x40
		}
		p[2] = byte(pid)
		p[3] = 0x10 | m.nextCC(pid)
		at := 4
		if hasAF {
			p[3] |= 0x20
			p[4] = byte(len(af))
			copy(p[5:], af)
			at = 5 + len(af)
		}
		k := copy(p[at:at+room], h)
		h = h[k:]
		k2 := copy(p[at+k:at+room], data)
		data = data[k2:]
		m.write(p)
		first = false
	}
}

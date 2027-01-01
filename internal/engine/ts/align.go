package ts

import "bytes"

// Packet sizes a source may send: plain packets, packets with a 4-byte time
// stamp before each (192) and packets with 16 bytes of error correction
// after each (204). The extra bytes are left out.
var strides = [...]int{PacketSize, 192, 204}

// MaxStride is the longest distance between two packets of a source.
const MaxStride = 204

// alignRun is how many sync bytes in a row, a packet apart, find the grid
// again after it was lost.
const alignRun = 3

// Faults counts what was wrong with a source's MPEG-TS.
type Faults struct {
	Dropped   uint64 `json:"dropped,omitempty"`   // packets left out: no sync byte where one belongs, or the bytes passed over until the grid was found again
	Realigned uint64 `json:"realigned,omitempty"` // times the packet grid was lost and found again
	Lost      uint64 `json:"lost,omitempty"`      // gaps in the continuity counters (a duplicate and an announced discontinuity are none)
	Flagged   uint64 `json:"flagged,omitempty"`   // packets the source itself marked as broken (transport_error_indicator)
}

// Errors is how many packets were damaged or missing (a realignment is the
// consequence of dropped packets, not one more).
func (f Faults) Errors() uint64 { return f.Dropped + f.Lost + f.Flagged }

// Sub returns f - o, field by field.
func (f Faults) Sub(o Faults) Faults {
	return Faults{f.Dropped - o.Dropped, f.Realigned - o.Realigned, f.Lost - o.Lost, f.Flagged - o.Flagged}
}

// Add returns f + o, field by field.
func (f Faults) Add(o Faults) Faults {
	return Faults{f.Dropped + o.Dropped, f.Realigned + o.Realigned, f.Lost + o.Lost, f.Flagged + o.Flagged}
}

const (
	ccSeen = 0x10 // the PID's counter is known
	ccDup  = 0x20 // the last packet repeated the one before (allowed once)
)

// Aligner finds the packets in the bytes of a source and counts what is
// wrong with them. Every packet is checked, not only the first of a read:
//
//   - a packet without its sync byte between two good ones is left out, and
//     the packets after it stay where they are
//   - when the grid is lost (a packet that is too short or too long), the
//     packet it was lost at is left out and the grid is found again at
//     alignRun sync bytes in a row
//   - 192- and 204-byte packets are reduced to 188
//   - packets may be split over reads in any way: what Align does not use
//     yet is given to it again with the next bytes
//
// The zero value is ready. It allocates nothing per packet.
type Aligner struct {
	Faults
	stride  int  // the distance between two packets; 0: not found (yet, or again)
	lost    bool // the grid was lost: finding it is a realignment
	skipped int  // bytes passed over since it was lost
	skip    int  // bytes of the last packet's trailer that the next read brings
	cc      [PIDNull + 1]uint8
}

// Reset begins a new stream (an HLS segment, a new connection): the grid and
// the continuity counters start again, the counts stay.
func (a *Aligner) Reset() {
	a.stride, a.lost, a.skipped, a.skip = 0, false, 0, 0
	clear(a.cc[:])
}

// Align returns the whole packets at the start of buf, 188 bytes each, and
// how many bytes of buf it used; the caller keeps buf[used:] and calls again
// once more bytes follow them. The packets are in buf itself (moved together
// in place where something between them was left out). Align never leaves
// more than 2*MaxStride bytes unused.
//
// A packet is handed on as soon as it is whole: Align does not wait for the
// one after it. So a packet that is cut short exactly where a read ends is
// passed on, filled up from the next read, before the grid is found again.
func (a *Aligner) Align(buf []byte) (pkts []byte, used int) {
	n := len(buf)
	r := min(a.skip, n)
	a.skip -= r
	from, w := -1, 0
	for {
		if a.stride == 0 {
			o, stride := a.find(buf[r:])
			if a.lost {
				a.skipped += o
			}
			r += o
			if stride == 0 {
				break
			}
			a.stride = stride
			if a.lost {
				a.Realigned++
				a.Dropped += uint64((a.skipped + stride - 1) / stride)
				a.lost, a.skipped = false, 0
			}
		}
		if n-r < PacketSize {
			break
		}
		s := a.stride
		if buf[r] != SyncByte {
			if r+s >= n {
				break // the next packet tells whether only this one is bad
			}
			if buf[r+s] != SyncByte {
				a.lose()
				continue
			}
			a.Dropped++ // one bad packet between good ones
			r += s
			continue
		}
		if r+s < n && buf[r+s] != SyncByte {
			// the next packet does not begin where it should: it is the bad
			// one when the packet after it is in its place, else this one is
			// too short or too long
			if r+2*s >= n {
				break
			}
			if buf[r+2*s] != SyncByte {
				a.lose()
				a.skipped, r = 1, r+1
				continue
			}
		}
		p := buf[r : r+PacketSize]
		a.count(p)
		if from < 0 {
			from, w = r, r
		}
		if w != r {
			copy(buf[w:], p)
		}
		w += PacketSize
		r += s
		if r > n { // the trailer of a 192- or 204-byte packet comes with the next read
			a.skip, r = r-n, n
		}
	}
	if from < 0 {
		return nil, r
	}
	return buf[from:w], r
}

// End returns the packets a stream ended in that Align kept back for the
// bytes after them (rest is what Align left unused): the whole 188-byte
// packets at its start, moved together in place. A stream of one or two
// packets never had alignRun sync bytes in a row.
func (a *Aligner) End(rest []byte) []byte {
	s := a.stride
	if s == 0 {
		s = PacketSize
	}
	w := 0
	for r := 0; r+PacketSize <= len(rest) && rest[r] == SyncByte; r += s {
		a.count(rest[r : r+PacketSize])
		copy(rest[w:], rest[r:r+PacketSize])
		w += PacketSize
	}
	return rest[:w]
}

func (a *Aligner) lose() { a.stride, a.lost = 0, true }

// find looks for the grid in b: the offset of the first packet and the
// stride, or where the bytes begin that more data has to decide about (stride
// 0; len(b): none of b can begin a packet). It takes alignRun sync bytes in a
// row, at the start of a stream too: two are found by chance in one stream
// of three hundred that is joined inside a packet, and a 192-byte stream
// read packet by packet looks like a 188-byte one until its second packet.
func (a *Aligner) find(b []byte) (off, stride int) {
	n := len(b)
	for o := 0; o < n; o++ {
		i := bytes.IndexByte(b[o:], SyncByte)
		if i < 0 {
			return n, 0
		}
		o += i
		open := false
	sizes:
		for _, s := range strides {
			for k := 1; k < alignRun; k++ {
				if o+k*s >= n {
					open = true
					continue sizes
				}
				if b[o+k*s] != SyncByte {
					continue sizes
				}
			}
			return o, s
		}
		if open {
			return o, 0
		}
	}
	return n, 0
}

// count checks one aligned packet's error flag and continuity counter.
func (a *Aligner) count(p []byte) {
	if p[1]&0x80 != 0 { // its header cannot be trusted either
		a.Flagged++
		return
	}
	pid := PID(p)
	if p[3]&0x10 == 0 || pid == PIDNull {
		return // without payload the counter stands still
	}
	cc, was := p[3]&0x0F, a.cc[pid]
	a.cc[pid] = cc | ccSeen
	switch {
	case was&ccSeen == 0, cc == (was+1)&0x0F:
	case cc == was&0x0F && was&ccDup == 0:
		a.cc[pid] |= ccDup
	case p[3]&0x20 != 0 && p[4] != 0 && p[5]&0x80 != 0: // discontinuity_indicator: the source says so
	default:
		a.Lost++
	}
}

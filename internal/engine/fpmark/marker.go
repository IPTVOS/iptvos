package fpmark

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// DefaultEvery is the longest stretch without a mark when a channel's
// keyframes are further apart (90 kHz).
const DefaultEvery = 5 * ts.ClockHz

// Marker inserts one viewer's mark into an MPEG-TS stream (ISO/IEC
// 13818-1). It follows PAT and PMT to the first H.264 or H.265 stream and
// puts the SEI NAL unit into the first packet of a video PES: after its
// access unit delimiter (or before its first NAL unit when it has none), at
// every keyframe and at least every Every of PTS. The bytes that no longer
// fit the packet go into one new packet of the same PID right after it,
// padded with adaptation-field stuffing; the continuity counters of the
// video PID after it are moved on by one, and a PES_packet_length that is
// set grows by the SEI's size. Every other packet passes unchanged.
//
// A Marker is one viewer's: not safe for concurrent use. Its zero value is
// not usable; see NewMarker.
type Marker struct {
	sig     *Signer
	line    uint64
	channel uint64
	// Now gives the record's time (default time.Now). An HLS segment is
	// marked with its own time, so every Range request of it gets the same
	// bytes.
	Now   func() time.Time
	Every int64 // 90 kHz; DefaultEvery when 0
	// Pause stops new marks; the stream keeps its moved continuity
	// counters (the channel's fingerprint option was turned off while the
	// viewer watches).
	Pause bool
	// Limit is the most marks written (0: no limit). An HLS segment gets
	// one, at its first keyframe: then the continuity counters of segment
	// n continue those of segment n-1 when both start at an offset of their
	// media sequence number (SetCCOffset).
	Limit int

	pat, pmt ts.Section
	pmtPID   int // -1: no PAT yet
	vpid     int // -1: no H.264/H.265 stream
	vtype    uint8
	ccOff    uint8
	lastPTS  int64
	marked   bool // a mark was written (lastPTS is set)
	rec      [RecordSize]byte
	recAt    int64 // unix seconds of rec; 0 none
	nal      []byte
	nalType  uint8 // the stream type nal was made for
	scratch  [2 * ts.PacketSize]byte

	// Inserted counts the marks written.
	Inserted uint64
}

// NewMarker returns a marker for one viewer: the server's signer, the line
// and the channel (Main's numbers).
func NewMarker(sig *Signer, line, channel uint64) *Marker {
	return &Marker{sig: sig, line: line, channel: channel, pmtPID: -1, vpid: -1}
}

// Append appends src (whole 188-byte packets) to dst with the mark
// inserted and returns it. dst must not overlap src.
func (m *Marker) Append(dst, src []byte) []byte {
	run := 0 // src before it is in dst
	for i := 0; i+ts.PacketSize <= len(src); i += ts.PacketSize {
		p := src[i : i+ts.PacketSize]
		if p[0] != ts.SyncByte {
			continue
		}
		switch pid := int(ts.PID(p)); {
		case pid == m.vpid:
			if ts.PUSI(p) && ts.HasPayload(p) {
				dst = m.flush(dst, src[run:i])
				run = i
				if out, ok := m.insert(dst, p); ok {
					dst = out
					run = i + ts.PacketSize
				}
			}
		case pid == ts.PIDPAT:
			if sec, ok := m.pat.Write(p); ok {
				if _, pmt, ok := ts.ParsePAT(sec); ok {
					m.pmtPID = int(pmt)
				}
			}
		case pid == m.pmtPID:
			if sec, ok := m.pmt.Write(p); ok {
				dst = m.flush(dst, src[run:i+ts.PacketSize]) // a new video PID applies after it
				run = i + ts.PacketSize
				m.onPMT(sec)
			}
		}
	}
	return m.flush(dst, src[run:]) // a partial packet at the end passes as it is
}

// flush appends b (packets that pass) and moves the continuity counters of
// its video packets on by the marks inserted so far.
func (m *Marker) flush(dst, b []byte) []byte {
	start := len(dst)
	dst = append(dst, b...)
	if m.ccOff != 0 && m.vpid >= 0 {
		for q := dst[start:]; len(q) >= ts.PacketSize; q = q[ts.PacketSize:] {
			if q[0] == ts.SyncByte && int(ts.PID(q)) == m.vpid {
				ts.SetCC(q, ts.CC(q)+m.ccOff)
			}
		}
	}
	return dst
}

func (m *Marker) onPMT(sec []byte) {
	pm, ok := ts.ParsePMT(sec)
	if !ok {
		return
	}
	for _, s := range pm.Streams {
		if s.Type == TypeH264 || s.Type == TypeH265 {
			if int(s.PID) != m.vpid {
				if m.vpid >= 0 { // another PID: its counters are its own
					m.ccOff = 0
				}
				m.vpid, m.vtype = int(s.PID), s.Type
			}
			return
		}
		if ts.IsVideo(s.Type) {
			break // another video codec first: not marked
		}
	}
	m.vpid = -1
}

// insert writes p with the mark and the packet that takes its overflow;
// false when this PES is not marked.
func (m *Marker) insert(dst, p []byte) ([]byte, bool) {
	if m.Pause || p[3]&0xC0 != 0 || (m.Limit > 0 && m.Inserted >= uint64(m.Limit)) { // paused, done or scrambled
		return nil, false
	}
	pay := ts.Payload(p)
	if len(pay) < 9 || pay[0] != 0 || pay[1] != 0 || pay[2] != 1 || pay[3]&0xF0 != 0xE0 || pay[6]&0xC0 != 0x80 {
		return nil, false
	}
	esAt := 9 + int(pay[8])
	if esAt+4 > len(pay) {
		return nil, false
	}
	es := pay[esAt:]
	pts, _, hasPTS := ts.PESTimes(p)
	_, key := ts.KeyStart(m.vtype, es)
	due := key || ts.RAI(p) || !m.marked
	if !due && hasPTS {
		every := m.Every
		if every <= 0 {
			every = DefaultEvery
		}
		d := ts.Diff(pts, m.lastPTS)
		due = d >= every || d < -every // and after a jump back
	}
	if !due {
		return nil, false
	}
	at := m.position(es)
	if at < 0 {
		return nil, false
	}
	m.makeNAL()
	off := ts.PacketSize - len(pay) // header and adaptation field
	cut := off + esAt + at          // where the SEI goes in p
	room := ts.PacketSize - cut     // p's bytes after it
	n := len(m.nal)
	// the bytes after the cut: the SEI first, then p's rest
	tail := m.scratch[:0]
	tail = append(tail, m.nal...)
	tail = append(tail, p[cut:]...)
	first := len(dst)
	dst = append(dst, p[:cut]...)
	dst = append(dst, tail[:room]...)
	q := dst[first : first+ts.PacketSize]
	if l := int(q[off+4])<<8 | int(q[off+5]); l != 0 { // PES_packet_length
		if l += n; l > 0xFFFF {
			l = 0 // unbounded, allowed for video in a transport stream
		}
		q[off+4], q[off+5] = byte(l>>8), byte(l)
	}
	cc := ts.CC(q) + m.ccOff
	ts.SetCC(q, cc)
	// the overflow: n bytes in a packet stuffed by its adaptation field
	rest := tail[room:]
	dst = append(dst, ts.SyncByte, p[1]&0x1F, p[2])
	if len(rest) == ts.PacketSize-4 {
		dst = append(dst, 0x10|(cc+1)&0x0F)
	} else {
		af := ts.PacketSize - 5 - len(rest)
		dst = append(dst, 0x30|(cc+1)&0x0F, byte(af))
		if af > 0 {
			dst = append(dst, 0x00)
			for i := 1; i < af; i++ {
				dst = append(dst, 0xFF)
			}
		}
	}
	dst = append(dst, rest...)
	m.ccOff = (m.ccOff + 1) & 0x0F
	m.marked = true
	if hasPTS {
		m.lastPTS = pts
	}
	m.Inserted++
	return dst, true
}

// position returns where in es (the PES's elementary stream bytes in its
// first packet) the SEI goes: after the access unit delimiter, or at the
// first NAL unit; -1 when es does not start with a NAL unit or the
// delimiter does not end in this packet.
func (m *Marker) position(es []byte) int {
	i := 0
	for i < 3 && i < len(es) && es[i] == 0 {
		i++
	}
	if i < 2 || i+1 >= len(es) || es[i] != 1 {
		return -1
	}
	h := es[i+1]
	aud := false
	if m.vtype == TypeH265 {
		aud = h>>1&0x3F == 35
	} else {
		aud = h&0x1F == 9
	}
	if !aud {
		return 0 // before the first NAL unit's start code
	}
	for j := i + 2; j+2 < len(es); j++ {
		if es[j] == 0 && es[j+1] == 0 && es[j+2] == 1 {
			if es[j-1] == 0 { // a four-byte start code: before its zero_byte
				j--
			}
			return j
		}
	}
	return -1
}

// makeNAL builds the SEI NAL unit for now (signed once per second).
func (m *Marker) makeNAL() {
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	t := now()
	if s := t.Unix(); s != m.recAt || len(m.nal) == 0 || m.nalType != m.vtype {
		m.sig.Record(m.rec[:], m.line, m.channel, t)
		m.recAt, m.nalType = s, m.vtype
		m.nal = appendSEI(m.nal[:0], m.vtype, m.rec[:])
	}
}

// SetSigner changes the signer (a new key from Main).
func (m *Marker) SetSigner(s *Signer) {
	m.sig = s
	m.recAt = 0
	m.nal = m.nal[:0]
}

// SetCCOffset moves the video PID's continuity counters on by off from
// here on (before the first packet: the stream starts with them moved).
func (m *Marker) SetCCOffset(off uint8) { m.ccOff = off & 0x0F }

// Reset forgets the stream (a new connection of the same viewer).
func (m *Marker) Reset() {
	m.pat, m.pmt = ts.Section{}, ts.Section{}
	m.pmtPID, m.vpid, m.ccOff, m.marked, m.recAt = -1, -1, 0, false, 0
	m.nal = m.nal[:0]
}

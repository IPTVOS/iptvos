package ts

// Stream is one elementary stream of a program map table.
type Stream struct {
	Type uint8
	PID  uint16
	Info []byte // ES_info descriptors, as in the source
}

// PMT is a parsed program map table.
type PMT struct {
	Program     uint16
	PCRPID      uint16
	ProgramInfo []byte
	Streams     []Stream
}

// Section collects one PSI section of a PID across packets.
type Section struct {
	buf    []byte
	want   int
	lastCC int // -1: none yet
	done   []byte
}

// Write adds a packet of the section's PID and returns a complete section
// (table_id to CRC) when one ends in this packet, also when the next one
// starts in the same packet (packed sections). The returned slice is valid
// until the next call. A lost continuation packet drops the section.
func (s *Section) Write(p []byte) ([]byte, bool) {
	pay := Payload(p)
	if len(pay) == 0 {
		return nil, false
	}
	cc := int(CC(p))
	inOrder := s.buf != nil && s.lastCC >= 0 && cc == (s.lastCC+1)&0x0F
	s.lastCC = cc
	var out []byte
	if PUSI(p) {
		at := 1 + int(pay[0])
		if at > len(pay) {
			s.buf, s.want = s.buf[:0], 0
			return nil, false
		}
		if inOrder && len(s.buf) > 0 { // the tail of the section in progress
			s.buf = append(s.buf, pay[1:at]...)
			out = s.complete()
		}
		s.buf = append(s.buf[:0], pay[at:]...)
		s.want = 0
		if out == nil {
			out = s.complete()
		} else if len(s.buf) > 0 && s.buf[0] != 0xFF {
			s.header() // a section that also ends here is read on the next call
		}
	} else {
		if !inOrder || len(s.buf) == 0 {
			s.buf, s.want = s.buf[:0], 0
			return nil, false
		}
		s.buf = append(s.buf, pay...)
		out = s.complete()
	}
	if out == nil || CRC32(out) != 0 {
		return nil, false
	}
	return out, true
}

func (s *Section) header() {
	if s.want == 0 && len(s.buf) >= 3 {
		s.want = 3 + (int(s.buf[1]&0x0F)<<8 | int(s.buf[2]))
		if s.want > 1024 || s.buf[0] == 0xFF {
			s.buf, s.want = s.buf[:0], 0
		}
	}
}

// complete returns the finished section and keeps what follows it.
func (s *Section) complete() []byte {
	s.header()
	if s.want == 0 || len(s.buf) < s.want {
		return nil
	}
	s.done = append(s.done[:0], s.buf[:s.want]...)
	s.buf = append(s.buf[:0], s.buf[s.want:]...)
	s.want = 0
	s.header()
	return s.done
}

// ParsePAT returns the first program of a PAT section and its PMT PID.
func ParsePAT(sec []byte) (program, pmtPID uint16, ok bool) {
	if len(sec) < 12 || sec[0] != 0x00 {
		return 0, 0, false
	}
	end := len(sec) - 4
	for i := 8; i+4 <= end; i += 4 {
		prog := uint16(sec[i])<<8 | uint16(sec[i+1])
		pid := uint16(sec[i+2]&0x1F)<<8 | uint16(sec[i+3])
		if prog != 0 { // 0 is the network PID
			return prog, pid, true
		}
	}
	return 0, 0, false
}

// ParsePMT parses a PMT section.
func ParsePMT(sec []byte) (PMT, bool) {
	var m PMT
	if len(sec) < 16 || sec[0] != 0x02 {
		return m, false
	}
	m.Program = uint16(sec[3])<<8 | uint16(sec[4])
	m.PCRPID = uint16(sec[8]&0x1F)<<8 | uint16(sec[9])
	pil := int(sec[10]&0x0F)<<8 | int(sec[11])
	end := len(sec) - 4
	i := 12 + pil
	if i > end {
		return m, false
	}
	m.ProgramInfo = append([]byte(nil), sec[12:i]...)
	for i+5 <= end {
		st := Stream{Type: sec[i], PID: uint16(sec[i+1]&0x1F)<<8 | uint16(sec[i+2])}
		n := int(sec[i+3]&0x0F)<<8 | int(sec[i+4])
		if i+5+n > end {
			return m, false
		}
		st.Info = append([]byte(nil), sec[i+5:i+5+n]...)
		m.Streams = append(m.Streams, st)
		i += 5 + n
	}
	return m, true
}

// IsVideo reports a video stream type.
func IsVideo(t uint8) bool {
	switch t {
	case 0x01, 0x02, 0x10, 0x1B, 0x24, 0x42, 0xEA:
		return true
	}
	return false
}

// IsAudio reports an audio stream: by its type, or a private stream (0x06)
// whose descriptors name AC-3, E-AC-3, DTS or AAC.
func IsAudio(s Stream) bool {
	switch s.Type {
	case 0x03, 0x04, 0x0F, 0x11, 0x81, 0x87:
		return true
	case 0x06:
		for d := s.Info; len(d) >= 2; {
			switch d[0] {
			case 0x6A, 0x7A, 0x7B, 0x7C:
				return true
			}
			n := 2 + int(d[1])
			if n > len(d) {
				break
			}
			d = d[n:]
		}
	}
	return false
}

// psiPacket wraps a section into one TS packet (stuffed with 0xFF). ok is
// false when the section does not fit one packet.
func psiPacket(dst []byte, pid uint16, cc uint8, sec []byte) bool {
	if len(sec)+5 > PacketSize {
		return false
	}
	dst[0] = SyncByte
	dst[1] = 0x40 | byte(pid>>8)&0x1F
	dst[2] = byte(pid)
	dst[3] = 0x10 | cc&0x0F
	dst[4] = 0 // pointer field
	n := copy(dst[5:], sec)
	for i := 5 + n; i < PacketSize; i++ {
		dst[i] = 0xFF
	}
	return true
}

func finishSection(sec []byte) []byte {
	l := len(sec) - 3 + 4 // after section_length, with the CRC
	sec[1] = sec[1]&0xF0 | byte(l>>8)&0x0F
	sec[2] = byte(l)
	c := CRC32(sec)
	return append(sec, byte(c>>24), byte(c>>16), byte(c>>8), byte(c))
}

// BuildPAT writes a one-program PAT packet into dst (188 bytes).
func BuildPAT(dst []byte, program, pmtPID uint16, version, cc uint8) {
	sec := []byte{
		0x00, 0xB0, 0x00, // table id, section syntax, length (set below)
		0x00, 0x01, // transport stream id
		0xC1 | (version&0x1F)<<1, // version, current
		0x00, 0x00,               // section numbers
		byte(program >> 8), byte(program),
		0xE0 | byte(pmtPID>>8)&0x1F, byte(pmtPID),
	}
	psiPacket(dst, PIDPAT, cc, finishSection(sec))
}

// BuildPMT writes a PMT packet into dst (188 bytes). ok is false when the
// table does not fit one packet; the caller then drops descriptors.
func BuildPMT(dst []byte, pmtPID uint16, m PMT, version, cc uint8) bool {
	sec := []byte{
		0x02, 0xB0, 0x00,
		byte(m.Program >> 8), byte(m.Program),
		0xC1 | (version&0x1F)<<1,
		0x00, 0x00,
		0xE0 | byte(m.PCRPID>>8)&0x1F, byte(m.PCRPID),
		0xF0 | byte(len(m.ProgramInfo)>>8)&0x0F, byte(len(m.ProgramInfo)),
	}
	sec = append(sec, m.ProgramInfo...)
	for _, s := range m.Streams {
		sec = append(sec, s.Type, 0xE0|byte(s.PID>>8)&0x1F, byte(s.PID),
			0xF0|byte(len(s.Info)>>8)&0x0F, byte(len(s.Info)))
		sec = append(sec, s.Info...)
	}
	return psiPacket(dst, pmtPID, cc, finishSection(sec))
}

var crcTable = func() (t [256]uint32) {
	for i := range t {
		c := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04C11DB7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return
}()

// CRC32 is the MPEG-2 CRC. Over a whole section including its CRC it is 0.
func CRC32(b []byte) uint32 {
	c := uint32(0xFFFFFFFF)
	for _, v := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^v]
	}
	return c
}

package fpmark

import (
	"bytes"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Scanner finds marks in a recording: MPEG-TS (every PID's payload is read
// as its own byte stream, so a mark split across packets is found) or any
// other container (MP4, MKV, FLV, a raw elementary stream: the bytes are
// read as they are; these containers keep a NAL unit in one piece). It is
// an io.Writer: write the recording in pieces of any size, then Close.
//
// With a key, each record's tag is checked: a record with a wrong tag (a
// forgery, another panel's mark, damage) is counted in Invalid and never
// named as a line.
type Scanner struct {
	Key []byte // the panel's mark key; nil: records are listed unverified

	mode    byte // 0 undecided, 't' MPEG-TS, 'r' raw
	head    []byte
	carry   []byte // MPEG-TS: an incomplete packet
	pids    map[uint16]*window
	raw     window
	groups  map[groupKey]*Group
	invalid int
	bytes   int64
	rec     []byte
}

type window struct{ buf []byte }

type groupKey struct {
	lb       uint32
	line, ch uint64
	valid    bool
}

// Group is one line's marks on one channel from one server.
type Group struct {
	Mark          // the first record's (its Time is First)
	Valid    bool // the tag was checked and is right
	Count    int  // records found
	First    time.Time
	Last     time.Time
	Verified bool `json:"-"` // a key was given (else Valid is false and means nothing)
}

// Result is what a scan found.
type Result struct {
	Groups  []Group // most records first
	Invalid int     // records whose tag was wrong (only with a key)
	Bytes   int64   // bytes read
	MPEGTS  bool    // read as MPEG-TS
}

// Write reads more of the recording.
func (s *Scanner) Write(p []byte) (int, error) {
	n := len(p)
	s.bytes += int64(n)
	if s.mode == 0 {
		s.head = append(s.head, p...)
		if len(s.head) < 3*ts.PacketSize {
			return n, nil
		}
		p, s.head = s.head, nil
		s.decide(p)
	}
	s.feed(p, false)
	return n, nil
}

func (s *Scanner) decide(p []byte) {
	s.mode = 'r'
	if len(p) >= 3*ts.PacketSize && p[0] == ts.SyncByte && p[ts.PacketSize] == ts.SyncByte && p[2*ts.PacketSize] == ts.SyncByte {
		s.mode = 't'
	}
}

func (s *Scanner) feed(p []byte, final bool) {
	if s.mode == 'r' {
		s.scan(&s.raw, p, final)
		return
	}
	if len(s.carry) > 0 {
		need := ts.PacketSize - len(s.carry)
		if len(p) < need {
			s.carry = append(s.carry, p...)
			p = nil
		} else {
			s.carry = append(s.carry, p[:need]...)
			p = p[need:]
			s.packet(s.carry)
			s.carry = s.carry[:0]
		}
	}
	for len(p) >= ts.PacketSize {
		if p[0] != ts.SyncByte { // lost sync: find it again
			i := bytes.IndexByte(p[1:], ts.SyncByte)
			if i < 0 {
				p = nil
				break
			}
			p = p[1+i:]
			continue
		}
		s.packet(p[:ts.PacketSize])
		p = p[ts.PacketSize:]
	}
	s.carry = append(s.carry, p...)
	if final {
		for _, w := range s.pids {
			s.scan(w, nil, true)
		}
	}
}

func (s *Scanner) packet(p []byte) {
	pay := ts.Payload(p)
	if len(pay) == 0 {
		return
	}
	if s.pids == nil {
		s.pids = map[uint16]*window{}
	}
	pid := ts.PID(p)
	w := s.pids[pid]
	if w == nil {
		w = &window{}
		s.pids[pid] = w
	}
	s.scan(w, pay, false)
}

// scan appends p to w and reads every record that is complete in it.
func (s *Scanner) scan(w *window, p []byte, final bool) {
	w.buf = append(w.buf, p...)
	i := 0
	for {
		k := bytes.Index(w.buf[i:], UUID[:])
		if k < 0 {
			i = max(i, len(w.buf)-(len(UUID)-1)) // keep what may begin a UUID
			break
		}
		k += i
		var ok bool
		s.rec, ok = unescape(s.rec[:0], w.buf[k+len(UUID):], RecordSize)
		if !ok && !final {
			i = k // wait for the rest of the record
			break
		}
		if ok {
			s.found(s.rec)
		}
		i = k + len(UUID)
	}
	if final {
		w.buf = w.buf[:0]
		return
	}
	w.buf = append(w.buf[:0], w.buf[i:]...)
}

func (s *Scanner) found(rec []byte) {
	m, ok := Parse(rec)
	if !ok {
		return
	}
	valid := false
	if s.Key != nil {
		if !Verify(s.Key, rec) {
			s.invalid++
			return
		}
		valid = true
	}
	if s.groups == nil {
		s.groups = map[groupKey]*Group{}
	}
	k := groupKey{m.LB, m.Line, m.Channel, valid}
	g := s.groups[k]
	if g == nil {
		g = &Group{Mark: m, Valid: valid, First: m.Time, Last: m.Time, Verified: s.Key != nil}
		s.groups[k] = g
	}
	g.Count++
	if m.Time.Before(g.First) {
		g.First = m.Time
	}
	if m.Time.After(g.Last) {
		g.Last = m.Time
	}
}

// Close ends the recording and returns the result.
func (s *Scanner) Close() Result {
	if s.mode == 0 {
		p := s.head
		s.head = nil
		s.decide(p)
		s.feed(p, true)
	} else {
		s.feed(nil, true)
	}
	r := Result{Invalid: s.invalid, Bytes: s.bytes, MPEGTS: s.mode == 't'}
	for _, g := range s.groups {
		r.Groups = append(r.Groups, *g)
	}
	sort.Slice(r.Groups, func(i, j int) bool {
		a, b := r.Groups[i], r.Groups[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Channel < b.Channel
	})
	return r
}

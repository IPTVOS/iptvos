package source

// Alternate audio renditions (EXT-X-MEDIA TYPE=AUDIO with a URI): the audio
// playlist is read as a second track next to the video variant, and hlsMux
// merges the two MPEG-TS streams into one program:
//
//   - both renditions share one timeline (RFC 8216 4.3.4.2.1), so the
//     packets are interleaved by the DTS of their PES and no timestamp is
//     changed: the audio stays where the packager put it
//   - the audio's PCR is left out: the program keeps the video's
//   - the video's PAT and PMT go out with the audio's elementary streams
//     added to the PMT (the audio's own PAT and PMT are dropped); an audio
//     PID that the video program uses already is moved
//   - nothing of the video goes out before the audio's PMT is known, so the
//     channel sees the full program from its first PMT
//   - at the start and after a joint, audio from before the video's first
//     PES is dropped (the audio track starts a segment early); audio more
//     than hlsMaxSkew behind or ahead of the video is dropped as well (a
//     rendition on another timeline must not hold either track up)
//   - a joint on one track waits for the other's (a restarted packager
//     writes a discontinuity in both): the channel gets one joint when both
//     reached it, or when the other track ran a target duration past the
//     point where the first one stopped
//   - when the audio track ends, the video goes on alone; when the video
//     ends, the session ends

import (
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

const (
	hlsMaxSkew      = 5 * ts.ClockHz // audio this far behind the video is dropped
	hlsAudioMovePID = 0x1F00         // the first PID an audio stream is moved to
	hlsNoPMTPackets = 20000          // audio packets without a PMT before the rendition is refused
)

// muxSide is one track's input to the merger.
type muxSide struct {
	in     <-chan hlsChunk
	buf    []byte // the batch being read
	off    int
	closed bool
	joint  bool             // a joint is next
	times  map[uint16]int64 // PID → DTS of its current PES
	last   int64            // the time of the last timed packet passed on
	hasLst bool
}

func (m *muxSide) head() []byte {
	if m.buf == nil || m.off >= len(m.buf) {
		return nil
	}
	return m.buf[m.off : m.off+ts.PacketSize]
}

// pop consumes the head packet.
func (m *muxSide) pop() {
	m.off += ts.PacketSize
	if m.off >= len(m.buf) {
		PutBatch(m.buf)
		m.buf, m.off = nil, 0
	}
}

// ready: a packet, a joint, or the end is next.
func (m *muxSide) ready() bool { return m.closed || m.joint || m.head() != nil }

// timeOf is the DTS of the PES a packet belongs to (false: not known, or
// not an elementary stream packet); it records a PES start.
func (m *muxSide) timeOf(p []byte, peek bool) (int64, bool) {
	pid := ts.PID(p)
	if ts.PUSI(p) {
		if _, dts, ok := ts.PESTimes(p); ok {
			if !peek {
				m.times[pid] = dts
			}
			return dts, true
		}
	}
	t, ok := m.times[pid]
	return t, ok
}

type hlsMux struct {
	s      *hlsSession
	out    chan<- hlsChunk
	slack  func() time.Duration // the video track's target duration
	batchN int
	v, a   muxSide
	cur    []byte // the batch being filled

	// the video program
	vPAT, vPMT ts.Section
	vPMTPID    uint16
	vProg      *ts.PMT // the video's last PMT
	vVersion   uint8
	pmtCC      uint8
	// the audio rendition
	aPAT, aPMT ts.Section
	aPMTPID    uint16
	aStreams   []ts.Stream       // its elementary streams, at their source PIDs
	remap      map[uint16]uint16 // audio PID → output PID
	lang       string            // the rendition's LANGUAGE (3 letters, else "")
	noPMT      int               // audio packets dropped before its PMT

	trim      bool  // drop audio from before the video's first PES
	vFirst    int64 // the video's first PES time since the start or joint
	vHasFirst bool
}

// mux merges the video and audio tracks into out and closes it.
func (s *hlsSession) mux(v, a <-chan hlsChunk, out chan<- hlsChunk, slack func() time.Duration, lang string) {
	defer close(out)
	m := &hlsMux{s: s, out: out, slack: slack, batchN: s.batchN, trim: true,
		v: muxSide{in: v, times: map[uint16]int64{}}, a: muxSide{in: a, times: map[uint16]int64{}}}
	if len(lang) == 3 {
		m.lang = lang
	}
	defer func() {
		for _, b := range [][]byte{m.cur, m.v.buf, m.a.buf} {
			if b != nil {
				PutBatch(b)
			}
		}
	}()
	for {
		if !m.v.ready() {
			if !m.recv(&m.v) {
				return
			}
			continue
		}
		if !m.a.ready() {
			if !m.recv(&m.a) {
				return
			}
			continue
		}
		if !m.step() {
			return
		}
	}
}

// recv waits for side's next chunk; false: the session ends.
func (m *hlsMux) recv(side *muxSide) bool {
	if !m.flush() {
		return false
	}
	select {
	case c, ok := <-side.in:
		switch {
		case !ok:
			side.closed = true
		case c.start:
			return m.s.send(m.out, c) // the video's segment starts (the retry rule)
		case c.joint:
			side.joint = true
		case len(c.b) > 0:
			side.buf, side.off = c.b, 0
		}
		return true
	case <-m.s.ctx.Done():
		return false
	}
}

// step passes on, drops or holds one thing; false: the merge ends.
func (m *hlsMux) step() bool {
	v, a := &m.v, &m.a
	if v.closed { // the video ended: so does the session
		return false
	}
	// the audio's PMT first: nothing of the video before it
	if m.aStreams == nil && !a.closed {
		if a.joint {
			a.joint = false
			return true
		}
		m.audioPacket(a.head())
		a.pop()
		return m.noPMT <= hlsNoPMTPackets || m.fail("the audio rendition has no PMT")
	}
	switch {
	case v.joint && (a.joint || a.closed):
		if a.joint && m.s.dash != nil {
			// a DASH period: its tracks may be other codecs. The program is
			// made anew from both tracks' new tables, as at the start, so
			// no table names one track's old stream beside the other's new
			m.aStreams, m.vProg, m.noPMT = nil, nil, 0
		}
		return m.joint()
	case v.joint: // the audio up to the video's joint
		p := a.head()
		if t, ok := a.timeOf(p, true); ok && (!v.hasLst || ts.Diff(t, v.last) > slackTicks(m.slack())) {
			return m.joint() // the audio has no joint here
		}
		return m.passAudio(p)
	case a.joint && !a.closed: // the video up to the audio's joint
		p := v.head()
		if t, ok := v.timeOf(p, true); ok && (!a.hasLst || ts.Diff(t, a.last) > slackTicks(m.slack())) {
			a.joint = false // the video has no joint here: the audio's goes with the next video one, or alone
			return m.joint()
		}
		return m.passVideo(p)
	}
	vp := v.head()
	vt, vok := v.timeOf(vp, true)
	if !vok || a.closed {
		return m.passVideo(vp)
	}
	ap := a.head()
	at, aok := a.timeOf(ap, true)
	if !aok {
		return m.passAudio(ap)
	}
	if d := ts.Diff(at, vt); d < 0 || d > hlsMaxSkew {
		return m.passAudio(ap) // (far ahead of the video: dropped there, so its later joint is read)
	}
	return m.passVideo(vp)
}

func slackTicks(d time.Duration) int64 { return int64(max(d, time.Second) / time.Millisecond * 90) }

// joint hands one joint on: both tracks start again.
func (m *hlsMux) joint() bool {
	m.v.joint, m.a.joint = false, false
	m.v.times, m.a.times = map[uint16]int64{}, map[uint16]int64{}
	m.v.hasLst, m.a.hasLst = false, false
	m.trim, m.vHasFirst = true, false
	m.vPAT, m.vPMT, m.aPAT, m.aPMT = ts.Section{}, ts.Section{}, ts.Section{}, ts.Section{}
	return m.flush() && m.s.send(m.out, hlsChunk{joint: true})
}

func (m *hlsMux) fail(why string) bool {
	m.s.fail(&Error{Kind: KindDead, Err: errors.New(why)})
	return false
}

// passVideo passes on the video's head packet (its PMT with the audio
// added).
func (m *hlsMux) passVideo(p []byte) bool {
	v := &m.v
	pid := ts.PID(p)
	ok := true
	switch {
	case pid == ts.PIDPAT:
		if sec, done := m.vPAT.Write(p); done {
			if _, pmt, good := ts.ParsePAT(sec); good {
				m.vPMTPID = pmt
			}
		}
		ok = m.put(p, nil)
	case m.vPMTPID != 0 && pid == m.vPMTPID:
		if sec, done := m.vPMT.Write(p); done {
			if pm, good := ts.ParsePMT(sec); good {
				m.vProg, m.vVersion = &pm, sec[5]>>1&0x1F
				ok = m.putPMT()
			}
		}
	default:
		if t, timed := v.timeOf(p, false); timed {
			v.last, v.hasLst = t, true
			if !m.vHasFirst {
				m.vFirst, m.vHasFirst = t, true
			}
		}
		ok = m.put(p, nil)
	}
	v.pop()
	return ok
}

// passAudio passes on or drops the audio's head packet.
func (m *hlsMux) passAudio(p []byte) bool {
	a := &m.a
	defer a.pop()
	out, isES := m.audioPacket(p)
	if !isES {
		return true
	}
	t, timed := a.timeOf(p, false)
	if !timed {
		return true // a PES whose start was not seen
	}
	if m.trim {
		if !m.vHasFirst || ts.Diff(t, m.vFirst) < 0 {
			return true
		}
		m.trim = false
	}
	if vp := m.v.head(); vp != nil {
		if vt, ok := m.v.timeOf(vp, true); ok && ts.Diff(t, vt) > hlsMaxSkew {
			return true // far ahead of the video (another timeline after a joint): it must not hold the audio up
		}
	}
	if m.v.hasLst && ts.Diff(m.v.last, t) > hlsMaxSkew {
		return true // far behind the video
	}
	a.last, a.hasLst = t, true
	if out == 0 {
		return true // the video program is not known yet
	}
	if !dropPCR(p) {
		return true
	}
	return m.put(p, &out)
}

// dropPCR takes the PCR out of an audio packet: the program's PCR is the
// video's, and a second one a little beside it reads as going back. false:
// nothing else is in the packet.
func dropPCR(p []byte) bool {
	if _, ok := ts.PCR(p); !ok {
		return true
	}
	if !ts.HasPayload(p) {
		return false
	}
	if p[5]&0x0F == 0 { // only stuffing follows the PCR
		p[5] &^= 0x10
		for i := 6; i < 12; i++ {
			p[i] = 0xFF
		}
	}
	return true
}

// audioPacket reads the audio's PSI; isES: p is one of its elementary
// streams, out its output PID (0: none yet).
func (m *hlsMux) audioPacket(p []byte) (out uint16, isES bool) {
	pid := ts.PID(p)
	switch {
	case pid == ts.PIDPAT:
		if sec, done := m.aPAT.Write(p); done {
			if _, pmt, good := ts.ParsePAT(sec); good {
				m.aPMTPID = pmt
			}
		}
		return 0, false
	case m.aPMTPID != 0 && pid == m.aPMTPID:
		if sec, done := m.aPMT.Write(p); done {
			if pm, good := ts.ParsePMT(sec); good {
				var es []ts.Stream
				for _, st := range pm.Streams {
					if !ts.IsVideo(st.Type) {
						es = append(es, st)
					}
				}
				if len(es) > 0 && !streamsEqual(es, m.aStreams) {
					m.aStreams = es
					if m.vProg != nil {
						m.putPMT() // the program changed
					}
				}
			}
		}
		return 0, false
	}
	for _, st := range m.aStreams {
		if st.PID == pid {
			return m.remap[pid], true
		}
	}
	if m.aStreams == nil {
		m.noPMT++
	}
	return 0, false
}

func streamsEqual(a, b []ts.Stream) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || a[i].PID != b[i].PID || string(a[i].Info) != string(b[i].Info) {
			return false
		}
	}
	return true
}

// putPMT writes the video's PMT with the audio's streams added.
func (m *hlsMux) putPMT() bool {
	pm := *m.vProg
	used := map[uint16]bool{ts.PIDPAT: true, ts.PIDNull: true, m.vPMTPID: true, pm.PCRPID: true}
	for _, st := range pm.Streams {
		used[st.PID] = true
	}
	remap := map[uint16]uint16{}
	pm.Streams = append([]ts.Stream(nil), pm.Streams...)
	for _, st := range m.aStreams {
		o, ok := m.remap[st.PID]
		if !ok || used[o] {
			o = st.PID
			for next := uint16(hlsAudioMovePID); used[o] || o < 0x20; next++ {
				o = next
			}
		}
		used[o] = true
		remap[st.PID] = o
		info := st.Info
		if m.lang != "" && !hasDescriptor(info, 0x0A) { // ISO 639 language from the playlist
			info = append(append([]byte(nil), info...), 0x0A, 4, m.lang[0], m.lang[1], m.lang[2], 0)
		}
		pm.Streams = append(pm.Streams, ts.Stream{Type: st.Type, PID: o, Info: info})
	}
	m.remap = remap
	var pkt [ts.PacketSize]byte
	if !ts.BuildPMT(pkt[:], m.vPMTPID, pm, m.vVersion, m.pmtCC) {
		for i := range pm.Streams { // too large for one packet: without descriptors
			pm.Streams[i].Info = nil
		}
		if !ts.BuildPMT(pkt[:], m.vPMTPID, pm, m.vVersion, m.pmtCC) {
			return m.fail("the video's PMT with the audio rendition does not fit one packet")
		}
	}
	m.pmtCC = (m.pmtCC + 1) & 0x0F
	return m.put(pkt[:], nil)
}

func hasDescriptor(d []byte, tag byte) bool {
	for len(d) >= 2 {
		if d[0] == tag {
			return true
		}
		n := 2 + int(d[1])
		if n > len(d) {
			return false
		}
		d = d[n:]
	}
	return false
}

// put adds a packet to the batch being filled (with its PID moved).
func (m *hlsMux) put(p []byte, pid *uint16) bool {
	if m.cur == nil {
		m.cur = GetBatch(m.batchN)
	}
	at := len(m.cur)
	m.cur = append(m.cur, p...)
	if pid != nil && *pid != ts.PID(p) {
		ts.SetPID(m.cur[at:at+ts.PacketSize], *pid)
	}
	if len(m.cur) >= m.batchN*ts.PacketSize {
		return m.flush()
	}
	return true
}

func (m *hlsMux) flush() bool {
	if len(m.cur) == 0 {
		return true
	}
	b := m.cur
	m.cur = nil
	return m.s.send(m.out, hlsChunk{b: b})
}

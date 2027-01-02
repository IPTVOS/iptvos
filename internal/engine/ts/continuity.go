package ts

// Continuity counters tell that packets are missing, but they are wrong in
// many ways that harm nobody: counters that never move, packets sent three
// times, packets without payload that count on, data and teletext PIDs that
// follow rules of their own, streams put together anew whose counters begin
// again. A reader that believed every gap would call a fine picture damaged.
// So a gap counts only when as much as possible speaks for it:
//
//   - Only the PIDs the program map names as picture or sound are looked at.
//     Without a program map nothing is.
//   - A packet with the counter of the one before is a repeat, however often
//     it comes. A packet without payload sets the counter to what it carries.
//     A discontinuity the source announces is none, and when the counter of
//     the program tables themselves jumps, the source was put together anew:
//     every stream begins again.
//   - A gap inside a PES packet whose header says how long it is (sound,
//     mostly) is weighed against that length: when the PES is whole after
//     all, the counter was wrong and nothing is counted; when bytes are
//     missing, the gap is counted and the PES is a broken one (Broken), the
//     proof that Lost alone never is.
//   - A gap nothing can confirm (a picture's PES has no length; between two
//     PES packets) is kept back while its PID is new: for ccTrial windows of
//     ccWindow PES packets each, which is a time and not an amount of data
//     (some twenty seconds of a picture). A PID that has gaps in half of
//     them, or in one of them a gap for every eighth packet, follows a rule of
//     its own: it is not counted again in this session, and neither is one
//     that later has four such windows in a row.
//
// What is left undecided is not counted: a source is rather not called
// damaged than called so wrongly.
const (
	maxES     = 16   // streams of a program that are looked at
	ccWindow  = 64   // PES packets of a PID: 2.5 s of a picture at 25 frames a second
	ccPackets = 8192 // or this many packets, for a PID whose PES packets are long
	ccTrial   = 8    // windows a new PID is watched before its unconfirmed gaps count

	ccSeen = 0x10 // the counter is known

	slotPSI = 0xFF // the PID of the program map
)

// es is one picture or sound stream of the program.
type es struct {
	pid   uint16
	cc    uint8 // the last counter | ccSeen
	muted bool  // its counter follows a rule of its own: unconfirmed gaps are not counted
	nolen bool  // its PES lengths are not to be trusted either

	// the PES in progress: the bytes its header announced (0: it has no
	// length, or none is open; pesDone: it ended where it should), the bytes
	// seen, the gaps inside it
	need, got int32
	gaps      uint32

	// gaps nothing confirms, by window
	wpk, wgaps uint32
	wpes       uint8
	nwin, bad  uint8 // windows seen while it is new, and those of them with gaps
	wild       uint8 // windows in a row with a gap for every eighth packet
	pending    uint32
}

const pesDone = -1

// continuity is the part of an Aligner that follows the continuity counters.
type continuity struct {
	slot     [PIDNull + 1]uint8 // 0: not looked at; slotPSI; else index+1 into es
	es       [maxES]es
	nes      int
	pat, pmt Section
	patCC    uint8 // | ccSeen
	pmtCC    uint8
	pmtPID   uint16
	pmtCRC   uint32
	pmtSeen  bool
}

// restart forgets where the counters stood and what was open; which streams
// there are and what is known about them stays.
func (c *continuity) restart() {
	for i := range c.es[:c.nes] {
		e := &c.es[i]
		e.cc, e.need, e.got, e.gaps = 0, 0, 0, 0
	}
	c.patCC, c.pmtCC = 0, 0
	c.pat.buf, c.pat.want = c.pat.buf[:0], 0
	c.pmt.buf, c.pmt.want = c.pmt.buf[:0], 0
}

// count checks one aligned packet.
func (a *Aligner) count(p []byte) {
	if p[1]&0x80 != 0 { // its header cannot be trusted either
		a.Flagged++
		return
	}
	pid := PID(p)
	switch s := a.slot[pid]; {
	case s == 0:
		if pid == PIDPAT && a.tables(&a.patCC, p) {
			if sec, ok := a.pat.Write(p); ok {
				a.readPAT(sec)
			}
		}
	case s == slotPSI:
		if a.tables(&a.pmtCC, p) {
			if sec, ok := a.pmt.Write(p); ok {
				a.readPMT(sec)
			}
		}
	default:
		a.follow(&a.es[s-1], p)
	}
}

// tables follows the counter of a table's PID; false: the packet has no
// payload. When that counter jumps, the source was put together anew (its
// tables come first): every stream's counter begins again.
func (a *Aligner) tables(last *uint8, p []byte) bool {
	if p[3]&0x10 == 0 {
		return false
	}
	cc, was := p[3]&0x0F, *last
	*last = cc | ccSeen
	if was&ccSeen != 0 && cc != was&0x0F && cc != (was+1)&0x0F {
		for i := range a.es[:a.nes] {
			e := &a.es[i]
			e.cc, e.need, e.got, e.gaps = 0, 0, 0, 0
		}
	}
	return true
}

func (a *Aligner) readPAT(sec []byte) {
	_, pid, ok := ParsePAT(sec)
	if !ok || pid == PIDPAT || pid >= PIDNull || pid == a.pmtPID && a.slot[pid] == slotPSI {
		return
	}
	if a.slot[a.pmtPID] == slotPSI {
		a.slot[a.pmtPID] = 0
	}
	if a.slot[pid] != 0 { // it was a stream of the old program
		a.drop(pid)
	}
	a.pmtPID, a.pmtSeen, a.pmtCC = pid, false, 0
	a.pmt.buf, a.pmt.want = a.pmt.buf[:0], 0
	a.slot[pid] = slotPSI
}

// drop takes a PID out of the streams.
func (a *Aligner) drop(pid uint16) {
	k := int(a.slot[pid]) - 1
	a.slot[pid] = 0
	copy(a.es[k:a.nes], a.es[k+1:a.nes])
	a.nes--
	for i := k; i < a.nes; i++ {
		a.slot[a.es[i].pid] = uint8(i + 1)
	}
}

// readPMT takes the picture and sound streams of a program map; a stream
// that was there before keeps what is known about it.
func (a *Aligner) readPMT(sec []byte) {
	if len(sec) < 16 || sec[0] != 0x02 {
		return
	}
	end := len(sec) - 4
	crc := uint32(sec[end])<<24 | uint32(sec[end+1])<<16 | uint32(sec[end+2])<<8 | uint32(sec[end+3])
	if a.pmtSeen && crc == a.pmtCRC {
		return
	}
	var keep [maxES]es
	n := 0
	i := 12 + (int(sec[10]&0x0F)<<8 | int(sec[11]))
	for i+5 <= end {
		st := Stream{Type: sec[i], PID: uint16(sec[i+1]&0x1F)<<8 | uint16(sec[i+2])}
		l := int(sec[i+3]&0x0F)<<8 | int(sec[i+4])
		if i+5+l > end {
			return
		}
		st.Info = sec[i+5 : i+5+l]
		i += 5 + l
		if n == maxES || st.PID == PIDPAT || st.PID >= PIDNull || st.PID == a.pmtPID || !IsVideo(st.Type) && !IsAudio(st) {
			continue
		}
		keep[n] = es{pid: st.PID}
		if k := a.slot[st.PID]; k != 0 && k != slotPSI {
			keep[n] = a.es[k-1]
		}
		n++
	}
	for _, e := range a.es[:a.nes] {
		a.slot[e.pid] = 0
	}
	a.es, a.nes = keep, n
	for k := range n {
		a.slot[a.es[k].pid] = uint8(k + 1)
	}
	a.pmtCRC, a.pmtSeen = crc, true
}

// follow checks a packet of a picture or sound stream.
func (a *Aligner) follow(e *es, p []byte) {
	cc := p[3] & 0x0F
	off, announced := 4, false
	if p[3]&0x20 != 0 {
		off = 5 + int(p[4])
		announced = p[4] != 0 && p[5]&0x80 != 0
	}
	if p[3]&0x10 == 0 || off >= PacketSize {
		// without payload the counter stands still; where it does not, the
		// next packet goes on from it
		if e.cc&ccSeen != 0 {
			e.cc = cc | ccSeen
		}
		return
	}
	was := e.cc
	e.cc = cc | ccSeen
	gap := false
	switch {
	case was&ccSeen == 0, announced:
		e.need, e.gaps = 0, 0
	case cc == was&0x0F:
		return // a repeat
	case cc != (was+1)&0x0F:
		gap = true
	}
	n := int32(PacketSize - off)
	start := p[1]&0x40 != 0
	if e.wpk++; start {
		e.wpes++
	}
	if e.wpes > ccWindow || e.wpk > ccPackets {
		a.window(e) // (the packet that begins the next one is its first)
		e.wpk = 1
		if start {
			e.wpes = 1
		}
	}
	if gap {
		switch {
		case e.need > 0:
			e.gaps++ // the PES's length tells
		case e.need == pesDone && !start:
			// the last PES was whole and this is not a new one: its start
			// is missing
			a.Lost++
			a.Broken++
			e.need = 0
		case !e.muted:
			e.wgaps++
		}
	}
	switch {
	case start:
		if e.need > 0 { // it ends short
			a.ended(e, false)
		}
		e.need, e.gaps = 0, 0
		if e.nolen || p[3]&0xC0 != 0 || n < 6 || p[off] != 0 || p[off+1] != 0 || p[off+2] != 1 {
			return
		}
		l := int32(p[off+4])<<8 | int32(p[off+5])
		switch {
		case l == 0:
		case n == l+6:
			e.need = pesDone
		case n > l+6:
			e.nolen = true
		default:
			e.need, e.got = l+6, n
		}
	case e.need > 0:
		if e.got += n; e.got >= e.need {
			a.ended(e, e.got == e.need)
		}
	case e.need == pesDone && !gap:
		e.need, e.nolen = 0, true // more than the header said, and nothing was missing
	}
}

// ended weighs the gaps inside a PES that had a length against it: whole,
// the counter was wrong; not, bytes are missing. A PES of another length
// than its header says without any gap: the lengths are wrong.
func (a *Aligner) ended(e *es, whole bool) {
	switch {
	case whole:
		e.need = pesDone
	case e.gaps > 0:
		a.Lost += uint64(e.gaps)
		a.Broken++
		e.need = 0
	default:
		e.need, e.nolen = 0, true
	}
	e.gaps = 0
}

// window ends a PID's window of the gaps nothing confirms.
func (a *Aligner) window(e *es) {
	g := e.wgaps
	wild := g >= 4 && g*8 >= e.wpk
	e.wpk, e.wgaps, e.wpes = 0, 0, 0
	switch {
	case e.muted:
	case e.nwin < ccTrial:
		e.nwin++
		if g > 0 {
			e.bad++
		}
		e.pending += g
		switch {
		case wild || e.bad >= ccTrial/2:
			e.muted, e.pending = true, 0
		case e.nwin == ccTrial:
			a.Lost += uint64(e.pending)
			e.pending = 0
		}
	case wild:
		if e.wild++; e.wild >= 4 {
			e.muted = true
		}
	default:
		e.wild = 0
		a.Lost += uint64(g)
	}
}

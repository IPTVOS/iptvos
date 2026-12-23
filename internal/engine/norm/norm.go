// Package norm turns the packets of one or more source sessions into one
// continuous MPEG-TS output:
//
//   - own PAT and PMT on fixed PIDs, re-sent before every keyframe; the PMT
//     version goes up when the streams change
//   - source PIDs mapped to fixed output PIDs, so a source switch does not
//     move a player's PIDs
//   - the source's PCR, PTS and DTS are kept; at a joint (a new session) one
//     constant offset is added so the output timeline continues after the
//     last output timestamp instead of jumping (no rebase to the wall clock)
//   - continuity counters rewritten per output PID
//   - nothing of a session before its first keyframe
package norm

import (
	"bytes"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Output PIDs.
const (
	OutPMTPID   = 0x1000
	OutFirstPID = 0x0100
	OutPCRPID   = 0x01FF // a source's PCR-only PID
)

// Options of a normalizer.
type Options struct {
	// AllStreams passes every stream of the program (all audio languages,
	// subtitles). Off: the first video and the first audio stream.
	AllStreams bool
	// Guard is added after the last output timestamp at a joint (90 kHz).
	// Default 3600 (40 ms).
	Guard int64
	// PSIEvery re-sends PAT and PMT after this many packets even without a
	// keyframe. Default 2000.
	PSIEvery int
	// Jump is the largest forward step of the key stream's source DTS inside
	// one session; a bigger one, or any step back of more than a second (an
	// encoder restart, a looped file), is joined like a new session.
	// Default 10 s.
	Jump int64
	// SkipWindow: after a joint, a stream whose timestamps would go back
	// drops its packets for at most this much output time. Default 3 s.
	SkipWindow int64
}

// Emit receives one output packet. start marks the first packet a viewer can
// start on (the PAT sent right before a keyframe). The slice is only valid
// during the call.
type Emit func(pkt []byte, start bool)

// Stats counts what the normalizer did.
type Stats struct {
	Sessions   uint64 // sessions begun
	Joints     uint64 // sessions joined to an earlier output
	Dropped    uint64 // source packets not passed
	Emitted    uint64 // output packets
	Keyframes  uint64
	Jumps      uint64 // timestamp jumps inside a session, joined like a new session
	PMTVersion uint8
}

// Normalizer is not safe for concurrent use.
type Normalizer struct {
	opt  Options
	emit Emit

	// the current session
	patSec, pmtSec ts.Section
	pmtPID         uint16
	srcPMT         ts.PMT
	havePMT        bool
	pidMap         map[uint16]uint16
	keyPID         uint16 // the PID whose access units are classified
	keyType        uint8  // its stream type; 0 = audio-only program
	started        bool
	deciding       bool
	held           [64][ts.PacketSize]byte // packets held while a keyframe is decided
	nheld          int
	es             []byte
	lastPCRIn      int64
	havePCRIn      bool
	offset         int64

	// across sessions
	outPMT     []byte // encoded with version 0, to compare
	pmt        ts.PMT
	pmtVersion uint8
	haveOut    bool
	cc         map[uint16]uint8
	pidLast    map[uint16]int64 // last output DTS per output PID
	pidStep    map[uint16]int64 // last DTS step per output PID (a PES's duration)
	skipping   map[uint16]bool  // dropping the rest of a PES that would go back in time
	passed     map[uint16]bool  // a PES of the output PID went out since the last joint
	lastStart  int64            // DTS of the last start point (audio-only programs)
	haveStart  bool
	joinedAt   int64 // output DTS of the last joint's keyframe
	joined     bool
	rawLast    int64 // the session's last source DTS on the key PID
	haveRaw    bool
	lastPTS    int64 // the key stream's latest output PTS (display order)
	havePTS    bool
	lastDTS    int64
	haveDTS    bool
	lastPCR    int64
	havePCR    bool
	sincePSI   int
	psi        [ts.PacketSize]byte
	stats      Stats
}

// New returns a normalizer writing to emit.
func New(opt Options, emit Emit) *Normalizer {
	if opt.Guard <= 0 {
		opt.Guard = 3600
	}
	if opt.PSIEvery <= 0 {
		opt.PSIEvery = 2000
	}
	if opt.Jump <= 0 {
		opt.Jump = 10 * ts.ClockHz
	}
	if opt.SkipWindow <= 0 {
		opt.SkipWindow = 3 * ts.ClockHz
	}
	n := &Normalizer{opt: opt, emit: emit, cc: map[uint16]uint8{}, pidLast: map[uint16]int64{}, pidStep: map[uint16]int64{}, skipping: map[uint16]bool{}, passed: map[uint16]bool{}}
	n.NewSession()
	n.stats.Sessions = 0
	return n
}

// Stats returns the counters.
func (n *Normalizer) Stats() Stats {
	s := n.stats
	s.PMTVersion = n.pmtVersion
	return s
}

// NewSession tells the normalizer that the following packets come from a
// new source connection (a reconnect or another source). Its packets are
// dropped until its PAT, PMT and first keyframe; the keyframe is joined to
// the output timeline.
func (n *Normalizer) NewSession() {
	n.patSec, n.pmtSec = ts.Section{}, ts.Section{}
	n.pmtPID = 0
	n.havePMT = false
	n.srcPMT = ts.PMT{}
	n.pidMap = nil
	n.keyPID, n.keyType = 0, 0
	n.started = false
	n.deciding = false
	n.nheld = 0
	n.havePCRIn = false
	n.haveRaw = false
	n.stats.Sessions++
}

// Write processes source packets; len(b) should be a multiple of 188 (a
// trailing partial packet is ignored). The packets are rewritten in place;
// b may be reused by the caller after Write returns (held packets are
// copied).
func (n *Normalizer) Write(b []byte) {
	for len(b) >= ts.PacketSize {
		p := b[:ts.PacketSize:ts.PacketSize]
		b = b[ts.PacketSize:]
		if p[0] != ts.SyncByte || p[1]&0x80 != 0 { // not aligned, or a transport error
			n.stats.Dropped++
			continue
		}
		n.packet(p)
	}
}

func (n *Normalizer) packet(p []byte) {
	pid := ts.PID(p)
	switch {
	case pid == ts.PIDPAT:
		if sec, ok := n.patSec.Write(p); ok {
			if _, pmtPID, ok := ts.ParsePAT(sec); ok && pmtPID != n.pmtPID {
				n.pmtPID = pmtPID
				n.havePMT = false
				n.pmtSec = ts.Section{}
			}
		}
		n.stats.Dropped++
		return
	case n.pmtPID != 0 && pid == n.pmtPID:
		if sec, ok := n.pmtSec.Write(p); ok {
			if m, ok := ts.ParsePMT(sec); ok {
				n.sourcePMT(m)
			}
		}
		n.stats.Dropped++
		return
	case !n.havePMT:
		n.stats.Dropped++
		return
	}
	if pid == n.srcPMT.PCRPID {
		if pcr, ok := ts.PCR(p); ok {
			n.lastPCRIn, n.havePCRIn = pcr, true
		}
	}
	if _, ok := n.pidMap[pid]; !ok {
		n.stats.Dropped++
		return
	}
	if n.deciding {
		if pid == n.keyPID && ts.PUSI(p) { // the next access unit began: the held one is no keyframe
			n.flush(false)
		} else {
			copy(n.held[n.nheld][:], p)
			n.nheld++
			if pid == n.keyPID {
				n.es = append(n.es, ts.Payload(p)...)
				if decided, key := ts.KeyStart(n.keyType, n.es); decided {
					n.flush(key)
				}
			}
			if n.deciding && n.nheld == len(n.held) {
				n.flush(false)
			}
			return
		}
	}
	if pid == n.keyPID && ts.PUSI(p) {
		if n.keyType == 0 { // audio-only program: a start point about every second
			key := true
			if _, dts, ok := ts.PESTimes(p); ok && n.haveStart && n.started {
				key = ts.Diff(ts.Add(dts, n.offset), n.lastStart) >= ts.ClockHz
			}
			n.process(p, key)
			return
		}
		if !ts.KnownKey(n.keyType) { // VC-1, AVS …: trust the random access indicator
			n.process(p, ts.RAI(p))
			return
		}
		n.es = append(n.es[:0], ts.PESData(p)...)
		if decided, key := ts.KeyStart(n.keyType, n.es); decided {
			n.process(p, key)
			return
		}
		n.deciding = true
		copy(n.held[0][:], p)
		n.nheld = 1
		return
	}
	n.process(p, false)
}

// flush ends a keyframe decision and processes the held packets.
func (n *Normalizer) flush(key bool) {
	n.deciding = false
	held := n.nheld
	n.nheld = 0
	for i := 0; i < held; i++ {
		n.process(n.held[i][:], key && i == 0)
	}
}

// sourcePMT applies the session's (new or changed) PMT.
func (n *Normalizer) sourcePMT(m ts.PMT) {
	if n.havePMT && pmtEqual(m, n.srcPMT) {
		return
	}
	changed := n.havePMT
	n.deciding, n.nheld = false, 0 // held packets belong to the old stream set
	n.srcPMT = m
	n.havePMT = true
	n.pidMap = map[uint16]uint16{}
	out := ts.PMT{Program: 1}
	var video, audio bool
	n.keyPID, n.keyType = 0, 0
	for _, s := range m.Streams {
		isVideo, isAudio := ts.IsVideo(s.Type), ts.IsAudio(s)
		if !n.opt.AllStreams {
			if !(isVideo && !video) && !(isAudio && !audio) {
				continue
			}
		}
		o := uint16(OutFirstPID + len(out.Streams))
		n.pidMap[s.PID] = o
		out.Streams = append(out.Streams, ts.Stream{Type: s.Type, PID: o, Info: s.Info})
		if isVideo && !video {
			video = true
			n.keyPID, n.keyType = s.PID, s.Type
		}
		if isAudio && !audio {
			audio = true
			if !video && n.keyType == 0 {
				n.keyPID = s.PID // audio until a video stream shows up
			}
		}
	}
	switch o, ok := n.pidMap[m.PCRPID]; {
	case ok:
		out.PCRPID = o
	case m.PCRPID == ts.PIDNull: // no PCR in this program
		out.PCRPID = ts.PIDNull
	default: // PCR on a PCR-only PID or on a stream not passed: only its PCRs go out
		n.pidMap[m.PCRPID] = OutPCRPID
		out.PCRPID = OutPCRPID
	}
	n.setOutPMT(out)
	if changed && n.started {
		n.started = false // new streams: wait for their keyframe and join again
	}
}

func pmtEqual(a, b ts.PMT) bool {
	if a.PCRPID != b.PCRPID || len(a.Streams) != len(b.Streams) || !bytes.Equal(a.ProgramInfo, b.ProgramInfo) {
		return false
	}
	for i := range a.Streams {
		x, y := a.Streams[i], b.Streams[i]
		if x.Type != y.Type || x.PID != y.PID || !bytes.Equal(x.Info, y.Info) {
			return false
		}
	}
	return true
}

// setOutPMT sets the output PMT, dropping descriptors that do not fit one
// packet, and raises the version when it differs from the last one.
func (n *Normalizer) setOutPMT(m ts.PMT) {
	var pkt [ts.PacketSize]byte
	if !ts.BuildPMT(pkt[:], OutPMTPID, m, 0, 0) {
		for i := range m.Streams { // keep only language descriptors
			m.Streams[i].Info = keepDescriptors(m.Streams[i].Info, 0x0A)
		}
		m.ProgramInfo = nil
		if !ts.BuildPMT(pkt[:], OutPMTPID, m, 0, 0) {
			for i := range m.Streams {
				m.Streams[i].Info = nil
			}
			ts.BuildPMT(pkt[:], OutPMTPID, m, 0, 0)
		}
	}
	enc := append([]byte(nil), pkt[:]...)
	if n.haveOut && !bytes.Equal(enc, n.outPMT) {
		n.pmtVersion = (n.pmtVersion + 1) & 0x1F
	}
	n.outPMT, n.pmt, n.haveOut = enc, m, true
}

func keepDescriptors(info []byte, tags ...byte) []byte {
	var out []byte
	for len(info) >= 2 {
		l := 2 + int(info[1])
		if l > len(info) {
			break
		}
		for _, t := range tags {
			if info[0] == t {
				out = append(out, info[:l]...)
			}
		}
		info = info[l:]
	}
	return out
}

// pcrOnly turns a packet of a PID that is passed only for its PCR into an
// adaptation-field-only packet; false when it carries no PCR.
func pcrOnly(p []byte) bool {
	if _, ok := ts.PCR(p); !ok {
		return false
	}
	af := ts.AdaptationField(p)
	end := 5 + len(af)
	for i := end; i < ts.PacketSize; i++ {
		p[i] = 0xFF
	}
	p[3] = p[3]&0xCF | 0x20 // adaptation field only
	p[4] = ts.PacketSize - 5
	p[1] &^= 0x40 // no payload unit starts here
	return true
}

func (n *Normalizer) nextCC(pid uint16) uint8 {
	c := n.cc[pid]
	n.cc[pid] = (c + 1) & 0x0F
	return c
}

func (n *Normalizer) sendPSI(start bool) {
	ts.BuildPAT(n.psi[:], 1, OutPMTPID, 0, n.nextCC(ts.PIDPAT))
	n.emit(n.psi[:], start)
	ts.BuildPMT(n.psi[:], OutPMTPID, n.pmt, n.pmtVersion, n.nextCC(OutPMTPID))
	n.emit(n.psi[:], false)
	n.stats.Emitted += 2
	n.sincePSI = 0
}

// process rewrites and emits one packet of a selected stream.
func (n *Normalizer) process(p []byte, key bool) {
	if ts.PID(p) == n.keyPID && ts.PUSI(p) {
		if _, dts, ok := ts.PESTimes(p); ok {
			if n.started && n.haveRaw {
				// the key stream's DTS never goes back in a sound source: a step
				// back of more than a second, or forward of more than Jump, is
				// a new clock
				if d := ts.Diff(dts, n.rawLast); d > n.opt.Jump || d < -ts.ClockHz {
					n.started = false // the source's clock jumped: join again at a keyframe
					n.stats.Jumps++
				}
			}
			n.rawLast, n.haveRaw = dts, true
		}
	}
	if !n.started {
		if !key {
			n.stats.Dropped++
			return
		}
		n.join(p)
	}
	out, ok := n.pidMap[ts.PID(p)]
	if !ok {
		n.stats.Dropped++
		return
	}
	if out == OutPCRPID && !pcrOnly(p) {
		n.stats.Dropped++
		return
	}
	if ts.PUSI(p) && out != OutPCRPID {
		if pts, dts, ok := ts.PESTimes(p); ok {
			dts, pts = ts.Add(dts, n.offset), ts.Add(pts, n.offset)
			// after a joint a stream whose timestamps lag the keyframe (audio
			// muxed ahead of video) would go back in time: drop its PES
			// packets until they are past what this PID already sent
			inWindow := n.joined && ts.Diff(dts, n.joinedAt) < n.opt.SkipWindow
			if n.joined && !inWindow && out == n.pidMap[n.keyPID] {
				n.joined = false // the window is over for good
			}
			// (a PES that starts before the last one of its PID ended overlaps
			// it: an audio frame twice, which decoders reject)
			// (not on the key stream: join put its keyframe after the last DTS
			// by the guard, which can be less than a frame below 25 fps)
			// (only up to the PID's first PES after the joint: the new
			// session's own PES do not overlap, and their steps vary, as at
			// the end of a segment of an HLS audio rendition)
			minStep := int64(1)
			if out != n.pidMap[n.keyPID] {
				minStep = max(1, n.pidStep[out])
			}
			if last, seen := n.pidLast[out]; seen && inWindow && !n.passed[out] && ts.Diff(dts, last) < minStep {
				n.skipping[out] = true
			} else {
				n.skipping[out] = false
				n.passed[out] = true
				if last, seen := n.pidLast[out]; seen && !inWindow {
					if d := ts.Diff(dts, last); d > 0 && d <= ts.ClockHz/2 {
						n.pidStep[out] = d
					}
				}
				n.pidLast[out] = dts
				if !n.haveDTS || ts.Diff(dts, n.lastDTS) > 0 {
					n.lastDTS, n.haveDTS = dts, true
				}
				if out == n.pidMap[n.keyPID] && (!n.havePTS || ts.Diff(pts, n.lastPTS) > 0) {
					n.lastPTS, n.havePTS = pts, true
				}
			}
		}
	}
	if n.skipping[out] && !key {
		n.stats.Dropped++
		return
	}
	if key {
		n.stats.Keyframes++
		n.sendPSI(true)
		if _, dts, ok := ts.PESTimes(p); ok {
			n.lastStart, n.haveStart = ts.Add(dts, n.offset), true
		}
	} else if n.sincePSI >= n.opt.PSIEvery {
		n.sendPSI(false)
	}
	ts.ShiftPCR(p, n.offset)
	if pcr, ok := ts.PCR(p); ok {
		n.lastPCR, n.havePCR = pcr, true
	}
	if ts.PUSI(p) && out != OutPCRPID {
		ts.ShiftPES(p, n.offset)
	}
	ts.SetPID(p, out)
	if ts.HasPayload(p) {
		ts.SetCC(p, n.nextCC(out))
	} else {
		ts.SetCC(p, n.cc[out]-1)
	}
	n.emit(p, false)
	n.stats.Emitted++
	n.sincePSI++
}

// join starts the session at keyframe packet p: the offset that puts p after
// the last output timestamp (and the session's PCR after the last output
// PCR). The first session keeps the source's own timeline.
func (n *Normalizer) join(p []byte) {
	n.started = true
	if !n.haveDTS {
		n.offset = 0
		return
	}
	n.stats.Joints++
	clear(n.passed)
	target := ts.Add(n.lastDTS, n.opt.Guard)
	defer func() { n.joinedAt, n.joined = target, true }()
	if pts, dts, ok := ts.PESTimes(p); ok {
		n.offset = ts.Diff(target, dts)
		// with B-frames the last pictures shown before the joint have
		// presentation times past the last DTS: the keyframe must be shown
		// after them too
		if n.havePTS {
			off := ts.Diff(ts.Add(n.lastPTS, n.opt.Guard), pts)
			if ts.Diff(ts.Add(dts, off), ts.Add(dts, n.offset)) > 0 {
				n.offset = off
			}
		}
		if n.havePCR && n.havePCRIn {
			// keep the PCR monotonic too: the source's PCR may lead its DTS
			// by less than the old source's did
			off := ts.Diff(ts.Add(n.lastPCR, n.opt.Guard), n.lastPCRIn)
			if ts.Diff(ts.Add(dts, off), ts.Add(dts, n.offset)) > 0 {
				n.offset = off
			}
		}
		return
	}
	if n.havePCR && n.havePCRIn {
		n.offset = ts.Diff(ts.Add(n.lastPCR, n.opt.Guard), n.lastPCRIn)
	}
}

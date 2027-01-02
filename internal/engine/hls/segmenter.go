package hls

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// audioStream is one audio stream of the channel.
type audioStream struct {
	typ     uint8
	sil     silence
	haveSil bool
	tried   bool
}

// pesTimes is what the segmenter saw of one PID's PES timestamps.
type pesTimes struct {
	last  int64    // DTS of the last PES
	steps [8]int64 // the last steps between two PES (0 unknown)
	n     int
}

// step is the longest of the last steps: what the last PES may last (a
// muxer may pack a varying number of audio frames into one PES).
func (p *pesTimes) step() int64 {
	var m int64
	for _, d := range p.steps {
		m = max(m, d)
	}
	return m
}

// segmenter is the output's writer goroutine.
type segmenter struct {
	at   int64 // the channel's position of the packets data was called with
	o    *Output
	opt  Options
	tmpN int

	cur       *openFile
	discNext  bool // the next segment gets a discontinuity
	lastSkips int
	lastWrite time.Time // last packet written to a source segment
	lead      ts.Lead   // what the source sent ahead of real time
	caught    bool      // the reader reached the end of the channel's buffer once (Output.caughtUp)

	// what the segmenter knows of the channel's output
	pat, pmt  []byte // the newest PAT and PMT packets
	pmtSec    ts.Section
	pmtRaw    []byte // the PMT section last applied
	prog      ts.PMT
	keyPID    uint16 // first video stream, else first audio stream
	video     bool   // keyPID is a video stream
	audio     map[uint16]*audioStream
	frameDur  int64 // of the key stream (90 kHz)
	lastDTS   int64 // last DTS of the key stream
	haveDTS   bool
	capturing bool // collecting the keyframe after a start point
	inKey     bool
	keyBuf    []byte
	keyAU     []byte // the newest complete keyframe access unit (ES bytes)
	keyDelta  int64  // its PTS - DTS
	live      map[uint16]*pesTimes
	lastPCR   int64
	havePCR   bool
	pcrLead   int64 // DTS of the key stream minus the PCR before it
	haveLead  bool

	// fw is who gets a copy of what is written (Output.Follow); nil: nobody
	fw *follower

	// shift is added to every timestamp (PCR, PTS, DTS) of the channel's
	// output before it is written: after a slate the live output goes on
	// after the slate's time, so the HLS timeline never goes back (#97)
	shift int64

	// slate
	slating      bool
	slateFrom    time.Time
	slateCount   int64
	slateStart   int64 // slateClock of the first slate segment
	slateClock   int64
	slatePic     int64
	slateDur     int64
	slateMux     *muxer
	slateLead    int64 // PCR lead of the slate
	slatePCR     int64 // the slate's last PCR
	slateHavePCR bool
	audioBase    map[uint16]int64
	audioK       map[uint16]int64
}

const maxKeyAU = 4 << 20

func (s *segmenter) run(ctx context.Context, rd *buffer.Reader) {
	buf := make([]byte, 348*ts.PacketSize)
	s.lastWrite = time.Now()
	defer func() {
		if s.cur != nil {
			s.cur.discard()
		}
		if s.slating { // a window handed to an agent upgrade goes on after the slate
			s.endSlate()
		}
	}()
	for {
		if fw := s.o.follow.Load(); fw != s.fw {
			s.follow(fw)
		}
		n, mark, err := rd.ReadMarked(ctx, buf, 100*time.Millisecond)
		now := time.Now()
		switch {
		case errors.Is(err, buffer.ErrIdle):
		case err != nil:
			return
		default:
			s.at = rd.Seq() - int64(n/ts.PacketSize)
			if err := s.data(buf[:n], mark, rd.Skips, now); err != nil {
				s.opt.Log.Error("hls: writing a segment", "err", err)
				return
			}
		}
		if !s.caught && rd.Pending() == 0 {
			s.caught = true
			s.o.caughtUp()
		}
		if err := s.gap(now); err != nil {
			s.opt.Log.Error("hls: writing a slate segment", "err", err)
			return
		}
	}
}

// curDur is the duration of the open segment so far.
func (s *segmenter) curDur() int64 {
	if s.cur == nil || !s.cur.haveFirst {
		return 0
	}
	return ts.Diff(s.cur.last, s.cur.first) + s.frameDur
}

// finish closes the open segment and publishes it; full: it ended at a
// start point of the same timeline.
func (s *segmenter) finish(full bool) error {
	f := s.cur
	s.cur = nil
	if f == nil {
		return nil
	}
	dur := int64(0)
	if f.haveFirst {
		dur = ts.Diff(f.last, f.first) + s.frameDur
	}
	s.pass(f)
	if err := f.close(); err != nil {
		f.discard()
		return err
	}
	if dur <= 0 { // nothing of the key stream: not a segment
		f.discard()
		s.discNext = s.discNext || f.disc
		return nil
	}
	seg := Segment{Duration: dur, Disc: f.disc, Size: f.size, Picture: s.picture()}
	if full && f.own && s.at > f.at { // finished at the start point the reader is at
		seg.At, seg.End = f.at, s.at
	}
	return s.o.publish(f.tmp, seg, full)
}

func (s *segmenter) data(b []byte, mark buffer.Mark, skips int, now time.Time) error {
	if skips != s.lastSkips { // the reader fell behind and jumped
		s.lastSkips = skips
		s.discNext = true
		if err := s.finish(false); err != nil {
			return err
		}
	}
	if mark.Start {
		if mark.Joint {
			s.discNext = true
		}
		if s.slating {
			s.endSlate()
			s.discNext = true
			s.opt.Log.Info("hls: slate ended")
		}
		if s.cur != nil && (s.discNext || s.curDur() >= ticks(s.opt.MinSegment)) {
			if err := s.finish(!s.discNext); err != nil {
				return err
			}
		}
		if s.cur == nil {
			f, err := s.create(s.discNext)
			if err != nil {
				return err
			}
			f.at, f.own = s.at, s.shift == 0 && skips == s.lastSkips
			s.cur, s.discNext = f, false
		}
		s.capturing, s.inKey = s.video, false
	}
	if s.cur == nil { // waiting for a start point
		return nil
	}
	s.lead.Add(b, now)
	if s.shift != 0 {
		for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
			p := b[i : i+ts.PacketSize]
			if pid := ts.PID(p); pid == ts.PIDPAT || pid == norm.OutPMTPID {
				continue
			}
			ts.ShiftPCR(p, s.shift)
			if ts.PUSI(p) {
				ts.ShiftPES(p, s.shift)
			}
		}
	}
	if _, err := s.cur.Write(b); err != nil {
		return err
	}
	s.pass(s.cur)
	s.lastWrite = now
	for i := 0; i+ts.PacketSize <= len(b); i += ts.PacketSize {
		s.scan(b[i : i+ts.PacketSize])
	}
	if s.curDur() > ticks(s.opt.MaxSegment) { // a GOP without end: cut, go on at the next start point
		s.discNext = true
		return s.finish(false)
	}
	return nil
}

// scan learns from one output packet: tables, timestamps, the keyframe and
// the audio formats the slate needs.
func (s *segmenter) scan(p []byte) {
	pid := ts.PID(p)
	switch {
	case pid == ts.PIDPAT:
		s.pat = append(s.pat[:0], p...)
		return
	case pid == norm.OutPMTPID:
		s.pmt = append(s.pmt[:0], p...)
		if sec, ok := s.pmtSec.Write(p); ok {
			if string(sec) != string(s.pmtRaw) { // it repeats at every start point
				if m, ok := ts.ParsePMT(sec); ok {
					s.pmtRaw = append(s.pmtRaw[:0], sec...)
					s.setPMT(m)
				}
			}
		}
		return
	}
	if pcr, ok := ts.PCR(p); ok {
		s.lastPCR, s.havePCR = pcr, true
	}
	if ts.PUSI(p) {
		if _, dts, ok := ts.PESTimes(p); ok {
			lt := s.live[pid]
			if lt == nil {
				lt = &pesTimes{}
				s.live[pid] = lt
			} else if d := ts.Diff(dts, lt.last); d > 0 && d <= ts.ClockHz/2 {
				lt.steps[lt.n%len(lt.steps)] = d
				lt.n++
			}
			lt.last = dts
		}
	}
	if pid == s.keyPID {
		if ts.PUSI(p) {
			if pts, dts, ok := ts.PESTimes(p); ok {
				if s.havePCR {
					if l := ts.Diff(dts, s.lastPCR); l >= 0 && l <= ts.ClockHz {
						s.pcrLead, s.haveLead = l, true
					}
				}
				if s.haveDTS {
					if d := ts.Diff(dts, s.lastDTS); d > 0 && d < ts.ClockHz {
						s.frameDur = d
					}
				}
				s.lastDTS, s.haveDTS = dts, true
				if !s.cur.haveFirst {
					s.cur.first, s.cur.haveFirst = dts, true
				}
				s.cur.last = dts
				if s.capturing {
					if s.inKey { // the keyframe is complete
						s.keyAU = append(s.keyAU[:0], s.keyBuf...)
						s.capturing, s.inKey = false, false
					} else {
						s.inKey = true
						s.keyDelta = ts.Diff(pts, dts)
						s.keyBuf = append(s.keyBuf[:0], ts.PESData(p)...)
					}
				}
			}
		} else if s.inKey {
			s.keyBuf = append(s.keyBuf, ts.Payload(p)...)
			if len(s.keyBuf) > maxKeyAU {
				s.capturing, s.inKey = false, false
			}
		}
	}
	if a := s.audio[pid]; a != nil && !a.tried && ts.PUSI(p) {
		if es := ts.PESData(p); len(es) >= 4 {
			a.tried = true
			a.sil, a.haveSil = silenceFor(a.typ, es)
		}
	}
}

func (s *segmenter) setPMT(m ts.PMT) {
	s.prog = m
	s.keyPID, s.video = 0, false
	s.audio = map[uint16]*audioStream{}
	for _, st := range m.Streams {
		switch {
		case ts.IsVideo(st.Type) && !s.video:
			s.keyPID, s.video = st.PID, true
		case ts.IsAudio(st):
			s.audio[st.PID] = &audioStream{typ: st.Type}
			if s.keyPID == 0 {
				s.keyPID = st.PID
			}
		}
	}
	if !s.video {
		s.keyAU = s.keyAU[:0]
	}
}

// picture is the stream type of the channel's picture (0: it has none).
func (s *segmenter) picture() uint8 {
	for _, st := range s.prog.Streams {
		if ts.IsVideo(st.Type) {
			return st.Type
		}
	}
	return 0
}

// maxAhead: at most this much content sent ahead puts the slate off.
const maxAhead = 20 * time.Second

// canSlate reports whether a slate can be made: the tables are known and,
// for a video channel, a keyframe.
func (s *segmenter) canSlate() bool {
	return s.pat != nil && s.pmt != nil && (!s.video || len(s.keyAU) > 0)
}

// gap starts the slate after SlateAfter without data and writes slate
// segments in real time while it lasts.
func (s *segmenter) gap(now time.Time) error {
	if !s.slating {
		// what a source that sends in bursts sent ahead still plays
		if now.Sub(s.lastWrite) < s.opt.SlateAfter+min(s.lead.Burst(), maxAhead) || !s.canSlate() {
			return nil
		}
		if err := s.finish(false); err != nil {
			return err
		}
		s.startSlate()
	}
	for !now.Before(s.slateFrom.Add(time.Duration((s.slateCount + 1) * s.slateDur * int64(time.Second) / ts.ClockHz))) {
		if err := s.slateSegment(s.slateCount == 0); err != nil {
			return err
		}
		s.slateCount++
	}
	return nil
}

func (s *segmenter) startSlate() {
	s.slating = true
	s.slateFrom = s.lastWrite
	s.slateCount = 0
	s.slatePic = ticks(s.opt.SlatePicture)
	if s.video {
		s.slatePic = max(s.frameDur, s.slatePic/s.frameDur*s.frameDur)
	}
	s.slateDur = max(s.slatePic, ticks(s.opt.MinSegment)/s.slatePic*s.slatePic)
	s.slateClock = 0
	if s.haveDTS {
		s.slateClock = ts.Add(s.lastDTS, s.frameDur)
	}
	s.slateStart = s.slateClock
	// each audio stream's silence starts where its live audio ended (audio
	// muxed ahead of the video ends later than the last picture)
	s.audioBase = map[uint16]int64{}
	for pid := range s.audio {
		base := s.slateClock
		if lt := s.live[pid]; lt != nil {
			if end := ts.Add(lt.last, lt.step()); ts.Diff(end, base) > 0 {
				base = end
			}
		}
		s.audioBase[pid] = base
	}
	s.audioK = map[uint16]int64{}
	// the slate's PCR leads its DTS as the channel's did, so the PCR goes on
	// smoothly at both ends of the slate
	s.slateLead, s.slateHavePCR = 9000, false
	if s.haveLead {
		s.slateLead = max(s.pcrLead, s.frameDur) // a picture is never due as it arrives
	}
	s.slateMux = newMuxer()
	s.opt.Log.Info("hls: source gap, slate started")
}

// slateSegment writes one slate segment: the tables, then per picture
// interval the last keyframe again (a frozen picture) and silent audio up
// to the next picture; the PCR rides on its PID as in the channel's PMT.
func (s *segmenter) slateSegment(disc bool) error {
	f, err := s.create(disc)
	if err != nil {
		return err
	}
	m := s.slateMux
	m.w, m.err = f, nil
	m.psi(s.pat)
	m.psi(s.pmt)
	pcrPID := s.prog.PCRPID
	end := s.slateClock + s.slateDur
	for t := s.slateClock; t < end; t += s.slatePic {
		pcr := ts.Add(t, -s.slateLead)
		pcrSent := pcrPID == ts.PIDNull
		if s.video {
			p := int64(-1)
			if pcrPID == s.keyPID {
				p, pcrSent = pcr, true
			}
			m.pes(s.keyPID, 0xE0, ts.Add(t, s.keyDelta), ts.Add(t, 0), p, true, s.keyAU)
		}
		for _, st := range s.prog.Streams { // in PMT order
			a := s.audio[st.PID]
			if a == nil || !a.haveSil {
				continue
			}
			k := s.audioK[st.PID]
			var frames []byte
			base := s.audioBase[st.PID]
			start := a.sil.at(base, k)
			for ts.Diff(a.sil.at(base, k), t+s.slatePic) < 0 {
				frames = append(frames, a.sil.frame...)
				k++
			}
			s.audioK[st.PID] = k
			if len(frames) == 0 {
				continue
			}
			p := int64(-1)
			if !pcrSent && pcrPID == st.PID {
				p, pcrSent = pcr, true
			}
			m.pes(st.PID, 0xC0, ts.Add(start, 0), ts.Add(start, 0), p, false, frames)
		}
		if !pcrSent {
			m.pcrOnly(pcrPID, pcr)
		}
		if pcrPID != ts.PIDNull { // a PCR at least every 40 ms (ISO/IEC 13818-1: 100 ms at most)
			for u := t + 3600; u < t+s.slatePic; u += 3600 {
				pcr = ts.Add(u, -s.slateLead)
				m.pcrOnly(pcrPID, pcr)
			}
			s.slatePCR, s.slateHavePCR = pcr, true
		}
	}
	if m.err != nil {
		f.discard()
		return m.err
	}
	s.pass(f)
	if err := f.close(); err != nil {
		f.discard()
		return err
	}
	s.slateClock = end
	return s.o.publish(f.tmp, Segment{Duration: s.slateDur, Disc: disc, Slate: true, Size: f.size, Picture: s.picture()}, false)
}

// endSlate ends the slate. The live output that follows goes on after the
// slate's timeline: its timestamps get the shift that puts every stream's
// next PES after what the slate wrote on it. The normalizer already put the
// live output after its own last timestamps (each stream after its last PES,
// the keyframe after the last DTS, the PCR after the last PCR), so the slate's
// length, per stream from where the slate started it, is enough.
func (s *segmenter) endSlate() {
	s.slating = false
	if s.slateCount == 0 {
		return
	}
	d := ts.Diff(s.slateClock, s.slateStart)
	for pid, base := range s.audioBase {
		a, lt := s.audio[pid], s.live[pid]
		if a == nil || !a.haveSil || lt == nil {
			continue
		}
		d = max(d, ts.Diff(a.sil.at(base, s.audioK[pid]), ts.Add(lt.last, lt.step())))
	}
	if s.slateHavePCR && s.havePCR {
		d = max(d, ts.Diff(s.slatePCR, s.lastPCR)+1)
	}
	s.slateCount = 0
	s.shift = ts.Add(s.shift, d)
	s.o.setShift(s.shift)
}

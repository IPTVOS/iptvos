package channel

import (
	"bytes"
	"hash/maphash"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Quality problems of a running channel (#131), from the output's bitstream
// only: nothing is decoded. The meter reads every output packet (as the FPS
// meter does) and keeps per video frame its size, whether it is a keyframe
// and a hash of its elementary stream bytes.
//
//   - Frozen picture: over one window (QualityWindow) the frames other than
//     keyframes are tiny next to the keyframes (an encoder that gets the same
//     picture again and again codes "no change"), or most frames are byte for
//     byte the frame at the same place of the previous GOP (MPEG-2 and black
//     pictures, where the first rule does not hold). Also frozen: no video
//     frame for VideoGap while the audio goes on.
//   - No audio: the program has no audio stream, or its audio stopped for
//     AudioGap, while the video plays.
//   - Silent: AAC audio whose bytes per second stay below SilentRate over two
//     windows (an AAC encoder codes silence in a few bytes per frame). MP2,
//     AC-3 and other constant-rate codecs cannot be told apart this way.
//   - Looping: the source's timestamps jumped (back more than a second, or a
//     big step forward: the normalizer joins those like a new session), or
//     keyframes come again byte for byte that were seen earlier in the last
//     LoopWindow, in the same order (a file played in a loop without
//     re-encoding). A loop re-encoded on every pass is not recognized.
//
// The thresholds were chosen with real FFmpeg sources (#131: x264, x265 and
// MPEG-2 still images and test patterns, a black picture, a still image with
// grain, a still image with a small moving picture in it, AAC and MP2 sine
// and silence, a looped clip), see quality_ffmpeg_test.go.
const (
	QualityWindow = 10 * time.Second
	VideoGap      = 8 * time.Second  // no video frame this long while audio goes on: frozen
	NoAudioAfter  = 20 * time.Second // video this long and never audio: no audio
	AudioGap      = 10 * time.Second // audio stopped this long while the video goes on: no audio
	SilentRate    = 1000             // AAC bytes per second below which the audio counts as silence
	LoopWindow    = 10 * time.Minute // loops counted within

	frozenRatio   = 0.01 // mean frame / mean keyframe below this: no change coded
	frozenRepeat  = 0.4  // share of frames equal to the previous GOP's frame at their place
	minFrames     = 10   // a window with fewer video frames decides nothing about the picture
	loopRun       = 3    // keyframes in a row that came before, in order, before a loop counts
	loopMinDist   = 3    // and they came at least this many keyframes earlier (1 or 2: a still picture)
	keyMemory     = 4096 // keyframe hashes kept for the loop check (about 2 h at a 2 s GOP)
	loopSlots     = 16   // loop times kept
	maxGOP        = 1024 // frame hashes kept per GOP
	maxKeyDecide  = 64 << 10
	silentWindows = 2
	jumpCovers    = time.Minute // a content loop this soon after a timestamp jump is that jump
)

// Quality is a channel's quality as its output shows it now.
type Quality struct {
	Frozen  bool // the picture does not change
	NoAudio bool // no audio stream, or its audio stopped
	Silent  bool // AAC audio that carries silence
	Loops   int  // loops (timestamp jumps, repeated content) in the last LoopWindow
}

var qualitySeed = maphash.MakeSeed()

// keySeen is a keyframe hash's last sighting.
type keySeen struct {
	seq uint64
	at  int64
}

// qualityMeter is written by the channel's run goroutine only (packet,
// restart, jumped); Quality reads it from any goroutine.
type qualityMeter struct {
	span time.Duration    // the window (QualityWindow; tests shorten it)
	raw  bool             // the output carries the source's own timestamps (Direct Source): jumps are seen here
	now  func() time.Time // the clock (tests)

	// tables
	patSec, pmtSec ts.Section
	pmtPID         uint16
	pmtLast        []byte
	videoPID       uint16
	videoType      uint8
	audioPID       uint16
	audioAAC       bool

	// the video frame being read
	inFrame  bool
	fsize    int
	fh       maphash.Hash
	es       []byte
	deciding bool
	key      bool
	lastDTS  int64
	haveDTS  bool

	prevGOP, curGOP []uint64

	// the window
	windows     int // ended since restart
	winFrames   int // video frames in the last ended one
	winCompared int // … and how many of them could be compared with the GOP before
	wCompared   int
	winFrom     time.Time
	wFrames     int
	wMatch      int
	wKeys       int
	wKeyBytes   int64
	wOther      int
	wOtherBytes int64
	wAudioBytes int64
	wAudio      bool
	keySize     int64 // the last mean keyframe size (a GOP longer than the window)
	silentRun   int

	// loops by content
	keySeq   uint64
	keys     map[uint64]keySeen
	loopDist uint64
	loopHit  int

	// read by Quality
	firstVideo, lastVideo, lastAudio atomic.Int64
	hasVideo, hasAudio, pmtSeen      atomic.Bool

	jumpsWas uint64
	jumpAt   int64 // the last timestamp jump (unix nano)

	mu     sync.Mutex
	frozen bool
	silent bool
	loopN  int
	loopAt [loopSlots]int64
}

func newQualityMeter(raw bool) *qualityMeter {
	m := &qualityMeter{span: QualityWindow, raw: raw, now: time.Now, keys: map[uint64]keySeen{}}
	m.fh.SetSeed(qualitySeed)
	return m
}

// packet takes one output packet.
func (m *qualityMeter) packet(p []byte) {
	pid := ts.PID(p)
	switch {
	case pid == ts.PIDPAT:
		if sec, ok := m.patSec.Write(p); ok {
			if _, pmt, ok := ts.ParsePAT(sec); ok && pmt != m.pmtPID {
				m.pmtPID, m.pmtSec, m.pmtLast = pmt, ts.Section{}, nil
			}
		}
		return
	case m.pmtPID != 0 && pid == m.pmtPID:
		if sec, ok := m.pmtSec.Write(p); ok && !bytes.Equal(sec, m.pmtLast) {
			m.pmtLast = append(m.pmtLast[:0], sec...)
			m.program(sec)
		}
		return
	case pid == 0:
		return
	case pid == m.videoPID:
		m.video(p)
	case pid == m.audioPID:
		if ts.PUSI(p) {
			now := m.now()
			m.lastAudio.Store(now.UnixNano())
			m.wAudio = true
			m.wAudioBytes += int64(len(ts.PESData(p)))
			m.tick(now)
		} else {
			m.wAudioBytes += int64(len(ts.Payload(p)))
		}
	}
}

// program takes a new PMT: the first video and the first audio stream.
func (m *qualityMeter) program(sec []byte) {
	pm, ok := ts.ParsePMT(sec)
	if !ok {
		return
	}
	var vpid, apid uint16
	var vtype uint8
	aac := false
	for _, s := range pm.Streams {
		switch {
		case vpid == 0 && ts.IsVideo(s.Type):
			vpid, vtype = s.PID, s.Type
		case apid == 0 && ts.IsAudio(s):
			apid, aac = s.PID, s.Type == 0x0F || s.Type == 0x11
		}
	}
	if vpid != m.videoPID || vtype != m.videoType {
		m.videoPID, m.videoType = vpid, vtype
		m.inFrame, m.prevGOP, m.curGOP = false, m.prevGOP[:0], m.curGOP[:0]
	}
	m.audioPID, m.audioAAC = apid, aac
	m.hasVideo.Store(vpid != 0)
	m.hasAudio.Store(apid != 0)
	m.pmtSeen.Store(true)
}

// video takes a packet of the video stream.
func (m *qualityMeter) video(p []byte) {
	if !ts.PUSI(p) {
		if !m.inFrame {
			return
		}
		d := ts.Payload(p)
		m.fsize += len(d)
		m.fh.Write(d)
		if m.deciding {
			m.decide(d)
		}
		return
	}
	now := m.now()
	m.endFrame(now)
	if m.raw {
		if _, dts, ok := ts.PESTimes(p); ok {
			if m.haveDTS {
				if d := ts.Diff(dts, m.lastDTS); d < -ts.ClockHz || d > 10*ts.ClockHz {
					m.jumpAt = now.UnixNano()
					m.loopEvent(now)
				}
			}
			m.lastDTS, m.haveDTS = dts, true
		}
	}
	d := ts.PESData(p)
	m.inFrame, m.fsize, m.key = true, len(d), false
	m.fh.Reset()
	m.fh.Write(d)
	m.es = m.es[:0]
	m.deciding = true
	if !ts.KnownKey(m.videoType) {
		m.key, m.deciding = ts.RAI(p), false
	} else {
		m.decide(d)
	}
	ns := now.UnixNano()
	m.firstVideo.CompareAndSwap(0, ns)
	m.lastVideo.Store(ns)
	m.tick(now)
}

func (m *qualityMeter) decide(d []byte) {
	m.es = append(m.es, d...)
	decided, key := ts.KeyStart(m.videoType, m.es)
	m.key = key
	m.deciding = !decided && len(m.es) < maxKeyDecide
}

// endFrame counts the frame that was read.
func (m *qualityMeter) endFrame(now time.Time) {
	if !m.inFrame {
		return
	}
	m.inFrame = false
	h := m.fh.Sum64()
	if m.key {
		m.prevGOP, m.curGOP = m.curGOP, m.prevGOP[:0]
		m.wKeys++
		m.wKeyBytes += int64(m.fsize)
		m.keyframe(h, now)
	} else {
		m.wOther++
		m.wOtherBytes += int64(m.fsize)
	}
	if i := len(m.curGOP); i < len(m.prevGOP) {
		m.wCompared++
		if m.prevGOP[i] == h {
			m.wMatch++
		}
	}
	if len(m.curGOP) < maxGOP {
		m.curGOP = append(m.curGOP, h)
	}
	m.wFrames++
}

// keyframe checks a keyframe against the ones seen before: a run of
// keyframes that came before in the same order, at the same distance, is a
// loop; one more loop each time the run passes another distance.
func (m *qualityMeter) keyframe(h uint64, now time.Time) {
	m.keySeq++
	ns := now.UnixNano()
	if s, ok := m.keys[h]; ok && ns-s.at <= int64(LoopWindow) && m.keySeq-s.seq >= loopMinDist {
		d := m.keySeq - s.seq
		if m.loopHit > 0 && d == m.loopDist {
			m.loopHit++
		} else {
			m.loopDist, m.loopHit = d, 1
		}
		n := uint64(m.loopHit)
		if n == loopRun || (n > loopRun && (n-loopRun)%d == 0) {
			// a still picture is no loop; nor is the content of a jump
			// counted already (a file played again with its own timestamps)
			if !m.frozenNow() && ns-m.jumpAt > int64(jumpCovers) {
				m.loopEvent(now)
			}
		}
	} else {
		m.loopHit = 0
	}
	if len(m.keys) >= keyMemory { // full: keep the newest 3/4 (sorted once per keyMemory/4 keyframes)
		ats := make([]int64, 0, len(m.keys))
		for _, s := range m.keys {
			ats = append(ats, s.at)
		}
		slices.Sort(ats)
		cut := ats[len(ats)/4]
		for k, s := range m.keys {
			if s.at < cut || ns-s.at > int64(LoopWindow) {
				delete(m.keys, k)
			}
		}
	}
	m.keys[h] = keySeen{seq: m.keySeq, at: ns}
}

// frozenNow: the last window was frozen, or the one running looks so far.
func (m *qualityMeter) frozenNow() bool {
	m.mu.Lock()
	f := m.frozen
	m.mu.Unlock()
	return f || (m.wFrames >= minFrames && float64(m.wMatch) >= frozenRepeat*float64(m.wFrames))
}

// tick ends the window when it lasted QualityWindow.
func (m *qualityMeter) tick(now time.Time) {
	if m.winFrom.IsZero() {
		m.winFrom = now
		return
	}
	took := now.Sub(m.winFrom)
	if took < m.span {
		return
	}
	frozen := false
	if m.wFrames >= minFrames {
		if m.wKeys > 0 {
			m.keySize = m.wKeyBytes / int64(m.wKeys)
		}
		if m.wOther >= minFrames && m.keySize > 0 && float64(m.wOtherBytes)/float64(m.wOther) < frozenRatio*float64(m.keySize) {
			frozen = true
		}
		if float64(m.wMatch) >= frozenRepeat*float64(m.wFrames) {
			frozen = true
		}
	}
	if m.audioAAC && m.wAudio && float64(m.wAudioBytes)/took.Seconds() < SilentRate {
		m.silentRun++
	} else {
		m.silentRun = 0
	}
	m.mu.Lock()
	m.frozen = frozen
	m.silent = m.silentRun >= silentWindows
	m.mu.Unlock()
	m.windows++
	m.winFrames, m.winCompared, m.wCompared = m.wFrames, m.wCompared, 0
	m.winFrom = now
	m.wFrames, m.wMatch, m.wKeys, m.wKeyBytes, m.wOther, m.wOtherBytes = 0, 0, 0, 0, 0, 0
	m.wAudioBytes, m.wAudio = 0, false
}

// loopEvent counts one loop.
func (m *qualityMeter) loopEvent(now time.Time) {
	m.mu.Lock()
	m.loopAt[m.loopN%loopSlots] = now.UnixNano()
	m.loopN++
	m.mu.Unlock()
}

// jumped takes the normalizer's count of timestamp jumps: each new one is a
// loop.
func (m *qualityMeter) jumped(jumps uint64) {
	if jumps <= m.jumpsWas {
		m.jumpsWas = jumps
		return
	}
	n := jumps - m.jumpsWas
	m.jumpsWas = jumps
	now := m.now()
	m.jumpAt = now.UnixNano()
	for range min(n, loopSlots) {
		m.loopEvent(now)
	}
}

// joint: a new stream inside the session (an HLS discontinuity, the next
// playout file) – its timestamps are its own, no jump.
func (m *qualityMeter) joint() {
	m.inFrame, m.haveDTS = false, false
}

// restart begins anew with a new source session: the picture and the audio
// are judged afresh; the loops and the keyframes seen stay (a source that
// starts its file again on a reconnect is looping).
func (m *qualityMeter) restart() {
	m.inFrame, m.haveDTS, m.deciding = false, false, false
	m.prevGOP, m.curGOP = m.prevGOP[:0], m.curGOP[:0]
	m.winFrom, m.windows = time.Time{}, 0
	m.winFrames, m.winCompared, m.wCompared = 0, 0, 0
	m.wFrames, m.wMatch, m.wKeys, m.wKeyBytes, m.wOther, m.wOtherBytes = 0, 0, 0, 0, 0, 0
	m.wAudioBytes, m.wAudio, m.silentRun, m.loopHit = 0, false, 0, 0
	m.firstVideo.Store(0)
	m.lastVideo.Store(0)
	m.lastAudio.Store(0)
	m.mu.Lock()
	m.frozen, m.silent = false, false
	m.mu.Unlock()
}

// quality is the state at now.
func (m *qualityMeter) quality(now time.Time) Quality {
	var q Quality
	ns := now.UnixNano()
	fv, lv, la := m.firstVideo.Load(), m.lastVideo.Load(), m.lastAudio.Load()
	m.mu.Lock()
	q.Frozen = m.frozen && lv != 0 && ns-lv < int64(VideoGap)
	q.Silent = m.silent && la != 0 && ns-la < int64(AudioGap)
	cut := ns - int64(LoopWindow)
	for i := range min(m.loopN, loopSlots) {
		if m.loopAt[i] >= cut {
			q.Loops++
		}
	}
	m.mu.Unlock()
	if m.hasVideo.Load() && fv != 0 {
		if lv != 0 && ns-lv > int64(VideoGap) && la != 0 && ns-la < int64(time.Second*3) {
			q.Frozen = true // the audio goes on, the picture stopped
		}
		if !q.Frozen && ns-fv > int64(NoAudioAfter) && ns-lv < int64(VideoGap) {
			switch {
			case m.pmtSeen.Load() && !m.hasAudio.Load(), la == 0:
				q.NoAudio = true
			case ns-la > int64(AudioGap):
				q.NoAudio = true
			}
		}
	}
	if q.NoAudio {
		q.Silent = false
	}
	return q
}

// A LoopMeter counts the loops of a source that is converted before the
// channel gets it: what FFmpeg makes of a repeated picture is never the same
// bytes twice, and its timestamps run on, so the channel's own meter cannot
// see a loop there. The converter shows this one the source's packets,
// normalized, and the normalizer's count of timestamp jumps.
type LoopMeter struct {
	mu sync.Mutex // one source session writes at a time
	m  *qualityMeter
}

// NewLoopMeter returns a meter for one source.
func NewLoopMeter() *LoopMeter { return &LoopMeter{m: newQualityMeter(false)} }

// Packet takes one packet of the source.
func (l *LoopMeter) Packet(p []byte) {
	l.mu.Lock()
	l.m.packet(p)
	l.mu.Unlock()
}

// Jumped takes the normalizer's count of timestamp jumps.
func (l *LoopMeter) Jumped(jumps uint64) {
	l.mu.Lock()
	l.m.jumped(jumps)
	l.mu.Unlock()
}

// Restart begins a new session of the source: what was seen stays (a source
// that starts its file again on a reconnect is looping).
func (l *LoopMeter) Restart() {
	l.mu.Lock()
	l.m.restart()
	l.m.jumpsWas = 0
	l.mu.Unlock()
}

// Loops is the number of loops in the last LoopWindow.
func (l *LoopMeter) Loops(now time.Time) int { return l.m.quality(now).Loops }

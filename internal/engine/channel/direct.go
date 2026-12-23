package channel

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// shaper turns a channel's source packets into its output: the normalizer,
// or for Direct Source the pass-through.
type shaper interface {
	Write(b []byte)
	NewSession()
	Stats() norm.Stats
	Timeline() (norm.Timeline, bool)
}

// passThrough is Direct Source (Options.DirectSource): every source packet
// goes to the buffer as it came (PIDs, continuity counters, PCR, PTS and
// DTS untouched; only bytes that are no packet are left out). It marks
// start points afterwards: when the video's next keyframe is recognized,
// the last PAT before it that a PMT followed becomes the start point
// (buffer.StartAt), so a viewer still starts with the tables and a
// keyframe. An audio-only program starts at such a PAT about every second.
// A new session continues the bytes as they come; its first start point is
// a joint (HLS would put a discontinuity there).
type passThrough struct {
	buf   *buffer.Buffer
	tap   func(p []byte) // every packet as it goes out (the FPS meter); nil: none
	stats norm.Stats
	out   bool // anything went out

	patSec, pmtSec ts.Section
	pmtPID         uint16
	videoPID       uint16
	videoType      uint8
	haveVideo      bool
	pat            int64 // the newest PAT's packet (-1: none this session)
	good           int64 // the newest PAT a PMT followed (-1: none)
	keyAt          int64 // good when the access unit being decided began
	deciding       bool
	es             []byte
	lastAudioStart time.Time
	now            func() time.Time
}

func newPassThrough(buf *buffer.Buffer, tap func([]byte)) *passThrough {
	buf.HoldUntilStart() // the start point is found after its PAT: keep more than a page before it
	p := &passThrough{buf: buf, tap: tap, now: time.Now}
	p.NewSession()
	p.stats.Sessions = 0
	return p
}

func (p *passThrough) NewSession() {
	p.patSec, p.pmtSec = ts.Section{}, ts.Section{}
	p.pmtPID, p.videoPID, p.videoType, p.haveVideo = 0, 0, 0, false
	p.pat, p.good, p.keyAt = -1, -1, -1
	p.deciding, p.es = false, p.es[:0]
	p.lastAudioStart = time.Time{}
	p.stats.Sessions++
	if p.out {
		p.stats.Joints++
		p.buf.MarkJoint()
	}
}

func (p *passThrough) Stats() norm.Stats { return p.stats }

// Timeline: the output has no timeline of its own to carry over an upgrade.
func (p *passThrough) Timeline() (norm.Timeline, bool) { return norm.Timeline{}, false }

func (p *passThrough) Write(b []byte) {
	for len(b) >= ts.PacketSize {
		pkt := b[:ts.PacketSize:ts.PacketSize]
		b = b[ts.PacketSize:]
		if pkt[0] != ts.SyncByte {
			p.stats.Dropped++
			continue
		}
		seq := p.buf.Seq()
		p.buf.Append(pkt, false)
		p.out = true
		p.stats.Emitted++
		if p.tap != nil {
			p.tap(pkt)
		}
		p.scan(pkt, seq)
	}
}

// scan follows the tables and the video's access units of packet pkt (at
// buffer position seq).
func (p *passThrough) scan(pkt []byte, seq int64) {
	pid := ts.PID(pkt)
	switch {
	case pid == ts.PIDPAT:
		if ts.PUSI(pkt) {
			p.pat = seq
		}
		if sec, ok := p.patSec.Write(pkt); ok {
			if _, pmtPID, ok := ts.ParsePAT(sec); ok && pmtPID != p.pmtPID {
				p.pmtPID = pmtPID
				p.pmtSec = ts.Section{}
			}
		}
		return
	case p.pmtPID != 0 && pid == p.pmtPID:
		sec, ok := p.pmtSec.Write(pkt)
		if !ok {
			return
		}
		m, ok := ts.ParsePMT(sec)
		if !ok {
			return
		}
		p.haveVideo = false
		for _, s := range m.Streams {
			if ts.IsVideo(s.Type) {
				p.videoPID, p.videoType, p.haveVideo = s.PID, s.Type, true
				break
			}
		}
		if p.pat >= 0 {
			p.good = p.pat
		}
		if !p.haveVideo && p.good >= 0 && p.now().Sub(p.lastAudioStart) >= time.Second {
			if p.mark(p.good) { // an audio-only program: a start point about every second
				p.lastAudioStart = p.now()
			}
		}
		return
	case !p.haveVideo || pid != p.videoPID:
		return
	}
	if ts.PUSI(pkt) {
		p.deciding = false
		if !ts.KnownKey(p.videoType) { // VC-1, AVS …: trust the random access indicator
			if ts.RAI(pkt) {
				p.mark(p.good)
			}
			return
		}
		p.keyAt = p.good
		p.es = append(p.es[:0], ts.PESData(pkt)...)
	} else if p.deciding {
		p.es = append(p.es, ts.Payload(pkt)...)
	} else {
		return
	}
	decided, key := ts.KeyStart(p.videoType, p.es)
	p.deciding = !decided && len(p.es) < 64<<10
	if decided && key {
		p.mark(p.keyAt)
	}
}

// mark makes packet seq a start point.
func (p *passThrough) mark(seq int64) bool {
	if seq < 0 || !p.buf.StartAt(seq) {
		return false
	}
	p.stats.Keyframes++
	return true
}

package main

import (
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// player is what a viewer's player would make of the MPEG-TS bytes it gets:
// the first byte, the first keyframe (the picture can start there), and,
// playing from that keyframe at real time after a jitter buffer, when it
// runs out of media (a stall). It also notes gaps in the data. The same model
// takes HLS segments, fed one after the other.
//
// With need set it is a player that starts only when it holds that much
// media (most players on TVs and phones want two to three seconds): playback
// begins when the media from the first keyframe on is that long, and the
// time until then is what the viewer waits after a channel change.
type player struct {
	jitter time.Duration
	need   time.Duration // media held before playback starts (0: at the first keyframe)
	gapMin time.Duration // data gaps this long are noted (0: none)
	edge   *atomic.Int64 // not nil: the newest media time is published here (a reader at the live edge)

	buf       []byte
	pmtPID    int
	videoPID  int
	videoType uint8
	pat, pmt  ts.Section

	firstByte, firstKey time.Time
	pendKey             []byte // the start of a video PES whose keyframe test needs more bytes
	pendDTS             int64

	started bool
	playing bool      // playback began (with need: the media was long enough)
	t0      time.Time // playback start (the first keyframe's arrival; with need: when it held enough)
	p0      int64     // media time at t0 (90 kHz, unwrapped)
	cur     int64     // media time of the newest frame, unwrapped
	maxT    int64     // the newest media time
	lastRaw int64
	stalled time.Duration

	stallN   int
	stallSum time.Duration
	stalls   [][2]int64
	lastData time.Time
	gaps     [][2]int64
	jumps    int
	bytes    int64
}

const (
	maxNoted = 100            // stalls and gaps kept per play
	jumpTick = 5 * ts.ClockHz // a timestamp step larger than this is a jump, not media time
	frameTck = ts.ClockHz / 25
)

func newPlayer(jitter, gapMin time.Duration) *player {
	return &player{jitter: jitter, gapMin: gapMin, pmtPID: -1, videoPID: -1}
}

// newConnection forgets a cut-off packet and the program tables (a new
// connection or segment may carry others); the timeline goes on.
func (p *player) newConnection() {
	p.buf = p.buf[:0]
	p.pat, p.pmt = ts.Section{}, ts.Section{}
	p.pendKey = nil
}

// feed takes bytes that arrived at now.
func (p *player) feed(b []byte, now time.Time) {
	if len(b) == 0 {
		return
	}
	if p.firstByte.IsZero() {
		p.firstByte = now
	}
	if p.gapMin > 0 && !p.lastData.IsZero() && now.Sub(p.lastData) >= p.gapMin && len(p.gaps) < maxNoted {
		p.gaps = append(p.gaps, [2]int64{p.lastData.UnixMilli(), now.UnixMilli()})
	}
	p.lastData = now
	p.bytes += int64(len(b))
	p.buf = append(p.buf, b...)
	i := 0
	for len(p.buf)-i >= ts.PacketSize {
		if p.buf[i] != ts.SyncByte {
			i++ // resync
			continue
		}
		p.packet(p.buf[i:i+ts.PacketSize], now)
		i += ts.PacketSize
	}
	p.buf = append(p.buf[:0], p.buf[i:]...)
}

func (p *player) packet(pkt []byte, now time.Time) {
	pid := int(ts.PID(pkt))
	switch {
	case pid == ts.PIDPAT:
		if sec, ok := p.pat.Write(pkt); ok {
			if _, pmt, ok := ts.ParsePAT(sec); ok {
				p.pmtPID = int(pmt)
			}
		}
	case pid == p.pmtPID:
		if sec, ok := p.pmt.Write(pkt); ok {
			if m, ok := ts.ParsePMT(sec); ok {
				for _, s := range m.Streams {
					if ts.IsVideo(s.Type) {
						p.videoPID, p.videoType = int(s.PID), s.Type
						break
					}
				}
			}
		}
	case pid == p.videoPID:
		if ts.PUSI(pkt) {
			_, dts, ok := ts.PESTimes(pkt)
			if !ok {
				return
			}
			if !p.started {
				p.pendKey, p.pendDTS = append([]byte(nil), ts.PESData(pkt)...), dts
				p.tryKey(now)
				return
			}
			p.frame(dts, now)
			return
		}
		if !p.started && p.pendKey != nil && ts.HasPayload(pkt) {
			p.pendKey = append(p.pendKey, ts.Payload(pkt)...)
			p.tryKey(now)
		}
	}
}

func (p *player) tryKey(now time.Time) {
	decided, key := ts.KeyStart(p.videoType, p.pendKey)
	if !decided && len(p.pendKey) < 4096 {
		return
	}
	dts := p.pendDTS
	p.pendKey = nil
	if !key {
		return
	}
	p.started, p.firstKey, p.t0 = true, now, now
	p.playing = p.need <= 0
	p.lastRaw, p.cur, p.p0, p.maxT = dts, dts, dts, dts
}

// frame takes a video access unit's DTS: when it extends the media, the
// player checks whether it had run out before it arrived.
func (p *player) frame(raw int64, now time.Time) {
	d := ts.Diff(raw, p.lastRaw)
	p.lastRaw = raw
	if d > jumpTick || d < -jumpTick { // a jump (new timeline): one frame of media
		p.jumps++
		d = frameTck
		if p.cur < p.maxT {
			p.cur = p.maxT
		}
	}
	p.cur += d
	if p.cur <= p.maxT {
		return // media the player has already (a reconnect replays the last GOP)
	}
	if p.playing {
		p.stallUntil(now)
	}
	p.maxT = p.cur
	if p.edge != nil {
		p.edge.Store(p.maxT)
	}
	if !p.playing && time.Duration(p.maxT-p.p0)*time.Second/ts.ClockHz >= p.need {
		p.playing, p.t0 = true, now
	}
}

// playEnd is when the media held so far runs out.
func (p *player) playEnd() time.Time {
	return p.t0.Add(p.jitter + p.stalled + time.Duration(p.maxT-p.p0)*time.Second/ts.ClockHz)
}

// stallUntil notes a stall from the end of the media held to now.
func (p *player) stallUntil(now time.Time) {
	end := p.playEnd()
	if !now.After(end) {
		return
	}
	s := now.Sub(end)
	p.stalled += s
	p.stallN++
	p.stallSum += s
	if len(p.stalls) < maxNoted {
		p.stalls = append(p.stalls, [2]int64{end.UnixMilli(), s.Milliseconds()})
	}
}

// finish ends the play at now: a stall in progress counts up to now.
func (p *player) finish(now time.Time) {
	if p.playing {
		p.stallUntil(now)
	}
}

// behind is how far the picture on the screen is behind media time edge at
// now (call it after finish); ok is false while nothing plays.
func (p *player) behind(edge int64, now time.Time) (time.Duration, bool) {
	if !p.playing {
		return 0, false
	}
	pos := p.maxT - int64(p.playEnd().Sub(now)*ts.ClockHz/time.Second)
	return time.Duration(edge-pos) * time.Second / ts.ClockHz, true
}

// watch is the time from the first keyframe to now.
func (p *player) watch(now time.Time) time.Duration {
	if !p.started {
		return 0
	}
	return now.Sub(p.firstKey)
}

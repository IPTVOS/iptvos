package card

import (
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// pace measures how far the variant is behind the channel, as its viewers'
// players feel it: not from packet to packet, but against the clock in the
// stream. A channel whose source sends a few seconds at once makes the variant
// late for most of them, which no player notices: it has to hold as much
// already. So the measure is the channel's own worst delay of the last
// seconds, and the variant is behind by what comes on top of that.
//
// The channel's pictures and the variant's have the same decoding times, the
// variant's DTS being set as far before the PTS as the channel's (Shape).
type pace struct {
	zero     time.Time
	dts0     int64         // ticks are counted from here
	worst    time.Duration // the channel's worst delay since turned
	before   time.Duration // and in the time before that
	turned   time.Time
	fed      int64     // the channel's newest picture
	fedAt    time.Time // and when it came
	out      int64     // the variant's newest picture
	outAt    time.Time // and when it came
	has      bool      // out is set
	goodFrom time.Time // since then the variant has been close behind the channel (zero: it is not)
	most     time.Duration
}

const (
	paceWindow = 5 * time.Second        // the channel's delay is the worst of one to two of these
	paceEnter  = 350 * time.Millisecond // a viewer is let in when the variant is at most this far behind
	paceSteady = 600 * time.Millisecond // and has been for this long
	// PaceLeave: a variant further behind ends. What a viewer misses in all,
	// where the card begins and by any fault of it, is no more than this: under half
	// a second with what the viewer's side takes to notice.
	PaceLeave = 450 * time.Millisecond
	// paceQuiet: the channel's own pauses are not the variant's. FFmpeg keeps the
	// last pictures until more come.
	paceQuiet = 100 * time.Millisecond
	// paceStill: a variant that made no picture for this long while the channel
	// went on by paceAhead stands still. Against the channel's worst delay
	// alone that would take longer where the channel's own is large.
	paceStill = 320 * time.Millisecond
	paceAhead = 280 * ts.ClockHz / 1000
)

// delay is when a picture was there, measured from its decoding time.
func (p *pace) delay(dts int64, at time.Time) time.Duration {
	return at.Sub(p.zero) - time.Duration(ts.Diff(dts, p.dts0))*time.Second/ts.ClockHz
}

// channel notes a picture of the channel.
func (p *pace) channel(dts int64, at time.Time) {
	if p.zero.IsZero() {
		p.zero, p.dts0, p.turned = at, dts, at
	}
	d := p.delay(dts, at)
	if at.Sub(p.turned) > paceWindow {
		p.before, p.worst, p.turned = p.worst, d, at
	}
	p.worst = max(p.worst, d)
	p.fed, p.fedAt = dts, at
}

// variant notes a picture of the variant; shown: viewers may see it.
func (p *pace) variant(dts int64, at time.Time, shown bool) {
	if p.zero.IsZero() {
		return
	}
	late := p.late(dts, at)
	p.out, p.outAt, p.has = dts, at, true
	switch {
	case late > paceEnter:
		p.goodFrom = time.Time{}
	case p.goodFrom.IsZero():
		p.goodFrom = at
	}
	if shown {
		p.most = max(p.most, late)
	}
}

// late is how much later than the channel's own pictures one with dts is at.
func (p *pace) late(dts int64, at time.Time) time.Duration {
	if p.zero.IsZero() {
		return 0
	}
	worst := p.worst
	if p.turned.Sub(p.zero) > 0 {
		worst = max(worst, p.before)
	}
	return max(0, p.delay(dts, at)-worst)
}

// behind is how late the next picture of the variant is at now.
func (p *pace) behind(now time.Time) time.Duration {
	if !p.has || ts.Diff(p.fed, p.out) <= 0 {
		return 0
	}
	if quiet := p.fedAt.Add(paceQuiet); now.After(quiet) {
		now = quiet
	}
	return p.late(p.out, now)
}

// still tells whether the variant stands still.
func (p *pace) still(now time.Time) bool {
	return p.has && ts.Diff(p.fed, p.out) > paceAhead && now.Sub(p.outAt) > paceStill
}

// gone tells whether the channel itself has had no picture for d.
func (p *pace) gone(now time.Time, d time.Duration) bool {
	return !p.fedAt.IsZero() && now.Sub(p.fedAt) > d
}

// ready tells whether the variant has been close behind the channel for a
// while: who waits for its next keyframe now waits for less than paceEnter.
func (p *pace) ready(now time.Time) bool {
	return !p.goodFrom.IsZero() && now.Sub(p.goodFrom) >= paceSteady && p.behind(now) <= paceEnter
}

package channel

import (
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// A source that goes on sending, but with a picture that stands still,
// without the sound it had or with damaged packets all the time (input.go)
// (Config.LeavePoor): neither a stall nor an error, so without this the
// viewers would stay on it. After Timing.PoorFor the
// next source is opened beside it, with a free provider connection only, and
// judged for a while (Timing.JudgeFor). It takes over when its own picture
// moves and its sound is there. When it is no better – the broadcast itself
// shows a still picture – nothing changes, and the sources are looked at
// again after Timing.PoorAgain. A main source that was left this way is
// judged in the same way before it takes over again.

// swap is the state of it in a session (run's goroutine).
type swap struct {
	since time.Time // the playing source is poor since
	next  time.Time // no other source is opened before
	off   int       // the source tried last, counted from the playing one

	judge  *qualityMeter // the source beside the playing one is judged by it; nil: none is, or it is taken as it is
	leaves bool          // it is there because the playing one is poor
	why    string        // what is wrong with the playing one
	prev   int           // the queue's batch with the start point before the newest
	last   int           // and with the newest
}

// poor says what is wrong with the playing source ("": nothing).
func (c *Channel) poor(now time.Time) string {
	q := c.q.quality(now)
	if c.q.lastAudio.Load() != 0 {
		c.heard = true
	}
	if why := poorOf(q, c.heard); why != "" {
		return why
	}
	if c.in.poor() && !c.guard().server() {
		return whyInput
	}
	return ""
}

// poorOf: silence is left alone (it may be meant), and so is a channel that
// never had sound.
func poorOf(q Quality, heard bool) string {
	switch {
	case q.Frozen:
		return "the picture stood still"
	case q.NoAudio && heard:
		return "the sound was gone"
	}
	return ""
}

// better is the verdict on a judged source; ok is false while it is open. A
// good one has shown a picture that moves (when the playing one has a picture
// at all) and its sound. That it moves can only be told once most frames of a
// window had a GOP before them to be compared with: a black picture looks
// like any other until then.
func (c *Channel) better(m *qualityMeter) (good, ok bool) {
	if m.windows == 0 {
		return false, false
	}
	now := time.Now()
	recent := func(at int64, gap time.Duration) bool { return at != 0 && now.UnixNano()-at < int64(gap) }
	if m.quality(now).Frozen || c.heard && !recent(m.lastAudio.Load(), AudioGap) {
		return false, true
	}
	if !c.q.hasVideo.Load() {
		return true, true
	}
	if !m.hasVideo.Load() || m.winFrames < minFrames || !recent(m.lastVideo.Load(), 3*time.Second) {
		return false, true
	}
	return true, float64(m.winCompared) >= 0.6*float64(m.winFrames)
}

// besidePoor is the next source to open beside a poor one (-1: every one was
// tried). One that was poor itself not long ago is left out: two poor sources
// never take turns.
func (c *Channel) besidePoor(s *swap) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.src)
	for s.off++; s.off < n; s.off++ {
		st := &c.src[(c.cur+s.off)%n]
		if now := time.Now(); !now.Before(st.breakerUntil) && (st.poorAt.IsZero() || now.Sub(st.poorAt) >= c.t.PoorAgain) {
			return (c.cur + s.off) % n
		}
	}
	return -1
}

// leavePoor: may the session leave a source that plays badly?
func (c *Channel) leavePoor() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.LeavePoor && !c.cfg.DirectSource && !c.cfg.DirectStream && len(c.src) > 1
}

// mainWasPoor: the main source was left because it played badly.
func (c *Channel) mainWasPoor() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.LeavePoor && !c.src[0].poorAt.IsZero()
}

// mainWasDamaged: … because its input was damaged.
func (c *Channel) mainWasDamaged() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.LeavePoor && !c.src[0].poorAt.IsZero() && c.src[0].poorInput
}

// leftPoor notes why source idx was left (c.mu held).
func (c *Channel) leftPoor(idx int, why string) {
	st := &c.src[idx]
	st.poorAt, st.poorInput, st.lastErr = time.Now(), why == whyInput, why
	c.lastFail, c.lastFailAt, c.lastFailIx = why, time.Now(), idx
	c.failures.Add(1)
	c.mem.failed(c.cfg.ID, c.cfg.Sources[idx], why, time.Now())
	c.mem.poor(c.cfg.ID, c.cfg.Sources[idx])
}

// plays forgets that the playing source was poor once it has played well for
// a window.
func (c *Channel) plays() {
	if c.q.windows == 0 {
		return
	}
	c.mu.Lock()
	c.src[c.cur].poorAt, c.src[c.cur].poorInput = time.Time{}, false
	c.mu.Unlock()
}

// trim keeps of a judged source's queue what begins at the start point before
// the newest: that is enough to take over with.
func (s *swap) trim(q [][]byte, bytes int) ([][]byte, int) {
	s.prev, s.last = s.last, len(q)-1
	for range s.prev {
		bytes -= len(q[0])
		source.PutBatch(q[0])
		q = q[1:]
	}
	s.last -= s.prev
	s.prev = 0
	return q, bytes
}

// judgeEnd ends the trial of a source beside a poor one that did not take
// over.
func (c *Channel) judgeEnd(s *swap, err error) {
	if errors.Is(err, ErrNoConnection) {
		c.log.Info("the playing source is poor, and no provider connection is free for another one beside it", "why", s.why)
	} else {
		c.log.Info("the playing source is poor, and another one is no better: staying", "why", s.why, "err", err)
	}
}

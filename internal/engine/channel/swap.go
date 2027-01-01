package channel

import (
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// A source that goes on sending, but with a picture that stands still or
// without the sound it had (Config.LeavePoor): neither a stall nor an error,
// so without this the viewers would stay on it. After Timing.PoorFor the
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
	return poorOf(q, c.heard)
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

// better is the verdict on a judged source; ok is false while it is open.
func (c *Channel) better(m *qualityMeter) (good, ok bool) {
	if m.windows == 0 {
		return false, false
	}
	now := time.Now()
	sound := !c.heard || m.lastAudio.Load() != 0 && now.UnixNano()-m.lastAudio.Load() < int64(AudioGap)
	return !m.quality(now).Frozen && sound, true
}

// besidePoor is the next source to open beside a poor one (-1: every one was
// tried).
func (c *Channel) besidePoor(s *swap) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(c.src)
	for s.off++; s.off < n; s.off++ {
		if i := (c.cur + s.off) % n; !time.Now().Before(c.src[i].breakerUntil) {
			return i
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
	return c.cfg.LeavePoor && c.src[0].poor
}

// leftPoor notes why source idx was left (c.mu held).
func (c *Channel) leftPoor(idx int, why string) {
	st := &c.src[idx]
	st.poor, st.lastErr = true, why
	c.lastFail, c.lastFailAt, c.lastFailIx = why, time.Now(), idx
	c.failures.Add(1)
	c.mem.failed(c.cfg.ID, c.cfg.Sources[idx], why, time.Now())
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
	s.leaves, s.judge = false, nil
}

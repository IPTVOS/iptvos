package channel

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// A start with a main source that is slow or silent: the first backup is
// opened beside it, and who has a picture first plays (Config.Race). It
// needs a provider connection of its own, a free one (Returning); without,
// the channel starts as before: one source after the other.

// ErrLostRace is the cause a session's context ends with when the other
// source of a race plays: its provider connection is not needed any more.
var ErrLostRace = errors.New("another source plays")

type racingKey struct{}
type startingKey struct{}

// Starting tells a Runner whose session is Racing that the main source is
// connecting right now, so that it has its provider connection first. Not set
// for a source opened beside one that plays badly (swap.go).
func Starting(ctx context.Context) bool { return ctx.Value(startingKey{}) != nil }

// Racing tells a Runner that the session is the backup beside a main source
// that is slow to start (Returning is true as well).
func Racing(ctx context.Context) bool {
	_, ok := ctx.Value(racingKey{}).(*atomic.Bool)
	return ok
}

// RaceLost tells a Runner whose session ended that it does not play in the
// end: the other source of the race does, or it brought nothing. Its
// provider connection is free at once then.
func RaceLost(ctx context.Context) bool {
	won, ok := ctx.Value(racingKey{}).(*atomic.Bool)
	return ok && !won.Load() || errors.Is(context.Cause(ctx), ErrLostRace)
}

// race is the state of a session's race.
type race struct {
	on   bool             // one may begin in this session
	late bool             // the main source sends data, but no picture yet
	idx  int              // the backup beside the main source; 0: none runs
	won  <-chan time.Time // the backup has its picture, the main source sends data
}

func (r *race) running() bool { return r.idx != 0 }

// end: no race (any more) in this session.
func (r *race) end() { *r = race{} }

// races tells whether a session that begins now may have a race. Not with a
// conversion: its pictures come later than a race waits for.
func (c *Channel) races() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.Race && c.cfg.Transcode == "" && !c.cfg.DirectSource && !c.cfg.DirectStream && c.cur == 0 && len(c.src) > 1
}

// backupReady: the main source is being read, and the first backup may be.
func (c *Channel) backupReady() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur == 0 && len(c.src) > 1 && !time.Now().Before(c.src[1].breakerUntil)
}

// slowStart notes that the main source src was slower than the backup: the
// next start begins with the backup (Failures).
func (c *Channel) slowStart(src source.Spec) {
	c.primaryFailed(src, "no picture before the backup's")
}

// startFailed notes the failure of the main source during a race.
func (c *Channel) startFailed(err error) {
	c.failures.Add(1)
	if source.KindOf(err) == source.KindStall {
		c.stalls.Add(1)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	st := &c.src[0]
	st.lastErr = err.Error()
	c.lastFail, c.lastFailAt, c.lastFailIx = st.lastErr, time.Now(), 0
	if source.KindOf(err) == source.KindDead {
		c.openBreaker(0)
	}
	if !errors.Is(err, ErrBusy) {
		c.mem.failed(c.cfg.ID, c.cfg.Sources[0], st.lastErr, time.Now())
	}
}

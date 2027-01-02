package channel

import (
	"math/rand/v2"
	"time"
)

// A held channel (recorded, kept running) has to come back by itself, for
// ever, whatever its sources do. Hundreds of them may hang on one provider,
// so while nobody watches they ask one that refuses ever more rarely, and not
// at the same moment. With a viewer the pace is that of every channel.

// longRefusal: after this many RecorderRetry without a source that plays (10
// min) the rounds are up to twice as far apart.
const longRefusal = 20

// onlyHeld: the channel is held and nobody watches it.
func (c *Channel) onlyHeld() bool { return c.holds.Load() > 0 && c.viewers.Load() == 0 }

// heldPause is the n-th pause after a round of sources that brought nothing:
// Backoff x1, 2, 5, 10, 20, 30, at most RecorderRetry.
func (c *Channel) heldPause(n int) time.Duration {
	steps := [...]time.Duration{1, 2, 5, 10, 20, 30}
	return min(steps[min(n, len(steps)-1)]*c.t.Backoff, max(c.t.RecorderRetry, c.t.Backoff))
}

// spread is d, for a held channel up to a fifth longer.
func (c *Channel) spread(d time.Duration) time.Duration {
	if c.holds.Load() == 0 {
		return d
	}
	return d + rand.N(d/5+1)
}

// rest is how long a held channel whose sources last played at played lets
// them rest between two rounds.
func (c *Channel) rest(played time.Time) time.Duration {
	d := c.t.RecorderRetry
	if c.onlyHeld() && time.Since(played) >= longRefusal*d {
		return 2*d - rand.N(2*d/5+1)
	}
	return c.spread(d)
}

// closeBreakers gives every source that rests one more try. A round under way
// goes on with the next source, or one further down that plays would never be
// reached; when all of them rest, the first one is next.
func (c *Channel) closeBreakers() {
	c.mu.Lock()
	defer c.mu.Unlock()
	now, all := time.Now(), true
	for j := range c.src {
		if st := &c.src[j]; now.Before(st.breakerUntil) {
			st.breakerUntil, st.trial = time.Time{}, true
		} else {
			all = false
		}
	}
	if all {
		c.cur = 0
	}
}

// roundOver: after source idx the next one begins a new round, and not all
// of them rest (their rest is the pause then) (c.mu held).
func (c *Channel) roundOver(idx, next int) bool {
	now, closed := time.Now(), false
	for j := range c.src {
		if now.Before(c.src[j].breakerUntil) {
			continue
		}
		if next > idx && j >= next {
			return false
		}
		closed = true
	}
	return closed
}

// allRest: every source's breaker is open (c.mu held).
func (c *Channel) allRest() bool {
	now := time.Now()
	for j := range c.src {
		if !now.Before(c.src[j].breakerUntil) {
			return false
		}
	}
	return true
}

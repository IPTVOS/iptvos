package source

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// maxQuiet is the longest silence a source that sends in bursts may have.
const maxQuiet = 20 * time.Second

// quiet is how long a source may send nothing: the channel's stall time and
// what it sent ahead of real time with its last data, with a quarter on top
// (segments do not come to the second).
func quiet(stall, burst time.Duration) time.Duration {
	if burst <= 0 {
		return stall
	}
	return max(stall, min(stall+burst+burst/4, maxQuiet))
}

// governor slows a source that keeps sending much faster than real time (a
// file in a loop, a broken restream) down to real time: else every viewer of
// the channel gets it at that speed. A head start is no such thing: once it
// is over the source sends no more than real time, and nothing is held.
type governor struct {
	on     bool
	anchor time.Duration
}

const fastAhead = 30 * time.Second // content ahead of real time within 5 s that makes a source too fast

// hold is how long to wait before the next read.
func (g *governor) hold(l *ts.Lead) time.Duration {
	if !g.on {
		if l.Since(5) < fastAhead && l.Since(20) < 2*fastAhead {
			return 0
		}
		g.on, g.anchor = true, l.Ahead()
	}
	return max(0, l.Ahead()-g.anchor)
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

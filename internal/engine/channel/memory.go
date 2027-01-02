package channel

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// ErrBusy is a Runner's refusal that says nothing about the source itself
// (the provider has no free connection, Main did not answer): the source is
// tried again at the channel's next start.
var ErrBusy = errors.New("source not read")

// Failures remembers, across the runs of channels, the sources that brought
// nothing. A channel stops when nobody watches; without this its next viewer
// waits for the same dead source again before the backup plays. The running
// channel tries the primary again beside the backup as always, so one that
// works again is back after Timing.Remember at the latest.
type Failures struct {
	mu sync.Mutex
	m  map[string][]failedSource // by channel id
}

type failedSource struct {
	spec source.Spec
	why  string
	at   time.Time
	poor bool // its picture stood still or its sound was gone (swap.go)
}

// Start begins a channel like the package's Start, with what f knows.
func (f *Failures) Start(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger) *Channel {
	return start(ctx, cfg, t, rd, log, nil, nil, f)
}

// StartAt begins a channel that goes on after an update of the agent: tl is
// its output's timeline in the process before (timestamps, continuity
// counters and the PMT version go on), from what it left of its source
// (HandOver); nil: nothing.
func (f *Failures) StartAt(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger, tl *norm.Timeline, from *Carried) *Channel {
	return start(ctx, cfg, t, rd, log, tl, from, f)
}

func (f *Failures) failed(id string, spec source.Spec, why string, at time.Time) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.m == nil {
		f.m = map[string][]failedSource{}
	}
	poor := slices.ContainsFunc(f.m[id], func(x failedSource) bool { return x.poor && sameSpec(x.spec, spec) })
	f.m[id] = append(f.without(id, spec), failedSource{spec: spec, why: why, at: at, poor: poor})
}

// poor marks a failure of the source as one of its picture or sound: it is
// judged before it plays again.
func (f *Failures) poor(id string, spec source.Spec) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.m[id] {
		if sameSpec(f.m[id][i].spec, spec) {
			f.m[id][i].poor = true
		}
	}
}

// works forgets a failure of the source: it plays.
func (f *Failures) works(id string, spec source.Spec) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.m[id]) == 0 {
		return
	}
	if f.m[id] = f.without(id, spec); len(f.m[id]) == 0 {
		delete(f.m, id)
	}
}

// without is the channel's list less spec; f.mu is held.
func (f *Failures) without(id string, spec source.Spec) []failedSource {
	var out []failedSource
	for _, x := range f.m[id] {
		if !sameSpec(x.spec, spec) {
			out = append(out, x)
		}
	}
	return out
}

// Forget drops what is known about the channel's sources (the operator starts
// it by hand: every source counts).
func (f *Failures) Forget(id string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	delete(f.m, id)
	f.mu.Unlock()
}

// Keep drops the channels has does not know any more.
func (f *Failures) Keep(has func(id string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id := range f.m {
		if !has(id) {
			delete(f.m, id)
		}
	}
}

// recall passes over the sources that failed just before the channel was
// started: it begins with the first one that did not. When all did, with the
// primary as always. The primary is due again Timing.Remember after its
// failure.
func (c *Channel) recall() {
	if c.mem == nil || len(c.cfg.Sources) < 2 {
		return
	}
	c.mem.mu.Lock()
	known := append([]failedSource(nil), c.mem.m[c.cfg.ID]...)
	c.mem.mu.Unlock()
	now, first := time.Now(), -1
	for i, spec := range c.cfg.Sources {
		bad := false
		for _, x := range known {
			// other headers or another proxy may be the repair: tried anew
			if now.Sub(x.at) < c.t.Remember && sameSpec(x.spec, spec) {
				bad = true
				c.src[i].lastErr = x.why
				if x.poor {
					c.src[i].poorAt = x.at
				}
				if i == 0 {
					c.primaryAt = x.at.Add(c.t.Remember)
				}
			}
		}
		if !bad && first < 0 {
			first = i
		}
	}
	if first <= 0 {
		c.primaryAt = time.Time{}
		return
	}
	c.cur = first
	c.log.Info("primary source failed just before: starting with a backup", "source", first)
}

func sameSpec(x, y source.Spec) bool { return reflect.DeepEqual(x, y) }

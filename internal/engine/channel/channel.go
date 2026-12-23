// Package channel runs one live channel: it reads the channel's sources in
// priority order, normalizes them into one continuous output and keeps the
// output in a buffer for the viewers.
//
// Source rules (2.0 plan, 3.2):
//   - 404/410: the source is dead; its breaker opens and the next one is used
//   - other failures (5xx, network, stall, an ended body): the same source is
//     tried once more at once, then the next one; FailStreak failures in a row
//     (without a session of MinPlay in between) that span at least
//     BreakerAfter open the breaker: a short outage never does
//   - when every breaker is open and viewers are attached, the soonest source
//     is tried every ViewerRetry instead of waiting out the breaker
//   - breaker: BreakerFirst the first time, BreakerNext after that
//   - while a lower source plays, the primary source is tried every
//     PrimaryRetry in the background; the switch back happens at its first
//     keyframe. Meanwhile the playing source keeps playing; without a
//     keyframe in PrimaryKeyWait the attempt is given up (the plan's "force
//     the switch after 2 s" applies to a source that failed: then the next
//     one starts at once)
//   - the channel stops IdleStop after its last viewer, never with a viewer
package channel

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// Config is one channel.
type Config struct {
	ID         string        `json:"id"`
	Num        uint64        `json:"num,omitempty"` // Main's numeric channel id (tokens name channels by it)
	Sources    []source.Spec `json:"sources"`
	AllStreams bool          `json:"all_streams,omitempty"`
	// Providers names the panel's provider of each source, in the order of
	// Sources (0 or missing: none). The agent counts the source connections
	// against them (LB mode, #114); the channel itself does not use them.
	Providers []int64 `json:"providers,omitempty"`
	// Pools tells, in the order of Sources, which sources take their
	// provider connection from Main's account pool (LB mode, #119): the
	// agent asks Main for a slot and opens the URL Main gives.
	Pools []bool `json:"pools,omitempty"`
	// Fingerprint: every viewer's output carries its line's invisible mark
	// (LB mode, #108; the agent's business, not the channel's).
	Fingerprint bool `json:"fingerprint,omitempty"`

	record.Settings // recording, catch-up and Minute Delay (phase 5)
	Options         // the settings of plan §8 (#102, options.go)
}

// Timing holds the channel's rules; zero fields take the plan's defaults.
type Timing struct {
	IdleStop       time.Duration // 60 s
	StallWarm      time.Duration // 1.5 s, with viewers
	StallNormal    time.Duration // 2.5 s
	BreakerFirst   time.Duration // 30 min
	BreakerNext    time.Duration // 60 min
	PrimaryRetry   time.Duration // 5 min
	PrimaryKeyWait time.Duration // 15 s: how long a returning primary may take to its first keyframe
	Window         time.Duration // 1 s, buffer.New
	MaxBufferBytes int           // 32 MB
	FailStreak     int           // 3
	MinPlay        time.Duration // 10 s: a session this long counts as a success
	BreakerAfter   time.Duration // 2 min: transient failures open the breaker only after failing this long
	ViewerRetry    time.Duration // 30 s: with viewers attached and every breaker open, the soonest source is tried this often
	Backoff        time.Duration // 1 s: pause after a round of sources without data (×1, 2, 5, 10)
	FPSWindow      time.Duration // 10 s: the window of the FPS drop detector (Options.FPSRestart)
}

func (t Timing) withDefaults() Timing {
	d := func(v *time.Duration, def time.Duration) {
		if *v <= 0 {
			*v = def
		}
	}
	d(&t.IdleStop, 60*time.Second)
	d(&t.StallWarm, 1500*time.Millisecond)
	d(&t.StallNormal, 2500*time.Millisecond)
	d(&t.BreakerFirst, 30*time.Minute)
	d(&t.BreakerNext, 60*time.Minute)
	d(&t.PrimaryRetry, 5*time.Minute)
	d(&t.PrimaryKeyWait, 15*time.Second)
	d(&t.Window, time.Second)
	d(&t.MinPlay, 10*time.Second)
	d(&t.BreakerAfter, 2*time.Minute)
	d(&t.ViewerRetry, 30*time.Second)
	d(&t.Backoff, time.Second)
	d(&t.FPSWindow, 10*time.Second)
	if t.MaxBufferBytes <= 0 {
		t.MaxBufferBytes = 32 << 20
	}
	if t.FailStreak <= 0 {
		t.FailStreak = 3
	}
	return t
}

// Errors of Attach.
var (
	ErrNotReady = errors.New("channel: no keyframe yet")
	ErrStopped  = errors.New("channel: stopped")
)

type sourceState struct {
	fails        int
	streakStart  time.Time // first failure of the current streak
	retried      bool
	breakerUntil time.Time
	breakerOpens int
	lastErr      string
}

// Status is a snapshot of a channel.
type Status struct {
	ID           string
	Running      bool
	Viewers      int
	ActiveSource int // -1 while no source plays
	Since        time.Time
	BufferBytes  int
	BytesIn      uint64
	Switches     uint64 // changes of the playing source
	Failures     uint64
	Stalls       uint64
	Joints       uint64
	Dropped      uint64
	Keyframes    uint64
	PMTVersion   uint8
	SourceErrors []string
	BreakerOpen  []bool
	LastFailure  string    // the most recent source failure
	LastFailedAt time.Time // when it happened
	FailedSource int       // the source of LastFailure (0 the primary)
	Quarantined  bool      // its TLS sources run in a worker process of their own
}

// Channel is one running channel.
type Channel struct {
	cfg  Config // as it runs (Direct Source: the first source only)
	orig Config // as it was given (Config)
	t    Timing
	rd   Runner
	log  *slog.Logger

	buf   *buffer.Buffer
	shape shaper        // the normalizer, or Direct Source's pass-through (direct.go)
	fps   *fpsMeter     // Options.FPSRestart (fps.go); nil: off
	q     *qualityMeter // frozen picture, no audio, loops (quality.go)

	viewers  atomic.Int32
	holds    atomic.Int32 // recorders: keep the channel running, not viewers
	halted   atomic.Bool  // stopped by Halt: the buffer stays open
	lastLeft atomic.Int64
	bytesIn  atomic.Uint64
	switches atomic.Uint64
	failures atomic.Uint64
	stalls   atomic.Uint64
	active   atomic.Int32

	mu         sync.Mutex
	src        []sourceState
	nstats     norm.Stats
	started    time.Time
	lastFail   string
	lastFailAt time.Time
	lastFailIx int

	restart chan struct{} // Restart: the sources are read again

	cancel context.CancelFunc
	done   chan struct{}
}

// Runner reads one source session (source.Reader.Run's contract). A
// *source.Reader reads in the agent's process; the worker pool's runner
// sends TLS sources to worker processes.
type Runner interface {
	Run(ctx context.Context, spec source.Spec, stall func() time.Duration, sink func([]byte)) error
}

// Start begins a channel.
func Start(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger) *Channel {
	return start(ctx, cfg, t, rd, log, nil)
}

func start(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger, tl *norm.Timeline) *Channel {
	t = t.withDefaults()
	if log == nil {
		log = slog.Default()
	}
	orig := cfg
	if cfg.DirectSource && len(cfg.Sources) > 1 { // Direct Source: the first source only, no backups
		cfg.Sources = cfg.Sources[:1]
	}
	c := &Channel{cfg: cfg, orig: orig, t: t, rd: rd, log: log.With("channel", cfg.ID),
		buf: buffer.New(t.Window, t.MaxBufferBytes), src: make([]sourceState, len(cfg.Sources)),
		done: make(chan struct{}), started: time.Now(), restart: make(chan struct{}, 1)}
	c.q = newQualityMeter(cfg.DirectSource)
	tap := c.q.packet
	if cfg.FPSRestart {
		c.fps = &fpsMeter{}
		tap = func(p []byte) {
			c.q.packet(p)
			c.fps.packet(p, time.Now())
		}
	}
	if cfg.DirectSource {
		c.shape = newPassThrough(c.buf, tap)
	} else {
		var joints uint64
		var n *norm.Normalizer
		n = norm.New(norm.Options{AllStreams: cfg.AllStreams}, func(pkt []byte, start bool) {
			// a start point that joined a new session (or a clock jump) is
			// marked in the buffer: HLS puts a discontinuity there
			if start {
				if j := n.Stats().Joints; j != joints {
					joints = j
					c.buf.MarkJoint()
				}
			}
			tap(pkt)
			c.buf.Append(pkt, start)
		})
		if tl != nil {
			n.Continue(*tl)
		}
		c.shape = n
	}
	c.active.Store(-1)
	c.lastLeft.Store(time.Now().UnixNano())
	ctx, c.cancel = context.WithCancel(ctx)
	go c.run(ctx)
	return c
}

// Stop ends the channel and waits for it.
func (c *Channel) Stop() {
	c.cancel()
	<-c.done
}

// Config is the channel's config as it was started (the agent compares it
// with a newer one).
func (c *Channel) Config() Config { return c.orig }

// Done is closed when the channel has stopped (by Stop or idle).
func (c *Channel) Done() <-chan struct{} { return c.done }

// BufferBytes is the memory of the channel's buffer.
func (c *Channel) BufferBytes() int { return c.buf.Bytes() }

// Attach adds a viewer. It waits up to wait for the first start point.
// release must be called when the viewer leaves.
func (c *Channel) Attach(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error) {
	c.viewers.Add(1)
	release := sync.OnceFunc(func() {
		if c.viewers.Add(-1) == 0 {
			c.lastLeft.Store(time.Now().UnixNano())
		}
	})
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if r, ok := c.buf.NewReader(); ok {
			return r, release, nil
		}
		select {
		case <-c.buf.Wait():
		case <-timer.C:
			release()
			return nil, nil, ErrNotReady
		case <-c.done:
			release()
			return nil, nil, ErrStopped
		case <-ctx.Done():
			release()
			return nil, nil, ctx.Err()
		}
	}
}

// Status returns a snapshot.
func (c *Channel) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Status{
		ID: c.cfg.ID, Viewers: int(c.viewers.Load()), ActiveSource: int(c.active.Load()),
		Since: c.started, BufferBytes: c.buf.Bytes(), BytesIn: c.bytesIn.Load(),
		Switches: c.switches.Load(), Failures: c.failures.Load(), Stalls: c.stalls.Load(),
		Joints: c.nstats.Joints, Dropped: c.nstats.Dropped, Keyframes: c.nstats.Keyframes, PMTVersion: c.nstats.PMTVersion,
	}
	select {
	case <-c.done:
	default:
		s.Running = true
	}
	if q, ok := c.rd.(interface{ Quarantined() bool }); ok {
		s.Quarantined = q.Quarantined()
	}
	now := time.Now()
	for _, st := range c.src {
		s.SourceErrors = append(s.SourceErrors, st.lastErr)
		s.LastFailure, s.LastFailedAt, s.FailedSource = c.lastFail, c.lastFailAt, c.lastFailIx
		s.BreakerOpen = append(s.BreakerOpen, now.Before(st.breakerUntil))
	}
	return s
}

func (c *Channel) stallTime() time.Duration {
	if c.viewers.Load() > 0 {
		return c.t.StallWarm
	}
	return c.t.StallNormal
}

func (c *Channel) idle() bool {
	return c.viewers.Load() == 0 && c.holds.Load() == 0 && time.Since(time.Unix(0, c.lastLeft.Load())) >= c.t.IdleStop
}

// pick returns the first source from i on (wrapping) whose breaker is
// closed, or -1, the time the first breaker closes and that source.
func (c *Channel) pick(i int) (int, time.Time, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var soonest time.Time
	first := -1
	for k := 0; k < len(c.src); k++ {
		j := (i + k) % len(c.src)
		if !now.Before(c.src[j].breakerUntil) {
			return j, time.Time{}, j
		}
		if soonest.IsZero() || c.src[j].breakerUntil.Before(soonest) {
			soonest, first = c.src[j].breakerUntil, j
		}
	}
	return -1, soonest, first
}

func (c *Channel) openBreaker(i int) {
	st := &c.src[i]
	d := c.t.BreakerFirst
	if st.breakerOpens > 0 {
		d = c.t.BreakerNext
	}
	st.breakerUntil = time.Now().Add(d)
	st.breakerOpens++
	st.fails, st.retried = 0, false
	c.log.Warn("source breaker open", "source", i, "for", d)
}

func (c *Channel) run(ctx context.Context) {
	defer close(c.done)
	defer func() {
		if !c.halted.Load() { // Halt leaves the buffer for its readers to finish (carry.go)
			c.buf.Close()
		}
	}()
	if len(c.cfg.Sources) == 0 {
		return
	}
	idx := 0
	quick := 0 // failed sessions in a row without data
	backoff := []time.Duration{c.t.Backoff, 2 * c.t.Backoff, 5 * c.t.Backoff, 10 * c.t.Backoff}
	for ctx.Err() == nil {
		j, until, first := c.pick(idx)
		if j < 0 {
			// every breaker is open. Without viewers the channel waits (and
			// stops when idle); with viewers waiting, the soonest source is
			// tried again every ViewerRetry: a short outage must not cost
			// them the whole breaker time
			// the wait goes in steps, so a viewer who arrives during a long
			// breaker wait gets a retry within one step
			d, probe := time.Until(until), false
			if d > c.t.ViewerRetry {
				d, probe = c.t.ViewerRetry, true
			}
			ok, again := c.sleep(ctx, d)
			if !ok {
				return
			}
			if again {
				idx, quick = 0, 0
				continue
			}
			if probe && c.viewers.Load() > 0 {
				c.mu.Lock()
				c.src[first].breakerUntil = time.Time{} // half-open: one more try
				c.mu.Unlock()
				idx = first
			}
			continue
		}
		idx = j
		res := c.session(ctx, idx)
		if res.stop {
			return
		}
		if res.restart {
			c.reopen()
			idx, quick = 0, 0
			continue
		}
		idx = res.idx
		kind := source.KindOf(res.err)
		if kind == source.KindStopped {
			return
		}
		c.failures.Add(1)
		if kind == source.KindStall {
			c.stalls.Add(1)
		}
		c.mu.Lock()
		st := &c.src[idx]
		st.lastErr = res.err.Error()
		c.lastFail, c.lastFailAt, c.lastFailIx = st.lastErr, time.Now(), idx
		if res.played >= c.t.MinPlay && !res.fpsDrop {
			st.fails, st.retried, st.breakerOpens = 0, false, 0
			quick = 0
		}
		next := idx
		switch {
		case kind == source.KindDead:
			c.openBreaker(idx)
			next = idx + 1
		default:
			if st.fails == 0 {
				st.streakStart = time.Now()
			}
			st.fails++
			switch {
			case st.fails >= c.t.FailStreak && time.Since(st.streakStart) >= c.t.BreakerAfter:
				c.openBreaker(idx)
				next = idx + 1
			case !st.retried:
				st.retried = true // the same source once more, at once
			default:
				st.retried = false
				next = idx + 1
			}
		}
		c.mu.Unlock()
		c.log.Info("source ended", "source", idx, "err", res.err, "played", res.played.Round(time.Millisecond))
		next %= len(c.cfg.Sources)
		if next != idx {
			c.switches.Add(1)
		}
		idx = next
		if res.played < time.Second {
			quick++
			if quick >= len(c.cfg.Sources)+1 { // a whole round without data: slow down
				ok, again := c.sleep(ctx, backoff[min(quick-len(c.cfg.Sources)-1, len(backoff)-1)])
				if !ok {
					return
				}
				if again {
					idx, quick = 0, 0
				}
			}
		}
	}
}

// sleep waits d, ending early (false) when the channel stops or goes idle;
// again: Restart ended the wait (the breakers are closed again).
func (c *Channel) sleep(ctx context.Context, d time.Duration) (ok, again bool) {
	t := time.NewTimer(d)
	defer t.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, false
		case <-t.C:
			return true, false
		case <-c.restart:
			c.reopen()
			return true, true
		case <-tick.C:
			if c.idle() {
				return false, false
			}
		}
	}
}

// Restart has the channel read its sources again, the primary first with
// every breaker closed (Main's restart, #82). The session that plays ends
// without counting as a failure; the next one joins the output like a
// reconnect, so the viewers stay. A channel that stopped ignores it.
func (c *Channel) Restart() {
	select {
	case c.restart <- struct{}{}:
	default: // one is pending
	}
}

// reopen closes every breaker and forgets the failure streaks.
func (c *Channel) reopen() {
	c.mu.Lock()
	for i := range c.src {
		st := &c.src[i]
		st.breakerUntil, st.fails, st.retried = time.Time{}, 0, false
	}
	c.mu.Unlock()
	c.log.Info("sources read again (restart)")
}

type sess struct {
	idx    int
	ev     chan []byte
	done   chan error
	cancel context.CancelFunc
	start  time.Time
	ended  bool // done was received
}

// finish records that done was received and releases the session's context.
func (s *sess) finish() {
	s.ended = true
	s.cancel()
}

func (c *Channel) open(ctx context.Context, idx int) *sess {
	sctx, cancel := context.WithCancel(ctx)
	s := &sess{idx: idx, ev: make(chan []byte, 64), done: make(chan error, 1), cancel: cancel, start: time.Now()}
	go func() {
		err := c.rd.Run(sctx, c.cfg.SourceSpec(idx), c.stallTime, func(b []byte) {
			select {
			case s.ev <- b:
			case <-sctx.Done():
				source.PutBatch(b)
			}
		})
		s.done <- err
	}()
	return s
}

// abandon stops a session and frees its queued batches; when its reader
// has not ended yet, that happens in the background.
func (s *sess) abandon() {
	s.cancel()
	free := func() {
		for {
			select {
			case b := <-s.ev:
				source.PutBatch(b)
			default:
				return
			}
		}
	}
	if s.ended {
		free()
		return
	}
	go func() {
		for {
			select {
			case b := <-s.ev:
				source.PutBatch(b)
			case <-s.done:
				free()
				return
			}
		}
	}()
}

type result struct {
	idx     int // the source that played last
	err     error
	played  time.Duration
	stop    bool
	restart bool // Restart ended it
	fpsDrop bool // the FPS detector ended it: no success, however long it played
}

func (c *Channel) write(b []byte) {
	if len(b) == 0 { // a new stream inside the session (the next playout file): joined like a new session
		c.shape.NewSession()
		c.q.joint()
		source.PutBatch(b)
		return
	}
	c.bytesIn.Add(uint64(len(b)))
	c.shape.Write(b)
	source.PutBatch(b)
}

func (c *Channel) flush() {
	c.buf.Flush()
	c.mu.Lock()
	c.nstats = c.shape.Stats()
	jumps := c.nstats.Jumps
	c.mu.Unlock()
	c.q.jumped(jumps)
}

// Quality is the channel's quality as its output shows it now (#131).
func (c *Channel) Quality() Quality { return c.q.quality(time.Now()) }

// drain writes what a session has queued.
func (c *Channel) drain(s *sess) {
	for {
		select {
		case b := <-s.ev:
			c.write(b)
		default:
			return
		}
	}
}

// session plays source idx until it fails or the channel stops or goes
// idle. While a lower source plays, the primary is tried in the background
// and takes over at its first keyframe (given up after PrimaryKeyWait).
func (c *Channel) session(ctx context.Context, idx int) result {
	act := c.open(ctx, idx)
	c.shape.NewSession()
	c.q.restart()
	if c.fps != nil {
		c.fps.restart()
	}
	defer c.active.Store(-1) // it plays from its first data on: a source that fails before never counted as playing
	var firstData time.Time

	var cand *sess
	var candQ [][]byte
	var candBytes int
	var candKey bool
	var candScan *norm.Normalizer
	var switchAt <-chan time.Time
	dropCand := func() {
		if cand != nil {
			cand.abandon()
		}
		for _, b := range candQ {
			source.PutBatch(b)
		}
		cand, candQ, candBytes, candKey, switchAt = nil, nil, 0, false, nil
	}
	defer dropCand()

	retry := time.NewTicker(c.t.PrimaryRetry)
	defer retry.Stop()
	idleTick := time.NewTicker(time.Second)
	defer idleTick.Stop()

	takeOver := func() {
		act.abandon()
		c.shape.NewSession()
		c.q.restart()
		if c.fps != nil {
			c.fps.restart()
		}
		for _, b := range candQ {
			c.write(b)
		}
		c.flush()
		c.switches.Add(1)
		c.log.Info("primary source back", "from", idx)
		act, idx = cand, cand.idx
		firstData = time.Time{}
		if len(candQ) > 0 { // it sent data; without, it plays from its first (the act.ev case)
			firstData = cand.start
			c.active.Store(int32(idx))
		} else {
			c.active.Store(-1)
		}
		c.mu.Lock()
		c.src[idx].fails, c.src[idx].retried = 0, false
		c.mu.Unlock()
		cand, candQ, candBytes, candKey, switchAt = nil, nil, 0, false, nil
	}

	for {
		var candEv <-chan []byte
		var candDone <-chan error
		if cand != nil {
			candEv, candDone = cand.ev, cand.done
		}
		select {
		case <-ctx.Done():
			act.abandon()
			return result{idx: idx, stop: true}
		case <-c.restart:
			act.abandon()
			c.flush()
			return result{idx: idx, restart: true}
		case b := <-act.ev:
			if firstData.IsZero() {
				firstData = time.Now()
				c.active.Store(int32(idx))
			}
			c.write(b)
			c.drain(act)
			c.flush()
		case err := <-act.done:
			act.finish()
			c.drain(act)
			c.flush()
			if cand != nil { // the primary is already connecting: let it take over now
				c.log.Info("source ended while the primary was coming back", "source", idx, "err", err)
				takeOver()
				continue
			}
			var played time.Duration
			if !firstData.IsZero() {
				played = time.Since(firstData)
			}
			return result{idx: idx, err: err, played: played}
		case now := <-idleTick.C:
			if c.idle() {
				act.abandon()
				c.log.Info("idle stop")
				return result{idx: idx, stop: true}
			}
			if c.fps != nil && !firstData.IsZero() {
				if err := c.fps.check(now, c.t.FPSWindow, c.cfg.threshold()); err != nil {
					// the second stall detector (plan 3.2): the source is
					// reconnected, the next one after a second drop
					act.abandon()
					c.log.Warn("source frame rate dropped", "source", idx, "err", err)
					return result{idx: idx, err: &source.Error{Kind: source.KindTransient, Err: err}, played: time.Since(firstData), fpsDrop: true}
				}
			}
		case <-retry.C:
			if idx == 0 || cand != nil {
				continue
			}
			if j, _, _ := c.pick(0); j != 0 {
				continue // the primary's breaker is open
			}
			cand = c.open(ctx, 0)
			candScan = norm.New(norm.Options{}, func(_ []byte, start bool) {
				if start {
					candKey = true
				}
			})
		case b := <-candEv:
			candQ = append(candQ, b)
			candBytes += len(b)
			if switchAt == nil {
				switchAt = time.After(c.t.PrimaryKeyWait)
			}
			if len(b) == 0 {
				candScan.NewSession()
			}
			candScan.Write(append([]byte(nil), b...))
			for candBytes > 4<<20 && len(candQ) > 1 && !candKey { // keep the newest 4 MB
				candBytes -= len(candQ[0])
				source.PutBatch(candQ[0])
				candQ = candQ[1:]
			}
			if candKey {
				takeOver()
			}
		case err := <-candDone:
			cand.finish()
			c.mu.Lock()
			c.src[0].lastErr = err.Error()
			c.mu.Unlock()
			c.log.Info("primary source still failing", "err", err)
			dropCand()
		case <-switchAt:
			// no keyframe from the primary in PrimaryKeyWait: the playing
			// source is healthy, so it stays; the primary is tried again later
			c.mu.Lock()
			c.src[0].lastErr = "no keyframe within the switch wait"
			c.mu.Unlock()
			c.log.Info("primary source sent no keyframe in time, staying", "source", idx)
			dropCand()
		}
	}
}

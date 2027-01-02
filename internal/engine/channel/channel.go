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
//   - a held channel (recorded, kept running) tries for ever, and while
//     nobody watches it asks a provider that refuses ever more rarely: round
//     after round of its sources up to RecorderRetry apart, after
//     BreakerAfter one try of each resting source every RecorderRetry, and
//     when that has not helped for longRefusal of them up to twice as far
//     apart. A source that keeps ending before it has played for
//     RecorderRetry counts as one that refuses (held.go)
//   - breaker: BreakerFirst the first time, BreakerNext after that
//   - while a lower source plays, the primary source is tried every
//     PrimaryRetry in the background; the switch back happens at its first
//     keyframe. Meanwhile the playing source keeps playing; without a
//     keyframe in PrimaryKeyWait the attempt is given up (the plan's "force
//     the switch after 2 s" applies to a source that failed: then the next
//     one starts at once). Without a free provider connection for the
//     attempt (ErrNoConnection) the playing source stays too, and the
//     primary is the next source tried when that one ends
//   - a new source list is taken over while the channel runs (SetSources),
//     as long as the source being read is still in it or nothing new is
//   - the channel stops IdleStop after its last viewer, never with a viewer
package channel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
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
	// Race: when the main source sends nothing at a start, the first backup
	// is opened beside it, and the first picture wins (race.go).
	Race bool `json:"race,omitempty"`
	// LeavePoor: a source whose picture stands still or whose sound is gone
	// is left for one that is better (swap.go).
	LeavePoor bool `json:"leave_poor,omitempty"`
	// Fingerprint: every viewer's output carries its line's invisible mark
	// (LB mode, #108; the agent's business, not the channel's).
	Fingerprint bool `json:"fingerprint,omitempty"`
	// KeepRunning: the agent starts the channel and keeps it running without a
	// viewer (keep.go of the agent; the channel itself does not use it).
	KeepRunning bool `json:"keep_running,omitempty"`
	// Ingest: what the own encoder of the first source ("ingest:srt",
	// "ingest:rtmp") must show to be let in (the agent's ingest.go; the
	// channel itself does not use it). nil: the encoder does not send to this
	// server.
	Ingest *source.Ingest `json:"ingest,omitempty"`

	record.Settings // recording, catch-up and Minute Delay (phase 5)
	Options         // the settings of plan §8 (#102, options.go)
}

// EveryStream tells whether viewers get every stream the source brings: as
// set, and always of a file list, which brings only the tracks it names.
func (c Config) EveryStream() bool {
	return c.AllStreams || slices.ContainsFunc(c.Sources, func(s source.Spec) bool { return s.Playout != nil })
}

// Timing holds the channel's rules; zero fields take the plan's defaults.
type Timing struct {
	IdleStop       time.Duration // 60 s
	StallWarm      time.Duration // 1.5 s, with viewers
	StallNormal    time.Duration // 2.5 s
	FirstData      time.Duration // 4 s: how long a connected source may take to its first data when another one waits
	FirstDataOnly  time.Duration // 10 s: the same for the channel's only source: nothing is gained by leaving it
	StallPatient   time.Duration // 8 s: the stall time of an only source that stalled after it played (for Remember)
	BreakerFirst   time.Duration // 30 min
	BreakerNext    time.Duration // 60 min
	PrimaryRetry   time.Duration // 5 min
	RaceAfter      time.Duration // 1.2 s: the main source sent nothing for so long after its connect: the backup is opened beside it (Config.Race)
	RacePicture    time.Duration // 3 s: the same when it sends data without a picture
	RaceGrace      time.Duration // 400 ms: the backup's picture waits so long for a main source that sends data
	PoorFor        time.Duration // 20 s: how long the picture stands still or the sound is gone, after the 10 s it takes to see it, before another source is opened (Config.LeavePoor)
	JudgeFor       time.Duration // 45 s: how long that source may take to show that it is better (a picture with 10 s between its keyframes needs 20)
	PoorAgain      time.Duration // 10 min: none was: how long until they are looked at again
	PrimaryKeyWait time.Duration // 15 s: how long a returning primary may take to its first keyframe
	Window         time.Duration // 1 s, buffer.New
	MaxBufferBytes int           // 32 MB
	Behind         time.Duration // 12 s: how far a viewer whose connection paused may be behind and still go on where it was (buffer.Lag); negative: not at all
	Spare          *buffer.Spare // the memory all channels may use together for that (nil: no limit of its own)
	FailStreak     int           // 3
	MinPlay        time.Duration // 10 s: a session this long counts as a success
	BreakerAfter   time.Duration // 2 min: transient failures open the breaker only after failing this long
	ViewerRetry    time.Duration // 30 s: with viewers attached and every breaker open, the soonest source is tried this often
	RecorderRetry  time.Duration // 30 s: the same for a channel that is held without a viewer (recorded, kept running): every source of it
	Backoff        time.Duration // 1 s: pause after a round of sources without data (×1, 2, 5, 10)
	Remember       time.Duration // 5 min: how long a source that brought nothing is passed over when the channel starts anew (Failures)
	FPSWindow      time.Duration // 10 s: the window of the FPS drop detector (Options.FPSRestart)

	qualityWindow time.Duration // QualityWindow (tests shorten it)
	inputTick     time.Duration // the second of the input meters (tests shorten it)
	inputGuard    *inputGuard   // nil: the one of this process (tests have their own)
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
	d(&t.FirstData, 4*time.Second)
	d(&t.FirstDataOnly, 10*time.Second)
	d(&t.StallPatient, 8*time.Second)
	d(&t.BreakerFirst, 30*time.Minute)
	d(&t.BreakerNext, 60*time.Minute)
	d(&t.PrimaryRetry, 5*time.Minute)
	d(&t.PrimaryKeyWait, 15*time.Second)
	d(&t.PoorFor, 20*time.Second)
	d(&t.JudgeFor, 45*time.Second)
	d(&t.PoorAgain, 10*time.Minute)
	d(&t.RaceAfter, 1200*time.Millisecond)
	d(&t.RacePicture, 3*time.Second)
	d(&t.RaceGrace, 400*time.Millisecond)
	d(&t.Window, time.Second)
	if t.Behind == 0 {
		t.Behind = 12 * time.Second
	}
	d(&t.MinPlay, 10*time.Second)
	d(&t.BreakerAfter, 2*time.Minute)
	d(&t.ViewerRetry, 30*time.Second)
	d(&t.RecorderRetry, 30*time.Second)
	d(&t.Backoff, time.Second)
	d(&t.Remember, 5*time.Minute)
	d(&t.FPSWindow, 10*time.Second)
	d(&t.qualityWindow, QualityWindow)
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

// ErrNoConnection is a Runner's refusal of an attempt to return to the
// primary source (Returning): the provider has no free connection beside
// the one the playing source uses.
var ErrNoConnection = errors.New("no free provider connection beside the playing source")

type returningKey struct{}

// Returning tells a Runner that the session tries the primary source while
// another source plays: it needs a connection of its own, and nothing is
// lost when there is none.
func Returning(ctx context.Context) bool {
	v, _ := ctx.Value(returningKey{}).(bool)
	return v
}

type sourceState struct {
	fails        int
	streakStart  time.Time // first failure of the current streak
	retried      bool
	trial        bool // it rested, and the next failure ends its try (closeBreakers)
	breakerUntil time.Time
	breakerOpens int
	stalledAt    time.Time // its last stall after it had played
	lastErr      string
	poorAt       time.Time // when it was left because its picture stood still, its sound was gone or its input was damaged (zero: no such thing since it last played well)
	poorInput    bool      // … and it was its input
	empties      int       // sessions in a row that were answered without any data (source.Empty)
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
	LastFailure  string        // the most recent source failure
	LastFailedAt time.Time     // when it happened
	FailedSource int           // the source of LastFailure (0 the primary)
	FirstPicture time.Duration // from its start to the first picture a viewer can begin with; 0: none yet, or Direct Source
	Input        Input         // what was wrong with the playing source's packets in the last minute (input.go)
	Quarantined  bool          // its TLS sources run in a worker process of their own
}

// Channel is one running channel.
type Channel struct {
	cfg  Config // as it runs (Direct Source: the first source only)
	orig Config // as it was given (Config)
	t    Timing
	rd   Runner
	log  *slog.Logger
	mem  *Failures // what earlier runs found out about the sources; nil: nothing kept

	buf    *buffer.Buffer
	starts int           // start points written, of the current session (run's goroutine)
	shape  shaper        // the normalizer, or Direct Source's pass-through (direct.go)
	fps    *fpsMeter     // Options.FPSRestart (fps.go); nil: off
	heard  bool          // the channel had sound once (run's goroutine, swap.go)
	q      *qualityMeter // frozen picture, no audio, loops (quality.go)
	in     inputMeter    // damaged input of the playing source (input.go; run's goroutine)

	viewers  atomic.Int32
	holds    atomic.Int32 // recorders: keep the channel running, not viewers
	halted   atomic.Bool  // stopped by Halt: the buffer stays open
	lastLeft atomic.Int64
	bytesIn  atomic.Uint64
	switches atomic.Uint64
	failures atomic.Uint64
	stalls   atomic.Uint64
	active   atomic.Int32
	first    atomic.Int64 // how long the first start point took (ns); 0: none yet
	// primaryAt is when the primary is tried again beside a lower source. It
	// belongs to run's goroutine and lasts across sessions: a backup that ends
	// more often than every PrimaryRetry must not put the attempt off forever.
	primaryAt time.Time

	mu         sync.Mutex
	cur        int // the source being read, or tried next; mu also guards cfg.Sources and orig, which SetSources replaces
	src        []sourceState
	nstats     norm.Stats
	started    time.Time
	lastFail   string
	lastFailAt time.Time
	lastFailIx int
	input      Input // the meter's last second

	from     *Carried        // of the process before, for the first session (carry.go; run's goroutine)
	within   *norm.Session   // where that session's output goes on, until its first data (run's goroutine)
	entering *source.Handoff // … and the session
	carried  *Carried        // for the next process, after done
	playing  *Carried        // its source before it was taken away (KeepBuffer)
	leave    chan struct{}   // HandOver
	leaves   sync.Once
	wanted   chan struct{} // closed when a reader waits (want)
	wants    sync.Once

	restart chan struct{} // Restart: the sources are read again
	primary chan struct{} // PrimaryNow: the primary can be read again
	changed chan struct{} // SetSources: the source list changed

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
	return start(ctx, cfg, t, rd, log, nil, nil, nil)
}

func start(ctx context.Context, cfg Config, t Timing, rd Runner, log *slog.Logger, tl *norm.Timeline, from *Carried, mem *Failures) *Channel {
	t = t.withDefaults()
	if log == nil {
		log = slog.Default()
	}
	orig := cfg
	if cfg.DirectSource && len(cfg.Sources) > 1 { // Direct Source: the first source only, no backups
		cfg.Sources = cfg.Sources[:1]
	}
	c := &Channel{cfg: cfg, orig: orig, t: t, rd: rd, mem: mem, log: log.With("channel", cfg.ID),
		buf: buffer.New(t.Window, t.MaxBufferBytes), src: make([]sourceState, len(cfg.Sources)),
		done: make(chan struct{}), started: time.Now(), restart: make(chan struct{}, 1), primary: make(chan struct{}, 1), changed: make(chan struct{}, 1), leave: make(chan struct{}), wanted: make(chan struct{})}
	c.buf.Lag(t.Behind, t.Spare)
	c.buf.Prebuffer(cfg.StartKeep())
	c.q = newQualityMeter(cfg.DirectSource)
	c.q.span = t.qualityWindow
	tap := c.q.packet
	if cfg.FPSRestart && cfg.Transcode == "" { // converted pictures come as fast as the server converts them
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
		n = norm.New(norm.Options{AllStreams: cfg.EveryStream()}, func(pkt []byte, start bool) {
			// a start point that joined a new session (or a clock jump) is
			// marked in the buffer: HLS puts a discontinuity there
			if start {
				c.starts++
				if c.first.Load() == 0 {
					c.first.Store(int64(max(time.Since(c.started), time.Millisecond)))
				}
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
	c.left()
	ctx, c.cancel = context.WithCancel(ctx)
	c.recall()
	if from != nil {
		c.buf.KeepFirst(firstFor)
		if from.Past != nil {
			c.buf.AwaitPast()
			go c.fetchPast(from.Past)
		}
		c.goOn(from)
	}
	go c.run(ctx)
	return c
}

// Stop ends the channel and waits for it.
func (c *Channel) Stop() {
	c.cancel()
	<-c.done
}

// Config is the channel's config as it was started, with the sources of the
// last SetSources (the agent compares it with a newer one).
func (c *Channel) Config() Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.orig
}

// SetSources gives the running channel cfg's source list without a cut:
// the source being read plays on, the next failover and the return to the
// primary use the new list. Known sources keep their failures and breakers.
// The source being read is known by what it reads (SameSource): a new user
// agent, cookie or header of it is used from its next connect on. When the
// new list only leaves sources out, the one being read among them, the
// channel goes on with the new list's first like after a failure. False (and
// nothing changed) when the source being read, or tried next, is not in the
// new list otherwise: only a new start can play that.
func (c *Channel) SetSources(cfg Config) bool { return c.setSources(cfg, false) }

// SetSourcesRelayed is SetSources for a channel that reads its stream from
// another server (internal/engine/agent, relay.go): it reads none of the
// sources itself, so every list is taken over.
func (c *Channel) SetSourcesRelayed(cfg Config) bool { return c.setSources(cfg, true) }

func (c *Channel) setSources(cfg Config, relayed bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := cfg.Sources
	if c.cfg.DirectSource && len(list) > 1 { // the first source only, no backups
		list = list[:1]
	}
	old := c.cfg.Sources
	if len(old) == 0 || len(list) == 0 {
		return false
	}
	at, moved := sourceIndex(list, old[c.cur], c.cur), false
	if at < 0 {
		if !relayed && slices.ContainsFunc(list, func(s source.Spec) bool { return sourceIndex(old, s, 0) < 0 }) {
			return false
		}
		at, moved = 0, !relayed
	}
	c.orig.Sources, c.orig.Providers, c.orig.Pools = cfg.Sources, cfg.Providers, cfg.Pools
	c.cfg.Providers, c.cfg.Pools = cfg.Providers, cfg.Pools
	c.cfg.Race, c.orig.Race = cfg.Race, cfg.Race // from the next session on
	c.cfg.LeavePoor, c.orig.LeavePoor = cfg.LeavePoor, cfg.LeavePoor
	if c.cfg.StartBuffer != cfg.StartBuffer { // for the next viewer
		c.cfg.StartBuffer, c.orig.StartBuffer = cfg.StartBuffer, cfg.StartBuffer
		c.buf.Prebuffer(cfg.StartKeep())
	}
	if reflect.DeepEqual(list, old) {
		return true
	}
	src := make([]sourceState, len(list))
	for i, s := range list {
		// a source read with other headers than it failed with is tried anew
		if j := sourceIndex(old, s, i); j >= 0 && reflect.DeepEqual(old[j], s) {
			src[i] = c.src[j]
		}
	}
	if c.lastFail != "" {
		if j := sourceIndex(list, old[c.lastFailIx], c.lastFailIx); j >= 0 {
			c.lastFailIx = j
		} else { // the source that failed is gone
			c.lastFail, c.lastFailAt, c.lastFailIx = "", time.Time{}, 0
		}
	}
	c.cfg.Sources, c.src, c.cur = list, src, at
	if moved {
		c.active.Store(-1)
		c.Restart() // ends the session of the source that was taken out
	} else if c.active.Load() >= 0 {
		c.active.Store(int32(at))
	}
	select {
	case c.changed <- struct{}{}:
	default: // one is pending
	}
	return true
}

// SameSource tells whether x and y read the same: the user agent, the cookie,
// the headers and the proxy they are read with aside. Two file lists under
// one key are the same source: the one that plays follows the other
// (source.Playout.Key).
func SameSource(x, y source.Spec) bool {
	x.UserAgent, x.Cookie, x.Headers, x.Proxy = y.UserAgent, y.Cookie, y.Headers, y.Proxy
	if x.Playout != nil && y.Playout != nil && x.Playout.Key != "" && x.Playout.Key == y.Playout.Key {
		x.Playout = y.Playout
	}
	x.Route, x.RouteKey = y.Route, y.RouteKey
	return reflect.DeepEqual(x, y)
}

// sourceIndex finds s in list (hint: where it is looked for first; a list
// may name a source twice), first as it is, then by SameSource; -1 when it is
// not there.
func sourceIndex(list []source.Spec, s source.Spec, hint int) int {
	for _, same := range []func(x, y source.Spec) bool{func(x, y source.Spec) bool { return reflect.DeepEqual(x, y) }, SameSource} {
		if hint < len(list) && same(list[hint], s) {
			return hint
		}
		if i := slices.IndexFunc(list, func(x source.Spec) bool { return same(x, s) }); i >= 0 {
			return i
		}
	}
	return -1
}

// Done is closed when the channel has stopped (by Stop or idle).
func (c *Channel) Done() <-chan struct{} { return c.done }

// BufferBytes is the memory of the channel's buffer.
func (c *Channel) BufferBytes() int { return c.buf.Bytes() }

// Started is when the channel started.
func (c *Channel) Started() time.Time { return c.started }

// HeldBytes is the part of it kept only for viewers that are behind.
func (c *Channel) HeldBytes() int { return c.buf.Held() }

// Attach adds a viewer. It waits up to wait for the first start point.
// release must be called when the viewer leaves.
func (c *Channel) Attach(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error) {
	return c.attach(ctx, wait, c.buf.NewReader)
}

// AttachPlayer is Attach for a player that starts: on a running channel it
// gets the GOP before the newest start point too (buffer.NewEarlyReader),
// so the picture comes at once. Not for a reader that goes on where another
// one ended (a relay): it would repeat that GOP.
func (c *Channel) AttachPlayer(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error) {
	return c.attach(ctx, wait, c.buf.NewEarlyReader)
}

// AttachPlayerBehind is AttachPlayer for a player that gets behind of output
// at once (Options.StartBuffer; buffer.NewReaderBehind). 0: AttachPlayer. A
// channel that starts gives its first keyframe as always: nothing waits for
// the buffer to fill.
func (c *Channel) AttachPlayerBehind(ctx context.Context, wait, behind time.Duration) (*buffer.Reader, func(), error) {
	return c.attach(ctx, wait, c.early(behind))
}

// early is how a reader that may begin behind live is made.
func (c *Channel) early(behind time.Duration) func() (*buffer.Reader, bool) {
	if behind <= 0 {
		return c.buf.NewEarlyReader
	}
	return func() (*buffer.Reader, bool) { return c.buf.NewReaderBehind(behind) }
}

// StartBehind is the channel's start buffer now (Options.StartBuffer).
func (c *Channel) StartBehind() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.StartBehind()
}

func (c *Channel) attach(ctx context.Context, wait time.Duration, newReader func() (*buffer.Reader, bool)) (*buffer.Reader, func(), error) {
	c.viewers.Add(1)
	release := sync.OnceFunc(func() {
		if c.viewers.Add(-1) == 0 {
			c.left()
		}
	})
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		if r, ok := newReader(); ok {
			unhold := r.Hold() // a pause of its connection costs it nothing it can still get
			return r, func() { unhold(); release() }, nil
		}
		c.want()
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
		FirstPicture: time.Duration(c.first.Load()),
		Joints:       c.nstats.Joints, Dropped: c.nstats.Dropped, Keyframes: c.nstats.Keyframes, PMTVersion: c.nstats.PMTVersion,
		Input: c.input,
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

// stallTime is how long a session's source may send nothing. The reader adds
// what the source sent ahead (source.quiet).
func (c *Channel) stallTime(s *sess) time.Duration {
	if !s.data.Load() {
		if s.only {
			return c.t.FirstDataOnly
		}
		return c.t.FirstData
	}
	if s.patient {
		return c.t.StallPatient
	}
	if c.viewers.Load() > 0 {
		return c.t.StallWarm
	}
	return c.t.StallNormal
}

// Unwatched: nobody watches, records or relays the channel now.
func (c *Channel) Unwatched() bool { return c.viewers.Load() == 0 && c.holds.Load() == 0 }

func (c *Channel) idle() bool {
	return c.Unwatched() && time.Since(epoch)-time.Duration(c.lastLeft.Load()) >= c.t.IdleStop
}

// pick makes the first source from the current one on (wrapping) whose
// breaker is closed the current one; false: every breaker is open, the
// first closes at soonest.
func (c *Channel) pick() (ok bool, soonest time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k := range c.src {
		j := (c.cur + k) % len(c.src)
		if !now.Before(c.src[j].breakerUntil) {
			c.cur = j
			return true, time.Time{}
		}
		if soonest.IsZero() || c.src[j].breakerUntil.Before(soonest) {
			soonest = c.src[j].breakerUntil
		}
	}
	return false, soonest
}

// halfOpen gives the source whose breaker closes first a new chance.
func (c *Channel) halfOpen() {
	c.mu.Lock()
	defer c.mu.Unlock()
	first := 0
	for j := range c.src {
		if c.src[j].breakerUntil.Before(c.src[first].breakerUntil) {
			first = j
		}
	}
	c.src[first].breakerUntil, c.src[first].trial = time.Time{}, false
	c.cur = first
}

// primaryDue: a lower source plays and the primary's breaker is closed.
func (c *Channel) primaryDue() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cur != 0 && !time.Now().Before(c.src[0].breakerUntil)
}

// setActive marks the current source as playing.
func (c *Channel) setActive() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active.Store(int32(c.cur))
	c.mem.works(c.cfg.ID, c.cfg.Sources[c.cur])
	return c.cur
}

func (c *Channel) openBreaker(i int) {
	st := &c.src[i]
	d := c.t.BreakerFirst
	if st.breakerOpens > 0 {
		d = c.t.BreakerNext
	}
	st.breakerUntil = time.Now().Add(d)
	st.breakerOpens++
	st.fails, st.retried, st.trial = 0, false, false
	c.log.Warn("source breaker open", "source", i, "for", d)
}

func (c *Channel) run(ctx context.Context) {
	defer close(c.done)
	defer func() {
		if !c.halted.Load() { // Halt leaves the buffer for its readers to finish (carry.go)
			c.buf.Close()
		}
		if c.from != nil {
			c.from.Handed.Close()
		}
	}()
	if len(c.cfg.Sources) == 0 {
		return
	}
	quick := 0             // failed sessions in a row without data
	pauses := 0            // how often a held channel slowed down since then
	played := time.Now()   // when a source last played for a while
	round := played        // when every source was last free to be tried, or one played
	rest := c.rest(played) // and how long a held channel waits from then on
	backoff := []time.Duration{c.t.Backoff, 2 * c.t.Backoff, 5 * c.t.Backoff, 10 * c.t.Backoff}
	for ctx.Err() == nil {
		// a channel that is held (it is recorded or kept running) has to come
		// back by itself, for ever: while none plays, no source rests for
		// longer than RecorderRetry, also when another one still fails its way
		// to its breaker
		if c.holds.Load() > 0 && time.Since(round) >= rest {
			c.closeBreakers()
			round, rest = time.Now(), c.rest(played)
		}
		if ok, until := c.pick(); !ok {
			// every breaker is open. Without viewers the channel waits (and
			// stops when idle); with viewers waiting, the soonest source is
			// tried again every ViewerRetry: a short outage must not cost
			// them the whole breaker time. (A held channel: above)
			// the wait goes in steps, so a viewer who arrives during a long
			// breaker wait gets a retry within one step
			d, probe := time.Until(until), false
			if step := min(c.t.ViewerRetry, c.t.RecorderRetry); d > step {
				d, probe = step, true
			}
			if c.holds.Load() > 0 {
				d = min(d, max(time.Until(round.Add(rest)), 0))
			}
			ok, again := c.sleep(ctx, d)
			if !ok {
				return
			}
			if again {
				quick, pauses = 0, 0
				continue
			}
			if probe && c.viewers.Load() > 0 {
				c.halfOpen()
			}
			continue
		}
		res := c.session(ctx)
		if res.stop {
			return
		}
		if res.restart {
			c.reopen()
			quick, pauses = 0, 0
			continue
		}
		kind := source.KindOf(res.err)
		if kind == source.KindStopped {
			return
		}
		c.failures.Add(1)
		if kind == source.KindStall {
			c.stalls.Add(1)
		}
		c.mu.Lock()
		idx, n := c.cur, len(c.src)
		st := &c.src[idx]
		st.lastErr = res.err.Error()
		if kind == source.KindStall && res.played > 0 {
			st.stalledAt = time.Now()
		}
		c.lastFail, c.lastFailAt, c.lastFailIx = st.lastErr, time.Now(), idx
		// a provider that ends the older one of two connections lets each
		// play for a moment: channels nobody watches must not take it from
		// each other again and again
		alone, enough, short := c.onlyHeld(), c.t.MinPlay, time.Second
		if alone {
			enough = max(enough, c.t.RecorderRetry)
			short = enough
		}
		if res.played >= enough && !res.fpsDrop {
			st.fails, st.retried, st.breakerOpens, st.trial = 0, false, 0, false
			quick, pauses, played = 0, 0, time.Now()
			round, rest = played, c.rest(played)
		}
		if res.played == 0 && !errors.Is(res.err, ErrBusy) {
			c.mem.failed(c.cfg.ID, c.cfg.Sources[idx], st.lastErr, time.Now())
		}
		next, tried := idx, st.trial
		if idx == 0 { // read just now
			c.primaryAt = time.Now().Add(c.t.PrimaryRetry)
		}
		if source.Empty(res.err) && res.played == 0 {
			st.empties++
		} else {
			st.empties = 0
		}
		switch {
		case kind == source.KindDead, alone && st.trial: // one try after its rest, not a new streak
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
			case kind == source.KindEnded:
				// it said that it is over: the next one at once. With no
				// other source it is opened again (a presentation that was
				// over from the start plays once more from its beginning)
				st.retried = false
				next = idx + 1
			case st.empties >= 2:
				// answered without any data for the second time in a row:
				// the next source, whatever was tried before. Its breaker
				// follows the rule of every failure
				st.empties, st.retried = 0, false
				next = idx + 1
			case !st.retried && !(alone && quick >= n) && !(n > 1 && res.played == 0 && res.took >= slowFailure):
				st.retried = true // the same source once more, at once
			default:
				st.retried = false
				next = idx + 1
			}
		}
		if res.primary && idx != 0 && !time.Now().Before(c.src[0].breakerUntil) {
			// the primary waited for this source's provider connection
			st.retried = false
			next = 0
		}
		next %= n
		if next != idx {
			c.switches.Add(1)
		}
		c.cur = next
		over := !alone || c.roundOver(idx, next)
		if alone && !tried && c.allRest() { // the last one goes to its rest now: a whole one
			round, rest = time.Now(), c.rest(played)
		}
		c.mu.Unlock()
		c.log.Info("source ended", "source", idx, "err", res.err, "played", res.played.Round(time.Millisecond))
		if res.played < short {
			quick++
			if quick >= n+1 && over { // a whole round without data: slow down
				d := backoff[min(quick-n-1, len(backoff)-1)]
				if alone {
					d = c.heldPause(pauses)
				}
				pauses++
				ok, again := c.sleep(ctx, c.spread(d))
				if !ok {
					return
				}
				if again {
					quick, pauses = 0, 0
				}
			}
		}
	}
}

// sleep waits d, ending early (false) when the channel stops or goes idle;
// again: Restart (the primary first, the breakers closed again), a new
// source list or the first viewer of a held channel ended the wait.
func (c *Channel) sleep(ctx context.Context, d time.Duration) (ok, again bool) {
	alone := c.onlyHeld()
	t := time.NewTimer(d)
	defer t.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, false
		case <-c.leave:
			return false, false
		case <-t.C:
			return true, false
		case <-c.restart:
			c.reopen()
			return true, true
		case <-c.primary:
			c.primaryBack()
			return true, true
		case <-c.changed:
			return true, true
		case <-tick.C:
			if c.idle() {
				return false, false
			}
			if alone && c.viewers.Load() > 0 { // it waited longer than a viewer should
				if ok, _ := c.pick(); !ok {
					c.halfOpen()
				}
				return true, true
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

// PrimaryNow tells the channel that its primary source can be read again
// now (an own encoder that began to send, internal/engine/ingest): its
// breaker closes, and it is opened beside the source that plays and takes
// over at its first keyframe, as when its turn comes by the clock. A channel
// that waits for a source tries it at once. One that plays the primary, or
// has stopped, ignores it.
func (c *Channel) PrimaryNow() {
	select {
	case c.primary <- struct{}{}:
	default: // one is pending
	}
}

// primaryBack closes the primary's breaker and makes it the next to read.
func (c *Channel) primaryBack() {
	c.mu.Lock()
	st := &c.src[0]
	st.breakerUntil, st.fails, st.retried, st.trial = time.Time{}, 0, false, false
	c.cur = 0
	c.mu.Unlock()
}

// reopen closes every breaker, forgets the failure streaks and goes back to
// the primary.
func (c *Channel) reopen() {
	c.mu.Lock()
	c.cur = 0
	for i := range c.src {
		st := &c.src[i]
		st.breakerUntil, st.fails, st.retried, st.trial, st.poorAt = time.Time{}, 0, false, false, time.Time{}
	}
	c.mu.Unlock()
	c.mem.Forget(c.cfg.ID)
	c.log.Info("sources read again (restart)")
}

type sess struct {
	src    source.Spec // the source as the list has it
	ev     chan []byte
	done   chan error
	cancel context.CancelFunc
	lose   func() // cancel, and its provider connection is free at once (ErrLostRace)
	start  time.Time
	ended  bool         // done was received
	won    *atomic.Bool // the backup of a race: set once it plays (RaceLost)
	h      *source.Handoff

	in      source.Counters // what its reader finds wrong with the packets
	data    atomic.Bool     // it sent something
	only    bool            // the channel has no other source
	patient bool            // and it stalled a short while ago, after it had played
}

// finish records that done was received and releases the session's context.
func (s *sess) finish() {
	s.ended = true
	s.cancel()
}

// open reads the current source; beside: source idx next to it (the
// primary that comes back, or a backup in a race).
func (c *Channel) open(ctx context.Context, idx int, beside bool) *sess {
	var won *atomic.Bool
	c.mu.Lock()
	if !beside {
		idx = c.cur
	} else {
		ctx = context.WithValue(ctx, returningKey{}, true)
		if idx != 0 {
			won = new(atomic.Bool)
			ctx = context.WithValue(ctx, racingKey{}, won)
		}
	}
	src, spec := c.cfg.Sources[idx], c.cfg.SourceSpec(idx)
	only := len(c.cfg.Sources) == 1
	patient := only && time.Since(c.src[idx].stalledAt) < c.t.Remember
	c.mu.Unlock()
	sctx, cause := context.WithCancelCause(ctx)
	cancel := func() { cause(nil) }
	s := &sess{src: src, ev: make(chan []byte, 64), done: make(chan error, 1), cancel: cancel, lose: func() { cause(ErrLostRace) }, start: time.Now(), only: only, patient: patient, won: won, h: &source.Handoff{}}
	if !beside && c.from != nil {
		s.h.From = c.from.Handed
		c.from = nil
	}
	go func() {
		defer s.h.Drop()
		err := c.rd.Run(source.WithHandoff(source.WithCounters(sctx, &s.in), s.h), spec, func() time.Duration { return c.stallTime(s) }, func(b []byte) {
			s.data.Store(true)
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
	err     error
	played  time.Duration
	took    time.Duration // from its connect to its end
	stop    bool
	restart bool // Restart ended it
	primary bool // the primary is due and only waited for a provider connection (ErrNoConnection)
	fpsDrop bool // the FPS detector ended it: no success, however long it played
}

func (c *Channel) write(b []byte) {
	if c.within != nil {
		c.goWithin()
	}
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

// setInput publishes the input meter's second for Status.
func (c *Channel) setInput(in Input) {
	c.mu.Lock()
	c.input = in
	c.mu.Unlock()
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

// session plays the current source until it fails or the channel stops or
// goes idle. While a lower source plays, the primary is tried in the background
// and takes over at its first keyframe (given up after PrimaryKeyWait).
func (c *Channel) session(ctx context.Context) result {
	goesOn := c.from != nil && c.from.Handed != nil
	c.within = nil
	if goesOn {
		c.within = c.from.Session
	}
	act := c.open(ctx, 0, false)
	if c.within != nil {
		c.entering = act.h
	} else {
		c.shape.NewSession()
	}
	if c.primaryAt.IsZero() {
		c.primaryAt = time.Now().Add(c.t.PrimaryRetry)
	}
	c.starts = 0
	c.q.restart()
	if c.fps != nil {
		c.fps.restart()
	}
	c.in.follow(&act.in)
	c.setInput(Input{})
	c.guard().plays(c, 1)
	defer c.guard().plays(c, -1)
	held := false // this session reads a source beside a damaged one (inputGuard)
	defer func() {
		if held {
			c.guard().done()
		}
	}()
	defer c.active.Store(-1) // it plays from its first data on: a source that fails before never counted as playing
	var firstData time.Time
	var candIn inputMeter
	inTick := time.NewTicker(c.t.inputSecond())
	defer inTick.Stop()

	var sw swap
	var cand *sess
	candIdx := 0 // its place in the list
	var candQ [][]byte
	var candBytes int
	var candKey bool
	var candScan *norm.Normalizer
	var switchAt <-chan time.Time
	rc := race{on: c.races() && !goesOn}
	raceT := time.NewTimer(c.t.RaceAfter)
	defer raceT.Stop()
	waits := false // the primary's last attempt found no provider connection
	dropCand := func() {
		if cand != nil {
			if sw.leaves {
				cand.lose()
			}
			cand.abandon()
		}
		sw.leaves, sw.judge = false, nil
		if held {
			held = false
			c.guard().done()
		}
		for _, b := range candQ {
			source.PutBatch(b)
		}
		cand, candQ, candBytes, candKey, switchAt = nil, nil, 0, false, nil
	}
	candStart := false // the batch being scanned has a start point
	openCand := func(idx int) {
		cctx := ctx
		if rc.running() {
			cctx = context.WithValue(ctx, startingKey{}, true)
		}
		cand, candIdx, candStart = c.open(cctx, idx, true), idx, false
		candIn.follow(&cand.in)
		sw.prev, sw.last = 0, 0
		if sw.leaves || idx == 0 && c.mainWasPoor() {
			sw.judge = newQualityMeter(false)
			sw.judge.span = c.q.span
		}
		judge := sw.judge
		candScan = norm.New(norm.Options{}, func(pkt []byte, start bool) {
			if start {
				candKey, candStart = true, true
			}
			if judge != nil {
				judge.packet(pkt)
			}
		})
	}
	defer dropCand()
	notBetter := func() { // the judged source does not take over
		if sw.leaves {
			c.judgeEnd(&sw, nil)
		} else {
			why := "the picture stood still or the sound was gone"
			if c.mainWasDamaged() {
				why = whyInput
			}
			c.primaryFailed(cand.src, why)
			c.log.Info("the primary source is still poor, staying")
			waits = false
		}
		cand.lose()
		dropCand()
	}

	retry := time.NewTimer(time.Until(c.primaryAt))
	defer retry.Stop()
	idleTick := time.NewTicker(time.Second)
	defer idleTick.Stop()

	// takeOver switches to cand; false when the source list changed and it
	// is no longer in its place beside another one (it is dropped)
	takeOver := func() bool {
		c.mu.Lock()
		from := c.cur
		to := candIdx
		ok := from != to && to < len(c.cfg.Sources) && reflect.DeepEqual(c.cfg.Sources[to], cand.src)
		if ok {
			c.cur = to
			c.src[to].fails, c.src[to].retried, c.src[to].poorAt, c.src[to].poorInput = 0, false, time.Time{}, false
			if sw.leaves {
				c.leftPoor(from, sw.why)
			}
			c.active.Store(-1)
		}
		c.mu.Unlock()
		if !ok {
			dropCand()
			rc.end()
			return false
		}
		if cand.won != nil {
			cand.won.Store(true)
		}
		if rc.running() || sw.leaves {
			act.lose()
			c.primaryAt = time.Now().Add(c.t.PrimaryRetry)
			retry.Reset(c.t.PrimaryRetry)
		}
		act.abandon()
		c.within = nil
		c.shape.NewSession()
		c.starts = 0
		c.q.restart()
		if c.fps != nil {
			c.fps.restart()
		}
		for _, b := range candQ {
			c.write(b)
		}
		c.flush()
		c.switches.Add(1)
		if rc.running() {
			c.log.Info("the backup's picture came first", "from", from, "to", to)
			rc.end()
		} else if sw.leaves {
			c.log.Warn("the playing source was poor: another one plays", "why", sw.why, "from", from, "to", to)
		} else {
			c.log.Info("primary source back", "from", from)
		}
		sw = swap{}
		if held {
			held = false
			c.guard().done()
		}
		act = cand
		c.in = candIn // what was counted beside the other source is its history
		c.setInput(c.in.sum)
		firstData = time.Time{}
		if len(candQ) > 0 { // it sent data; without, it plays from its first (the act.ev case)
			firstData = cand.start
			c.setActive()
		}
		cand, candQ, candBytes, candKey, switchAt, waits = nil, nil, 0, false, nil, false
		return true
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
			return result{stop: true}
		case <-c.leave:
			c.handOver(act)
			return result{stop: true}
		case <-c.restart:
			act.abandon()
			c.flush()
			return result{restart: true}
		case <-c.changed: // another primary, or the playing source is the primary now
			c.mu.Lock()
			keep := cand != nil && !rc.running() && !sw.leaves && c.cur != 0 && reflect.DeepEqual(c.cfg.Sources[0], cand.src)
			c.mu.Unlock()
			if !keep {
				dropCand()
				rc.end()
			}
			waits, c.heard, sw = false, false, swap{judge: sw.judge, prev: sw.prev, last: sw.last}
		case b := <-act.ev:
			if firstData.IsZero() {
				firstData = time.Now()
				c.setActive()
			}
			c.write(b)
			c.drain(act)
			c.flush()
			if c.starts > 0 {
				if rc.running() { // the main source has its picture: it plays
					cand.lose()
					dropCand()
				}
				rc.end()
			}
		case <-raceT.C:
			if !rc.on || rc.running() || cand != nil {
				continue
			}
			if !firstData.IsZero() && !rc.late { // it sends data: some more time for the picture
				rc.late = true
				raceT.Reset(c.t.RacePicture - c.t.RaceAfter)
				continue
			}
			if c.viewers.Load() == 0 && c.holds.Load() == 0 || !c.backupReady() {
				rc.end()
				continue
			}
			rc.idx = 1
			c.log.Info("the main source is slow to start: the backup is opened beside it")
			openCand(rc.idx)
		case <-rc.won:
			rc.won = nil
			if rc.running() && candKey {
				c.slowStart(act.src)
				takeOver()
			}
		case err := <-act.done:
			act.finish()
			c.drain(act)
			c.flush()
			if cand != nil { // the primary is already connecting: let it take over now
				if rc.running() {
					c.startFailed(err)
				}
				c.log.Info("source ended while another one was being opened", "err", err)
				if takeOver() {
					continue
				}
			}
			var played time.Duration
			if !firstData.IsZero() {
				played = time.Since(firstData)
			}
			return result{err: err, played: played, took: time.Since(act.start), primary: waits}
		case <-inTick.C:
			in := c.in.tick()
			c.guard().tell(c, c.in.poor())
			in.Server = in.Damaged() && c.guard().server()
			c.setInput(in)
			if cand != nil {
				candIn.tick()
			}
		case now := <-idleTick.C:
			if c.idle() {
				act.abandon()
				c.log.Info("idle stop")
				return result{stop: true}
			}
			if c.noPicture(firstData) {
				// data without a picture: the stall watchdog sees nothing wrong
				act.abandon()
				err := fmt.Errorf("no picture in %v", c.t.PrimaryKeyWait)
				c.log.Warn("source sends data but no picture", "err", err)
				return result{err: &source.Error{Kind: source.KindTransient, Err: err}, took: time.Since(act.start), primary: waits}
			}
			if c.fps != nil && !firstData.IsZero() {
				if err := c.fps.check(now, c.t.FPSWindow, c.cfg.threshold()); err != nil {
					// the second stall detector (plan 3.2): the source is
					// reconnected, the next one after a second drop
					act.abandon()
					c.log.Warn("source frame rate dropped", "err", err)
					return result{err: &source.Error{Kind: source.KindTransient, Err: err}, played: time.Since(firstData), fpsDrop: true, primary: waits}
				}
			}
			why := ""
			if c.starts > 0 && (c.viewers.Load() > 0 || c.holds.Load() > 0) && c.leavePoor() {
				why = c.poor(now)
			}
			switch {
			case why == "":
				sw.since = time.Time{}
				c.plays()
				if sw.leaves { // it is well again
					dropCand()
				}
			case sw.since.IsZero():
				sw.since, sw.off = now, 0
			case cand == nil && now.Sub(sw.since) >= c.t.PoorFor && !now.Before(sw.next):
				if why == whyInput {
					if !c.guard().open() {
						continue // enough channels of this server read a second source now: later
					}
					held = true
				}
				if idx := c.besidePoor(&sw); idx >= 0 {
					sw.leaves, sw.why = true, why
					c.log.Info("the playing source is poor: another one is opened beside it", "why", why, "source", idx)
					openCand(idx)
				} else {
					sw.off, sw.next = 0, now.Add(c.t.PoorAgain)
					if held {
						held = false
						c.guard().done()
					}
				}
			}
		case <-c.primary:
			c.mu.Lock()
			beside := c.cur != 0
			if beside {
				c.src[0].breakerUntil = time.Time{}
			}
			c.mu.Unlock()
			if !beside || cand != nil {
				continue
			}
			c.primaryAt = time.Now().Add(c.t.PrimaryRetry)
			retry.Reset(c.t.PrimaryRetry)
			openCand(0)
		case <-retry.C:
			c.primaryAt = time.Now().Add(c.t.PrimaryRetry)
			retry.Reset(c.t.PrimaryRetry)
			if cand != nil || !c.primaryDue() {
				continue
			}
			openCand(0)
		case b := <-candEv:
			candQ = append(candQ, b)
			candBytes += len(b)
			if switchAt == nil {
				wait := c.t.PrimaryKeyWait
				if sw.judge != nil {
					wait = c.t.JudgeFor
				}
				switchAt = time.After(wait)
			}
			candStart = false
			if len(b) == 0 {
				candScan.NewSession()
			}
			candScan.Write(append([]byte(nil), b...))
			for candBytes > 4<<20 && len(candQ) > 1 && !candKey { // keep the newest 4 MB
				candBytes -= len(candQ[0])
				source.PutBatch(candQ[0])
				candQ = candQ[1:]
				sw.last = 0
			}
			if sw.judge != nil {
				if candStart {
					candQ, candBytes = sw.trim(candQ, candBytes)
				}
				good, ok := c.better(sw.judge)
				if good && ok {
					good, ok = c.cleaner(&candIn, sw.leaves && sw.why == whyInput, !sw.leaves && c.mainWasDamaged())
				}
				switch {
				case candBytes > c.t.MaxBufferBytes, ok && !good:
					notBetter()
				case ok && candKey:
					takeOver()
				}
				continue
			}
			switch {
			case !candKey || rc.won != nil:
			case !rc.running():
				takeOver()
			case firstData.IsZero():
				c.slowStart(act.src)
				takeOver()
			default: // the main source sends data: its picture may be there any moment
				rc.won = time.After(c.t.RaceGrace)
			}
		case err := <-candDone:
			cand.finish()
			if rc.running() {
				c.log.Info("the backup brought nothing beside the main source", "err", err)
				rc.end()
				dropCand()
				continue
			}
			if sw.leaves {
				c.judgeEnd(&sw, err)
				dropCand()
				continue
			}
			if waits = errors.Is(err, ErrNoConnection); waits {
				c.log.Info("primary source not tried: the provider has no free connection beside the playing source")
			} else {
				c.primaryFailed(cand.src, err.Error())
				c.log.Info("primary source still failing", "err", err)
			}
			dropCand()
		case <-switchAt:
			if rc.running() {
				rc.end()
				dropCand()
				continue
			}
			if sw.judge != nil {
				notBetter()
				continue
			}
			// no keyframe from the primary in PrimaryKeyWait: the playing
			// source is healthy, so it stays; the primary is tried again later
			c.primaryFailed(cand.src, "no keyframe within the switch wait")
			c.log.Info("primary source sent no keyframe in time, staying")
			waits = false
			dropCand()
		}
	}
}

// slowFailure: a source that took this long to bring nothing (a connect or
// answer timeout) is not tried once more before the next one: the viewers
// would be gone (agent StartWait).
const slowFailure = 3 * time.Second

// noPicture: the playing source has sent data for PrimaryKeyWait without a
// start point, and there is another source. (Direct Source is not looked at.)
func (c *Channel) noPicture(first time.Time) bool {
	if c.cfg.DirectSource || c.starts > 0 || first.IsZero() || time.Since(first) < c.t.PrimaryKeyWait {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.src) > 1
}

// primaryFailed notes why the primary src did not come back.
func (c *Channel) primaryFailed(src source.Spec, why string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reflect.DeepEqual(c.cfg.Sources[0], src) {
		c.src[0].lastErr = why
		c.mem.failed(c.cfg.ID, src, why, time.Now())
	}
}

package channel

import (
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Damaged input: what the readers find wrong with a source's MPEG-TS before
// it is passed on (source.Counters): packets dropped, the packet grid found
// again, gaps in the continuity counters of the picture and the sound,
// packets the source marked as broken. Every one of them is a piece the
// viewers did not get.
//
// The measure is the errored second: a second in which at least one packet
// was damaged or missing, counted over the last minute. A count of packets
// would not do: one hiccup of the source's own network loses a packet on each
// of its streams at once, and a source that sends damaged packets all the
// time may lose few each time.
//
//   - A healthy source has none: the readers count only what they are sure
//     of (ts/continuity.go).
//   - InputMarked errored seconds in the minute: the input counts as damaged
//     and the channel says so. One hiccup is one errored second (two when it
//     falls on the turn of a second), so a single one never marks a channel.
//   - A source is poor like one with a frozen picture (Config.LeavePoor,
//     swap.go) when all of this holds for Timing.PoorFor: InputPoor errored
//     seconds in the minute (one second in six); InputMarked of them with
//     proof beside the counters (ts.Faults.Proven: a counter alone never
//     costs a source its place); it still goes on (InputMarked errored
//     seconds in the last inputJudge); and it is not this server's own loss
//     (inputGuard).
//   - Another source takes over only when it has been read beside the poor
//     one for inputJudge seconds in which the poor one went on being damaged
//     and it had at most half the errored seconds itself. The source that
//     was left is not tried again for Timing.PoorAgain and, when it is the
//     main source, comes back when it is no worse than the one that plays.
const (
	InputWindow = 60 // seconds looked at
	InputMarked = 3  // errored seconds in them: damaged
	InputPoor   = 10 // errored seconds in them: poor

	inputJudge = 20 // seconds a source is read beside a damaged one before the two are compared
)

// Input is what was wrong with the playing source's packets in the last
// InputWindow seconds.
type Input struct {
	ts.Faults
	Seconds int // seconds of them in which a packet was damaged or missing
	Proven  int // and those in which that did not rest on a counter alone
	// Server: most channels of this server have damaged input at the same
	// time, so it is rather the server than the sources (set in Status).
	Server bool
}

// Damaged: often enough to tell the operator.
func (in Input) Damaged() bool { return in.Seconds >= InputMarked }

// inputMeter follows one session's counters, a second at a time (run's
// goroutine).
type inputMeter struct {
	src  *source.Counters
	last ts.Faults
	ring [InputWindow]ts.Faults
	at   int
	n    int // seconds metered, at most InputWindow
	sum  Input
}

// follow starts again with the counters of a new session.
func (m *inputMeter) follow(c *source.Counters) { *m = inputMeter{src: c} }

// tick ends a second.
func (m *inputMeter) tick() Input {
	if m.src == nil {
		return Input{}
	}
	now := m.src.Load()
	d, old := now.Sub(m.last), m.ring[m.at]
	m.last, m.ring[m.at] = now, d
	m.at = (m.at + 1) % InputWindow
	m.n = min(m.n+1, InputWindow)
	m.sum.Faults = m.sum.Faults.Sub(old).Add(d)
	if old.Errors() > 0 {
		m.sum.Seconds--
	}
	if old.Proven() > 0 {
		m.sum.Proven--
	}
	if d.Errors() > 0 {
		m.sum.Seconds++
	}
	if d.Proven() > 0 {
		m.sum.Proven++
	}
	return m.sum
}

// seconds is how many of the last span seconds were errored.
func (m *inputMeter) seconds(span int) int {
	n := 0
	for i := 1; i <= min(span, m.n); i++ {
		if m.ring[(m.at-i+InputWindow)%InputWindow].Errors() > 0 {
			n++
		}
	}
	return n
}

// poor: damaged so much, so surely and so lately that another source is
// worth a look.
func (m *inputMeter) poor() bool {
	return m.sum.Seconds >= InputPoor && m.sum.Proven >= InputMarked && m.seconds(inputJudge) >= InputMarked
}

// whyInput is why a source with damaged input is left.
const whyInput = "the input was damaged"

// cleaner is the verdict on the input of a source that is judged beside the
// playing one (its meter is cand); ok is false while it is open.
//
// Beside a source that is to be left for its damaged input, the playing one
// must have gone on being damaged while both were read (a burst that is over
// is no reason to change), and the other must have had at most half the
// errored seconds. Any other judged source (one beside a frozen picture, a
// main source that comes back) takes over when its input is not poor, or no
// worse than the playing one's over the same time: a main source that was
// left for its input is watched as long, and needs no perfection to return.
func (c *Channel) cleaner(cand *inputMeter, damaged, wasDamaged bool) (good, ok bool) {
	if (damaged || wasDamaged) && cand.n < inputJudge {
		return false, false
	}
	theirs, ours := cand.seconds(cand.n), c.in.seconds(cand.n)
	if damaged {
		return ours >= InputMarked && 2*theirs <= ours, true
	}
	return theirs < InputMarked || theirs*InputWindow < InputPoor*cand.n || theirs <= ours, true
}

// inputSecond is how long the meters' second lasts (tests shorten it).
func (t Timing) inputSecond() time.Duration {
	if t.inputTick > 0 {
		return t.inputTick
	}
	return time.Second
}

// inputGuard keeps the channels of one server from acting on damage that is
// the server's own: packets lost in its socket buffers or for want of
// processor time look the same on every channel at once, and no other source
// would be better. While at least guardMany channels and half of those that
// play have poor input, none of them opens another source for that reason.
// And however many do, only a few read a second source at the same time: each
// of them takes a provider connection and the server's own capacity.
type inputGuard struct {
	mu      sync.Mutex
	playing int
	poor    map[*Channel]struct{}
	beside  int
}

const guardMany = 3

// inputs is the guard of this process: one agent.
var inputs = &inputGuard{}

func (c *Channel) guard() *inputGuard {
	if c.t.inputGuard != nil {
		return c.t.inputGuard
	}
	return inputs
}

// plays counts a channel's session in (d = 1) and out (-1).
func (g *inputGuard) plays(c *Channel, d int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.playing += d
	if d < 0 {
		delete(g.poor, c)
	}
}

// tell notes whether a channel's input is poor now.
func (g *inputGuard) tell(c *Channel, poor bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !poor {
		delete(g.poor, c)
		return
	}
	if g.poor == nil {
		g.poor = map[*Channel]struct{}{}
	}
	g.poor[c] = struct{}{}
}

// server: so many at once that it is rather this server.
func (g *inputGuard) server() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.many()
}

func (g *inputGuard) many() bool { return len(g.poor) >= guardMany && 2*len(g.poor) >= g.playing }

// open asks for leave to read another source beside a damaged one; the
// caller gives it back with done.
func (g *inputGuard) open() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.many() || g.beside >= 2+g.playing/25 {
		return false
	}
	g.beside++
	return true
}

func (g *inputGuard) done() {
	g.mu.Lock()
	g.beside--
	g.mu.Unlock()
}

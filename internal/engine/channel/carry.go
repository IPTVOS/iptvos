package channel

import (
	"context"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// Timeline returns the output timeline of a stopped channel; ok is false
// while it runs or when it never had output.
func (c *Channel) Timeline() (norm.Timeline, bool) {
	select {
	case <-c.done:
	default:
		return norm.Timeline{}, false
	}
	return c.shape.Timeline()
}

// Halt stops the channel like Stop but leaves its buffer open, so viewers
// can read what it holds to the end (an agent upgrade hands each viewer
// over at the last packet the channel made); CloseBuffer ends them.
func (c *Channel) Halt() {
	c.halted.Store(true)
	c.cancel()
	<-c.done
}

// KeepBuffer has the channel leave its buffer open however it ends from now
// on. Before its source is taken away (the workers let go): the channel may
// end by that, before Halt. What it reads now is what HandOver names then.
func (c *Channel) KeepBuffer() {
	c.halted.Store(true)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cfg.Sources) > 0 {
		c.playing = &Carried{Source: c.cur, Spec: source.SpecHash(c.cfg.Sources[c.cur])}
	}
}

// CloseBuffer closes the buffer of a halted channel.
func (c *Channel) CloseBuffer() { c.buf.Close() }

// Carried is what a channel leaves for the same channel in the next process,
// beside its Timeline.
type Carried struct {
	Source  int            // the source that played or was tried, by its place in the list
	Spec    string         // and by what it is (source.SpecHash)
	Session *norm.Session  // where the output stands inside the source's session
	Handed  *source.Handed // the source itself; nil: it stays with its worker, or is opened again
	// Past fetches what the channel's buffer held (buffer.History) and blocks
	// until it is here; nil from it: there is none. Once soon is closed a
	// viewer waits for it. nil: the channel begins without it.
	Past func(soon <-chan struct{}) *buffer.Past `json:"-"`
}

// Close gives up what c carries.
func (c *Carried) Close() {
	if c != nil {
		c.Handed.Close()
	}
}

const (
	// firstFor is how long the channel keeps its output from the first packet
	// on, for the viewers the process before handed over.
	firstFor = 5 * time.Second
	// pastWait is how long new viewers wait for what the process before had,
	// before they wait for the next keyframe like on a channel that starts.
	pastWait = 3 * time.Second
	// handWait is how long a source may take to let go of its connection.
	handWait = 2 * time.Second
)

// HandOver is Halt for an update of the agent: a source that can go to the
// next process is not closed but returned. nil: the channel read nothing.
func (c *Channel) HandOver() *Carried {
	c.halted.Store(true)
	c.leaves.Do(func() { close(c.leave) })
	<-c.done
	c.cancel()
	if was := c.playing; was != nil && (c.carried == nil || c.carried.Spec != was.Spec) { // its source was taken away meanwhile
		c.carried.Close()
		return was
	}
	return c.carried
}

// handOver ends the playing session: its source goes if it can, and
// everything it sent goes out first.
func (c *Channel) handOver(act *sess) {
	c.mu.Lock()
	out := &Carried{Source: c.cur, Spec: source.SpecHash(c.cfg.Sources[c.cur])}
	c.mu.Unlock()
	c.carried = out
	if !act.h.Ask() {
		act.abandon()
		c.flush()
		return
	}
	late := time.NewTimer(handWait)
	defer late.Stop()
	for !act.ended {
		select {
		case b := <-act.ev:
			c.write(b)
		case <-act.done:
			c.drain(act)
			act.finish()
		case <-late.C:
			act.cancel()
		}
	}
	c.flush()
	if out.Handed = act.h.Handed(); out.Handed == nil {
		return
	}
	if c.within != nil { // it did not send anything here either
		out.Session = c.within
	} else if n, ok := c.shape.(*norm.Normalizer); ok {
		if s, ok := n.Session(); ok {
			out.Session = &s
		}
	}
}

// goOn begins with the source that played in the process before, when the
// channel still has it.
func (c *Channel) goOn(from *Carried) {
	i := slices.IndexFunc(c.cfg.Sources, func(s source.Spec) bool { return source.SpecHash(s) == from.Spec })
	if i < 0 {
		from.Close()
		return
	}
	if from.Source < len(c.cfg.Sources) && source.SpecHash(c.cfg.Sources[from.Source]) == from.Spec {
		i = from.Source // a list may name a source twice
	}
	c.cur = i
	if _, ok := c.shape.(*norm.Normalizer); !ok {
		from.Session = nil
	}
	c.from = from
}

// History is what the buffer of a halted channel holds (buffer.History).
func (c *Channel) History() *buffer.History { return c.buf.History() }

// fetchPast puts what the process before had before this channel's first
// packet.
func (c *Channel) fetchPast(get func(soon <-chan struct{}) *buffer.Past) {
	late := time.AfterFunc(pastWait, func() { c.buf.Prepend(nil) })
	defer late.Stop()
	c.buf.Prepend(get(c.wanted))
}

// want: somebody waits for the channel's first start point.
func (c *Channel) want() { c.wants.Do(func() { close(c.wanted) }) }

// goWithin decides with the first data of a handed source: the session goes
// on, or the source had to be opened again and is joined like any other.
func (c *Channel) goWithin() {
	if n, ok := c.shape.(*norm.Normalizer); ok && c.entering.Continued() {
		n.Within(*c.within)
	} else {
		c.shape.NewSession()
	}
	c.within, c.entering = nil, nil
}

// AttachFirst is Attach for a viewer the process before handed over: it goes
// on with the first packet this channel made.
func (c *Channel) AttachFirst(ctx context.Context, wait time.Duration) (*buffer.Reader, func(), error) {
	return c.attach(ctx, wait, c.buf.NewFirstReader)
}

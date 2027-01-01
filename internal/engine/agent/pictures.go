package agent

// Live pictures: a small JPEG of a running channel for the panel, made from
// the newest complete keyframe in the channel's own buffer (package picture).
// Main names the channels (the `pictures` message); each channel is in one
// server's list only.
//
// A picture costs no provider connection and keeps nothing running: a
// channel that does not run here is left out, and reading the buffer is no
// viewer. One FFmpeg at a time decodes one frame, at the lowest priority,
// with a timeout and a size limit, and over time never more than a sixteenth
// of the server's cores; nothing is made while the server is busy. A channel
// whose frames do not decode (encrypted, without a video stream, broken) is
// tried less and less often. A Direct Stream has no output of its own, so it
// has no picture.

import (
	"cmp"
	"context"
	"hash/maphash"
	"os/exec"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/picture"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Timing and limits of the live pictures.
const (
	picTimeout   = 5 * time.Second  // one picture takes no longer
	picRetry     = 10 * time.Second // after the first failure of a channel, then twice as long each time
	picRetryMax  = 15 * time.Minute
	picBusyCPU   = 80               // percent: from here on the server has no time for pictures
	picShare     = 16               // the pictures' part of the cores: one sixteenth
	picIdle      = time.Second      // how often the loop looks when nothing is due
	picEveryMin  = 10 * time.Second // what Main may ask for
	picEveryMax  = 10 * time.Minute
	picToolEvery = time.Minute // how often FFmpeg is looked for
)

// frameSource is a running channel as the pictures need it.
type frameSource interface {
	Keyframe(fields bool) ([]byte, error)
}

// pictures is the scheduler. Its loop's state is used by run alone.
type pictures struct {
	asked atomic.Pointer[uplink.Pictures]
	anew  atomic.Bool  // Main asked for none since the last step: it keeps no pictures either
	cpu   atomic.Int64 // percent, as of the last report

	tool   atomic.Bool
	toolAt time.Time // the report's goroutine

	ready   func() bool                                                 // Main is connected and this process is not handing over
	running func(id string) frameSource                                 // nil: it does not run here
	decode  func(ctx context.Context, frame []byte) ([]byte, error)     // one frame → a JPEG
	send    func(ctx context.Context, channel string, jpg []byte) error // to Main
	fail    func(channel string, tries int, err error)                  // a channel gave no picture
	now     func() time.Time
	cores   int
	busy    int64 // percent of CPU: from here on nothing is made (0 = picBusyCPU)

	seed maphash.Seed
	chs  map[string]*picChannel
}

// picChannel is what the scheduler knows of one channel.
type picChannel struct {
	run   frameSource // the run it is about: another one starts over
	due   time.Time
	fails int    // in a row
	sum   uint64 // the frame sent last
	// fields: a keyframe alone is half a picture here (interlaced video that
	// sends each field on its own)
	fields bool
}

func newPictures(a *Agent) *pictures {
	return &pictures{
		ready: func() bool { return a.lb != nil && !a.ho.frozen() && a.lb.decide().Connected },
		running: func(id string) frameSource {
			a.mu.Lock()
			c := a.running[id]
			a.mu.Unlock()
			if c == nil {
				return nil
			}
			if st := c.Status(); !st.Running || st.ActiveSource < 0 { // an old picture would pass for a new one
				return nil
			}
			return c
		},
		decode: func(ctx context.Context, frame []byte) ([]byte, error) {
			return a.ff.Convert(ctx, picture.Args(), frame, picture.MaxBytes)
		},
		send: func(ctx context.Context, ch string, jpg []byte) error { return a.lb.client.Picture(ctx, ch, jpg) },
		fail: func(ch string, tries int, err error) {
			if tries == 1 {
				a.log.Debug("no live picture", "channel", ch, "err", err)
			}
		},
		now: time.Now, cores: runtime.NumCPU(), seed: maphash.MakeSeed(), chs: map[string]*picChannel{},
	}
}

// ask takes Main's list.
func (p *pictures) ask(m *uplink.Pictures) {
	p.asked.Store(m)
	if m == nil || len(m.Channels) == 0 {
		p.anew.Store(true)
	}
}

// available tells whether FFmpeg is there (the report).
func (p *pictures) available(ffmpeg string) bool {
	if now := p.now(); p.toolAt.IsZero() || now.Sub(p.toolAt) >= picToolEvery {
		_, err := exec.LookPath(ffmpeg)
		p.tool.Store(err == nil)
		p.toolAt = now
	}
	return p.tool.Load()
}

// run makes the pictures until ctx ends.
func (p *pictures) run(ctx context.Context) {
	t := time.NewTimer(picIdle)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		t.Reset(p.step(ctx))
	}
}

// step makes at most one picture, the one that is due longest, and returns
// how long the loop waits before the next.
func (p *pictures) step(ctx context.Context) time.Duration {
	if p.anew.Swap(false) {
		clear(p.chs)
	}
	m := p.asked.Load()
	if m == nil || len(m.Channels) == 0 {
		return picIdle
	}
	if !p.tool.Load() || p.cpu.Load() >= cmp.Or(p.busy, picBusyCPU) || !p.ready() {
		return picIdle
	}
	begin := p.now()
	var id string
	var next *picChannel
	seen := make(map[string]*picChannel, len(m.Channels))
	for _, ch := range m.Channels {
		run := p.running(ch)
		if run == nil {
			continue // its next start begins anew
		}
		c := p.chs[ch]
		if c == nil || c.run != run {
			c = &picChannel{run: run}
		}
		seen[ch] = c
		if !begin.Before(c.due) && (next == nil || c.due.Before(next.due)) {
			id, next = ch, c
		}
	}
	p.chs = seen
	if next == nil {
		return picIdle
	}
	err := p.make(ctx, id, next)
	took := p.now().Sub(begin)
	if err != nil {
		next.fails++
		next.due = p.now().Add(min(picRetry<<min(next.fails-1, 10), picRetryMax))
		p.fail(id, next.fails, err)
	} else {
		next.fails = 0
		every := time.Duration(m.EverySeconds) * time.Second
		next.due = begin.Add(min(max(every, picEveryMin), picEveryMax))
	}
	return took * time.Duration(max(picShare-p.cores, 0)) / time.Duration(max(p.cores, 1))
}

// make makes and sends one picture of a channel.
func (p *pictures) make(ctx context.Context, id string, c *picChannel) error {
	frame, err := c.run.Keyframe(c.fields)
	if err != nil {
		return err
	}
	sum := maphash.Bytes(p.seed, frame)
	if sum == c.sum {
		return nil // no new keyframe since: the panel's picture is as old as it says
	}
	dctx, cancel := context.WithTimeout(ctx, picTimeout)
	defer cancel()
	jpg, err := p.picture(dctx, frame)
	if err != nil && !c.fields && dctx.Err() == nil {
		both, ferr := c.run.Keyframe(true)
		if ferr != nil {
			return err
		}
		if jpg, ferr = p.picture(dctx, both); ferr != nil {
			return err
		}
		c.fields, err = true, nil
		sum = 0 // the next one is compared with both fields
	}
	if err != nil {
		return err
	}
	if err := p.send(ctx, id, jpg); err != nil {
		return err
	}
	c.sum = sum
	return nil
}

// picture decodes one frame; what comes out is a picture as the panel takes it.
func (p *pictures) picture(ctx context.Context, frame []byte) ([]byte, error) {
	jpg, err := p.decode(ctx, frame)
	if err != nil {
		return nil, err
	}
	return jpg, picture.Check(jpg)
}

package agent

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Pushes: channels this server sends on to other platforms (channel.Push in
// Main's list, protocol 28). Like a recorder a push keeps its channel running
// and reads its output; its own FFmpeg publishes it (ffsrc.Push). A push that
// fails is tried again after a pause that grows to a minute.

const (
	pushPauseMin = 5 * time.Second
	pushPauseMax = time.Minute
	// pushGood: a push that ran this long starts with the short pause again.
	pushGood = time.Minute
)

type pusher struct {
	a   *Agent
	ctx context.Context
	end context.CancelFunc
	wg  sync.WaitGroup
	min time.Duration // pushPauseMin; tests shorten it

	mu     sync.Mutex
	closed bool
	m      map[int64]*push
}

type push struct {
	id     int64
	ch     string
	url    string
	cancel context.CancelFunc
	done   chan struct{}

	mu    sync.Mutex
	state string
	since time.Time
	err   string
	size  int64 // sent by the running FFmpeg
	total int64 // by the ones before it
}

func (p *push) set(state, err string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if state != p.state {
		p.state, p.since = state, time.Now()
	}
	p.err = err
}

// StartPushes starts sending the channels that are to be pushed from here;
// later lists start and stop them.
func (a *Agent) StartPushes() {
	p := &pusher{a: a, m: map[int64]*push{}, min: pushPauseMin}
	p.ctx, p.end = context.WithCancel(a.ctx)
	a.pushP.Store(p)
	p.sync()
}

// sync applies the channel list.
func (p *pusher) sync() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	want := map[int64]*push{}
	for id, c := range p.a.tab().configs {
		if c.Direct() {
			continue
		}
		for _, t := range c.Push {
			want[t.ID] = &push{id: t.ID, ch: id, url: t.URL}
		}
	}
	prev := map[int64]chan struct{}{}
	for id, x := range p.m {
		if w := want[id]; w != nil && w.ch == x.ch && w.url == x.url {
			delete(want, id) // goes on
			continue
		}
		x.cancel()
		prev[id] = x.done
		delete(p.m, id)
	}
	for id, x := range want {
		var ctx context.Context
		ctx, x.cancel = context.WithCancel(p.ctx)
		x.done, x.state, x.since = make(chan struct{}), uplink.PushStarting, time.Now()
		p.m[id] = x
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			defer close(x.done)
			if before := prev[id]; before != nil { // a platform takes one sender per key
				<-before
			}
			p.run(ctx, x)
		}()
	}
}

// close ends the pushes and waits for them.
func (p *pusher) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.end()
	p.wg.Wait()
}

func (p *pusher) run(ctx context.Context, x *push) {
	log := p.a.log.With("channel", x.ch, "push", x.id)
	pause := p.min
	for ctx.Err() == nil {
		began := time.Now()
		err := p.send(ctx, x)
		if ctx.Err() != nil {
			return
		}
		x.mu.Lock()
		x.total, x.size = x.total+x.size, 0
		x.mu.Unlock()
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		x.set(uplink.PushFailed, msg)
		if time.Since(began) >= pushGood {
			pause = p.min
		}
		log.Warn("push ended, tried again", "err", msg, "in", pause)
		t := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		pause = min(pause*2, pushPauseMax)
	}
}

// send pushes until it fails.
func (p *pusher) send(ctx context.Context, x *push) error {
	if p.a.lb != nil && p.a.lb.decide().Stop {
		return errPushStopped
	}
	ch, err := p.a.channel(x.ch)
	if err != nil {
		return err
	}
	release := ch.Hold()
	defer release()
	rd, err := ch.Tap(ctx, p.a.StartWait)
	if err != nil {
		return errPushNoPicture
	}
	return p.a.ff.Push(ctx, x.url, func(ctx context.Context, b []byte) (int, error) { return rd.Read(ctx, b, p.a.GapClose) }, func(n int64) {
		x.mu.Lock()
		x.size = n
		x.mu.Unlock()
		x.set(uplink.PushSending, "")
	})
}

type pushError string

func (e pushError) Error() string { return string(e) }

const (
	errPushStopped   = pushError("the server is not to run channels now")
	errPushNoPicture = pushError("the channel has no picture")
)

// pushReport is the pushes for the report.
func (a *Agent) pushReport() []uplink.PushState {
	p := a.pushP.Load()
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]uplink.PushState, 0, len(p.m))
	for _, x := range p.m {
		x.mu.Lock()
		out = append(out, uplink.PushState{ID: x.id, Channel: x.ch, State: x.state, Since: x.since, Error: x.err, Bytes: x.total + x.size})
		x.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

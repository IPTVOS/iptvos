package agent

import (
	"cmp"
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ffsrc"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// Pushes: channels this server sends on to other platforms (uplink.MsgPushes,
// protocol 28). Like a recorder a push keeps its channel running and reads its
// output; its own FFmpeg publishes it (ffsrc.Push). A push that fails is tried
// again after a pause that grows to a minute. Without a word from Main all end
// after uplink.PushLinkless: Main may give them to another server.

const (
	pushPauseMin = 5 * time.Second
	pushPauseMax = time.Minute
	// pushGood: a push that ran this long starts with the short pause again.
	pushGood = 5 * time.Minute
)

type pusher struct {
	a   *Agent
	ctx context.Context
	end context.CancelFunc
	wg  sync.WaitGroup
	min time.Duration

	mu     sync.Mutex
	closed bool
	m      map[int64]*push
	ending map[string]chan struct{} // the last push to an address, until it has ended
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

// StartPushes lets Main's pushes run from here on (SetPushes).
func (a *Agent) StartPushes() {
	p := &pusher{a: a, m: map[int64]*push{}, ending: map[string]chan struct{}{}, min: cmp.Or(a.pushMin, pushPauseMin)}
	p.ctx, p.end = context.WithCancel(a.ctx)
	a.pushP.Swap(p).close()
	p.sync() // the list may have come before, or is from before a failed upgrade
	if a.lb != nil {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			p.watch(a.lb.client.LastContact)
		}()
	}
}

// SetPushes applies Main's list of pushes.
func (a *Agent) SetPushes(list []uplink.PushTarget) {
	a.pushWant.Store(&list)
	a.pushP.Load().sync()
}

// watch ends the pushes while Main is out of reach.
func (p *pusher) watch(contact func() time.Time) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-t.C:
		}
		if time.Since(contact()) > uplink.PushLinkless {
			p.mu.Lock()
			n := len(p.m)
			p.mu.Unlock()
			if n > 0 {
				p.a.log.Warn("pushes ended: no contact with Main", "count", n)
				p.a.SetPushes(nil)
			}
		}
	}
}

// sync makes the pushes those of the list: what is not in it ends.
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
	if list := p.a.pushWant.Load(); list != nil {
		for _, t := range *list {
			want[t.ID] = &push{id: t.ID, ch: t.Channel, url: t.URL}
		}
	}
	for url, done := range p.ending {
		select {
		case <-done:
			delete(p.ending, url)
		default:
		}
	}
	prev := map[int64]chan struct{}{}
	for id, x := range p.m {
		if w := want[id]; w != nil && w.ch == x.ch && w.url == x.url {
			delete(want, id) // goes on
			continue
		}
		x.cancel()
		prev[id], p.ending[x.url] = x.done, x.done
		delete(p.m, id)
	}
	for id, x := range want {
		var ctx context.Context
		ctx, x.cancel = context.WithCancel(p.ctx)
		x.done, x.state, x.since = make(chan struct{}), uplink.PushStarting, time.Now()
		p.m[id] = x
		p.wg.Add(1)
		before := []chan struct{}{prev[id], p.ending[x.url]}
		go func() {
			defer p.wg.Done()
			defer close(x.done)
			for _, done := range before { // a platform takes one sender per key
				if done != nil {
					<-done
				}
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
		if errors.Is(err, ffsrc.ErrPushChanged) { // another source: again at once, for its codecs
			log.Info("push starts again: the channel's codecs changed")
			continue
		}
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

const errPushNoPicture = pushError("the channel has no picture")

// Pushes is how the pushes do, for the report.
func (a *Agent) Pushes() []uplink.PushState {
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

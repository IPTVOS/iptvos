package agent

// What the channels' buffers held when an update stopped them goes to the
// next process, so that a viewer who changes to a running channel then gets
// its last keyframes at once, as before the update (buffer/past.go). The
// update does not wait for it: the old process keeps the memory, and the new
// one fetches it over one local socket, channel after channel, the ones a
// viewer waits for first. After a failed update the channels that start again
// get it in the same process.

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
)

// CapPast is the capability to fetch it.
const CapPast = "past"

const (
	pastIdle  = 10 * time.Second // nobody asks any more: the memory goes back
	pastPiece = 10 * time.Second // one channel's, at most
	pastMax   = 1 << 30
)

// pastAsk is the message on the socket, new to old.
type pastAsk struct {
	Channel string `json:"channel"`
}

// pasts is the old process's side.
type pasts struct {
	mu   sync.Mutex
	held map[string]*buffer.History
	conn net.Conn      // nil: the next process does not fetch it
	done chan struct{} // closed when it has fetched what it wanted
	over bool          // the next process serves: nothing is needed twice
}

// hold keeps what the halted channels' buffers hold. offer: the other end of
// the socket is returned for the next process.
func (p *pasts) hold(chs []*channel.Channel, offer bool) (theirs []upgrade.HandedConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.held, p.over = map[string]*buffer.History{}, false
	for _, c := range chs {
		if h := c.History(); h != nil {
			p.held[c.Config().ID] = h
		}
	}
	if !offer || len(p.held) == 0 {
		return nil
	}
	mine, other, err := localPair()
	if err != nil {
		return nil // new viewers wait for a keyframe
	}
	p.conn, p.done = mine, make(chan struct{})
	go p.serve(mine, p.done)
	return []upgrade.HandedConn{{Meta: connMeta{Past: true}.json(), File: other}}
}

func (p *pasts) serve(conn net.Conn, done chan struct{}) {
	defer close(done)
	defer conn.Close()
	for dec := json.NewDecoder(conn); ; {
		var m pastAsk
		if dec.Decode(&m) != nil {
			return
		}
		p.mu.Lock()
		h := p.held[m.Channel]
		p.mu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(pastPiece))
		if h.Send(conn) != nil {
			return
		}
		p.mu.Lock()
		if p.over {
			delete(p.held, m.Channel)
			h.Close()
		}
		p.mu.Unlock()
	}
}

// drop gives all of it back.
func (p *pasts) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, h := range p.held {
		h.Close()
	}
	p.held = nil
}

// finish is called when the next process serves.
func (p *pasts) finish() {
	p.mu.Lock()
	p.over = true
	conn, done := p.conn, p.done
	p.mu.Unlock()
	if conn == nil {
		p.drop()
		return
	}
	go func() {
		p.wait(3 * pastIdle)
		conn.Close()
		<-done
		p.drop()
	}()
}

// wait waits at most d until the next process has what it wants.
func (p *pasts) wait(d time.Duration) {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-time.After(d):
	}
}

// back is called after a failed update, when the next process is gone: the
// channels that start again fetch it here.
func (p *pasts) back() map[string]func(<-chan struct{}) *buffer.Past {
	p.mu.Lock()
	conn, done := p.conn, p.done
	p.conn, p.done = nil, nil
	p.mu.Unlock()
	if conn != nil {
		conn.Close()
		<-done
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	held := p.held
	p.held = nil
	get := map[string]func(<-chan struct{}) *buffer.Past{}
	for id, h := range held {
		var once sync.Once
		left := time.AfterFunc(pastIdle, func() { once.Do(h.Close) })
		get[id] = func(<-chan struct{}) (past *buffer.Past) {
			left.Stop()
			once.Do(func() {
				defer h.Close()
				r, w := io.Pipe()
				go func() { w.CloseWithError(h.Send(w)) }()
				past, _ = buffer.ReadPast(r, pastMax)
				_, _ = io.Copy(io.Discard, r) // Send has ended
			})
			return past
		}
	}
	return get
}

// pastLoader is the new process's side.
type pastLoader struct {
	conn net.Conn
	asks chan *pastWaiter
	gone chan struct{} // no more of it
}

type pastWaiter struct {
	id   string
	soon <-chan struct{} // closed: a viewer waits
	got  chan *buffer.Past
}

func (w *pastWaiter) urgent() bool {
	select {
	case <-w.soon:
		return true
	default:
		return false
	}
}

// loadPasts fetches what n channels held through f.
func loadPasts(ctx context.Context, f *os.File, n int) *pastLoader {
	conn, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return nil
	}
	l := &pastLoader{conn: conn, asks: make(chan *pastWaiter), gone: make(chan struct{})}
	go l.run(ctx, n)
	return l
}

// get is channel.Carried.Past for channel id.
func (l *pastLoader) get(id string) func(<-chan struct{}) *buffer.Past {
	return func(soon <-chan struct{}) *buffer.Past {
		w := &pastWaiter{id: id, soon: soon, got: make(chan *buffer.Past, 1)}
		select {
		case l.asks <- w:
			return <-w.got
		case <-l.gone:
			return nil
		}
	}
}

func (l *pastLoader) run(ctx context.Context, n int) {
	var wait []*pastWaiter
	defer func() {
		close(l.gone)
		l.conn.Close()
		for _, w := range wait {
			w.got <- nil
		}
	}()
	idle := time.NewTimer(pastIdle)
	defer idle.Stop()
	for n > 0 {
		var w *pastWaiter
		if len(wait) == 0 {
			select {
			case w = <-l.asks:
			case <-idle.C:
				return
			case <-ctx.Done():
				return
			}
		} else {
			select {
			case w = <-l.asks:
			default:
			}
		}
		if w != nil {
			wait = append(wait, w)
			continue // whoever asks is heard before the next one is fetched
		}
		i := max(0, slices.IndexFunc(wait, (*pastWaiter).urgent))
		w = wait[i]
		_ = l.conn.SetDeadline(time.Now().Add(pastPiece))
		if json.NewEncoder(l.conn).Encode(pastAsk{Channel: w.id}) != nil {
			return
		}
		p, err := buffer.ReadPast(l.conn, pastMax)
		if err != nil {
			return
		}
		wait = slices.Delete(wait, i, i+1)
		w.got <- p
		n--
		idle.Reset(pastIdle)
	}
}

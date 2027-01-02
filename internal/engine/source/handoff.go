package source

// A source read in the agent moves to the next agent process without a second
// connection at the provider (docs/stream-engine.md, Phase 4).
//
// HTTP MPEG-TS: the connection itself goes (its descriptor), with the bytes
// that were read and not used and the state of the body's framing. net/http
// does not tell where it stands in an answer, so the dialer wraps the
// connection (wire): it follows the body beside net/http and keeps the last
// bytes of it. What net/http has read and not handed out is what the wire
// counted more than the reader got.
//
// HLS: the position goes (hls_handoff.go).
//
// A source a worker process reads stays there; what goes is the local socket
// it sends on (worker/handoff.go).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// ErrHanded ends a session whose source went to the next process.
var ErrHanded = errors.New("handed to the next process")

// SpecHash identifies a source's settings (URL and headers).
func SpecHash(s Spec) string {
	b, _ := json.Marshal(s) // map keys come out sorted
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// HandedState is what the next process needs to go on reading, beside the
// descriptor. Fields are only added.
type HandedState struct {
	Kind string `json:"kind"` // kindTS or kindHLS
	Spec string `json:"spec"` // SpecHash of what was opened

	// MPEG-TS: the descriptor is the source's connection
	Rest    []byte        `json:"rest,omitempty"` // the body as far as it was read and not used
	Framing framing       `json:"framing"`        // of what comes next on the connection
	Grid    ts.Grid       `json:"grid"`
	Burst   time.Duration `json:"burst,omitempty"` // how much the source sends ahead (quiet.go)

	// HLS: the descriptor is a local socket with what was downloaded
	HLS *handedHLS `json:"hls,omitempty"`

	// A worker's session: the descriptor is the local socket it sends on, Rest
	// the piece of a packet that was read from it
	Worker  string `json:"worker,omitempty"`
	Session string `json:"session,omitempty"`
}

// Kinds of HandedState.
const (
	kindTS  = "ts"
	kindHLS = "hls"
	// KindWorker is a session of a worker process.
	KindWorker = "worker"
)

// Handed is a source on its way between two processes.
type Handed struct {
	State HandedState
	File  *os.File
	// Tail: closed when this process has passed on all it still had; nil:
	// nothing is left to pass on. Stop ends that early.
	Tail <-chan struct{}
	Stop func()
}

// Close gives the source up: its connection ends, nothing more is read.
func (h *Handed) Close() {
	if h == nil {
		return
	}
	if h.File != nil {
		h.File.Close()
		h.File = nil
	}
	if h.Stop != nil {
		h.Stop()
	}
}

// Handoff lets a session leave this process (Ask), and a session begin where
// one of the process before ended (From). Put it into the session's context
// with WithHandoff.
type Handoff struct {
	From *Handed // taken by the first session that reads the same source; any other closes it

	mu    sync.Mutex
	leave func() bool // ends the session's reading at once; nil: the source cannot be handed
	asked bool
	went  bool
	out   *Handed
}

type handoffKey struct{}

// WithHandoff makes the session run with ctx one that can be handed over.
func WithHandoff(ctx context.Context, h *Handoff) context.Context {
	return context.WithValue(ctx, handoffKey{}, h)
}

// WithoutHandoff takes it out again: the session stays in this process.
func WithoutHandoff(ctx context.Context) context.Context { return WithHandoff(ctx, nil) }

func handoffOf(ctx context.Context) *Handoff {
	h, _ := ctx.Value(handoffKey{}).(*Handoff)
	return h
}

// Ask makes the session end with ErrHanded; its sink may still get what was
// read. false: the source cannot be handed, the session goes on.
func (h *Handoff) Ask() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.leave == nil || h.asked {
		return h.asked
	}
	h.asked = h.leave()
	return h.asked
}

// Handed is the source after the session ended with ErrHanded.
func (h *Handoff) Handed() *Handed {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.out
}

// settle waits until an Ask that is under way is decided.
func (h *Handoff) settle() {
	if h != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
	}
}

// offer says that the session can be handed from now on, by leave; nil: it no
// longer can.
func (h *Handoff) offer(leave func() bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.leave = leave
	h.mu.Unlock()
}

// Offer and Give are for a session that is read in another process (package
// worker).
func (h *Handoff) Offer(leave func() bool) { h.offer(leave) }

// Give is what goes to the next process (Offer).
func (h *Handoff) Give(out *Handed) { h.give(out) }

// HandoffOf is the handoff of the session that runs with ctx (nil: none).
func HandoffOf(ctx context.Context) *Handoff { return handoffOf(ctx) }

// FromWorker tells whether From is a worker's session.
func (h *Handoff) FromWorker() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.From != nil && h.From.State.Kind == KindWorker
}

// TakeWorker is the worker's session the process before handed over when its
// source is spec; go on with it (Went), or Close it.
func (h *Handoff) TakeWorker(spec string) *Handed {
	if !h.FromWorker() {
		return nil
	}
	h.mu.Lock()
	from := h.From
	h.From = nil
	h.mu.Unlock()
	if from.State.Spec != spec || from.File == nil {
		from.Close()
		return nil
	}
	return from
}

// Went: the session goes on with what TakeWorker returned.
func (h *Handoff) Went() {
	h.mu.Lock()
	h.went = true
	h.mu.Unlock()
}

func (h *Handoff) give(out *Handed) {
	h.mu.Lock()
	h.out = out
	h.mu.Unlock()
}

// Continued tells whether the session goes on with From, from its first data
// on. false: it opened the source anew.
func (h *Handoff) Continued() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.went
}

// Drop closes From when no session took it.
func (h *Handoff) Drop() {
	h.mu.Lock()
	from := h.From
	h.From = nil
	h.mu.Unlock()
	from.Close()
}

// take is the source the process before handed over when it is spec; another
// one is closed: its connection must be gone before a new one is opened.
func (h *Handoff) take(spec string) *Handed {
	if h == nil {
		return nil
	}
	h.mu.Lock()
	from := h.From
	h.From = nil
	h.mu.Unlock()
	if from == nil {
		return nil
	}
	ok := from.State.Spec == spec && from.File != nil
	switch from.State.Kind {
	case kindTS:
	case kindHLS:
		ok = ok && from.State.HLS != nil
	default:
		ok = false
	}
	if !ok {
		from.Close()
		return nil
	}
	h.mu.Lock()
	h.went = true
	h.mu.Unlock()
	return from
}

// movable is an answer's body whose connection can go to the next process.
type movable interface {
	io.ReadCloser
	// detach copies the connection's descriptor and ends the Read that waits.
	detach() (*os.File, error)
	// rest is the body beyond the first consumed bytes as far as it was read,
	// and the framing of what follows; false: it is not known.
	rest(consumed int64) ([]byte, framing, bool)
}

// wireKeep is how much of a body a wire keeps: more than net/http ever holds
// back (its read buffer is 4 KB).
const wireKeep = 16 << 10

// wire is a connection whose answer's body is followed (see above).
type wire struct {
	net.Conn

	mu    sync.Mutex
	head  []byte // the answer as far as its body's framing is not known yet
	began bool   // head begins with the body
	known bool   // f is the body's framing
	lost  bool   // the answer could not be followed
	f     framing
	total int64  // bytes of the body so far
	tail  []byte // its last ones
}

// wired wraps a dialer so that the sessions that can be handed over know
// their connection's state.
func wired(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		c, err := dial(ctx, network, address)
		if err != nil || handoffOf(ctx) == nil {
			return c, err
		}
		return &wire{Conn: c}, nil
	}
}

func (w *wire) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if n > 0 {
		w.mu.Lock()
		w.note(p[:n])
		w.mu.Unlock()
	}
	return n, err
}

// note follows the answer through b (w.mu held).
func (w *wire) note(b []byte) {
	switch {
	case w.lost:
	case w.known:
		w.follow(b)
	default:
		if w.head = append(w.head, b...); len(w.head) > 4*wireKeep { // not read as a stream
			w.lost, w.head = true, nil
			return
		}
		for !w.began {
			end, size := headerEnd(w.head)
			if end < 0 {
				return
			}
			informational := len(w.head) > 9 && w.head[9] == '1' // "HTTP/1.1 100 Continue": the answer follows
			w.head = w.head[end+size:]
			w.began = !informational
		}
	}
}

// headerEnd finds the empty line that ends an answer's header.
func headerEnd(b []byte) (at, size int) {
	for i := 0; i < len(b); i++ {
		if b[i] != '\n' {
			continue
		}
		if i+1 < len(b) && b[i+1] == '\n' {
			return i, 2
		}
		if i+2 < len(b) && b[i+1] == '\r' && b[i+2] == '\n' {
			return i, 3
		}
	}
	return -1, 0
}

func (w *wire) follow(b []byte) {
	err := w.f.each(b, func(p []byte) {
		w.total += int64(len(p))
		if len(p) >= wireKeep {
			w.tail = append(w.tail[:0], p[len(p)-wireKeep:]...)
			return
		}
		if len(w.tail)+len(p) > 2*wireKeep {
			w.tail = append(w.tail[:0], w.tail[len(w.tail)-wireKeep:]...)
		}
		w.tail = append(w.tail, p...)
	})
	w.lost = err != nil // the body ended: there is nothing to hand over
}

// start tells the framing of the answer's body, before it is read.
func (w *wire) start(f framing) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.f, w.known = f, true
	if !w.began {
		w.lost = true
		return
	}
	head := w.head
	w.head = nil
	w.follow(head)
}

func (w *wire) detach() (*os.File, error) { return detach(w.Conn) }

func (w *wire) rest(consumed int64) ([]byte, framing, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := w.total - consumed
	if w.lost || !w.known || n < 0 || n > int64(len(w.tail)) {
		return nil, framing{}, false
	}
	return slices.Clone(w.tail[int64(len(w.tail))-n:]), w.f, true
}

// detach copies conn's descriptor, then ends the Read that waits on conn.
func detach(conn net.Conn) (*os.File, error) {
	if c, ok := conn.(*icyConn); ok {
		conn = c.Conn
	}
	c, ok := conn.(interface{ File() (*os.File, error) })
	if !ok {
		return nil, errors.New("the connection has no descriptor")
	}
	f, err := c.File()
	if err != nil {
		return nil, err
	}
	if err := conn.SetReadDeadline(time.Unix(1, 0)); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// answered is an answer whose body net/http reads and whose connection is w.
type answered struct {
	io.ReadCloser
	w *wire
}

func (a answered) detach() (*os.File, error) { return a.w.detach() }
func (a answered) rest(consumed int64) ([]byte, framing, bool) {
	return a.w.rest(consumed)
}

// lookedAt is an answer whose first bytes were read to tell what it is: they
// come again, then the rest.
type lookedAt struct {
	movable
	ahead []byte
	read  int64 // bytes taken from movable
}

func (l *lookedAt) Read(p []byte) (int, error) {
	if len(l.ahead) > 0 {
		n := copy(p, l.ahead)
		l.ahead = l.ahead[n:]
		return n, nil
	}
	n, err := l.movable.Read(p)
	l.read += int64(n)
	return n, err
}

func (l *lookedAt) rest(int64) ([]byte, framing, bool) {
	b, f, ok := l.movable.rest(l.read)
	return append(slices.Clone(l.ahead), b...), f, ok
}

// connOf notes the connection that answers a request made with the context.
func connOf(ctx context.Context, conn *net.Conn) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(i httptrace.GotConnInfo) { *conn = i.Conn }})
}

// bodyOf is the body of resp: a movable one when its connection conn can be
// handed over (plain HTTP/1.x over this reader's own dialer).
func bodyOf(resp *http.Response, conn net.Conn) io.ReadCloser {
	w, ok := conn.(*wire)
	if !ok || resp.ProtoMajor != 1 {
		return resp.Body
	}
	f := framing{Kind: untilClose}
	switch {
	case len(resp.TransferEncoding) == 1 && resp.TransferEncoding[0] == "chunked":
		f = framing{Kind: byChunks}
	case len(resp.TransferEncoding) > 0:
		return resp.Body
	case resp.ContentLength >= 0:
		f = framing{Kind: byLength, Left: resp.ContentLength}
	}
	w.start(f)
	return answered{resp.Body, w}
}

// handedBody reads on where the process before stopped.
type handedBody struct {
	conn net.Conn
	pend []byte
	f    framing
	err  error
}

func newHandedBody(h *Handed) (*handedBody, error) {
	conn, err := net.FileConn(h.File)
	h.File.Close()
	h.File = nil
	if err != nil {
		return nil, err
	}
	return &handedBody{conn: conn, pend: h.State.Rest, f: h.State.Framing}, nil
}

func (b *handedBody) Read(p []byte) (int, error) {
	if len(b.pend) > 0 {
		n := copy(p, b.pend)
		b.pend = b.pend[n:]
		return n, nil
	}
	for b.err == nil && len(p) > 0 {
		n, err := b.conn.Read(p)
		got := 0
		ferr := b.f.each(p[:n], func(d []byte) { got += copy(p[got:], d) }) // d never lies before p[got:]
		switch {
		case ferr != nil:
			b.err = ferr
		case errors.Is(err, io.EOF) && b.f.Kind != untilClose:
			b.err = io.ErrUnexpectedEOF
		default:
			b.err = err
		}
		if got > 0 {
			return got, nil
		}
	}
	return 0, b.err
}

func (b *handedBody) Close() error { return b.conn.Close() }

func (b *handedBody) detach() (*os.File, error) { return detach(b.conn) }

func (b *handedBody) rest(int64) ([]byte, framing, bool) {
	ok := b.err == nil || errors.Is(b.err, os.ErrDeadlineExceeded)
	return slices.Clone(b.pend), b.f, ok
}

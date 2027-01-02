// Package pace sends a movie or an episode at about the speed it is watched
// at instead of as fast as the player can read: a fast start, then a
// multiple of the film's own bitrate. A program that copies the file takes a
// share of the film's length for it and does not fill the server's network
// line.
//
// The rule above all others: a viewer never notices. So a title is paced
// only when its bitrate is known for certain (its size and a length measured
// on the file itself, and a bitrate a film can have); in doubt it goes out
// as fast as it is read.
//
// A viewer has one budget for a title, whatever the number of connections
// and Range requests it is read with (Set, by the caller's key):
//
//   - The budget starts full: StartSeconds of film go out at once, so the
//     film starts and the player's buffer fills as without pacing.
//   - It fills again at the film's bitrate times the operator's multiple, up
//     to the same size: a player that reads more slowly than that, which
//     every player does that plays, has it full and rides out the film's
//     loud scenes on it.
//   - Every new request starts at once and gets SeekSeconds of film at once
//     when the budget holds less: a skip is as fast as without pacing. A
//     viewer has seekStock of these and gets one back every seekEvery,
//     enough for somebody who holds the skip key down.
//   - A short answer (an index at the end of the file) is never held back.
//     It draws on the budget all the same, and only a little beyond it.
//   - Two sessions on one budget (two viewers of a line behind one address
//     on the same film) fill it twice as fast.
//
// Waiting costs a timer a few times a second per viewer that reads faster
// than its rate and nothing for all others.
package pace

import (
	"context"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// MinBitrate and MaxBitrate (bytes per second; 1 and 150 Mbit/s): a
	// bitrate outside is not a film's but a wrong size or length, and the
	// title is not paced.
	MinBitrate = 1_000_000 / 8
	MaxBitrate = 150_000_000 / 8

	// StartSeconds of film go out at once, and at least minStart bytes (a
	// large index at the end of a file and the first pictures). It is also
	// what a viewer has in reserve for scenes far above the film's average
	// bitrate: three minutes of film.
	StartSeconds = 180
	minStart     = 32 << 20
	// SeekSeconds of film go out at once with a new request, at least
	// minSeek: more than a player needs to show the picture after a skip.
	SeekSeconds = 6
	minSeek     = 2 << 20
	// seekStock and seekEvery: sixty skips in a row, and one a second for
	// ever. A program that asks for a file in pieces gains SeekSeconds of
	// film a second by it at most.
	seekStock = 60
	seekEvery = time.Second

	// small: an answer of at most this many bytes is never held back, as
	// long as the budget is not overdrawn by more than overdraft of its rate.
	small     = 1 << 20
	overdraft = 2 * time.Second
	// quantum: a held answer goes on once this much of its rate has come
	// together, so a paced viewer wakes its connection four times a second
	// and not once per packet.
	quantum = 250 * time.Millisecond
	// maxWait: a held answer looks at the setting again at least this often,
	// so switching the pace off reaches it at once.
	maxWait = time.Second
)

// Title is what a title is paced by: its file's size in bytes and its
// length, both as measured on the file itself. 0: not known.
type Title struct {
	Size       int64
	DurationMS int64
}

// Rate is the title's bytes per second of film; 0: not known for certain,
// the title is not paced.
func (t Title) Rate() float64 {
	if t.Size <= 0 || t.DurationMS <= 0 {
		return 0
	}
	r := float64(t.Size) * 1000 / float64(t.DurationMS)
	if r < MinBitrate || r > MaxBitrate {
		return 0
	}
	return r
}

// Viewer is the part of a viewer's address a budget's key is made of: an
// IPv6 address by its /64 network, which is what one home has.
func Viewer(ip netip.Addr) string {
	ip = ip.Unmap()
	if ip.Is6() {
		if p, err := ip.Prefix(64); err == nil {
			return p.Addr().String()
		}
	}
	return ip.String()
}

// limiter is a viewer's budget for a title.
type limiter struct {
	mu      sync.Mutex
	film    float64   // bytes per second of film
	mult    int       // the multiple it fills at
	tokens  float64   // bytes that may go out now (negative: owed)
	seeks   float64   // new requests that may still start full
	at      time.Time // tokens and seeks as of
	started bool
	open    map[string]int // the sessions with an answer on its way
}

// viewers: how many sessions read on the budget now, at least one.
func (l *limiter) viewers() float64 { return float64(max(1, len(l.open))) }
func (l *limiter) rate() float64    { return l.film * float64(l.mult) * l.viewers() }
func (l *limiter) start() float64   { return max(minStart, l.film*StartSeconds) * l.viewers() }
func (l *limiter) seek() float64    { return max(minSeek, l.film*SeekSeconds) }

// fill adds what came together since the last call (l.mu held).
func (l *limiter) fill(now time.Time) {
	if dt := now.Sub(l.at).Seconds(); dt > 0 {
		l.tokens = min(l.start(), l.tokens+l.rate()*dt)
		l.seeks = min(seekStock, l.seeks+dt/seekEvery.Seconds())
	}
	l.at = now
}

// begin starts an answer of length bytes (-1: not known) to the session who.
func (l *limiter) begin(film float64, mult int, who string, length int64, now time.Time) (short bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	short = length >= 0 && length <= small
	if !l.started {
		l.film, l.mult = film, mult
		l.started, l.at, l.tokens, l.seeks = true, now, l.start(), seekStock
	} else {
		l.fill(now)
		l.film, l.mult = film, mult
	}
	if short {
		return true
	}
	if l.open == nil {
		l.open = map[string]int{}
	}
	l.open[who]++
	if l.tokens < l.seek() && l.seeks >= 1 {
		l.seeks--
		l.tokens = l.seek()
	}
	return false
}

// end: a long answer to the session who is over.
func (l *limiter) end(who string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open[who]--; l.open[who] <= 0 {
		delete(l.open, who)
	}
}

// take draws n bytes and says how long their answer has to wait first. The
// first bytes of an answer never wait: every request starts at once.
func (l *limiter) take(n, mult int, short, first bool, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill(now)
	l.mult = mult
	l.tokens -= float64(n)
	if first {
		return 0
	}
	return l.owed(short)
}

// wait says how long an answer that drew its bytes already still has to wait.
func (l *limiter) wait(mult int, short bool, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill(now)
	l.mult = mult
	return l.owed(short)
}

func (l *limiter) owed(short bool) time.Duration {
	rate := l.rate()
	floor := 0.0
	if short {
		floor = -rate * overdraft.Seconds()
	}
	if l.tokens >= floor || rate <= 0 {
		return 0
	}
	return time.Duration((floor - l.tokens + rate*quantum.Seconds()) / rate * float64(time.Second))
}

// back returns bytes that were drawn and never went out.
func (l *limiter) back(n int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.tokens = min(l.start(), l.tokens+float64(n))
}

// idle: nobody reads on the budget and it is what a new one would be.
func (l *limiter) idle(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill(now)
	return len(l.open) == 0 && l.tokens >= l.start() && l.seeks >= seekStock
}

// Set holds the viewers' budgets. The zero value is ready.
type Set struct {
	mu    sync.Mutex
	m     map[string]*limiter
	swept time.Time
}

// sweepEvery: how often budgets that are full again are dropped. A viewer
// who comes back gets a new one, which is the same.
const sweepEvery = time.Minute

func (s *Set) get(key string, now time.Time) *limiter {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*limiter{}
	}
	if now.Sub(s.swept) >= sweepEvery {
		s.swept = now
		for k, l := range s.m {
			if l.idle(now) {
				delete(s.m, k)
			}
		}
	}
	l := s.m[key]
	if l == nil {
		l = &limiter{}
		s.m[key] = l
	}
	return l
}

// Len is the number of budgets held (tests, metrics).
func (s *Set) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}

// Writer paces the body of one answer of the title t to the viewer named by
// key, on the budget that viewer has for the title; who is the viewer's
// session. multiple is asked with every write (0: as fast as it is read), so
// a changed setting reaches an answer on its way. ctx ends a wait. Call End
// when the answer is over.
func (s *Set) Writer(ctx context.Context, w http.ResponseWriter, key, who string, t Title, multiple func() int) *Writer {
	return &Writer{ResponseWriter: w, ctx: ctx, set: s, key: key, who: who, t: t, multiple: multiple, off: -1}
}

// Writer is an answer that is paced.
type Writer struct {
	http.ResponseWriter
	// Sent, when set, is told what went out: the bytes' place in the file
	// (-1: not known) and their number.
	Sent func(offset int64, n int)

	ctx      context.Context
	set      *Set
	key, who string
	t        Title
	multiple func() int
	status   int
	wrote    bool
	off      int64 // where in the file the next byte is from; -1: not known
	lim      *limiter
	short    bool
	timer    *time.Timer
}

// SetSize tells the file's size when it is known only once its source
// answered. Call it before the body is written.
func (w *Writer) SetSize(n int64) { w.t.Size = n }

// SetDuration tells the title's length likewise.
func (w *Writer) SetDuration(ms int64) { w.t.DurationMS = ms }

// Size is the file's size as the writer knows it.
func (w *Writer) Size() int64 { return w.t.Size }

func (w *Writer) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// offset reads from the answer's header where in the file its body begins.
func (w *Writer) offset() int64 {
	switch w.status {
	case 0, http.StatusOK:
		return 0
	case http.StatusPartialContent:
		v, ok := strings.CutPrefix(w.Header().Get("Content-Range"), "bytes ")
		if !ok {
			return -1
		}
		first, _, _ := strings.Cut(v, "-")
		if n, err := strconv.ParseInt(first, 10, 64); err == nil {
			return n
		}
	}
	return -1
}

func (w *Writer) Write(b []byte) (int, error) {
	first := !w.wrote
	if first {
		w.wrote = true
		w.off = w.offset()
	}
	mult, film := 0, 0.0
	if w.multiple != nil {
		mult = w.multiple()
	}
	if mult > 0 {
		film = w.t.Rate()
	}
	if mult <= 0 || film <= 0 {
		return w.pass(b, 0)
	}
	now := time.Now()
	if w.lim == nil {
		length := int64(-1)
		if n, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64); err == nil {
			length = n
		}
		if w.status != 0 && w.status != http.StatusOK && w.status != http.StatusPartialContent {
			length = 0 // an error's text
		}
		w.lim = w.set.get(w.key, now)
		w.short = w.lim.begin(film, mult, w.who, length, now)
		first = true // the first bytes under a pace that came with the answer on its way
	}
	d := w.lim.take(len(b), mult, w.short, first, now)
	for d > 0 {
		d = min(d, maxWait)
		if w.timer == nil {
			w.timer = time.NewTimer(d)
		} else {
			w.timer.Reset(d)
		}
		select {
		case <-w.ctx.Done():
			w.timer.Stop()
			w.lim.back(len(b))
			return 0, w.ctx.Err()
		case <-w.timer.C:
		}
		if mult = w.multiple(); mult <= 0 {
			break // switched off: the rest goes out as it is read
		}
		d = w.lim.wait(mult, w.short, time.Now())
	}
	return w.pass(b, len(b))
}

// pass writes b on; drawn of its bytes were drawn from the budget.
func (w *Writer) pass(b []byte, drawn int) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if drawn > n {
		w.lim.back(drawn - n) // the viewer is gone: what it never got is not counted
	}
	if n > 0 {
		if w.Sent != nil {
			w.Sent(w.off, n)
		}
		if w.off >= 0 {
			w.off += int64(n)
		}
	}
	return n, err
}

// End tells the budget that the answer is over. It may be called twice.
func (w *Writer) End() {
	if w.lim != nil && !w.short {
		w.lim.end(w.who)
	}
	w.lim, w.short = nil, true
}

// Flush passes what was written on to the viewer.
func (w *Writer) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *Writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

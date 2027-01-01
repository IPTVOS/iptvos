// Package pace sends a movie or an episode at about the speed it is watched
// at instead of as fast as the player can read: a fast start, then a
// multiple of the film's own bitrate. A player that plays notices nothing;
// one that copies the file takes a share of the film's length for it and
// does not fill the server's network line.
//
// A viewer has one budget for a title, whatever the number of connections
// and Range requests it is read with (Set, by the caller's key):
//
//   - The budget starts full: StartSeconds of film go out at once, so the
//     film starts and the player's buffer fills as without pacing.
//   - It fills again at the film's bitrate times the operator's multiple, up
//     to the same size: a player that paused, or reads more slowly than
//     that, has it full again when it comes back.
//   - A new request with an empty budget is taken for a seek and gets
//     SeekSeconds of film at once. A viewer has seekStock of them and gets
//     one back every seekEvery: a player that is searched through a film
//     stays fast, a program that asks for a file in pieces gains little.
//   - A short answer (an index at the end of the file, a playlist) is never
//     held back. It draws on the budget all the same, and only a little
//     beyond it, so a file cannot be fetched in short pieces either.
//
// Waiting costs a timer a few times a second per viewer that reads faster
// than its rate and nothing for all others.
package pace

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	// MinBitrate (bytes per second, 2 Mbit/s): a film with a lower bitrate
	// is paced like one of this. Its loud scenes need far more than its
	// average, and so little data is not worth holding back.
	MinBitrate = 2_000_000 / 8
	// UnknownBitrate (16 Mbit/s): the rate of a film whose length or size
	// is not known. Higher than nearly every film's, so none stalls.
	UnknownBitrate = 16_000_000 / 8

	// StartSeconds of film go out at once, and at least minStart bytes (a
	// large index at the end of a file and the first pictures).
	StartSeconds = 60
	minStart     = 32 << 20
	// SeekSeconds of film go out at once after a seek, at least minSeek.
	SeekSeconds = 20
	minSeek     = 8 << 20
	seekStock   = 3
	seekEvery   = 30 * time.Second

	// small: an answer of at most this many bytes is never held back, as
	// long as the budget is not overdrawn by more than overdraft of its rate.
	small     = 1 << 20
	overdraft = 2 * time.Second
	// quantum: a held answer goes on once this much of its rate has come
	// together, so a paced viewer wakes its connection four times a second
	// and not once per packet.
	quantum = 250 * time.Millisecond
)

// Title is what a title is paced by.
type Title struct {
	// Multiple of the film's bitrate it is sent at; 0: as fast as it is read.
	Multiple int
	// Size in bytes and DurationMS of the file; 0: not known.
	Size       int64
	DurationMS int64
}

// film is the title's bytes per second of film.
func (t Title) film() float64 {
	if t.Size <= 0 || t.DurationMS <= 0 {
		return UnknownBitrate
	}
	return max(MinBitrate, float64(t.Size)*1000/float64(t.DurationMS))
}

// limiter is a viewer's budget for a title.
type limiter struct {
	mu      sync.Mutex
	film    float64 // bytes per second of film
	rate    float64 // bytes per second it fills at
	tokens  float64 // bytes that may go out now (negative: owed)
	seeks   float64
	at      time.Time // tokens and seeks as of
	started bool
}

func (l *limiter) start() float64 { return max(minStart, l.film*StartSeconds) }
func (l *limiter) seek() float64  { return max(minSeek, l.film*SeekSeconds) }

// fill adds what came together since the last call (l.mu held).
func (l *limiter) fill(now time.Time) {
	if dt := now.Sub(l.at).Seconds(); dt > 0 {
		l.tokens = min(l.start(), l.tokens+l.rate*dt)
		l.seeks = min(seekStock, l.seeks+dt/seekEvery.Seconds())
	}
	l.at = now
}

// begin starts an answer of length bytes (-1: not known).
func (l *limiter) begin(t Title, length int64, now time.Time) (short bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.film = t.film()
	l.rate = l.film * float64(t.Multiple)
	short = length >= 0 && length <= small
	if !l.started {
		l.started, l.at, l.tokens, l.seeks = true, now, l.start(), seekStock
		return short
	}
	l.fill(now)
	if !short && l.tokens < l.seek() && l.seeks >= 1 {
		l.seeks--
		l.tokens = l.seek()
	}
	return short
}

// take draws n bytes and says how long their answer has to wait first.
func (l *limiter) take(n int, short bool, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill(now)
	l.tokens -= float64(n)
	floor := 0.0
	if short {
		floor = -l.rate * overdraft.Seconds()
	}
	if l.tokens >= floor {
		return 0
	}
	return time.Duration((floor - l.tokens + l.rate*quantum.Seconds()) / l.rate * float64(time.Second))
}

// full: the budget is what a new one would be.
func (l *limiter) full(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fill(now)
	return l.tokens >= l.start() && l.seeks >= seekStock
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
			if l.full(now) {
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

// Writer paces the body of one answer to the viewer named by key, on the
// budget that viewer has for the title. With t.Multiple 0 it passes
// everything on as it comes. ctx ends a wait.
func (s *Set) Writer(ctx context.Context, w http.ResponseWriter, key string, t Title) *Writer {
	return &Writer{ResponseWriter: w, ctx: ctx, set: s, key: key, t: t}
}

// Writer is an answer that is paced.
type Writer struct {
	http.ResponseWriter
	ctx    context.Context
	set    *Set
	key    string
	t      Title
	status int
	lim    *limiter
	short  bool
	timer  *time.Timer
}

// SetSize tells the file's size when it is known only once its source
// answered. Call it before the body is written.
func (w *Writer) SetSize(n int64) { w.t.Size = n }

// SetDuration tells the title's length likewise.
func (w *Writer) SetDuration(ms int64) { w.t.DurationMS = ms }

func (w *Writer) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *Writer) Write(b []byte) (int, error) {
	if w.t.Multiple <= 0 {
		return w.ResponseWriter.Write(b)
	}
	now := time.Now()
	if w.lim == nil {
		w.lim = w.set.get(w.key, now)
		length := int64(-1)
		if n, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64); err == nil {
			length = n
		}
		if w.status != 0 && w.status != http.StatusOK && w.status != http.StatusPartialContent {
			length = 0 // an error's text
		}
		w.short = w.lim.begin(w.t, length, now)
	}
	if d := w.lim.take(len(b), w.short, now); d > 0 {
		if w.timer == nil {
			w.timer = time.NewTimer(d)
		} else {
			w.timer.Reset(d)
		}
		select {
		case <-w.ctx.Done():
			w.timer.Stop()
			return 0, w.ctx.Err()
		case <-w.timer.C:
		}
	}
	return w.ResponseWriter.Write(b)
}

// Flush passes what was written on to the viewer.
func (w *Writer) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *Writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

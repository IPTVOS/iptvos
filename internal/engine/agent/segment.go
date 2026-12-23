package agent

import (
	"context"
	"net/http"
	"sync"
	"time"
)

const kindArchive byte = 0x40
const parallelSegments = 8

type segmentLease struct {
	http.ResponseWriter
	mu      sync.Mutex
	ctx     context.Context
	stop    context.CancelFunc
	rc      *http.ResponseController
	timeout time.Duration
	release func()
	closed  bool
}

func (c *segmentLease) Unwrap() http.ResponseWriter { return c.ResponseWriter }
func (c *segmentLease) cancel() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.stop()
	_ = c.rc.SetWriteDeadline(time.Now())
}
func (c *segmentLease) Write(b []byte) (int, error) {
	c.mu.Lock()
	err := c.ctx.Err()
	if err == nil {
		_ = c.rc.SetWriteDeadline(time.Now().Add(c.timeout))
	}
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return c.ResponseWriter.Write(b)
}

func (l *LB) holdSegment(w http.ResponseWriter, r *http.Request, ch uint64) (*segmentLease, bool) {
	sid := r.URL.Query().Get("s")
	l.mu.Lock()
	if l.stopped || len(l.segments[sid]) >= parallelSegments {
		l.mu.Unlock()
		refuse(w, http.StatusTooManyRequests, "too many parallel segments")
		return nil, false
	}
	if l.segments == nil {
		l.segments = make(map[string]map[*segmentLease]bool)
	}
	if l.segments[sid] == nil {
		l.segments[sid] = map[*segmentLease]bool{}
	}
	ctx, stop := context.WithCancel(r.Context())
	c := &segmentLease{ResponseWriter: w, ctx: ctx, stop: stop, rc: http.NewResponseController(w), timeout: l.a.WriteTimeout}
	l.segments[sid][c] = true
	l.mu.Unlock()
	c.release = func() {
		l.mu.Lock()
		delete(l.segments[sid], c)
		if len(l.segments[sid]) == 0 {
			delete(l.segments, sid)
		}
		l.mu.Unlock()
		c.mu.Lock()
		c.closed = true
		stop()
		_ = c.rc.SetWriteDeadline(time.Time{})
		c.mu.Unlock()
	}
	if _, ok := l.sess.Touch(sid, ch, peerIP(r)); !ok {
		c.release()
		refuse(w, http.StatusForbidden, "session ended")
		return nil, false
	}
	return c, true
}

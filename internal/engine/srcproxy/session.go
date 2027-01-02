package srcproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"
)

// Session is the way out of one source session: an http.RoundTripper that
// chooses the proxy with the session's first request (failing over to the
// next while none has answered) and sends everything that follows through
// the same one: playlists, segments, keys, renewed addresses. A proxy that
// fails later is set aside (one that no longer reaches the source is passed
// over for it) and the session is told (OnFault); it is not moved, its next
// start goes elsewhere.
type Session struct {
	Pool  *Pool
	Route Route
	Key   string // what remembers its proxy: the channel, the title
	// Alive asks a proxy for a sign of life (Dialer.Alive) when a request
	// has no answer after SilentAfter. nil: the request's own time limits
	// have to do.
	Alive func(ctx context.Context, p Proxy) (Fault, string)
	// Make is the transport through via (nil: directly). It is called once
	// per proxy tried.
	Make func(via *Proxy) http.RoundTripper
	// OnFault is told that the session's proxy failed after it had
	// answered (at most once per failed request).
	OnFault func(err error)
	// OnAnswered is told once that an answer came through a proxy.
	OnAnswered func()

	start sync.Mutex // the start, and then lease and rt

	lease    *Lease
	rt       http.RoundTripper
	closed   bool
	answered bool
	unclear  map[string]int // per host:port: requests in a row without its answer, after the session had begun
	fault    Fault
	why      string
}

// Judge says what the end of a request that went through p tells about p:
// whose fault it was and why.
func Judge(p Proxy, req *http.Request, resp *http.Response, err error) (Fault, string) {
	f, why, _ := verdict(&p, req, resp, err)
	return f, why
}

// verdict says what a request's end tells about the proxy it went through.
func verdict(p *Proxy, req *http.Request, resp *http.Response, err error) (Fault, string, error) {
	if p == nil {
		return FaultNone, "", err
	}
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return pe.Fault, pe.Why, err
		}
		if forward(p, req.URL) { // no answer, and the proxy stood between: it or the source
			return FaultUnclear, WhySilent, err
		}
		return FaultNone, "", err // the tunnel stood: the source's own
	}
	switch {
	case forward(p, req.URL) && resp.StatusCode == http.StatusProxyAuthRequired: // through a tunnel it is the source's
		return FaultProxy, WhyLogin, &Error{Fault: FaultProxy, Why: WhyLogin, Status: resp.StatusCode}
	case forward(p, req.URL) && (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable ||
		resp.StatusCode == http.StatusGatewayTimeout):
		return FaultUnclear, WhyRefused, &Error{Fault: FaultUnclear, Why: WhyRefused, Status: resp.StatusCode}
	}
	return FaultNone, "", nil
}

func closeIdle(rt http.RoundTripper) {
	if c, ok := rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func drop(resp *http.Response) {
	if resp != nil {
		_, _ = io.CopyN(io.Discard, resp.Body, 4096)
		resp.Body.Close()
	}
}

// ending is an answer's body that ends its request's context with it.
type ending struct {
	io.ReadCloser
	end context.CancelFunc
}

func (b *ending) Close() error {
	defer b.end()
	return b.ReadCloser.Close()
}

// Gone tells whether why, the end of a sign of life asked for beside a
// request, means that the request gets no answer either. A proxy that turns a
// second connection away (its login allows only one) is not gone.
func Gone(why string) bool { return why == WhySilent || why == WhyUnreachable }

// try sends req through via. A proxy that is silent for SilentAfter is asked
// for a sign of life beside it: without one the request ends, and the error
// says that the proxy failed.
func (s *Session) try(rt http.RoundTripper, via *Proxy, req *http.Request) (*http.Response, error) {
	if via == nil || s.Alive == nil {
		return rt.RoundTrip(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	watch, stop := context.WithCancel(ctx)
	defer stop()
	var mu sync.Mutex
	var ended bool
	var dead error // the verdict, when it came before the answer
	t := time.AfterFunc(SilentAfter, func() {
		f, why := s.Alive(watch, *via)
		mu.Lock()
		defer mu.Unlock()
		if f == FaultProxy && Gone(why) && !ended {
			dead = &Error{Fault: f, Why: why, Err: errors.New("no answer")}
			cancel()
		}
	})
	defer t.Stop()
	resp, err := rt.RoundTrip(req.WithContext(ctx))
	mu.Lock()
	ended = true
	gone := dead
	mu.Unlock()
	if gone != nil {
		drop(resp)
		return nil, gone
	}
	if err != nil {
		cancel()
		return nil, err
	}
	resp.Body = &ending{resp.Body, cancel}
	return resp, nil
}

// RoundTrip sends req through the session's proxy.
func (s *Session) RoundTrip(req *http.Request) (*http.Response, error) {
	s.start.Lock()
	if s.closed {
		s.start.Unlock()
		return nil, errors.New("the source session is over")
	}
	if s.lease != nil {
		l, rt := s.lease, s.rt
		s.start.Unlock()
		resp, err := s.try(rt, l.proxy, req)
		if req.Context().Err() == nil {
			f, why, ferr := verdict(l.proxy, req, resp, err)
			s.later(l, req, f, why, ferr)
		}
		return resp, err
	}
	defer s.start.Unlock()
	w := s.Pool.Start(s.Route, s.Key, req.URL.String())
	var last *http.Response // an answer of the proxy itself (407, a gateway error), kept when no other proxy is left
	for {
		l, err := w.Next(req.Context())
		if err != nil {
			if last != nil {
				return last, nil
			}
			return nil, err
		}
		drop(last)
		last = nil
		rt := s.Make(l.Proxy())
		resp, err := s.try(rt, l.Proxy(), req)
		if req.Context().Err() != nil { // stopped: nobody's fault
			l.Release()
			drop(resp)
			closeIdle(rt)
			return nil, req.Context().Err()
		}
		f, why, ferr := verdict(l.Proxy(), req, resp, err)
		if f == FaultNone {
			if l.Proxy() == nil && err != nil {
				w.Failed(l, f, why, err)
			} else {
				w.Answered(l)
			}
			s.lease, s.rt, s.answered = l, rt, l.Proxy() != nil
			s.fault, s.why = FaultNone, ""
			if s.OnAnswered != nil && l.Proxy() != nil {
				s.OnAnswered()
			}
			return resp, err
		}
		s.fault, s.why = f, why
		w.Failed(l, f, why, ferr)
		closeIdle(rt)
		last = resp
	}
}

// maxUnclear is how many requests to a host in a row may end without its
// answer before the proxy is passed over for the source.
const maxUnclear = 3

// later takes what a request after the session's first tells about the
// proxy: a fault of the proxy, and its refusal to go where the source sends
// us, end the session; what is unclear only makes the next start go
// elsewhere when it lasts.
func (s *Session) later(l *Lease, req *http.Request, f Fault, why string, err error) {
	host := targetOf(req.URL)
	s.start.Lock()
	lasting := false
	switch f {
	case FaultNone:
		delete(s.unclear, host)
	case FaultUnclear:
		if s.unclear == nil {
			s.unclear = map[string]int{}
		}
		s.unclear[host]++
		lasting = s.unclear[host] == maxUnclear
	default:
		s.fault, s.why = f, why
	}
	s.start.Unlock()
	switch {
	case lasting:
		l.PassOver()
	case f == FaultProxy || f == FaultTarget:
		l.Broke(f, why)
		if s.OnFault != nil {
			s.OnFault(err)
		}
	}
}

// Optional sends requests through the proxy the session has, for what its
// source can do without (a time server): how they end says nothing about the
// proxy and does not end the session.
func (s *Session) Optional() http.RoundTripper { return optional{s} }

type optional struct{ s *Session }

func (o optional) RoundTrip(req *http.Request) (*http.Response, error) {
	o.s.start.Lock()
	rt, over := o.s.rt, o.s.closed || o.s.lease == nil
	o.s.start.Unlock()
	if over {
		return nil, errors.New("the source session has no connection")
	}
	return rt.RoundTrip(req)
}

// Remake makes the session's transport anew (Make's settings changed). The
// proxy stays.
func (s *Session) Remake() {
	s.start.Lock()
	defer s.start.Unlock()
	if s.lease == nil || s.closed {
		return
	}
	closeIdle(s.rt)
	s.rt = s.Make(s.lease.Proxy())
}

// Via is the proxy the session goes through (nil: directly, or not started).
func (s *Session) Via() *Proxy {
	s.start.Lock()
	defer s.start.Unlock()
	if s.lease == nil {
		return nil
	}
	return s.lease.Proxy()
}

// Outcome tells how the session did with its proxies: whether an answer
// came through one, and the fault that it ended with or that kept it from
// starting.
func (s *Session) Outcome() (answered bool, f Fault, why string) {
	s.start.Lock()
	defer s.start.Unlock()
	return s.answered, s.fault, s.why
}

// Close ends the session: its proxy connection is counted no longer.
func (s *Session) Close() {
	s.start.Lock()
	defer s.start.Unlock()
	s.closed = true
	if s.rt != nil {
		closeIdle(s.rt)
	}
	if s.lease != nil {
		s.lease.Release() // last: the next one may come at once
	}
}

// CloseIdleConnections closes the idle connections of the session's way out.
func (s *Session) CloseIdleConnections() {
	s.start.Lock()
	rt := s.rt
	s.start.Unlock()
	if rt != nil {
		closeIdle(rt)
	}
}

package srcproxy

import (
	"errors"
	"io"
	"net/http"
	"sync"
)

// Session is the way out of one source session: an http.RoundTripper that
// chooses the proxy with the session's first request (failing over to the
// next while none has answered) and sends everything that follows through
// the same one: playlists, segments, keys, renewed addresses. A proxy that
// fails later is set aside and the session is told (OnFault); it is not
// moved, its next start goes elsewhere.
type Session struct {
	Pool  *Pool
	Route Route
	Key   string // what remembers its proxy: the channel, the title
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
	case resp.StatusCode == http.StatusProxyAuthRequired:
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
		resp, err := rt.RoundTrip(req)
		if f, why, ferr := verdict(l.proxy, req, resp, err); f == FaultProxy && req.Context().Err() == nil {
			l.Failed(why)
			s.start.Lock()
			s.fault, s.why = f, why
			s.start.Unlock()
			if s.OnFault != nil {
				s.OnFault(ferr)
			}
		}
		return resp, err
	}
	defer s.start.Unlock()
	w := s.Pool.Start(s.Route, s.Key)
	var last *http.Response // an answer of the proxy itself (407, a gateway error), kept when no other proxy is left
	for {
		l, err := w.Next()
		if err != nil {
			if last != nil {
				return last, nil
			}
			return nil, err
		}
		drop(last)
		last = nil
		rt := s.Make(l.Proxy())
		resp, err := rt.RoundTrip(req)
		if req.Context().Err() != nil { // stopped: nobody's fault
			l.Release()
			drop(resp)
			closeIdle(rt)
			return nil, req.Context().Err()
		}
		f, why, ferr := verdict(l.Proxy(), req, resp, err)
		if f == FaultNone {
			w.Answered(l)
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
	if s.lease != nil {
		s.lease.Release()
	}
	if s.rt != nil {
		closeIdle(s.rt)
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

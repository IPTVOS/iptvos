package srcproxy

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// DialFunc opens a TCP connection (the caller's own dialer: its resolver
// and its guard apply to the proxy's address too).
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Dialer reaches sources through proxies.
type Dialer struct {
	// Dial opens the connection to the proxy. nil: a plain dialer.
	Dial DialFunc
	// TLS is the configuration for HTTPS proxies (nil: the system roots).
	TLS *tls.Config
	// ProxyTimeout bounds the way to the proxy itself: TCP, its TLS and a
	// SOCKS5 proxy's greeting and login. Default 3 s.
	ProxyTimeout time.Duration
	// ConnectTimeout bounds the proxy's answer that it reached the source.
	// Default 5 s.
	ConnectTimeout time.Duration
}

// A start that has no answer after SilentAfter asks the proxy for a sign of
// life (Alive), which has aliveWait to come.
const (
	SilentAfter = time.Second
	aliveWait   = 2 * time.Second
)

func (d *Dialer) proxyTimeout() time.Duration {
	if d.ProxyTimeout > 0 {
		return d.ProxyTimeout
	}
	return 3 * time.Second
}

func (d *Dialer) connectTimeout() time.Duration {
	if d.ConnectTimeout > 0 {
		return d.ConnectTimeout
	}
	return 5 * time.Second
}

func timedOut(err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout())
}

// stopped: the caller gave up; nobody is at fault.
func stopped(ctx context.Context, err error) error {
	if ctx.Err() != nil && errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	return err
}

// Proxy opens the connection to p itself: TCP, and TLS for an HTTPS proxy.
// Every failure is the proxy's.
func (d *Dialer) Proxy(ctx context.Context, p Proxy) (net.Conn, error) {
	dial := d.Dial
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	pctx, cancel := context.WithTimeout(ctx, d.proxyTimeout())
	defer cancel()
	c, err := dial(pctx, "tcp", p.Addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var known *Error // the caller's dialer says why
		if errors.As(err, &known) {
			return nil, known
		}
		return nil, &Error{Fault: FaultProxy, Why: WhyUnreachable, Err: err}
	}
	if p.Kind != KindHTTPS {
		return c, nil
	}
	cfg := &tls.Config{}
	if d.TLS != nil {
		cfg = d.TLS.Clone()
	}
	if cfg.ServerName == "" {
		cfg.ServerName, _, _ = net.SplitHostPort(p.Addr)
	}
	tc := tls.Client(c, cfg)
	if err := tc.HandshakeContext(pctx); err != nil {
		c.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		why := WhyTLS
		if timedOut(err) {
			why = WhySilent
		}
		return nil, &Error{Fault: FaultProxy, Why: why, Err: err}
	}
	return tc, nil
}

// Tunnel opens a connection to target (host:port; the proxy resolves the
// name) through p. The returned connection carries the source's bytes.
func (d *Dialer) Tunnel(ctx context.Context, p Proxy, target string) (net.Conn, error) {
	c, err := d.Proxy(ctx, p)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() }) // the caller's stop ends the waits below
	defer stop()
	var out net.Conn
	if p.Kind == KindSOCKS5 {
		out, err = d.socks5(c, p, target)
	} else {
		out, err = d.connect(c, p, target)
	}
	if err != nil {
		c.Close()
		return nil, stopped(ctx, err)
	}
	_ = c.SetDeadline(time.Time{})
	return out, nil
}

// Alive asks p for a sign of life without naming a source: a SOCKS5 proxy
// its greeting and login, an HTTP(S) proxy an answer to a request that is
// not for a proxy (any will do, also a closed connection). It says what is
// wrong with the proxy, or FaultNone.
func (d *Dialer) Alive(ctx context.Context, p Proxy) (Fault, string) {
	ctx, cancel := context.WithTimeout(ctx, aliveWait)
	defer cancel()
	c, err := d.Proxy(ctx, p)
	if err == nil {
		defer c.Close()
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		_ = c.SetDeadline(time.Now().Add(aliveWait))
		if p.Kind == KindSOCKS5 {
			err = greet(c, p)
		} else {
			_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: "+p.Addr+"\r\nConnection: close\r\n"+p.authorization()+"\r\n")
			var resp *http.Response
			resp, err = http.ReadResponse(bufio.NewReaderSize(c, 1024), nil)
			switch {
			case err == nil && resp.StatusCode == http.StatusProxyAuthRequired:
				err = &Error{Fault: FaultProxy, Why: WhyLogin, Status: resp.StatusCode}
			case err != nil && (timedOut(err) || ctx.Err() != nil): // the deadline may close the connection first
				err = &Error{Fault: FaultProxy, Why: WhySilent, Err: err}
			default: // it spoke
				err = nil
			}
		}
	}
	var pe *Error
	switch {
	case err == nil || errors.Is(ctx.Err(), context.Canceled): // the caller needs it no longer
		return FaultNone, ""
	case errors.As(err, &pe):
		return pe.Fault, pe.Why
	}
	return FaultProxy, WhySilent // the time ran out
}

// authorization is the request header with the proxy's login ("": none).
func (p Proxy) authorization() string {
	if p.User == "" && p.Pass == "" {
		return ""
	}
	return "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(p.User+":"+p.Pass)) + "\r\n"
}

// connect asks an HTTP(S) proxy for a tunnel. The login goes with the first
// request: a proxy that wants one is not asked twice.
func (d *Dialer) connect(c net.Conn, p Proxy, target string) (net.Conn, error) {
	_ = c.SetDeadline(time.Now().Add(d.connectTimeout()))
	req := "CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n" + p.authorization()
	if _, err := io.WriteString(c, req+"\r\n"); err != nil {
		return nil, &Error{Fault: FaultProxy, Why: WhyUnreachable, Err: err}
	}
	br := bufio.NewReaderSize(c, 1024)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		var ne net.Error // it may be waiting for the source, or closed the connection because of it
		if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, &Error{Fault: FaultUnclear, Why: WhySilent, Err: err}
		}
		return nil, &Error{Fault: FaultProxy, Why: WhyProtocol, Err: errors.New("no HTTP answer to CONNECT")}
	}
	switch s := resp.StatusCode; {
	case s >= 200 && s <= 299:
	case s == http.StatusProxyAuthRequired:
		return nil, &Error{Fault: FaultProxy, Why: WhyLogin, Status: s}
	case s == http.StatusBadGateway || s == http.StatusServiceUnavailable || s == http.StatusGatewayTimeout:
		return nil, &Error{Fault: FaultUnclear, Why: WhyRefused, Status: s} // it says it cannot reach the source
	default: // it answers, and does not want to go there: another source may be welcome
		return nil, &Error{Fault: FaultTarget, Why: WhyRefused, Status: s}
	}
	if br.Buffered() > 0 { // the source spoke first
		return &prefixed{Conn: c, r: br}, nil
	}
	return c, nil
}

// prefixed reads what the tunnel's answer already brought along first.
type prefixed struct {
	net.Conn
	r *bufio.Reader
}

func (c *prefixed) Read(b []byte) (int, error) { return c.r.Read(b) }

// SOCKS5 (RFC 1928, login RFC 1929).
const (
	socksVersion  = 5
	socksNoAuth   = 0
	socksUserPass = 2
	socksRefused  = 0xFF
)

// bad is a failure of the proxy's own part of the conversation.
func bad(err error) error {
	if timedOut(err) {
		return &Error{Fault: FaultProxy, Why: WhySilent, Err: err}
	}
	return &Error{Fault: FaultProxy, Why: WhyProtocol, Err: err}
}

// greet is the greeting and the login: the proxy's alone.
func greet(c net.Conn, p Proxy) error {
	login := p.User != "" || p.Pass != ""
	hello := []byte{socksVersion, 1, socksNoAuth}
	if login {
		hello = []byte{socksVersion, 2, socksNoAuth, socksUserPass}
	}
	if _, err := c.Write(hello); err != nil {
		return bad(err)
	}
	var b [4]byte
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return bad(err)
	}
	if b[0] != socksVersion {
		return bad(errors.New("no SOCKS5 answer"))
	}
	switch b[1] {
	case socksNoAuth:
	case socksUserPass:
		if !login {
			return &Error{Fault: FaultProxy, Why: WhyLogin}
		}
		m := append([]byte{1, byte(len(p.User))}, p.User...)
		m = append(append(m, byte(len(p.Pass))), p.Pass...)
		if _, err := c.Write(m); err != nil {
			return bad(err)
		}
		if _, err := io.ReadFull(c, b[:2]); err != nil {
			return bad(err)
		}
		if b[1] != 0 {
			return &Error{Fault: FaultProxy, Why: WhyLogin}
		}
	default: // socksRefused: none of the ways offered
		return &Error{Fault: FaultProxy, Why: WhyLogin}
	}
	return nil
}

func (d *Dialer) socks5(c net.Conn, p Proxy, target string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(target)
	port, _ := strconv.Atoi(portStr)
	if err != nil || host == "" || len(host) > 255 || port < 1 || port > 65535 {
		return nil, errors.New("the source's address cannot go through a SOCKS5 proxy")
	}
	_ = c.SetDeadline(time.Now().Add(d.proxyTimeout()))
	if err := greet(c, p); err != nil {
		return nil, err
	}

	_ = c.SetDeadline(time.Now().Add(d.connectTimeout()))
	var b [4]byte
	m := []byte{socksVersion, 1, 0}
	if ip := net.ParseIP(host); ip == nil {
		m = append(append(m, 3, byte(len(host))), host...) // the name itself: the proxy resolves it
	} else if v4 := ip.To4(); v4 != nil {
		m = append(append(m, 1), v4...)
	} else {
		m = append(append(m, 4), ip.To16()...)
	}
	m = append(m, byte(port>>8), byte(port))
	if _, err := c.Write(m); err != nil {
		return nil, bad(err)
	}
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return nil, &Error{Fault: FaultUnclear, Why: WhySilent, Err: err} // it took the login: it may be waiting for the source
	}
	if b[0] != socksVersion {
		return nil, bad(errors.New("no SOCKS5 answer"))
	}
	switch b[1] {
	case 0:
	case 2, 7, 8: // not allowed by its rules, command or address kind not supported
		return nil, &Error{Fault: FaultTarget, Why: WhyRefused, Status: int(b[1])}
	case 5: // the source refused the connection
		return nil, &Error{Fault: FaultNone, Why: WhyRefused, Status: int(b[1]), Err: errors.New("the source refused the connection")}
	default: // a general failure, network or host unreachable, the time ran out
		return nil, &Error{Fault: FaultUnclear, Why: WhyRefused, Status: int(b[1])}
	}
	n := 0 // the bound address follows
	switch b[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return nil, bad(err)
		}
		n = int(b[0])
	default:
		return nil, bad(errors.New("no SOCKS5 answer"))
	}
	if _, err := io.CopyN(io.Discard, c, int64(n)+2); err != nil {
		return nil, bad(err)
	}
	return c, nil
}

// forward tells whether a request to u goes to proxy p as it is (an http://
// address through an HTTP or HTTPS proxy) instead of through a tunnel.
func forward(p *Proxy, u *url.URL) bool {
	return p != nil && p.Kind != KindSOCKS5 && u != nil && u.Scheme == "http"
}

// Transport is base made to reach its sources through p: http:// addresses
// are asked of an HTTP(S) proxy as they are (as net/http does it), anything
// else goes through a tunnel. The way to the proxy uses base's own dialer.
func (d *Dialer) Transport(base *http.Transport, p Proxy) *http.Transport {
	t := base.Clone()
	dd := *d
	if dd.Dial == nil {
		dd.Dial = base.DialContext
	}
	t.DialTLS, t.Dial = nil, nil //nolint:staticcheck // the deprecated hooks would go past the proxy
	if p.Kind == KindSOCKS5 {
		t.Proxy = nil
		t.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) { return dd.Tunnel(ctx, p, addr) }
		t.DialTLSContext = nil
		return t
	}
	// the login goes in the request's Proxy-Authorization; TLS to an HTTPS
	// proxy is made here, so net/http sees a plain one
	pu := &url.URL{Scheme: "http", Host: p.Addr}
	if p.User != "" || p.Pass != "" {
		pu.User = url.UserPassword(p.User, p.Pass)
	}
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Scheme == "http" {
			return pu, nil
		}
		return nil, nil
	}
	t.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dd.Proxy(ctx, p) }
	tlsTimeout := base.TLSHandshakeTimeout
	t.DialTLSContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		c, err := dd.Tunnel(ctx, p, addr)
		if err != nil {
			return nil, err
		}
		cfg := &tls.Config{}
		if base.TLSClientConfig != nil {
			cfg = base.TLSClientConfig.Clone()
		}
		if cfg.ServerName == "" {
			cfg.ServerName, _, _ = net.SplitHostPort(addr)
		}
		if tlsTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, tlsTimeout)
			defer cancel()
		}
		tc := tls.Client(c, cfg)
		if err := tc.HandshakeContext(ctx); err != nil { // the source's own TLS: not the proxy's fault
			c.Close()
			return nil, err
		}
		return tc, nil
	}
	return t
}

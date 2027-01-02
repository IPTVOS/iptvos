// Package srcproxy sends a source's connections through the operator's own
// proxies: HTTP, HTTPS (TLS to the proxy) and SOCKS5 with the name resolved
// by the proxy. A source names a Route: one proxy, or a group of them in
// order or evenly shared. The Pool of a process knows which proxies failed
// (set aside for AsideFor, then tried again with one connection), which one
// a channel used last, and how many sources read through each.
//
// What counts as the proxy's fault is decided where the bytes are seen
// (dial.go, Session): no connection to the proxy, its TLS, its login (407,
// a SOCKS5 refusal), and a proxy that says nothing at all. Such a proxy is
// set aside for everybody. Whatever happens once the proxy has connected to
// the source is the source's. A proxy that works and refuses one source (a
// 403 to CONNECT, SOCKS5 "not allowed") is passed over for that source's
// address alone. In between lies what nobody can tell from here (the proxy
// says it cannot reach the source, or works and has no answer in time): the
// next proxy is tried once, and when that one gets an answer the first is
// passed over for that address.
//
// While a start waits for its first answer, a second connection asks a
// silent proxy for a sign of life after SilentAfter (Dialer.Alive): a proxy
// that hangs is found out in three seconds, and a slow source through a
// healthy proxy keeps the time it has without one.
//
// This is for the operator's own sources only. Nothing here finds proxies.
package srcproxy

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// Kinds of Proxy.
const (
	KindHTTP   = "http"
	KindHTTPS  = "https"  // HTTP over TLS to the proxy
	KindSOCKS5 = "socks5" // the proxy resolves the source's name
)

// ValidKind tells whether k is a kind of proxy.
func ValidKind(k string) bool { return k == KindHTTP || k == KindHTTPS || k == KindSOCKS5 }

// Proxy is one proxy. User and Pass are secrets: String and the log value
// leave them out.
type Proxy struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"`
	Addr string `json:"addr"` // host:port
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
}

// String names the proxy without its login.
func (p Proxy) String() string { return p.Kind + "://" + p.Addr }

// LogValue keeps the login out of the log.
func (p Proxy) LogValue() slog.Value { return slog.StringValue(p.String()) }

// Validate checks a proxy's own fields.
func (p Proxy) Validate() error {
	if !ValidKind(p.Kind) {
		return errors.New("the proxy's kind must be http, https or socks5")
	}
	host, port, err := net.SplitHostPort(p.Addr)
	if n, _ := strconv.Atoi(port); err != nil || host == "" || n < 1 || n > 65535 {
		return errors.New("the proxy needs a host and a port")
	}
	if len(p.User) > 255 || len(p.Pass) > 255 || strings.ContainsAny(p.User+p.Pass, "\r\n\x00") {
		return errors.New("the proxy's login is not usable")
	}
	return nil
}

// fingerprint changes with anything that makes it another proxy (also a new
// password: a proxy set aside for its login is tried at once).
func (p Proxy) fingerprint() string {
	h := sha256.Sum256([]byte(p.Kind + "\x00" + p.Addr + "\x00" + p.User + "\x00" + p.Pass))
	return hex.EncodeToString(h[:8])
}

// Route is what a source goes out through: the proxies in the group's
// order. Table carries proxies the process has no table for (a title's
// source as Main sends it; Main's own use).
type Route struct {
	// Group names the group (0: a single proxy): channels remember the
	// proxy they used per group.
	Group   int64   `json:"group,omitempty"`
	Proxies []int64 `json:"proxies"`
	// Shared: every start takes the proxy with the fewest sources instead
	// of the first that works.
	Shared bool `json:"shared,omitempty"`
	// Direct: when no proxy works the source is read directly. The
	// provider then sees the server's own address.
	Direct bool    `json:"direct,omitempty"`
	Table  []Proxy `json:"table,omitempty"`
}

// Target names the source an address leads to, as the proxies see it:
// host:port ("": none).
func Target(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return targetOf(u)
}

func targetOf(u *url.URL) string {
	if u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		}
	}
	return net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}

// Validate checks a route.
func (r *Route) Validate() error {
	if r == nil {
		return nil
	}
	if len(r.Proxies) > MaxGroup {
		return fmt.Errorf("a proxy group has at most %d proxies", MaxGroup)
	}
	for _, p := range r.Table {
		if err := p.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// MaxGroup is the most proxies a group has.
const MaxGroup = 64

// Fault says whose fault a failure is.
type Fault int

// Faults.
const (
	FaultNone    Fault = iota // the proxy did its part
	FaultProxy                // the proxy's: it is set aside
	FaultUnclear              // the proxy's or the source's: nobody can tell from here
	FaultTarget               // the proxy works and refuses this source
)

func (f Fault) String() string {
	switch f {
	case FaultProxy:
		return "proxy"
	case FaultUnclear:
		return "unclear"
	case FaultTarget:
		return "target"
	}
	return ""
}

// FaultOf reads a Fault's name ("": none).
func FaultOf(s string) Fault {
	switch s {
	case "proxy":
		return FaultProxy
	case "unclear":
		return FaultUnclear
	case "target":
		return FaultTarget
	}
	return FaultNone
}

// Why a proxy failed, as the panel shows it.
const (
	WhyUnreachable = "unreachable" // no connection to the proxy
	WhySilent      = "silent"      // connected, and it said nothing in time
	WhyTLS         = "tls"         // its certificate or TLS
	WhyLogin       = "login"       // it refuses the login
	WhyRefused     = "refused"     // it refuses to connect to the source
	WhyProtocol    = "protocol"    // it does not speak the kind it is entered as
	WhyPrivate     = "private"     // it is in a private network, which this process may not enter
)

// Error is a failure on the way through a proxy. Its text never holds the
// proxy's login.
type Error struct {
	Fault  Fault
	Why    string
	Status int // an HTTP proxy's answer to CONNECT, 0: none
	Err    error
}

func (e *Error) Error() string {
	status := ""
	if e.Status != 0 {
		status = " (" + strconv.Itoa(e.Status) + ")"
	}
	switch e.Fault {
	case FaultProxy:
		return "the proxy failed: " + e.Why + status
	case FaultUnclear:
		return "through the proxy: the source could not be reached" + status
	case FaultTarget:
		return "the proxy refuses to connect to the source" + status
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "through the proxy: " + e.Why + status
}

func (e *Error) Unwrap() error { return e.Err }

// Timeout: the failure was a wait that ran out.
func (e *Error) Timeout() bool {
	var ne net.Error
	return errors.As(e.Err, &ne) && ne.Timeout()
}

// Errors of a route as a whole.
var (
	// ErrNoProxy: the route has no proxy this process may use (none
	// entered, all switched off), or names one it does not know (its table
	// has not come yet, its password cannot be read). The source is not
	// read directly because of it.
	ErrNoProxy = errors.New("no proxy of the source's proxy choice can be used")
	// ErrFull: every proxy that works has all its connections in use.
	ErrFull = errors.New("all connections of the source's proxies are in use")
)

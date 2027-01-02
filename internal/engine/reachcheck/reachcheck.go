// Package reachcheck looks at a play address from the machine it runs on:
// does the name resolve (A and AAAA), does the port take a connection, is
// the TLS certificate valid and for this name, and does the stream server
// answer. Main runs it itself and asks every stream server to run it for
// the others (uplink.MsgReachCheck), so the panel can tell a server that is
// down, a name that is gone or a certificate that ran out from a server
// that is fine from everywhere it can look.
//
// It only looks: one connection, one GET /healthz, nothing of the answer
// but its status is kept. A play name may be a reseller's, and lead anywhere:
// the name is looked up once, the connection goes to what was found then, and
// to an internal address only when it is known as the server's own.
package reachcheck

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// Target is a play address: the name or IP viewers are sent to, its port and
// whether they connect with TLS.
type Target struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	TLS  bool   `json:"tls,omitempty"`
}

// States of a step. Empty: the step was not tried (an earlier one failed, or
// the address has no TLS).
const (
	OK = "ok"
	// DNS
	NoName   = "no_name"  // the name does not exist or has no address
	DNSError = "dns_fail" // the resolver did not answer
	// Port
	Refused = "refused" // nothing listens there
	Timeout = "timeout" // no answer in time
	Failed  = "failed"  // another error
	// Internal: it leads to internal addresses that are not known as the
	// server's own; no connection was tried.
	Internal = "internal"
	// TLS
	Expired   = "expired"    // the certificate ran out (or is not valid yet)
	WrongName = "wrong_name" // it is for another name
	Untrusted = "untrusted"  // its issuer is not trusted
	// HTTP
	NoAnswer = "no_answer" // the connection gave no HTTP answer
	BadCode  = "bad_code"  // another answer than a stream server's 200
)

// Result is what one place saw of a target.
type Result struct {
	Target
	DNS      string     `json:"dns,omitempty"`
	V4       []string   `json:"v4,omitempty"` // the addresses the name resolves to here, sorted, at most MaxAddrs
	V6       []string   `json:"v6,omitempty"`
	Port     string     `json:"port,omitempty"`
	Cert     string     `json:"cert,omitempty"`
	NotAfter *time.Time `json:"not_after,omitempty"` // the certificate's end, when one was shown
	HTTP     string     `json:"http,omitempty"`
	Status   int        `json:"status,omitempty"` // the HTTP status
	MS       int        `json:"ms,omitempty"`     // until the answer, in milliseconds
}

// Fine: every step that applies passed.
func (r Result) Fine() bool {
	return r.DNS == OK && r.Port == OK && r.HTTP == OK && (!r.TLS || r.Cert == OK)
}

const (
	// MaxTargets bounds one request; MaxAddrs the addresses kept per family.
	MaxTargets = 8
	MaxAddrs   = 8
	stepWait   = 5 * time.Second
	maxHost    = 253
)

// Valid: a target that may be checked.
func (t Target) Valid() bool {
	return t.Host != "" && len(t.Host) <= maxHost && t.Port > 0 && t.Port < 65536
}

// Checker runs the checks. The zero value uses the system's resolver and
// certificate roots.
type Checker struct {
	Resolver *net.Resolver
	Roots    *x509.CertPool // nil: the system's
	Now      func() time.Time
	// Own are internal addresses that are the server's own: a connection to
	// these is allowed.
	Own map[netip.Addr]bool
}

// IsInternal: an address inside a network or a machine, not on the internet.
func IsInternal(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() ||
		sharedSpace.Contains(a) || thisNetwork.Contains(a)
}

var (
	sharedSpace = netip.MustParsePrefix("100.64.0.0/10") // behind a provider's NAT
	thisNetwork = netip.MustParsePrefix("0.0.0.0/8")
)

// Check looks at one target (at most about three times stepWait).
func (c Checker) Check(ctx context.Context, t Target) Result {
	res := Result{Target: t}
	if !t.Valid() {
		res.DNS = NoName
		return res
	}
	start := time.Now()
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(t.Host); err == nil { // an address: nothing to resolve
		res.DNS, addrs = OK, []netip.Addr{ip.Unmap()}
		if ip.Unmap().Is4() {
			res.V4 = []string{ip.Unmap().String()}
		} else {
			res.V6 = []string{ip.String()}
		}
	} else if addrs = c.resolve(ctx, &res); addrs == nil {
		return res
	}
	addrs = slices.DeleteFunc(addrs, func(a netip.Addr) bool { return IsInternal(a) && !c.Own[a] })
	if len(addrs) == 0 {
		res.Port = Internal
		return res
	}
	dctx, cancel := context.WithTimeout(ctx, stepWait)
	defer cancel()
	conn, err := dial(dctx, addrs, t.Port)
	if err != nil {
		res.Port = dialState(err)
		return res
	}
	defer conn.Close()
	res.Port = OK
	_ = conn.SetDeadline(time.Now().Add(2 * stepWait))
	if t.TLS {
		tc, ok := c.handshake(dctx, conn, &res)
		if !ok {
			return res
		}
		conn = tc
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(t.Host, strconv.Itoa(t.Port))+"/healthz", nil)
	req.Header.Set("Connection", "close")
	req.Header.Set("User-Agent", "IPTVOS-Check")
	res.HTTP = NoAnswer
	if err := req.Write(conn); err != nil {
		return res
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), req)
	if err != nil {
		return res
	}
	resp.Body.Close()
	res.Status, res.MS = resp.StatusCode, int(time.Since(start).Milliseconds())
	res.HTTP = OK
	if resp.StatusCode != http.StatusOK {
		res.HTTP = BadCode
	}
	return res
}

// dial connects to the first of the addresses that answers, in the resolver's
// order; each gets its share of the time, at least two seconds.
func dial(ctx context.Context, addrs []netip.Addr, port int) (conn net.Conn, err error) {
	end, _ := ctx.Deadline()
	for i, a := range addrs {
		one, cancel := context.WithTimeout(ctx, max(time.Until(end)/time.Duration(len(addrs)-i), 2*time.Second))
		c, e := (&net.Dialer{}).DialContext(one, "tcp", netip.AddrPortFrom(a, uint16(port)).String())
		cancel()
		if e == nil {
			return c, nil
		}
		if err == nil { // the first one's error, as a player that tries them in this order
			err = e
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}

// resolve fills the addresses of a name and returns them in the resolver's
// order; nil: it has none here.
func (c Checker) resolve(ctx context.Context, res *Result) []netip.Addr {
	r := c.Resolver
	if r == nil {
		r = net.DefaultResolver
	}
	rctx, cancel := context.WithTimeout(ctx, stepWait)
	defer cancel()
	addrs, err := r.LookupNetIP(rctx, "ip", res.Host)
	if err != nil || len(addrs) == 0 {
		res.DNS = DNSError
		var de *net.DNSError
		if err == nil || (errors.As(err, &de) && de.IsNotFound) {
			res.DNS = NoName
		}
		return nil
	}
	for i, a := range addrs {
		a = a.Unmap().WithZone("")
		if addrs[i] = a; a.Is4() {
			res.V4 = append(res.V4, a.String())
		} else {
			res.V6 = append(res.V6, a.String())
		}
	}
	res.V4, res.V6 = tidy(res.V4), tidy(res.V6)
	res.DNS = OK
	return addrs
}

func tidy(list []string) []string {
	slices.Sort(list)
	list = slices.Compact(list)
	if len(list) > MaxAddrs {
		list = list[:MaxAddrs]
	}
	return list
}

func dialState(err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return Timeout
	case isRefused(err):
		return Refused
	}
	return Failed
}

func isRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

// handshake does the TLS handshake and judges the certificate itself, so
// the certificate's end is known also when it is not valid.
func (c Checker) handshake(ctx context.Context, conn net.Conn, res *Result) (net.Conn, bool) {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	res.Cert = Failed
	tc := tls.Client(conn, &tls.Config{ServerName: res.Host, MinVersion: tls.VersionTLS12,
		// verified just below, with the reason kept
		InsecureSkipVerify: true, //nolint:gosec
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			leaf := cs.PeerCertificates[0]
			na := leaf.NotAfter
			res.NotAfter = &na
			inter := x509.NewCertPool()
			for _, ic := range cs.PeerCertificates[1:] {
				inter.AddCert(ic)
			}
			// the name first: a certificate for another name that also ran
			// out is, for the operator, the wrong certificate
			if err := leaf.VerifyHostname(res.Host); err != nil {
				res.Cert = WrongName
				return err
			}
			if now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
				res.Cert = Expired
				return errors.New("certificate not valid now")
			}
			if _, err := leaf.Verify(x509.VerifyOptions{Roots: c.Roots, Intermediates: inter, CurrentTime: now}); err != nil {
				res.Cert = Untrusted
				return err
			}
			res.Cert = OK
			return nil
		}})
	if err := tc.HandshakeContext(ctx); err != nil {
		return nil, false
	}
	return tc, true
}

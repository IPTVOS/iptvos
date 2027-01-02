// Package access decides who may watch on a stream server (an LB):
//
//   - Token: Main signs a short-lived viewer token (Ed25519, so an LB can
//     check but never mint one) that names the line, the channel, the LB,
//     the viewer's IP and an expiry. It opens a session once.
//   - Session: the LB then gives the viewer its own session id, extended on
//     every request, for HLS segments, Range requests and reconnects.
//   - Reconcile: Main closes the newest sessions over a line's limit.
//
// There is no admission without Main (K-251): the line cache that let an LB
// check lines itself while Main was away is gone.
package access

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/netip"
	"sync"
	"time"
)

// Token errors.
var (
	ErrMalformed = errors.New("access: malformed token")
	ErrSignature = errors.New("access: bad signature")
	ErrExpired   = errors.New("access: token expired")
	ErrWrongLB   = errors.New("access: token is for another server")
	ErrWrongIP   = errors.New("access: token is for another address")
	ErrReplayed  = errors.New("access: token already used")
	ErrRevoked   = errors.New("access: line revoked")
)

// Claims of a viewer token.
type Claims struct {
	Archive bool // an explicit, signed catch-up grant
	Line    uint64
	Channel uint64
	LB      uint32
	IP      netip.Addr
	Expires time.Time // whole milliseconds
	Nonce   uint64
	// Peer is not in the token: the address it was used from when that is of
	// the other family than IP (a viewer who reaches Main over IPv6 and this
	// server over IPv4). Sessions are reported with IP, the one Main knows.
	Peer netip.Addr
}

// TokenTTL is the lifetime of a viewer token; ClockSkew the tolerance for
// clocks of Main and LB.
const (
	TokenTTL  = 30 * time.Second
	ClockSkew = 2 * time.Second
)

const payloadLen = 8 + 8 + 4 + 16 + 8 + 8

func (c Claims) payload() []byte {
	b := make([]byte, payloadLen)
	binary.BigEndian.PutUint64(b[0:], c.Line)
	binary.BigEndian.PutUint64(b[8:], c.Channel)
	binary.BigEndian.PutUint32(b[16:], c.LB)
	ip := c.IP.As16()
	copy(b[20:], ip[:])
	binary.BigEndian.PutUint64(b[36:], uint64(c.Expires.UnixMilli()))
	binary.BigEndian.PutUint64(b[44:], c.Nonce)
	if c.Archive {
		b = append(b, 1)
	}
	return b
}

// Signatures carry a context so a token can never be taken for anything
// else signed with the same key. ("iptv-os line cache v1" was the line
// cache's, retired with K-251; it is not reused.)
const tokenContext = "iptv-os viewer token v1\x00"

func withContext(ctx string, b []byte) []byte { return append([]byte(ctx), b...) }

// Sign makes a token (URL-safe text) for c with Main's private key.
func Sign(key ed25519.PrivateKey, c Claims) string {
	p := c.payload()
	return base64.RawURLEncoding.EncodeToString(append(p, ed25519.Sign(key, withContext(tokenContext, p))...))
}

// Parse checks a token's form and signature and returns its claims; it does
// not check expiry, LB, IP or reuse (Verifier does).
func Parse(pub ed25519.PublicKey, tok string) (Claims, error) {
	b, err := base64.RawURLEncoding.DecodeString(tok)
	size := len(b) - ed25519.SignatureSize
	if err != nil || (size != payloadLen && (size != payloadLen+1 || b[payloadLen] != 1)) {
		return Claims{}, ErrMalformed
	}
	p, sig := b[:size], b[size:]
	if !ed25519.Verify(pub, withContext(tokenContext, p), sig) {
		return Claims{}, ErrSignature
	}
	var ip [16]byte
	copy(ip[:], p[20:36])
	return Claims{
		Archive: size > payloadLen,
		Line:    binary.BigEndian.Uint64(p[0:]),
		Channel: binary.BigEndian.Uint64(p[8:]),
		LB:      binary.BigEndian.Uint32(p[16:]),
		IP:      netip.AddrFrom16(ip).Unmap(),
		Expires: time.UnixMilli(int64(binary.BigEndian.Uint64(p[36:]))),
		Nonce:   binary.BigEndian.Uint64(p[44:]),
	}, nil
}

// Verifier checks tokens on one LB: signature, expiry (with ClockSkew), that
// the token names this LB and the viewer's address, that it is used once,
// and that its line was not revoked after it was issued. Used nonces live in
// memory: an LB that restarts within a token's life could accept it once
// more; the token is still bound to the LB, the address and 32 s.
type Verifier struct {
	pub ed25519.PublicKey
	lb  uint32
	now func() time.Time

	mu      sync.Mutex
	used    map[uint64]time.Time // nonce → when it may be forgotten
	arrived map[uint64]arrival   // nonce → when it came here (arrivals.go)
	revoked map[uint64]time.Time // line → revoked at
	sweep   time.Time
}

// NewVerifier returns a verifier for LB id lb.
func NewVerifier(pub ed25519.PublicKey, lb uint32) *Verifier {
	return &Verifier{pub: pub, lb: lb, now: time.Now, used: map[uint64]time.Time{}, arrived: map[uint64]arrival{}, revoked: map[uint64]time.Time{}}
}

// Revoke marks lines revoked at the given time (Main sends the list every
// few seconds). Tokens issued before that time are refused.
func (v *Verifier) Revoke(lines map[uint64]time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for l, at := range lines {
		v.revoked[l] = at
	}
}

// Verify accepts a token once.
func (v *Verifier) Verify(tok string, ip netip.Addr) (Claims, error) {
	c, err := Parse(v.pub, tok)
	if err != nil {
		return c, err
	}
	now, ip := v.now(), ip.Unmap()
	if c.LB == v.lb {
		v.noteArrival(c, now)
	}
	switch {
	case now.After(c.Expires.Add(ClockSkew)):
		return c, ErrExpired
	case c.Expires.Sub(now) > TokenTTL+ClockSkew: // issued too far ahead: a forged long life is impossible, a clock is off
		return c, ErrExpired
	case c.LB != v.lb:
		return c, ErrWrongLB
	case c.IP != ip && c.IP.Is4() == ip.Is4():
		return c, ErrWrongIP
	case c.IP != ip: // the viewer's other family; the token stays short-lived and good for one use here
		c.Peer = ip
	}
	issued := c.Expires.Add(-TokenTTL)
	v.mu.Lock()
	defer v.mu.Unlock()
	if at, ok := v.revoked[c.Line]; ok && !issued.After(at) {
		return c, ErrRevoked
	}
	if _, ok := v.used[c.Nonce]; ok {
		return c, ErrReplayed
	}
	v.used[c.Nonce] = c.Expires.Add(ClockSkew)
	if now.Sub(v.sweep) > 5*time.Second {
		v.sweep = now
		for n, until := range v.used {
			if now.After(until) {
				delete(v.used, n)
			}
		}
		for l, at := range v.revoked {
			if now.Sub(at) > TokenTTL+2*ClockSkew {
				delete(v.revoked, l) // no token from before it can still be valid
			}
		}
	}
	return c, nil
}

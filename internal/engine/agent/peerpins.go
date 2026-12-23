package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"net"
	"net/http"
	"sync"
	"time"
)

// The CA identifies the installation. Main additionally identifies the current
// enrollment of each member. Track sockets in both directions across rotations.
type peerGate struct {
	mu       sync.Mutex
	required bool
	legacy   bool
	allowed  map[uint32]string
	live     map[net.Conn]string
}
type peerSocketKey struct{}

func (g *peerGate) track(c net.Conn, fp string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.legacy && c != nil {
		if g.live == nil {
			g.live = map[net.Conn]string{}
		}
		g.live[c] = fp
		return true
	}
	if !g.required && g.allowed == nil {
		return true
	}
	for _, want := range g.allowed {
		if want != "" && fp == want && c != nil {
			if g.live == nil {
				g.live = map[net.Conn]string{}
			}
			g.live[c] = fp
			return true
		}
	}
	return false
}
func (g *peerGate) forget(c net.Conn)           { g.mu.Lock(); delete(g.live, c); g.mu.Unlock() }
func (g *peerGate) replace(p map[uint32]string) { g.configure(p, false) }
func (g *peerGate) configure(p map[uint32]string, legacy bool) {
	g.mu.Lock()
	g.legacy = legacy
	if legacy {
		g.allowed = nil
		g.mu.Unlock()
		return
	}
	g.allowed = p
	valid := map[string]bool{}
	for _, v := range p {
		valid[v] = true
	}
	var drop []net.Conn
	for c, fp := range g.live {
		if !valid[fp] {
			delete(g.live, c)
			drop = append(drop, c)
		}
	}
	g.mu.Unlock()
	for _, c := range drop {
		_ = c.SetDeadline(time.Now())
		_ = c.Close()
	}
}

func (g *peerGate) serve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
			c, _ := r.Context().Value(peerSocketKey{}).(net.Conn)
			if !g.track(c, uplink.Fingerprint(r.TLS.PeerCertificates[0].Raw)) {
				w.Header().Set("Connection", "close")
				http.Error(w, "unknown enrollment", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type peerConn struct {
	net.Conn
	gate *peerGate
}

func (c *peerConn) Close() error { c.gate.forget(c); return c.Conn.Close() }

// Preserve the transport's address selection and TLS chain and identity checks.
func (g *peerGate) secure(tr *http.Transport) *http.Transport {
	dial := tr.DialContext
	if dial == nil {
		dial = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	}
	tr.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		raw, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		conn := tls.Client(raw, tr.TLSClientConfig)
		ctx, cancel := context.WithTimeout(ctx, tr.TLSHandshakeTimeout)
		defer cancel()
		if err = conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, err
		}
		wrapped := &peerConn{conn, g}
		chain := conn.ConnectionState().PeerCertificates
		if len(chain) == 0 || !g.track(wrapped, uplink.Fingerprint(chain[0].Raw)) {
			raw.Close()
			return nil, errors.New("unknown peer enrollment")
		}
		return wrapped, nil
	}
	return tr
}

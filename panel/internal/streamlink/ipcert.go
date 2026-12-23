package streamlink

// Certificates for load balancers added by their IP address (#182). Without
// a play domain no certificate names such a server, so its viewers play over
// plain HTTP on port 80 (install.go, lbPlayURL; it stays for old set-top
// boxes). Let's Encrypt also issues certificates for IP addresses, in its
// short-lived profile only (about 6 days): the panel obtains one per load
// balancer with ACME HTTP-01 – the answer goes to that server alone, which
// serves it on its port 80 – renews it when half of it is left, and sends it
// to that server over the control stream. Its port 443 then serves HTTPS for
// its own address (https://<ip>); the play address stays as the operator
// set it.
//
// Only while no play domain is set: with one, every server gets the play
// domain's certificate (playcert.go), as round-robin DNS may send any viewer
// to any of them. Only public addresses (a CA cannot reach a private one).
// The CA is the one chosen for the play domain (Let's Encrypt or its staging
// CA); the setting engine_ip_certs ("off") turns it off.

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/IPTVOS/iptvos/internal/engine/certs"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

const (
	settingIPCerts  = "engine_ip_certs"     // "off": no certificates for IP addresses
	settingIPCertPf = "engine_ip_cert_"     // + server id: its chain (PEM)
	settingIPKeyPf  = "engine_ip_key_"      // + server id: its key, sealed with SECRET_KEY
	settingIPDirPf  = "engine_ip_cert_dir_" // + server id: the ACME directory it came from

	ipRenewBefore = 80 * time.Hour // half of the short-lived profile's 160 hours
	ipAlarmAt     = 48 * time.Hour
)

// ipCert is one load balancer's certificate for its address.
type ipCert struct {
	ip      string
	dir     string
	renewer *certs.Renewer
	cur     *playCert
	loaded  bool // the stored one was read
	state   string
	lastAt  time.Time
	lastErr string
}

// ipCerts is the IP certificates' state (its own lock: taken under e.mu,
// never e.mu under it).
type ipCerts struct {
	mu  sync.Mutex
	by  map[uint32]*ipCert
	off bool // the setting said off at the last check
}

// ipOf is the public IP address in a play address ("" when it names a
// host or a private address).
func (e *Engine) ipOf(playURL string) string {
	u, err := url.Parse(playURL)
	if err != nil {
		return ""
	}
	a, err := netip.ParseAddr(u.Hostname())
	if err != nil {
		return ""
	}
	a = a.Unmap()
	if !e.o.IPCertPrivate && privateAddr(a) {
		return ""
	}
	return a.String()
}

// ipCertServer: a load balancer that gets a certificate for its address
// (e.mu held): an active one, added by a public address, while no play
// domain is set and the setting is on.
func (e *Engine) ipCertServer(s Server, domains []string) string {
	if (s.Role != RoleLB && s.Role != RoleProxy) || s.Status != StatusActive || len(domains) > 0 {
		return ""
	}
	e.ipc.mu.Lock()
	off := e.ipc.off
	e.ipc.mu.Unlock()
	if off {
		return ""
	}
	return e.ipOf(s.PlayURL)
}

// ipCertCheck is one round of the IP certificates (certLoop, after the
// play domain's): obtains, renews and sends them.
func (e *Engine) ipCertCheck(ctx context.Context) {
	raw, err := e.d.setting(ctx, settingPlayDomains, "")
	if err != nil {
		return
	}
	domains := strings.Fields(raw)
	onoff, err := e.d.setting(ctx, settingIPCerts, "on")
	if err != nil {
		return
	}
	ca, err := e.d.setting(ctx, settingACMECA, CALetsEncrypt)
	if err != nil {
		return
	}
	dir := e.directory(ca)
	e.ipc.mu.Lock()
	e.ipc.off = onoff == "off"
	if e.ipc.by == nil {
		e.ipc.by = map[uint32]*ipCert{}
	}
	e.ipc.mu.Unlock()
	type target struct {
		id        uint32
		ip        string
		connected bool
	}
	var todo []target
	e.mu.Lock()
	for id, s := range e.servers {
		if ip := e.ipCertServer(s, domains); ip != "" {
			l := e.live[id]
			todo = append(todo, target{id: id, ip: ip, connected: l != nil && l.connected})
		}
	}
	e.mu.Unlock()
	keep := map[uint32]bool{}
	for _, t := range todo {
		keep[t.id] = true
		e.ipCertOne(ctx, t.id, t.ip, dir, t.connected)
		if ctx.Err() != nil {
			return
		}
	}
	e.ipc.mu.Lock()
	for id := range e.ipc.by {
		if !keep[id] {
			delete(e.ipc.by, id)
		}
	}
	e.ipc.mu.Unlock()
}

// ipCertOne obtains or renews one server's certificate.
func (e *Engine) ipCertOne(ctx context.Context, id uint32, ip, dir string, connected bool) {
	e.ipc.mu.Lock()
	c := e.ipc.by[id]
	if c == nil {
		c = &ipCert{state: "waiting"}
		e.ipc.by[id] = c
	}
	loaded := c.loaded
	e.ipc.mu.Unlock()
	if !loaded {
		cur := e.loadIPCert(ctx, id)
		e.ipc.mu.Lock()
		c.cur, c.loaded = cur, true
		e.ipc.mu.Unlock()
	}
	e.ipc.mu.Lock()
	if c.renewer == nil || c.ip != ip || c.dir != dir {
		c.ip, c.dir = ip, dir
		c.renewer = e.newIPRenewer(id, ip, dir)
	}
	r := c.renewer
	e.ipc.mu.Unlock()
	if !connected {
		e.ipc.mu.Lock()
		if c.state != "failed" {
			c.state = "waiting"
		}
		e.ipc.mu.Unlock()
		return
	}
	if r.Issuer.Client.Key == nil {
		k, err := e.accountKey(ctx)
		if err != nil {
			e.ipResult(id, err)
			return
		}
		r.Issuer.Client.Key = k
	}
	renewed, err := r.Check(ctx)
	if err != nil && ctx.Err() != nil {
		return
	}
	if renewed || err != nil {
		e.ipResult(id, err)
		return
	}
	e.ipc.mu.Lock()
	c.state = "ok"
	e.ipc.mu.Unlock()
}

func (e *Engine) ipResult(id uint32, err error) {
	e.ipc.mu.Lock()
	defer e.ipc.mu.Unlock()
	c := e.ipc.by[id]
	if c == nil {
		return
	}
	c.lastAt = time.Now()
	if err != nil {
		c.state, c.lastErr = "failed", err.Error()
		e.log.Warn("certificate for a load balancer's address not obtained", "lb", id, "ip", c.ip, "err", err)
		return
	}
	c.state, c.lastErr = "ok", ""
	e.log.Info("certificate for a load balancer's address obtained", "lb", id, "ip", c.ip)
}

func (e *Engine) newIPRenewer(id uint32, ip, dir string) *certs.Renewer {
	iss := &certs.Issuer{
		Client:  &acme.Client{DirectoryURL: dir, HTTPClient: e.o.ACMEHTTPClient, UserAgent: "iptv-os-panel"},
		Profile: certs.ProfileShortLived,
		Publish: func(ctx context.Context, token, keyAuth string) error {
			return e.publishIP(ctx, id, ip, token, keyAuth)
		},
		Unpublish: func(token string) { e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: token}) },
	}
	return &certs.Renewer{
		Issuer:      iss,
		Domains:     []string{ip},
		RenewBefore: ipRenewBefore,
		AlarmAt:     ipAlarmAt,
		Current: func() []byte {
			e.ipc.mu.Lock()
			defer e.ipc.mu.Unlock()
			if c := e.ipc.by[id]; c != nil && c.cur != nil && c.cur.dir == dir && namesIP(c.cur.leaf, ip) {
				return c.cur.cert
			}
			return nil
		},
		Save: func(certPEM, keyPEM []byte) error { return e.saveIPCert(id, ip, dir, certPEM, keyPEM) },
	}
}

// namesIP tells whether leaf names the address ip.
func namesIP(leaf *x509.Certificate, ip string) bool {
	want := net.ParseIP(ip)
	for _, a := range leaf.IPAddresses {
		if a.Equal(want) {
			return true
		}
	}
	return false
}

// publishIP gives the challenge answer to the one server and waits until
// it serves it on its port 80.
func (e *Engine) publishIP(ctx context.Context, id uint32, ip, token, keyAuth string) error {
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: token, ACMEKeyAuth: keyAuth}) {
		return fmt.Errorf("streamlink: stream server %d went away", id)
	}
	addr := net.JoinHostPort(ip, "80")
	if e.o.ChallengeAddr != nil {
		addr = e.o.ChallengeAddr(id)
	}
	ctx, cancel := context.WithTimeout(ctx, selfCheckWait)
	defer cancel()
	for {
		err := certs.SelfCheck(ctx, []string{addr}, ip, token, keyAuth)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: token})
			return fmt.Errorf("the server does not serve the challenge answer on port 80: %w", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// saveIPCert stores a server's new certificate (the key sealed) and sends
// it to that server.
func (e *Engine) saveIPCert(id uint32, ip, dir string, certPEM, keyPEM []byte) error {
	leaf, err := leafOf(certPEM)
	if err != nil {
		return err
	}
	if !namesIP(leaf, ip) {
		return errors.New("streamlink: the certificate does not name the server's address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	n := strconv.FormatUint(uint64(id), 10)
	tx, err := e.o.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for k, v := range map[string]string{settingIPCertPf + n: string(certPEM), settingIPKeyPf + n: e.o.Box.Seal(string(keyPEM)), settingIPDirPf + n: dir} {
		if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	c := &playCert{cert: certPEM, key: keyPEM, dir: dir, leaf: leaf}
	e.ipc.mu.Lock()
	if cur := e.ipc.by[id]; cur != nil {
		cur.cur = c
	}
	e.ipc.mu.Unlock()
	if !e.hub.Send(id, uplink.Message{Type: uplink.MsgCert, CertPEM: c.cert, KeyPEM: c.key}) {
		e.log.Warn("certificate for a load balancer's address not sent (sent again when it connects)", "lb", id)
	}
	return nil
}

// loadIPCert reads a server's stored certificate (nil: none or unreadable).
func (e *Engine) loadIPCert(ctx context.Context, id uint32) *playCert {
	n := strconv.FormatUint(uint64(id), 10)
	chain, err := e.d.setting(ctx, settingIPCertPf+n, "")
	if err != nil || chain == "" {
		return nil
	}
	sealed, _ := e.d.setting(ctx, settingIPKeyPf+n, "")
	dir, _ := e.d.setting(ctx, settingIPDirPf+n, "")
	key, err := e.o.Box.Open(sealed)
	if err != nil {
		e.log.Error("a load balancer's certificate key cannot be opened (another SECRET_KEY?)", "lb", id)
		return nil
	}
	leaf, err := leafOf([]byte(chain))
	if err != nil {
		return nil
	}
	return &playCert{cert: []byte(chain), key: []byte(key), dir: dir, leaf: leaf}
}

// ipCertFor is the stored certificate a server that (re)connected gets
// (nil: none, or the server gets none for its address).
func (e *Engine) ipCertFor(id uint32) *playCert {
	e.ipc.mu.Lock()
	defer e.ipc.mu.Unlock()
	if c := e.ipc.by[id]; c != nil {
		return c.cur
	}
	return nil
}

// usesIPCert tells whether a server gets a certificate for its address
// (it then gets no play domain certificate).
func (e *Engine) usesIPCert(id uint32) bool {
	e.ipc.mu.Lock()
	defer e.ipc.mu.Unlock()
	_, ok := e.ipc.by[id]
	return ok
}

// dropIPCert forgets a removed server's certificate.
func (e *Engine) dropIPCert(ctx context.Context, id uint32) {
	n := strconv.FormatUint(uint64(id), 10)
	_, _ = e.o.Pool.Exec(ctx, `DELETE FROM settings WHERE key = ANY($1)`, []string{settingIPCertPf + n, settingIPKeyPf + n, settingIPDirPf + n})
	e.ipc.mu.Lock()
	delete(e.ipc.by, id)
	e.ipc.mu.Unlock()
}

// ipCertView is a server's certificate for its address (e.mu may be held).
func (e *Engine) ipCertView(id uint32) (CertView, bool) {
	e.ipc.mu.Lock()
	defer e.ipc.mu.Unlock()
	c := e.ipc.by[id]
	if c == nil {
		return CertView{}, false
	}
	v := CertView{Kind: "ip", Names: []string{c.ip}, State: c.state, LastError: c.lastErr}
	if c.cur != nil {
		v.fill(c.cur.leaf)
	}
	if !c.lastAt.IsZero() {
		at := c.lastAt
		v.LastAttempt = &at
	}
	return v, true
}

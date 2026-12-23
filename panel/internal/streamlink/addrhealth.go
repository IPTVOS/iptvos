package streamlink

// The play addresses' health and certificates (#190). Every two minutes
// (and at once after a change) the panel checks each enabled address of a
// connected load balancer or proxy server, and of Main, in this order:
//
//   - dns: a domain resolves to one of the server's addresses (where its
//     control stream comes from, its interfaces', its SSH host);
//   - cert: a domain the play certificate does not name gets its own
//     certificate (ACME HTTP-01 through that server alone, as for an IP
//     address, ipcert.go; Let's Encrypt or the CA chosen for the play
//     certificate), renewed 30 days before its end and sent to the server
//     (protocol 23: served by its name beside the play certificate);
//   - port: the address's port answers from outside;
//   - tls: an https address serves a valid certificate for its name.
//
// The first step that fails marks the address failed (the step, the error,
// since when): viewers skip it and it is a server issue (#183). A
// reseller's domain is used only once a check passed: its DNS and its
// certificate come first. An address whose certificate is off (TLS) gets
// none: HTTP only.
//
// Main's names (maindomains.go) are checked for their DNS and port 80 (HTTP
// always works there); their certificates are Caddy's, so a missing one
// does not fail the address (viewers get HTTP) but is an issue of its own.

import (
	"context"
	"crypto/tls"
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
	addrEvery       = 2 * time.Minute
	addrTimeout     = 5 * time.Second
	addrParallel    = 8
	addrCertRenew   = 30 * 24 * time.Hour
	addrCertRetry   = 30 * time.Minute // a failed certificate is tried again after this
	addrCertResend  = 30 * time.Second // a named certificate the server does not serve yet is sent again after this
	maxAddrErrorLen = 300
)

// addrChecks is the checks' state (its own lock: taken under e.mu, never
// e.mu under it).
type addrChecks struct {
	mu    sync.Mutex
	kick  chan struct{}
	certs map[int]*addrCert // by address id
	sent  map[string]time.Time
}

// addrCert is one domain's certificate renewer.
type addrCert struct {
	host    string
	dir     string
	renewer *certs.Renewer
}

func (e *Engine) kickAddrs() {
	e.addrChk.mu.Lock()
	k := e.addrChk.kick
	e.addrChk.mu.Unlock()
	if k != nil {
		select {
		case k <- struct{}{}:
		default:
		}
	}
}

func (e *Engine) addrLoop(ctx context.Context) {
	every := e.o.AddrEvery
	if every <= 0 {
		every = addrEvery
	}
	e.addrChk.mu.Lock()
	if e.addrChk.kick == nil {
		e.addrChk.kick = make(chan struct{}, 1)
	}
	kick := e.addrChk.kick
	e.addrChk.mu.Unlock()
	t := time.NewTimer(5 * time.Second) // the servers connect first
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		e.addrRound(ctx)
		t.Reset(every)
	}
}

// addrTarget is one address to check with what the check needs.
type addrTarget struct {
	a        PlayAddress
	server   uint32
	ips      map[netip.Addr]bool
	named    bool // the server takes named certificates (protocol 23)
	playName bool // the play certificate names it
	main     bool // one of Main's (maindomains.go)
}

// addrRound checks every enabled address of the connected load balancers
// and proxy servers.
func (e *Engine) addrRound(ctx context.Context) {
	pc := e.playSnap()
	var todo []addrTarget
	var mainIPs map[netip.Addr]bool
	e.mu.Lock()
	for id, list := range e.addrs {
		s, ok := e.servers[id]
		l := e.live[id]
		main := ok && s.Role == RoleMain
		if !ok || (!main && (s.Status != StatusActive || l == nil || !l.connected)) {
			continue
		}
		ips := e.serverAddrSet(s, l)
		if main {
			mainIPs = ips
		}
		for _, a := range list {
			if !a.Enabled {
				continue
			}
			t := addrTarget{a: a, server: id, ips: ips, main: main, playName: inList(pc.domains, a.host())}
			t.named = l != nil && l.rep.Protocol >= ProxyProtocol
			todo = append(todo, t)
		}
	}
	e.mu.Unlock()
	// Main: also the addresses the panel's own names resolve to (the link
	// host and PUBLIC_URL's host may be names)
	if mainIPs != nil {
		for _, h := range []string{hostOf(e.o.LinkHost), publicHost(e.o.PublicURL)} {
			if h == "" || net.ParseIP(h) != nil {
				continue
			}
			if ips, err := e.lookup(ctx, h); err == nil {
				for _, ip := range ips {
					if a, err := netip.ParseAddr(ip); err == nil && !privateAddr(a.Unmap()) {
						mainIPs[a.Unmap()] = true
					}
				}
			}
		}
	}
	sem := make(chan struct{}, addrParallel)
	var wg sync.WaitGroup
	for _, t := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			step, err := e.checkAddr(ctx, t)
			if ctx.Err() != nil {
				return
			}
			state, msg := AddrOK, ""
			var note addrNote
			if errors.As(err, &note) { // passed, with a remark
				msg, err = string(note), nil
			}
			if err != nil {
				state, msg = AddrFailed, err.Error()
				if len(msg) > maxAddrErrorLen {
					msg = msg[:maxAddrErrorLen]
				}
			}
			if err := e.d.saveAddrHealth(ctx, t.a.ID, state, step, msg, time.Now()); err != nil && ctx.Err() == nil {
				e.log.Warn("play address check not saved", "address", t.a.URL, "err", err)
			}
		}()
	}
	wg.Wait()
	e.dropAddrCerts(todo)
	_ = e.refresh(ctx)
	e.sendAddrCerts()
	e.readCaddy()
	e.writeMainSites()
}

// publicHost is the host of a URL ("" none).
func publicHost(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return ""
	}
	return p.Hostname()
}

func inList(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// serverAddrSet is where a server can be reached (e.mu held): its control
// stream's source, its public interface addresses (a private, loopback,
// link-local or container network address of an interface proves nothing
// about a public name), its SSH host and the IP addresses of its play
// addresses.
func (e *Engine) serverAddrSet(s Server, l *lbLive) map[netip.Addr]bool {
	out := map[netip.Addr]bool{}
	parse := func(v string) (netip.Addr, bool) {
		if a, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil {
			return a.Unmap(), true
		} else if p, err := netip.ParsePrefix(v); err == nil {
			return p.Addr().Unmap(), true
		}
		return netip.Addr{}, false
	}
	add := func(v string) {
		if a, ok := parse(v); ok {
			out[a] = true
		}
	}
	add(e.hub.Addr(s.ID))
	if s.Role == RoleMain { // the address the servers reach the panel at, and PUBLIC_URL's
		add(hostOf(e.o.LinkHost))
		add(publicHost(e.o.PublicURL))
	}
	if l != nil && l.rep.Host != nil {
		for _, v := range l.rep.Host.Addrs {
			if a, ok := parse(v); ok && !privateAddr(a) && !a.IsMulticast() {
				out[a] = true
			}
		}
	}
	add(s.SSHHost)
	if h, _, err := net.SplitHostPort(s.RelayAddr); err == nil {
		add(h)
	}
	for _, a := range e.addrs[s.ID] {
		add(a.host())
	}
	return out
}

// checkAddr runs one address's steps; it returns the step that failed.
func (e *Engine) checkAddr(ctx context.Context, t addrTarget) (string, error) {
	host := t.a.host()
	port := portOf(t.a.URL)
	dial := host
	if t.a.isDomain() {
		ips, err := e.lookup(ctx, host)
		if err != nil {
			return StepDNS, fmt.Errorf("the name does not resolve: %s", plainNetErr(err))
		}
		match := ""
		for _, ip := range ips {
			if a, err := netip.ParseAddr(ip); err == nil && t.ips[a.Unmap()] {
				match = a.Unmap().String()
				break
			}
		}
		if match == "" {
			return StepDNS, fmt.Errorf("the name points to %s, not to this server", strings.Join(ips, ", "))
		}
		dial = match
		// its own certificate: needed for an https address; an http one
		// gets it too (HTTPS on every address, #192) but plays without it.
		// Not for a private address: no CA reaches it (as ipcert.go).
		if a := netip.MustParseAddr(match); !t.main && t.a.TLS && !t.playName && (e.o.IPCertPrivate || !privateAddr(a)) {
			if err := e.addrCertOne(ctx, t); err != nil && strings.HasPrefix(t.a.URL, "https://") {
				return StepCert, err
			}
		}
	}
	target := net.JoinHostPort(dial, port)
	if t.main && e.o.MainHTTPAddr != "" && port == "80" {
		target = e.o.MainHTTPAddr // tests: Caddy's HTTP port
	}
	d := net.Dialer{Timeout: addrTimeout}
	c, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		// Main's own name whose DNS points here: a server behind NAT may
		// not reach its own public address (no hairpin); Caddy listening
		// on this host's port 80 is what answers the name
		if t.main && t.a.isDomain() && port == "80" {
			if lc, lerr := d.DialContext(ctx, "tcp", e.mainLocalHTTP()); lerr == nil {
				lc.Close()
				return "", addrNote(fmt.Sprintf("port 80 checked on this server: its public address %s does not answer from here (%s; NAT without hairpin?)",
					dial, plainNetErr(err)))
			}
		}
		return StepPort, fmt.Errorf("port %s does not answer: %s", port, plainNetErr(err))
	}
	c.Close()
	if strings.HasPrefix(t.a.URL, "https://") {
		roots := e.o.AddrRoots
		tc, err := tls.DialWithDialer(&net.Dialer{Timeout: addrTimeout}, "tcp", net.JoinHostPort(dial, port),
			&tls.Config{ServerName: host, RootCAs: roots, MinVersion: tls.VersionTLS12})
		if err != nil {
			var ve *tls.CertificateVerificationError
			if errors.As(err, &ve) && t.a.isDomain() && !t.named && !t.playName {
				return StepTLS, errors.New("the server's agent is too old for a certificate of its own (update it)")
			}
			return StepTLS, fmt.Errorf("no valid certificate: %s", plainNetErr(err))
		}
		tc.Close()
	}
	return "", nil
}

// addrNote is a passed check with a remark (kept as its last_error).
type addrNote string

func (n addrNote) Error() string { return string(n) }

// mainLocalHTTP is where Caddy listens for HTTP on the panel's server
// (Options.MainLocalHTTP; default 127.0.0.1:80).
func (e *Engine) mainLocalHTTP() string {
	if e.o.MainLocalHTTP != "" {
		return e.o.MainLocalHTTP
	}
	return "127.0.0.1:80"
}

// lookup resolves a host name (Options.LookupHost in tests).
func (e *Engine) lookup(ctx context.Context, host string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, addrTimeout)
	defer cancel()
	if e.o.LookupHost != nil {
		return e.o.LookupHost(ctx, host)
	}
	return net.DefaultResolver.LookupHost(ctx, host)
}

// portOf is an address's port (by its scheme when none is written).
func portOf(u string) string {
	if i := strings.Index(u, "://"); i > 0 {
		hp := u[i+3:]
		if _, p, err := net.SplitHostPort(hp); err == nil {
			return p
		}
		if u[:i] == "http" {
			return "80"
		}
	}
	return "443"
}

// ---- certificates for domains ------------------------------------------------------

// addrCertOne obtains or renews a domain address's certificate (its DNS
// passed). Only for servers whose agent serves named certificates.
func (e *Engine) addrCertOne(ctx context.Context, t addrTarget) error {
	if !t.named {
		return nil // the TLS step says so for an https address
	}
	host := t.a.host()
	// after a failed attempt the next one waits (the CA limits failed
	// validations per name): kept by the name, so removing the address and
	// adding it again does not start over; a certificate with time left
	// keeps serving
	if at, msg, ok := e.addrCertFailure(ctx, host); ok && time.Since(at) < addrCertRetry {
		if cur := e.storedAddrCert(t.a.ID); cur != nil && time.Until(cur.NotAfter) > alarmAt {
			return nil
		}
		return fmt.Errorf("its certificate could not be obtained: %s", msg)
	}
	ca, err := e.d.setting(ctx, settingACMECA, CALetsEncrypt)
	if err != nil {
		return err
	}
	dir := e.directory(ca)
	e.addrChk.mu.Lock()
	if e.addrChk.certs == nil {
		e.addrChk.certs = map[int]*addrCert{}
	}
	c := e.addrChk.certs[t.a.ID]
	if c == nil || c.host != host || c.dir != dir {
		c = &addrCert{host: host, dir: dir, renewer: e.newAddrRenewer(t.a.ID, t.server, host, dir)}
		e.addrChk.certs[t.a.ID] = c
	}
	r := c.renewer
	e.addrChk.mu.Unlock()
	if r.Issuer.Client.Key == nil {
		k, err := e.accountKey(ctx)
		if err != nil {
			return err
		}
		r.Issuer.Client.Key = k
	}
	_, err = r.Check(ctx)
	if err != nil && ctx.Err() == nil {
		msg := err.Error()
		if len(msg) > maxAddrErrorLen {
			msg = msg[:maxAddrErrorLen]
		}
		_, _ = e.o.Pool.Exec(ctx, `UPDATE engine_play_addresses SET cert_error = $2, cert_at = now() WHERE id = $1`, t.a.ID, msg)
		_, _ = e.o.Pool.Exec(ctx, `INSERT INTO engine_addr_cert_failures (name, failed_at, error) VALUES ($1, now(), $2)
			ON CONFLICT (name) DO UPDATE SET failed_at = now(), error = $2`, host, msg)
		// a certificate that still has time left keeps serving
		if cur := e.storedAddrCert(t.a.ID); cur != nil && time.Until(cur.NotAfter) > alarmAt {
			return nil
		}
		return fmt.Errorf("its certificate could not be obtained: %w", err)
	}
	if err == nil {
		_, _ = e.o.Pool.Exec(ctx, `DELETE FROM engine_addr_cert_failures WHERE name = $1`, host)
	}
	return nil
}

// addrCertFailure is the last failed certificate attempt for a name.
func (e *Engine) addrCertFailure(ctx context.Context, host string) (time.Time, string, bool) {
	var at time.Time
	var msg string
	if err := e.o.Pool.QueryRow(ctx, `SELECT failed_at, error FROM engine_addr_cert_failures WHERE name = $1`, host).Scan(&at, &msg); err != nil {
		return time.Time{}, "", false
	}
	return at, msg, true
}

func (e *Engine) newAddrRenewer(id int, server uint32, host, dir string) *certs.Renewer {
	iss := &certs.Issuer{
		Client: &acme.Client{DirectoryURL: dir, HTTPClient: e.o.ACMEHTTPClient, UserAgent: "iptv-os-panel"},
		Publish: func(ctx context.Context, token, keyAuth string) error {
			return e.publishAddr(ctx, server, host, token, keyAuth)
		},
		Unpublish: func(token string) { e.hub.Send(server, uplink.Message{Type: uplink.MsgACME, ACMEToken: token}) },
	}
	return &certs.Renewer{
		Issuer:      iss,
		Domains:     []string{host},
		RenewBefore: addrCertRenew,
		AlarmAt:     alarmAt,
		Current: func() []byte {
			a, err := e.d.playAddress(context.Background(), id)
			if err != nil || a.certPEM == "" || a.certDir != dir {
				return nil
			}
			if leaf, err := leafOf([]byte(a.certPEM)); err != nil || leaf.VerifyHostname(host) != nil {
				return nil
			}
			return []byte(a.certPEM)
		},
		Save: func(certPEM, keyPEM []byte) error { return e.saveAddrCert(id, server, host, dir, certPEM, keyPEM) },
	}
}

// publishAddr gives the challenge answer to the one server and waits until
// it serves it on its port 80 for the name.
func (e *Engine) publishAddr(ctx context.Context, server uint32, host, token, keyAuth string) error {
	if !e.hub.Send(server, uplink.Message{Type: uplink.MsgACME, ACMEToken: token, ACMEKeyAuth: keyAuth}) {
		return fmt.Errorf("streamlink: stream server %d went away", server)
	}
	addr := net.JoinHostPort(host, "80")
	if e.o.ChallengeAddr != nil {
		addr = e.o.ChallengeAddr(server)
	}
	ctx, cancel := context.WithTimeout(ctx, selfCheckWait)
	defer cancel()
	for {
		err := certs.SelfCheck(ctx, []string{addr}, host, token, keyAuth)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			e.hub.Send(server, uplink.Message{Type: uplink.MsgACME, ACMEToken: token})
			return fmt.Errorf("the server does not serve the challenge answer on port 80: %w", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// saveAddrCert stores a domain's new certificate (the key sealed) and
// sends it to its server.
func (e *Engine) saveAddrCert(id int, server uint32, host, dir string, certPEM, keyPEM []byte) error {
	leaf, err := leafOf(certPEM)
	if err != nil {
		return err
	}
	if leaf.VerifyHostname(host) != nil {
		return errors.New("streamlink: the certificate does not name the address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := e.o.Pool.Exec(ctx, `UPDATE engine_play_addresses SET cert_pem = $2, cert_key_enc = $3, cert_dir = $4, cert_error = '',
		cert_at = now() WHERE id = $1`, id, string(certPEM), e.o.Box.Seal(string(keyPEM)), dir); err != nil {
		return err
	}
	if !e.hub.Send(server, uplink.Message{Type: uplink.MsgCert, CertName: host, CertPEM: certPEM, KeyPEM: keyPEM}) {
		e.log.Warn("certificate for a play address not sent (sent again when the server connects)", "lb", server, "name", host)
	}
	e.addrChk.mu.Lock()
	if e.addrChk.sent == nil {
		e.addrChk.sent = map[string]time.Time{}
	}
	e.addrChk.sent[sentKey(server, host)] = time.Now()
	e.addrChk.mu.Unlock()
	e.log.Info("certificate for a play address obtained", "lb", server, "name", host)
	return nil
}

func sentKey(server uint32, host string) string {
	return strconv.FormatUint(uint64(server), 10) + "/" + host
}

// storedAddrCert is an address's stored leaf (nil: none).
func (e *Engine) storedAddrCert(id int) *x509.Certificate {
	a, err := e.d.playAddress(context.Background(), id)
	if err != nil || a.certPEM == "" {
		return nil
	}
	leaf, err := leafOf([]byte(a.certPEM))
	if err != nil {
		return nil
	}
	return leaf
}

// dropAddrCerts forgets the renewers of addresses no longer checked.
func (e *Engine) dropAddrCerts(checked []addrTarget) {
	keep := map[int]bool{}
	for _, t := range checked {
		keep[t.a.ID] = true
	}
	e.addrChk.mu.Lock()
	for id := range e.addrChk.certs {
		if !keep[id] {
			delete(e.addrChk.certs, id)
		}
	}
	e.addrChk.mu.Unlock()
}

// sendAddrCerts brings every connected server of protocol 23 to serve
// exactly its domains' certificates: a stored one it does not serve (or
// an older one) is sent, one it serves for a name it no longer has is
// removed. Read from its report; at most every addrCertResend per name.
func (e *Engine) sendAddrCerts() {
	type send struct {
		id   uint32
		name string
		cert []byte
		key  []byte
	}
	var sends []send
	now := time.Now()
	e.mu.Lock()
	for id, l := range e.live {
		s := e.servers[id]
		if !l.connected || l.repAt.IsZero() || l.rep.Protocol < ProxyProtocol || s.Role == RoleMain || s.Status != StatusActive {
			continue
		}
		served := map[string]time.Time{}
		for _, c := range l.rep.NamedCerts {
			for _, n := range c.Names {
				served[strings.ToLower(n)] = c.NotAfter
			}
		}
		want := map[string]bool{}
		for _, a := range e.addrs[id] {
			if !a.isDomain() || a.certPEM == "" || !a.TLS {
				continue // a name without a certificate (TLS off) leaves the server
			}
			h := a.host()
			want[h] = true
			leaf, err := leafOf([]byte(a.certPEM))
			if err != nil {
				continue
			}
			if na, ok := served[h]; ok && na.Equal(leaf.NotAfter) {
				continue
			}
			key, err := e.o.Box.Open(a.keyEnc)
			if err != nil {
				continue
			}
			sends = append(sends, send{id, h, []byte(a.certPEM), []byte(key)})
		}
		for n := range served {
			if !want[n] {
				sends = append(sends, send{id: id, name: n})
			}
		}
	}
	e.mu.Unlock()
	for _, s := range sends {
		k := sentKey(s.id, s.name)
		if s.cert == nil {
			k += "/removed"
		}
		e.addrChk.mu.Lock()
		if e.addrChk.sent == nil {
			e.addrChk.sent = map[string]time.Time{}
		}
		last, seen := e.addrChk.sent[k]
		if seen && now.Sub(last) < addrCertResend {
			e.addrChk.mu.Unlock()
			continue
		}
		e.addrChk.sent[k] = now
		e.addrChk.mu.Unlock()
		e.hub.Send(s.id, uplink.Message{Type: uplink.MsgCert, CertName: s.name, CertPEM: s.cert, KeyPEM: s.key})
	}
}

// addrCertView is an address's own certificate for the views (nil: an IP
// address).
func addrCertView(a PlayAddress, playNames []string) *AddrCertView {
	if !a.isDomain() {
		return nil
	}
	if !a.TLS {
		return &AddrCertView{State: "off"}
	}
	if inList(playNames, a.host()) {
		return &AddrCertView{State: "play"}
	}
	v := &AddrCertView{State: "waiting", LastError: a.certErr, At: a.certAt}
	if a.certPEM != "" {
		if leaf, err := leafOf([]byte(a.certPEM)); err == nil {
			na := leaf.NotAfter
			v.NotAfter, v.Issuer, v.State = &na, issuerName(leaf), "ok"
		}
	}
	if a.certErr != "" && (v.NotAfter == nil || time.Until(*v.NotAfter) < alarmAt) {
		v.State = "failed"
	}
	return v
}

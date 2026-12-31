package streamlink

// The play domain's certificate (#51): the panel obtains and renews it with
// ACME HTTP-01 (internal/engine/certs), pushes each challenge answer to every
// connected stream server and checks on their port 80 that all of them serve
// it before the CA is asked, and sends the chain and key to every server over
// the control stream, again whenever a server (re)connects.

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/IPTVOS/iptvos/internal/engine/certs"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/alert"
)

// Settings of the play certificate (table settings).
const (
	settingPlayDomains = "engine_play_domains"  // the names, space separated; empty: no certificate
	settingACMECA      = "engine_acme_ca"       // CALetsEncrypt | CAStaging
	settingACMEAccount = "engine_acme_account"  // the ACME account key (PKCS #8 PEM), sealed with SECRET_KEY
	settingPlayCert    = "engine_play_cert"     // the chain (PEM)
	settingPlayKey     = "engine_play_key"      // its key (PKCS #8 PEM), sealed with SECRET_KEY
	settingPlayCertDir = "engine_play_cert_dir" // the ACME directory the chain came from
)

// ACME CAs the operator picks from.
const (
	CALetsEncrypt = "letsencrypt"         // Let's Encrypt (the default)
	CAStaging     = "letsencrypt_staging" // Let's Encrypt's staging CA: untrusted certificates, for trying it out
)

const stagingURL = "https://acme-staging-v02.api.letsencrypt.org/directory"

// Timing of the play certificate.
const (
	certEvery     = time.Hour        // the renewer's check
	selfCheckWait = 60 * time.Second // every server serves a challenge answer by then
	maxPlayNames  = 20
	alarmAt       = 21 * 24 * time.Hour // certs.Renewer's default
)

var (
	errBadDomain = errors.New("streamlink: bad play domain")
	errNoServer  = errors.New("streamlink: no stream server connected")
)

// CertStatus is the play certificate on the stream servers page.
type CertStatus struct {
	Domains  []string   `json:"domains"`
	CA       string     `json:"ca"`        // CALetsEncrypt | CAStaging
	CustomCA bool       `json:"custom_ca"` // ENGINE_ACME_DIRECTORY overrides CA
	State    string     `json:"state"`     // off | waiting | ok | failed
	NotAfter *time.Time `json:"not_after"` // the stored certificate's expiry
	// #182: who issued the stored certificate and when (its last renewal)
	Issuer      string     `json:"issuer,omitempty"`
	IssuedAt    *time.Time `json:"issued_at,omitempty"`
	LastAttempt *time.Time `json:"last_attempt"`
	LastError   string     `json:"last_error"`
}

// playCert is the stored certificate in memory.
type playCert struct {
	cert, key []byte // PEM; the key in the clear (memory only)
	dir       string // the ACME directory it came from
	leaf      *x509.Certificate
}

// certState is the renewer's state (e.certMu).
type certState struct {
	cur     *playCert
	chals   map[string]string // pending challenge answers: token → key authorization
	peers   map[uint32]string // a server's address as the control port saw it
	renewer *certs.Renewer
	domains []string // the renewer's
	dir     string   // the renewer's
	gen     int      // a new renewer: an older one's Save is refused
	state   string
	lastAt  time.Time
	lastErr string
	alarmed bool
}

// PlayCert returns the stored chain (nil when there is none).
func (e *Engine) PlayCert() []byte {
	e.certMu.Lock()
	defer e.certMu.Unlock()
	if e.cs.cur == nil {
		return nil
	}
	return e.cs.cur.cert
}

// directory is the ACME directory URL for ca.
func (e *Engine) directory(ca string) string {
	if e.o.ACMEDirectory != "" {
		return e.o.ACMEDirectory
	}
	if ca == CAStaging {
		return stagingURL
	}
	return acme.LetsEncryptURL
}

// NormalizeDomains checks the play domain names: host names (no IP, no
// wildcard: HTTP-01 cannot validate one), lower case, each once.
func NormalizeDomains(in []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, raw := range in {
		for _, d := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
			d = strings.TrimSuffix(strings.ToLower(d), ".")
			if !validHost(d) {
				return nil, errBadDomain
			}
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	if len(out) > maxPlayNames {
		return nil, errBadDomain
	}
	return out, nil
}

func validHost(d string) bool {
	if d == "" || len(d) > 253 || net.ParseIP(d) != nil {
		return false
	}
	labels := strings.Split(d, ".")
	if _, err := strconv.Atoi(labels[len(labels)-1]); err == nil { // a numeric top-level label
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// loadPlayCert reads the stored certificate (the panel's start).
func (e *Engine) loadPlayCert(ctx context.Context) error {
	chain, err := e.d.setting(ctx, settingPlayCert, "")
	if err != nil || chain == "" {
		return err
	}
	sealed, err := e.d.setting(ctx, settingPlayKey, "")
	if err != nil {
		return err
	}
	dir, err := e.d.setting(ctx, settingPlayCertDir, "")
	if err != nil {
		return err
	}
	key, err := e.o.Box.Open(sealed)
	if err != nil {
		return fmt.Errorf("the play certificate's key cannot be opened (another SECRET_KEY?): %w", err)
	}
	leaf, err := leafOf([]byte(chain))
	if err != nil {
		return err
	}
	e.certMu.Lock()
	e.cs.cur = &playCert{cert: []byte(chain), key: []byte(key), dir: dir, leaf: leaf}
	e.certMu.Unlock()
	return nil
}

func leafOf(chain []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(chain)
	if b == nil || b.Type != "CERTIFICATE" {
		return nil, errors.New("streamlink: no certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

// covers tells whether leaf names every domain.
func covers(leaf *x509.Certificate, domains []string) bool {
	for _, d := range domains {
		if leaf.VerifyHostname(d) != nil {
			return false
		}
	}
	return true
}

// accountKey returns the ACME account key, made once and kept sealed.
func (e *Engine) accountKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	sealed, err := e.d.setting(ctx, settingACMEAccount, "")
	if err != nil {
		return nil, err
	}
	if sealed != "" {
		plain, err := e.o.Box.Open(sealed)
		if err != nil {
			return nil, fmt.Errorf("the ACME account key cannot be opened (another SECRET_KEY?): %w", err)
		}
		b, _ := pem.Decode([]byte(plain))
		if b == nil {
			return nil, errors.New("streamlink: bad ACME account key")
		}
		k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			return nil, err
		}
		if ek, ok := k.(*ecdsa.PrivateKey); ok {
			return ek, nil
		}
		return nil, errors.New("streamlink: bad ACME account key")
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	if err := e.d.setSetting(ctx, settingACMEAccount, e.o.Box.Seal(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})))); err != nil {
		return nil, err
	}
	return k, nil
}

// certLoop runs the renewer: at the start, every hour, and when kicked (the
// settings changed, a server connected while none was).
func (e *Engine) certLoop(ctx context.Context) {
	for {
		e.certCheck(ctx)
		e.ipCertCheck(ctx) // the load balancers added by their address (ipcert.go)
		select {
		case <-ctx.Done():
			return
		case <-time.After(certEvery):
		case <-e.certKick:
		}
	}
}

// kickCert asks the loop for a check now.
func (e *Engine) kickCert() {
	select {
	case e.certKick <- struct{}{}:
	default:
	}
}

// certCheck is one round of the renewer.
func (e *Engine) certCheck(ctx context.Context) {
	raw, err := e.d.setting(ctx, settingPlayDomains, "")
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("play certificate: settings not read", "err", err)
		}
		return
	}
	domains := strings.Fields(raw)
	ca, err := e.d.setting(ctx, settingACMECA, CALetsEncrypt)
	if err != nil {
		if ctx.Err() == nil {
			e.log.Warn("play certificate: settings not read", "err", err)
		}
		return
	}
	dir := e.directory(ca)
	targets := len(e.certTargets()) // before certMu: mu is never taken under it
	e.certMu.Lock()
	if len(domains) == 0 {
		e.cs.renewer, e.cs.domains, e.cs.state = nil, nil, "off"
		e.certMu.Unlock()
		return
	}
	if targets == 0 {
		e.cs.state = "waiting"
		cur := e.cs.cur
		e.certMu.Unlock()
		// nothing to renew through, but a certificate running out is still an alarm
		if cur != nil && time.Until(cur.leaf.NotAfter) <= alarmAt {
			e.certAlarm(domains, errNoServer)
		}
		return
	}
	r := e.cs.renewer
	if r == nil || e.cs.dir != dir || strings.Join(e.cs.domains, " ") != strings.Join(domains, " ") {
		e.cs.gen++
		r = e.newRenewer(domains, dir, e.cs.gen)
		e.cs.renewer, e.cs.domains, e.cs.dir = r, domains, dir
	}
	gen := e.cs.gen // the renewer's (SetCertSettings drops a renewer when it moves gen)
	e.certMu.Unlock()

	if r.Issuer.Client.Key == nil {
		k, err := e.accountKey(ctx)
		if err != nil {
			e.certResult(err, domains)
			return
		}
		r.Issuer.Client.Key = k
	}
	renewed, err := r.Check(ctx)
	if (err != nil && ctx.Err() != nil) || e.staleGen(gen) { // ended, or the settings changed: the next round counts
		return
	}
	if renewed || err != nil {
		e.certResult(err, domains)
	} else {
		e.certMu.Lock()
		e.cs.state = "ok"
		e.certMu.Unlock()
		e.certClear(domains)
	}
}

// certIncident is the incident of the play certificate's alarm.
const certIncident = "play_cert"

// certResult records an attempt and sends the all-clear after an alarm.
func (e *Engine) certResult(err error, domains []string) {
	e.certMu.Lock()
	e.cs.lastAt = time.Now()
	if err != nil {
		e.cs.state, e.cs.lastErr = "failed", err.Error()
	} else {
		e.cs.state, e.cs.lastErr = "ok", ""
	}
	e.certMu.Unlock()
	if err != nil {
		e.log.Warn("play certificate not renewed", "domains", domains, "err", err)
		return
	}
	e.log.Info("play certificate renewed", "domains", domains)
	e.certClear(domains)
}

// certClear sends the all-clear after an alarm: the certificate is good.
func (e *Engine) certClear(domains []string) {
	e.certMu.Lock()
	resolved := e.cs.alarmed
	e.cs.alarmed = false
	e.certMu.Unlock()
	if resolved {
		alert.Send(e.o.Notify, alert.Event{Type: alert.TypeHealth, Level: alert.LevelResolved, Key: "notify.play_cert_renewed",
			Args: map[string]string{"domain": domains[0]}, Link: "/stream-servers", Incident: certIncident})
	}
}

func (e *Engine) newRenewer(domains []string, dir string, gen int) *certs.Renewer {
	iss := &certs.Issuer{
		Client: &acme.Client{DirectoryURL: dir, HTTPClient: e.o.ACMEHTTPClient, UserAgent: "iptv-os-panel"},
		Publish: func(ctx context.Context, token, keyAuth string) error {
			return e.publish(ctx, domains[0], token, keyAuth)
		},
		Unpublish: e.unpublish,
	}
	return &certs.Renewer{
		Issuer:  iss,
		Domains: domains,
		Current: func() []byte {
			e.certMu.Lock()
			defer e.certMu.Unlock()
			// another CA or other names: a new certificate
			if c := e.cs.cur; c != nil && c.dir == dir && covers(c.leaf, domains) {
				return c.cert
			}
			return nil
		},
		Save: func(certPEM, keyPEM []byte) error { return e.savePlayCert(gen, dir, domains, certPEM, keyPEM) },
		Alarm: func(_ time.Duration, err error) {
			if !e.staleGen(gen) {
				e.certAlarm(domains, err)
			}
		},
	}
}

// certAlarm: renewing failed with 21 days or less left (or no certificate,
// or none for the names set). The days are those of the stored certificate.
func (e *Engine) certAlarm(domains []string, err error) {
	e.certMu.Lock()
	e.cs.alarmed = true
	left := time.Duration(0)
	if c := e.cs.cur; c != nil {
		left = time.Until(c.leaf.NotAfter)
	}
	e.certMu.Unlock()
	days := max(int(left.Hours()/24), 0)
	e.log.Error("play certificate: renewing failed", "domains", domains, "days_left", days, "err", err)
	alert.Send(e.o.Notify, alert.Event{Type: alert.TypeHealth, Level: alert.LevelCritical, Key: "notify.play_cert_failed",
		Args: map[string]string{"domain": domains[0], "days": strconv.Itoa(days), "error": err.Error()},
		Link: "/stream-servers", Dedupe: "play_cert_failed", Window: 24 * time.Hour, Incident: certIncident, ResolveAfter: -1})
}

// savePlayCert stores a new chain and key (the key sealed with SECRET_KEY)
// and sends both to every connected server.
func (e *Engine) savePlayCert(gen int, dir string, domains []string, certPEM, keyPEM []byte) error {
	leaf, err := leafOf(certPEM)
	if err != nil {
		return err
	}
	if !covers(leaf, domains) {
		return errors.New("streamlink: the certificate does not name the play domain")
	}
	if e.staleGen(gen) {
		return errors.New("streamlink: the play domain changed meanwhile")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tx, err := e.o.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for k, v := range map[string]string{settingPlayCert: string(certPEM), settingPlayKey: e.o.Box.Seal(string(keyPEM)), settingPlayCertDir: dir} {
		if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`, k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	c := &playCert{cert: certPEM, key: keyPEM, dir: dir, leaf: leaf}
	e.certMu.Lock()
	e.cs.cur = c
	e.certMu.Unlock()
	for _, id := range e.certReceivers() {
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgCert, CertPEM: c.cert, KeyPEM: c.key}) {
			e.log.Warn("play certificate not sent (sent again when the server connects)", "lb", id)
		}
	}
	return nil
}

// staleGen tells whether the settings changed since renewer gen was made.
func (e *Engine) staleGen(gen int) bool {
	e.certMu.Lock()
	defer e.certMu.Unlock()
	return gen != e.cs.gen
}

// certTargets are the connected active servers that must serve the
// challenge answers on their port 80. Main (#69) only when its play address
// is a play domain name (round-robin DNS may send the CA to it) or when no
// load balancer is connected (a one-server install): otherwise a Main that
// the play domain does not name (its viewers come at the panel's address)
// would hold back every load balancer's certificate.
func (e *Engine) certTargets() []uint32 {
	e.certMu.Lock()
	domains := append([]string(nil), e.cs.domains...)
	e.certMu.Unlock()
	var out []uint32
	var main uint32
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.hub.Connected() {
		s, ok := e.servers[id]
		switch {
		case !ok || !takesPart(s):
		case s.Role == RoleMain && !playHostIn(s.PlayURL, domains):
			main = id
		default:
			out = append(out, id)
		}
	}
	if len(out) == 0 && main != 0 {
		out = append(out, main)
	}
	return out
}

// certReceivers are the connected active servers: each gets a new
// certificate (Main too: Caddy there serves the play domain with it).
func (e *Engine) certReceivers() []uint32 {
	var out []uint32
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.hub.Connected() {
		if s, ok := e.servers[id]; ok && takesPart(s) {
			out = append(out, id)
		}
	}
	return out
}

// playHostIn tells whether the host of play address u is one of domains.
func playHostIn(u string, domains []string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	h := strings.ToLower(p.Hostname())
	for _, d := range domains {
		if d == h {
			return true
		}
	}
	return false
}

// publish sends a challenge answer to every connected server and returns
// once all of them serve it on their port 80.
func (e *Engine) publish(ctx context.Context, domain, token, keyAuth string) (err error) {
	ids := e.certTargets()
	if len(ids) == 0 {
		return errNoServer
	}
	defer func() { // the issuer removes the answer only after a success
		if err != nil {
			e.unpublish(token)
		}
	}()
	e.certMu.Lock()
	e.cs.chals[token] = keyAuth
	e.certMu.Unlock()
	addrs := make([]string, 0, len(ids))
	for _, id := range ids {
		a := e.challengeAddr(id)
		if a == "" {
			return fmt.Errorf("streamlink: the address of stream server %d is not known yet", id)
		}
		addrs = append(addrs, a)
		if !e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: token, ACMEKeyAuth: keyAuth}) {
			return fmt.Errorf("streamlink: stream server %d went away", id)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, selfCheckWait)
	defer cancel()
	for {
		err := certs.SelfCheck(ctx, addrs, domain, token, keyAuth)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("not every stream server serves the challenge answer on port 80: %w", err)
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// unpublish removes a challenge answer from every connected server.
func (e *Engine) unpublish(token string) {
	e.certMu.Lock()
	delete(e.cs.chals, token)
	e.certMu.Unlock()
	for _, id := range e.certTargets() {
		e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: token})
	}
}

// challengeAddr is host:port of a server's port 80: the host of its play
// address unless that is a play domain name (round-robin DNS: any server
// may answer), else the address its control stream comes from.
func (e *Engine) challengeAddr(id uint32) string {
	if e.o.ChallengeAddr != nil {
		return e.o.ChallengeAddr(id)
	}
	e.mu.Lock()
	s := e.servers[id]
	e.mu.Unlock()
	e.certMu.Lock()
	defer e.certMu.Unlock()
	if u, err := url.Parse(s.PlayURL); err == nil && u.Hostname() != "" {
		h := strings.ToLower(u.Hostname())
		shared := false
		for _, d := range e.cs.domains {
			shared = shared || d == h
		}
		if !shared {
			return net.JoinHostPort(h, "80")
		}
	}
	if p := e.cs.peers[id]; p != "" {
		return net.JoinHostPort(p, "80")
	}
	return ""
}

// notePeer keeps the address each server's control stream and reports come
// from (challengeAddr).
func (e *Engine) notePeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 && len(r.TLS.PeerCertificates) > 0 {
			if id, ok := uplink.LBFromCert(r.TLS.PeerCertificates[0]); ok && (registry{e}).Allowed(id, r.TLS.PeerCertificates[0]) {
				if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
					e.certMu.Lock()
					e.cs.peers[id] = host
					e.certMu.Unlock()
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// sendPlayCert gives a server that (re)connected the pending challenge
// answers and the stored certificate.
func (e *Engine) sendPlayCert(id uint32) {
	e.certMu.Lock()
	c := e.cs.cur
	chals := make(map[string]string, len(e.cs.chals))
	for t, k := range e.cs.chals {
		chals[t] = k
	}
	waiting := e.cs.state == "waiting"
	domains := append([]string(nil), e.cs.domains...)
	e.certMu.Unlock()
	e.mu.Lock()
	s := e.servers[id]
	e.mu.Unlock()
	for t, k := range chals {
		e.hub.Send(id, uplink.Message{Type: uplink.MsgACME, ACMEToken: t, ACMEKeyAuth: k})
	}
	// a load balancer with a certificate for its address gets that one
	// (ipcert.go; only while no play domain is set), or a check now
	if e.usesIPCert(id) {
		c = e.ipCertFor(id)
		if c == nil {
			waiting = true
		}
	} else if e.ipCertServer(s, domains) != "" { // its first: a check now
		waiting = true
	}
	if c != nil && !e.hub.Send(id, uplink.Message{Type: uplink.MsgCert, CertPEM: c.cert, KeyPEM: c.key}) {
		e.log.Warn("play certificate not sent to a server that connected", "lb", id)
	}
	if waiting {
		e.kickCert()
	}
}

// CertStatus returns the play certificate's state.
func (e *Engine) CertStatus(ctx context.Context) (CertStatus, error) {
	raw, err := e.d.setting(ctx, settingPlayDomains, "")
	if err != nil {
		return CertStatus{}, err
	}
	ca, err := e.d.setting(ctx, settingACMECA, CALetsEncrypt)
	if err != nil {
		return CertStatus{}, err
	}
	st := CertStatus{Domains: strings.Fields(raw), CA: ca, CustomCA: e.o.ACMEDirectory != "", State: "off"}
	if st.Domains == nil {
		st.Domains = []string{}
	}
	e.certMu.Lock()
	defer e.certMu.Unlock()
	if len(st.Domains) > 0 {
		st.State = e.cs.state
		if st.State == "" || st.State == "off" {
			st.State = "waiting"
		}
	}
	if c := e.cs.cur; c != nil {
		na, nb := c.leaf.NotAfter, c.leaf.NotBefore
		st.NotAfter, st.IssuedAt, st.Issuer = &na, &nb, issuerName(c.leaf)
	}
	if !e.cs.lastAt.IsZero() {
		at := e.cs.lastAt
		st.LastAttempt = &at
	}
	st.LastError = e.cs.lastErr
	return st, nil
}

// SetCertSettings changes the play domain names and the CA; the renewer
// checks at once.
func (e *Engine) SetCertSettings(ctx context.Context, domains []string, ca string) error {
	if ca != CALetsEncrypt && ca != CAStaging {
		return errBadSetting
	}
	names, err := NormalizeDomains(domains)
	if err != nil {
		return err
	}
	if err := e.d.setSetting(ctx, settingPlayDomains, strings.Join(names, " ")); err != nil {
		return err
	}
	if err := e.d.setSetting(ctx, settingACMECA, ca); err != nil {
		return err
	}
	e.certMu.Lock()
	e.cs.lastErr, e.cs.lastAt = "", time.Time{}
	e.cs.gen++ // a renewal running for the old settings saves nothing
	e.cs.renewer = nil
	e.certMu.Unlock()
	e.kickCert()
	return nil
}

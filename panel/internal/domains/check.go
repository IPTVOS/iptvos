package domains

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// A domain works when this panel answers on it over HTTPS with a valid
// certificate. The check asks /healthz there with a fresh number; the
// panel's answer carries a code only this running panel can make from it, so
// another web server, an error page and the old server after a move do not
// count – and a domain behind Cloudflare does, although its addresses are
// Cloudflare's. Where the name points is only looked at to say why another
// one answers.

// Domain states (domains.status).
const (
	StatusOK       = "ok"
	StatusNoDNS    = "dns_missing"
	StatusMismatch = "dns_mismatch"  // it points to another server
	StatusTLS      = "tls"           // no valid certificate
	StatusDown     = "unreachable"   // nobody answers, or Cloudflare does not reach this server
	StatusOther    = "other_service" // it answers, but not this panel
)

const (
	askHeader    = "X-Iptvos-Check"
	answerHeader = "X-Iptvos-Answer"
)

var askRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

type checker struct {
	key      []byte // of this run of the panel
	resolver Resolver
	client   *http.Client
	// proxied tells whether an address is one of the CDN's (Cloudflare);
	// ownIPs are this server's public addresses. nil: not known.
	proxied func(ip string) bool
	ownIPs  func(ctx context.Context) []string
	// local are the addresses of this server's network interfaces: the one
	// exception from public addresses the check connects to.
	local func() []string
}

func newChecker() checker {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(err)
	}
	return checker{key: key, resolver: net.DefaultResolver, local: interfaceIPs,
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// interfaceIPs are this server's addresses, without loopback and link-local.
func interfaceIPs() []string {
	addrs, _ := net.InterfaceAddrs()
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.IsGlobalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	return out
}

func loopback(ip string) bool { return net.ParseIP(ip).IsLoopback() }

// transport connects to public addresses and to this server's own. The
// address is checked when it connects, so what the name resolves to then
// counts. Loopback is this server too: /etc/hosts often names it 127.0.1.1.
// Only the HTTPS port counts there, the one the check asks.
func (s *Service) transport() *http.Transport {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		host, _, _ = strings.Cut(host, "%") // the zone of a link-local address
		ip := net.ParseIP(host)
		if ip != nil && (webhooks.PublicIP(ip) || ip.IsLoopback() && port == "443" || slices.Contains(s.local(), ip.String())) {
			return nil
		}
		return webhooks.ErrPrivate
	}}
	return &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true}
}

// SetNetwork plugs in Cloudflare's networks and this server's addresses.
func (s *Service) SetNetwork(proxied func(ip string) bool, ownIPs func(ctx context.Context) []string) {
	s.proxied, s.ownIPs = proxied, ownIPs
}

// Proxied tells whether an address is one of Cloudflare's.
func (s *Service) Proxied(ip string) bool { return s.proxied != nil && s.proxied(ip) }

func (s *Service) answer(ask string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte("domain check:" + ask))
	return hex.EncodeToString(m.Sum(nil))
}

// Middleware adds this panel's code to the answer of a domain check.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.probe(w, r) { // a Cloudflare check's question (cloudflare.go)
			return
		}
		if ask := r.Header.Get(askHeader); ask != "" && r.URL.Path == "/healthz" && askRe.MatchString(ask) {
			w.Header().Set(answerHeader, s.answer(ask))
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// Check looks the domain up and asks it over HTTPS.
func (s *Service) Check(ctx context.Context, d *store.Domain) (status, detail string, certExpires *time.Time) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ips, err := s.resolver.LookupHost(ctx, d.Host)
	if err != nil || len(ips) == 0 {
		return StatusNoDNS, "no DNS record", nil
	}
	cdn := s.proxied != nil && !slices.ContainsFunc(ips, func(ip string) bool { return !s.proxied(ip) })
	// elsewhere explains a failed check: the name points to another server
	elsewhere := func(status, detail string) (string, string, *time.Time) {
		if want := s.expectedIPs(ctx, d); !cdn && len(want) > 0 && !overlap(ips, want) && !slices.ContainsFunc(ips, loopback) {
			return StatusMismatch, "points to " + strings.Join(ips, ", ") + ", expected " + strings.Join(want, ", "), nil
		}
		return status, detail, certExpires
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	ask := hex.EncodeToString(b)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+d.Host+"/healthz", nil)
	req.Header.Set(askHeader, ask)
	resp, err := s.client.Do(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) || strings.Contains(err.Error(), "certificate") || strings.Contains(err.Error(), "tls") {
			return elsewhere(StatusTLS, err.Error())
		}
		return elsewhere(StatusDown, err.Error())
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		t := resp.TLS.PeerCertificates[0].NotAfter
		certExpires = &t
	}
	if hmac.Equal([]byte(resp.Header.Get(answerHeader)), []byte(s.answer(ask))) {
		return StatusOK, "", certExpires
	}
	switch {
	case cdn && resp.Header.Get("Cf-Mitigated") != "":
		// Cloudflare asks visitors to prove they are people: it is up, and the
		// check cannot get past it
		return StatusOK, "Cloudflare answers with a visitor check, so the panel's own answer could not be verified", certExpires
	case cdn && resp.StatusCode >= 520 && resp.StatusCode <= 530:
		return StatusDown, fmt.Sprintf("Cloudflare does not reach this server (HTTP %d)", resp.StatusCode), certExpires
	}
	return elsewhere(StatusOther, fmt.Sprintf("another service answers (HTTP %d)", resp.StatusCode))
}

// expectedIPs are the addresses the domain should point to: this server's,
// as far as they are known, and the ones of the PUBLIC_URL host.
func (s *Service) expectedIPs(ctx context.Context, d *store.Domain) []string {
	var out []string
	add := func(ips ...string) {
		for _, ip := range ips {
			if !slices.Contains(out, ip) && (s.proxied == nil || !s.proxied(ip)) {
				out = append(out, ip)
			}
		}
	}
	if s.ownIPs != nil {
		add(s.ownIPs(ctx)...)
	}
	switch host := s.publicHost; {
	case host == "" || host == d.Host:
	case net.ParseIP(host) != nil:
		add(host)
	default:
		ips, _ := s.resolver.LookupHost(ctx, host)
		add(ips...)
	}
	return out
}

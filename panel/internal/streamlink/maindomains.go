package streamlink

// Main's own play addresses (owner, 19 Dec 2026: many domains on Main, as
// simple as in XUI; a certificate by itself, but every name may also run
// without one; old MAG boxes must keep working).
//
// Main has the same address list as the load balancers (addresses.go).
// Caddy on the panel's server answers for its names; the panel cannot run
// Caddy itself, so it writes the names that get HTTPS to MainSitesFile in
// its data dir and the host renders them into the Caddyfile and reloads
// Caddy (deploy/panel/iptvos: render_caddy, iptvos-playcert.path).
//
//   - HTTP: every name, always (Caddy's catch-all on port 80 forwards to
//     the panel and, for the agent's paths, to Main's agent). Nothing is
//     redirected to HTTPS for viewers (#192).
//   - HTTPS: a name whose certificate is on (TLS) and whose DNS check
//     passed (A/AAAA points at this server) becomes a Caddy site; Caddy
//     obtains and renews its certificate with its own ACME. A name that
//     does not point here never gets a site, so Caddy never asks a CA for
//     it. A name that has its site keeps it while its DNS check fails, for
//     mainDNSGrace (a certificate or not); longer, it loses its site.
//   - A name the play certificate names is not one of these sites: Caddy
//     serves it with the play certificate (render_caddy); the views say
//     "play" for it, as for a load balancer's (addrCertView).
//   - Which certificates Caddy holds is read from its storage
//     (Options.CaddyCertDir, read only): Main hands a viewer HTTPS for a
//     name only while a valid certificate for it is there – the same rule
//     for the IP certificate of an IP-only panel (PANEL_HTTPS_IP, #198). A
//     name that has no certificate mainCertGrace after it got its site,
//     or whose certificate runs out without renewal, is a server issue.
//   - Panel: a Main name marked so serves the admin and reseller panels as
//     well (MainHost, the panel's host rules); the others serve viewers
//     only. The panel's own address (PUBLIC_URL, `iptvos domain`) stays
//     its primary one.
//
// Why Caddy's ACME and not the panel's (addrhealth.go's, for the load
// balancers): Caddy already terminates TLS on the panel's server and holds
// the panel's own and its IP certificate; it issues, renews, retries with
// backoff (and against the CA's staging endpoint after failures) and
// staples OCSP by itself, and it works while the stream engine or Main's
// agent is down (the panel's ACME answers its HTTP-01 challenges through
// an agent); the keys never pass the panel's database.

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/clientip"
)

// MainSitesFile is the file in the panel's data dir that lists Main's names
// that get HTTPS, one per line (deploy/panel/iptvos reads it).
const MainSitesFile = "main-sites"

const mainSitesHeader = "# Main's names with HTTPS (Servers › Main › Addresses), written by the panel: deploy/panel/iptvos renders them into the Caddyfile\n"

const (
	mainCertGrace  = 15 * time.Minute // a new HTTPS name without a certificate after this is an issue
	mainDNSGrace   = time.Hour        // a name whose DNS check fails keeps its site this long
	caddyEvery     = 30 * time.Second // Caddy's storage is read this often
	maxCaddyCerts  = 5000             // files read at most per round
	maxCaddyCertSz = 64 << 10
)

// mainTLS is what the panel knows of Caddy's HTTPS on Main (its own lock:
// taken under e.mu, never e.mu under it).
type mainTLS struct {
	mu     sync.Mutex
	certs  map[string]caddyCert // by name (lower case) or IP address
	readAt time.Time
	https  map[string]time.Time // the names written to MainSitesFile, since when (nil: not read back yet)
	gone   map[string]goneSite  // names that lost their site, for mainDNSGrace: their since again when they come back
	ipMiss time.Time            // the IP certificate (PanelHTTPSIP) missing since
}

// goneSite is a name that lost its site: since when it had it, and when it
// left.
type goneSite struct{ since, left time.Time }

// caddyCert is a certificate in Caddy's storage.
type caddyCert struct {
	notBefore, notAfter time.Time
	issuer              string
}

func (c caddyCert) validAt(now time.Time) bool {
	return !now.Before(c.notBefore) && now.Before(c.notAfter)
}

// hostOf is the host of host[:port] or [v6]:port.
func hostOf(hp string) string {
	if h, _, err := net.SplitHostPort(hp); err == nil {
		return h
	}
	return strings.Trim(hp, "[]")
}

// readCaddyCerts reads Caddy's certificate storage
// (<dir>/<issuer>/<name>/<name>.crt): for each name and IP address the
// certificate valid longest. Certificates of a CA's staging endpoint
// (acme-staging…; Caddy falls back to Let's Encrypt's after failures) are
// left out: no player trusts them.
func readCaddyCerts(dir string) map[string]caddyCert {
	out := map[string]caddyCert{}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*.crt"))
	files = slices.DeleteFunc(files, func(f string) bool {
		return strings.HasPrefix(strings.ToLower(filepath.Base(filepath.Dir(filepath.Dir(f)))), "acme-staging")
	})
	if len(files) > maxCaddyCerts {
		files = files[:maxCaddyCerts]
	}
	for _, f := range files {
		st, err := os.Lstat(f)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxCaddyCertSz {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		blk, _ := pem.Decode(b)
		if blk == nil || blk.Type != "CERTIFICATE" {
			continue
		}
		leaf, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			continue
		}
		c := caddyCert{notBefore: leaf.NotBefore, notAfter: leaf.NotAfter, issuer: issuerName(leaf)}
		names := slices.Clone(leaf.DNSNames)
		for _, ip := range leaf.IPAddresses {
			names = append(names, ip.String())
		}
		for _, n := range names {
			n = strings.ToLower(n)
			if old, ok := out[n]; !ok || c.notAfter.After(old.notAfter) {
				out[n] = c
			}
		}
	}
	return out
}

// caddyLoop reads Caddy's storage every caddyEvery (the installed server
// only).
func (e *Engine) caddyLoop(ctx context.Context) {
	if e.o.CaddyCertDir == "" {
		return
	}
	t := time.NewTicker(caddyEvery)
	defer t.Stop()
	for {
		e.readCaddy()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// readCaddy reads Caddy's storage now and notes since when the IP
// certificate is missing.
func (e *Engine) readCaddy() {
	if e.o.CaddyCertDir == "" {
		return
	}
	certs := readCaddyCerts(e.o.CaddyCertDir)
	now := time.Now()
	m := &e.mainTLS
	m.mu.Lock()
	defer m.mu.Unlock()
	m.certs, m.readAt = certs, now
	if ip := e.panelHTTPSIP(); ip != "" {
		if c, ok := certs[ip]; ok && c.validAt(now) {
			m.ipMiss = time.Time{}
		} else if m.ipMiss.IsZero() {
			m.ipMiss = now
		}
	}
}

// panelHTTPSIP is PanelHTTPSIP as an address ("" none).
func (e *Engine) panelHTTPSIP() string {
	a, err := netip.ParseAddr(strings.Trim(e.o.PanelHTTPSIP, "[]"))
	if err != nil {
		return ""
	}
	return a.Unmap().String()
}

// caddyCertFor is the certificate Caddy holds for name, valid at now.
func (e *Engine) caddyCertFor(name string, now time.Time) (caddyCert, bool) {
	name = strings.ToLower(strings.Trim(name, "[]"))
	if a, err := netip.ParseAddr(name); err == nil {
		name = a.Unmap().String()
	}
	m := &e.mainTLS
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.certs[name]
	return c, ok && c.validAt(now)
}

// mainServesHTTPS tells whether Caddy on the panel's server serves HTTPS
// for host now (e.mu held; servesHTTPS): the panel's own HTTPS address,
// the IP certificate of an IP-only panel while it is valid (#198), or one
// of Main's names with its site and a valid certificate.
func (e *Engine) mainServesHTTPS(id uint32, host string, now time.Time) bool {
	if u, err := url.Parse(strings.TrimSpace(e.o.PublicURL)); err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), host) {
		return true
	}
	if ip, a := net.ParseIP(strings.Trim(e.o.PanelHTTPSIP, "[]")), net.ParseIP(host); ip != nil && a != nil && ip.Equal(a) {
		if e.o.CaddyCertDir == "" {
			return true // not known (development): as configured
		}
		_, ok := e.caddyCertFor(host, now)
		return ok
	}
	if e.o.CaddyCertDir == "" {
		return false
	}
	for _, a := range e.addrs[id] {
		if a.Enabled && a.TLS && a.isDomain() && strings.EqualFold(a.host(), host) {
			// a name of the play certificate: Caddy serves it with that
			// certificate, as Main's agent reports it
			if l := e.live[id]; l != nil && certNames(l.rep.Cert, host, now) {
				return true
			}
			e.mainTLS.mu.Lock()
			_, site := e.mainTLS.https[a.host()]
			e.mainTLS.mu.Unlock()
			if !site {
				return false
			}
			_, ok := e.caddyCertFor(host, now)
			return ok
		}
	}
	return false
}

// mainEligible: Main's row a gets an HTTPS site (e.mu held): a domain with
// its certificate on whose DNS check passed, not one the play certificate
// names (play: Caddy serves it with that one). A name that has its site
// keeps it while its DNS check fails for less than mainDNSGrace, whether
// Caddy holds a certificate for it yet or not.
func (e *Engine) mainEligible(a PlayAddress, now time.Time, play []string) bool {
	if !a.Enabled || !a.TLS || !a.isDomain() || inList(play, a.host()) {
		return false
	}
	switch {
	case a.State == AddrOK:
		return true
	case a.State == AddrFailed && a.FailedStep != StepDNS:
		return true
	case a.State == AddrFailed && a.FailingSince != nil && now.Sub(*a.FailingSince) < mainDNSGrace:
		e.mainTLS.mu.Lock()
		_, site := e.mainTLS.https[a.host()]
		e.mainTLS.mu.Unlock()
		return site
	}
	return false // pending: no site (and no ACME) before its DNS check
}

// mainID is Main's id (e.mu held; 0: none).
func (e *Engine) mainID() uint32 {
	for id, s := range e.servers {
		if s.Role == RoleMain {
			return id
		}
	}
	return 0
}

// mainProxied: Caddy forwards Main's viewers to its agent (its report
// says so) and the panel is not behind a CDN (e.mu held; withDefaults).
func (e *Engine) mainProxied(id uint32) bool {
	l := e.live[id]
	return l != nil && l.rep.Proxied && !clientip.EdgeOn()
}

// mainDefault is the address Main's viewers get while its list is empty
// (e.mu held; "" when it has a list or none).
func (e *Engine) mainDefault(s Server) string {
	if len(e.addrs[s.ID]) > 0 {
		return ""
	}
	return s.PlayURL
}

// writeMainSites brings MainSitesFile to Main's names that get HTTPS now
// (written only when they changed: each change makes the host reload
// Caddy).
func (e *Engine) writeMainSites() { e.writeMainSitesAt(time.Now()) }

func (e *Engine) writeMainSitesAt(now time.Time) {
	if e.o.DataDir == "" {
		return
	}
	path := filepath.Join(e.o.DataDir, MainSitesFile)
	e.readMainSites(path)
	pc := e.playSnap() // before e.mu: the two locks are never held together
	var names []string
	e.mu.Lock()
	if id := e.mainID(); id != 0 {
		for _, a := range e.addrs[id] {
			if e.mainEligible(a, now, pc.domains) && !slices.Contains(names, a.host()) {
				names = append(names, a.host())
			}
		}
	}
	e.mu.Unlock()
	slices.Sort(names)
	m := &e.mainTLS
	m.mu.Lock()
	if m.gone == nil {
		m.gone = map[string]goneSite{}
	}
	next := map[string]time.Time{}
	for _, n := range names {
		g, back := m.gone[n]
		switch at, ok := m.https[n]; {
		case ok:
			next[n] = at
		case back && now.Sub(g.left) < mainDNSGrace: // a flap: its since stays
			next[n] = g.since
		default:
			next[n] = now
		}
		delete(m.gone, n)
	}
	for n, at := range m.https {
		if _, ok := next[n]; !ok {
			m.gone[n] = goneSite{since: at, left: now}
		}
	}
	for n, g := range m.gone {
		if now.Sub(g.left) >= mainDNSGrace {
			delete(m.gone, n)
		}
	}
	m.https = next
	m.mu.Unlock()
	body := mainSitesHeader
	for _, n := range names {
		body += n + "\n"
	}
	if old, err := os.ReadFile(path); err == nil && string(old) == body {
		return
	} else if errors.Is(err, os.ErrNotExist) && len(names) == 0 {
		return
	}
	if err := writeFile0600(path, []byte(body)); err != nil {
		e.log.Warn("Main's HTTPS names not written", "err", err)
	}
}

// readMainSites takes the names MainSitesFile lists as the sites they are
// (once, after the panel started): a name keeps its site through a DNS
// failure across a restart as well. Since: the file's time (none earlier).
func (e *Engine) readMainSites(path string) {
	m := &e.mainTLS
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.https != nil {
		return
	}
	m.https = map[string]time.Time{}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, n := range strings.Split(string(b), "\n") {
		if n = strings.TrimSpace(n); n != "" && !strings.HasPrefix(n, "#") && validHost(n) {
			m.https[n] = st.ModTime()
		}
	}
}

// mainCertView is a Main row's certificate as Caddy holds it (nil: an IP
// address other than the IP-only panel's; play: a name of the play
// certificate, which Caddy serves with that one).
func (e *Engine) mainCertView(a PlayAddress, now time.Time, play []string) *AddrCertView {
	h := a.host()
	if !a.isDomain() {
		if ip := e.panelHTTPSIP(); ip == "" || !strings.EqualFold(ip, h) || e.o.CaddyCertDir == "" {
			return nil
		}
	} else if !a.TLS {
		return &AddrCertView{State: "off"}
	} else if inList(play, h) {
		return &AddrCertView{State: "play"}
	}
	v := &AddrCertView{State: "waiting"}
	if c, ok := e.caddyCertFor(h, now); ok {
		na := c.notAfter
		v.State, v.NotAfter, v.Issuer = "ok", &na, c.issuer
		return v
	}
	if since, ok := e.mainCertMissing(a, now); ok && now.Sub(since) >= mainCertGrace {
		v.State, v.LastError = "failed", "Caddy holds no valid certificate for it (sudo iptvos logs caddy)"
		v.At = &since
	}
	return v
}

// mainCertMissing: since when Main's row a should have a certificate
// (its site, or the IP-only panel's IP certificate) and Caddy holds none.
func (e *Engine) mainCertMissing(a PlayAddress, now time.Time) (time.Time, bool) {
	if e.o.CaddyCertDir == "" {
		return time.Time{}, false
	}
	if _, ok := e.caddyCertFor(a.host(), now); ok {
		return time.Time{}, false
	}
	m := &e.mainTLS
	m.mu.Lock()
	defer m.mu.Unlock()
	if !a.isDomain() {
		return m.ipMiss, !m.ipMiss.IsZero()
	}
	at, ok := m.https[a.host()]
	return at, ok
}

// mainCertIssues are Main's certificate issues (e.mu held): a name with its
// HTTPS site, or the IP-only panel's address (#198), without a valid
// certificate mainCertGrace on, or one close to its end (Caddy renews a
// month ahead: a renewal that keeps failing). HTTP keeps working: warnings.
func (e *Engine) mainCertIssues(now time.Time) []ServerIssue {
	if e.o.CaddyCertDir == "" {
		return nil
	}
	var out []ServerIssue
	check := func(name string, missing time.Time) {
		if c, ok := e.caddyCertFor(name, now); ok {
			if expiring(c.notBefore, c.notAfter, now) {
				days := max(int(c.notAfter.Sub(now).Hours()/24), 0)
				out = append(out, ServerIssue{Kind: IssueCertExpiring, Level: "warning",
					Args: map[string]string{"value": strconv.Itoa(days), "names": name}, Alarm: true})
			}
			return
		}
		if !missing.IsZero() && now.Sub(missing) >= mainCertGrace {
			since := missing
			out = append(out, ServerIssue{Kind: IssueCertFailed, Level: "warning", Since: &since,
				Detail: "Caddy holds no valid certificate for it (sudo iptvos logs caddy)", Args: map[string]string{"names": name}, Alarm: true})
		}
	}
	m := &e.mainTLS
	m.mu.Lock()
	sites := make(map[string]time.Time, len(m.https))
	for n, at := range m.https {
		sites[n] = at
	}
	ipMiss := m.ipMiss
	m.mu.Unlock()
	names := make([]string, 0, len(sites))
	for n := range sites {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		check(n, sites[n])
	}
	if ip := e.panelHTTPSIP(); ip != "" {
		check(ip, ipMiss)
	}
	return out
}

// MainHost tells whether host is one of Main's play domains and whether
// it serves the panels (the panel's host rules, server.Public). An IP
// address and the panel's own address are never Main's alone: the panels
// always answer there (the operator is never locked out).
func (e *Engine) MainHost(host string) (known, panel bool) {
	host = strings.ToLower(strings.TrimSuffix(hostOf(host), "."))
	if host == "" || host == "localhost" || net.ParseIP(host) != nil {
		return false, false
	}
	if u, err := url.Parse(strings.TrimSpace(e.o.PublicURL)); err == nil && strings.EqualFold(u.Hostname(), host) {
		return false, false
	}
	m := e.mainHosts.Load() // asked on every request of the panel: no engine lock
	if m == nil {
		return false, false
	}
	panel, known = (*m)[host]
	return known, panel
}

// setMainHosts keeps MainHost's map of Main's domains (refresh).
func (e *Engine) setMainHosts(list []Server, addrs map[uint32][]PlayAddress) {
	m := map[string]bool{}
	for _, s := range list {
		if s.Role != RoleMain {
			continue
		}
		for _, a := range addrs[s.ID] {
			if a.isDomain() {
				m[a.host()] = m[a.host()] || (a.Enabled && a.Panel)
			}
		}
	}
	e.mainHosts.Store(&m)
}

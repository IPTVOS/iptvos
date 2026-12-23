package streamlink

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/playscheme"
)

func TestCertNames(t *testing.T) {
	now := time.Now()
	c := &uplink.CertInfo{Names: []string{"play.example.com", "*.cdn.example.com", "203.0.113.7", "2001:db8::7"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	for host, want := range map[string]bool{
		"play.example.com": true, "PLAY.example.com": false, // the caller lowers the host
		"a.cdn.example.com": true, "a.b.cdn.example.com": false, "cdn.example.com": false,
		"203.0.113.7": true, "203.0.113.8": false, "2001:db8::7": true, "other.example.com": false, "": false,
	} {
		if got := certNames(c, host, now); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
	if certNames(c, "play.example.com", now.Add(2*time.Hour)) || certNames(c, "play.example.com", now.Add(-2*time.Hour)) {
		t.Error("outside its validity")
	}
	if certNames(nil, "play.example.com", now) {
		t.Error("no certificate")
	}
}

// TestPlayScheme (#192): the address a viewer gets follows its player and
// the line, and is HTTPS only where the server serves it now.
func TestPlayScheme(t *testing.T) {
	e := pickRig(t)
	now := time.Now()
	e.o.PublicURL = "https://panel.example.com"
	valid := func(names ...string) *uplink.CertInfo {
		return &uplink.CertInfo{Names: names, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	}
	e.servers[1] = Server{ID: 1, Role: RoleLB, Status: StatusActive, PlayURL: "https://play.example.com"}
	e.live[1].rep.Cert = valid("play.example.com")
	e.servers[2] = Server{ID: 2, Role: RoleLB, Status: StatusActive, PlayURL: "http://203.0.113.7"}
	e.servers[3] = Server{ID: 3, Role: RoleMain, Status: StatusActive, PlayURL: "https://panel.example.com"}
	e.live[3] = &lbLive{connected: true, repAt: now}
	e.servers[4] = Server{ID: 4, Role: RoleLB, Status: StatusActive, PlayURL: "https://lb4.example.com:8443"}
	e.live[4] = &lbLive{connected: true, repAt: now}

	tls := playscheme.With(context.Background(), playscheme.Auto, playscheme.TLS)
	mag := playscheme.With(context.Background(), playscheme.Auto, playscheme.Legacy)
	forced := playscheme.With(context.Background(), playscheme.HTTPS, playscheme.Legacy)
	plain := playscheme.With(context.Background(), playscheme.HTTP, playscheme.TLS)
	for _, c := range []struct {
		name string
		ctx  context.Context
		lb   uint32
		want string
	}{
		{"no preference: as the server has it", context.Background(), 1, "https://play.example.com"},
		{"app on the play domain", tls, 1, "https://play.example.com"},
		{"MAG on the play domain", mag, 1, "http://play.example.com"},
		{"line forces HTTP", plain, 1, "http://play.example.com"},
		{"line forces HTTPS for a MAG", forced, 1, "https://play.example.com"},
		{"IP address without a certificate", tls, 2, "http://203.0.113.7"},
		{"Main at the panel's HTTPS address", tls, 3, "https://panel.example.com"},
		{"MAG on Main", mag, 3, "http://panel.example.com"},
		{"a port of its own stays", mag, 4, "https://lb4.example.com:8443"},
	} {
		if got := e.withScheme(c.ctx, c.lb, e.servers[c.lb].PlayURL); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	// the IP certificate arrives (#182): the app gets HTTPS on the address
	e.live[2].rep.Cert = valid("203.0.113.7")
	if got := e.withScheme(tls, 2, e.servers[2].PlayURL); got != "https://203.0.113.7" {
		t.Errorf("with an IP certificate: %s", got)
	}
	// an expired certificate: back to HTTP
	e.live[1].rep.Cert = &uplink.CertInfo{Names: []string{"play.example.com"}, NotBefore: now.Add(-48 * time.Hour), NotAfter: now.Add(-time.Hour)}
	if got := e.withScheme(tls, 1, e.servers[1].PlayURL); got != "http://play.example.com" {
		t.Errorf("expired: %s", got)
	}
	// PlayURL hands it out with the token
	e.live[1].rep.Cert = valid("play.example.com")
	e.servers[2] = Server{ID: 2, Role: RoleLB, Status: StatusActive, PlayURL: "https://play.example.com"}
	e.live[2].rep.Cert = valid("play.example.com")
	dest, _, err := e.PlayURL(mag, 7, 0, "192.0.2.10", 1, false)
	if err != nil || !strings.HasPrefix(dest, "http://play.example.com/live/1.ts?t=") {
		t.Fatalf("PlayURL for a MAG: %q %v", dest, err)
	}
	dest, _, err = e.PlayURL(tls, 8, 0, "192.0.2.11", 1, true)
	if err != nil || !strings.HasPrefix(dest, "https://play.example.com/live/1.m3u8?t=") {
		t.Fatalf("PlayURL for an app: %q %v", dest, err)
	}
}

// TestPlaySchemeIPPanel (M3): an IP-only panel whose Caddy holds an IP
// certificate (PANEL_HTTPS_IP): a browser on https://<ip> gets HTTPS from
// Main; a MAG keeps HTTP; without the certificate everyone gets HTTP.
func TestPlaySchemeIPPanel(t *testing.T) {
	e := pickRig(t)
	e.o.PublicURL = "http://203.0.113.7"
	e.servers[3] = Server{ID: 3, Role: RoleMain, Status: StatusActive, PlayURL: "http://203.0.113.7"}
	e.live[3] = &lbLive{connected: true, repAt: time.Now()}
	e.servers[5] = Server{ID: 5, Role: RoleMain, Status: StatusActive, PlayURL: "http://[2001:db8::7]"}
	e.live[5] = &lbLive{connected: true, repAt: time.Now()}
	browser := playscheme.With(context.Background(), playscheme.Auto, playscheme.TLS)
	mag := playscheme.With(context.Background(), playscheme.Auto, playscheme.Legacy)
	if got := e.withScheme(browser, 3, e.servers[3].PlayURL); got != "http://203.0.113.7" {
		t.Errorf("no IP certificate: %s", got)
	}
	e.o.PanelHTTPSIP = "203.0.113.7"
	if got := e.withScheme(browser, 3, e.servers[3].PlayURL); got != "https://203.0.113.7" {
		t.Errorf("browser with the IP certificate: %s", got)
	}
	if got := e.withScheme(mag, 3, e.servers[3].PlayURL); got != "http://203.0.113.7" {
		t.Errorf("MAG: %s", got)
	}
	e.servers[2] = Server{ID: 2, Role: RoleLB, Status: StatusActive, PlayURL: "http://203.0.113.7"}
	if got := e.withScheme(browser, 2, e.servers[2].PlayURL); got != "http://203.0.113.7" {
		t.Errorf("only Main serves the panel's IP certificate: %s", got)
	}
	e.o.PanelHTTPSIP = "2001:db8::7"
	if got := e.withScheme(browser, 5, e.servers[5].PlayURL); got != "https://[2001:db8::7]" {
		t.Errorf("IPv6: %s", got)
	}
}

// TestPlaySchemeIPPanelCertificate (#198): with Caddy's storage known
// (CADDY_CERT_DIR), the IP-only panel's address is HTTPS only while Caddy
// holds a valid certificate for it; a missing one is an issue after
// mainCertGrace.
func TestPlaySchemeIPPanelCertificate(t *testing.T) {
	e := pickRig(t)
	dir := t.TempDir()
	e.o.PublicURL, e.o.PanelHTTPSIP, e.o.CaddyCertDir = "http://203.0.113.7", "203.0.113.7", dir
	e.servers[3] = Server{ID: 3, Role: RoleMain, Status: StatusActive, PlayURL: "http://203.0.113.7"}
	e.live[3] = &lbLive{connected: true, repAt: time.Now()}
	browser := playscheme.With(context.Background(), playscheme.Auto, playscheme.TLS)
	e.readCaddy()
	if got := e.withScheme(browser, 3, e.servers[3].PlayURL); got != "http://203.0.113.7" {
		t.Errorf("no certificate obtained: %s", got)
	}
	if is := e.mainCertIssues(time.Now().Add(mainCertGrace + time.Minute)); len(is) != 1 || is[0].Kind != IssueCertFailed || is[0].Args["names"] != "203.0.113.7" {
		t.Errorf("issue: %+v", is)
	}
	caddyCertFile(t, dir, "203.0.113.7", time.Now().Add(-time.Hour), time.Now().Add(6*24*time.Hour))
	e.readCaddy()
	if got := e.withScheme(browser, 3, e.servers[3].PlayURL); got != "https://203.0.113.7" {
		t.Errorf("with the certificate: %s", got)
	}
	if is := e.mainCertIssues(time.Now()); len(is) != 0 {
		t.Errorf("issues with a fresh certificate: %+v", is)
	}
	caddyCertFile(t, dir, "203.0.113.7", time.Now().Add(-7*24*time.Hour), time.Now().Add(-time.Minute)) // expired
	e.readCaddy()
	if got := e.withScheme(browser, 3, e.servers[3].PlayURL); got != "http://203.0.113.7" {
		t.Errorf("expired: %s", got)
	}
}

// caddyCertFile writes a certificate for name into a Caddy storage layout.
func caddyCertFile(t *testing.T, dir, name string, nb, na time.Time) {
	t.Helper()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name}, NotBefore: nb, NotAfter: na,
		Issuer: pkix.Name{CommonName: "Test CA"}}
	if ip := net.ParseIP(name); ip != nil {
		tpl.IPAddresses = []net.IP{ip}
	} else {
		tpl.DNSNames = []string{name}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, "acme-v02.api.letsencrypt.org-directory", name)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, name+".crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

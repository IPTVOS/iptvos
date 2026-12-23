package streamlink

import (
	"bytes"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/letsencrypt/pebble/v2/ca"
	pebbledb "github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"

	"github.com/IPTVOS/iptvos/internal/engine/certs"
)

// pebbleShortLived is Pebble with Let's Encrypt's short-lived profile, the
// one that names IP addresses.
func pebbleShortLived(t *testing.T, httpPort int) *httptest.Server {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	logger := log.New(io.Discard, "", 0)
	store := pebbledb.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{
		"default":               {Description: "test", ValidityPeriod: 0},
		certs.ProfileShortLived: {Description: "short", ValidityPeriod: 160 * 3600},
	})
	validator := va.New(logger, httpPort, 0, false, "", store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)
	return srv
}

// A load balancer added by its address, without a play domain (#182): the
// panel obtains a short-lived certificate for that address through it alone,
// stores it sealed, sends it to it (its TLS port serves it, its report says
// so), shows its state on the server page; a play domain set later takes
// over.
func TestCertificateForALoadBalancersAddress(t *testing.T) {
	http1 := listenBoth(t)
	port := http1[0].Addr().(*net.TCPAddr).Port
	acmeSrv := pebbleShortLived(t, port)
	r := newRig(t, func(o *Options) {
		o.ACMEDirectory, o.ACMEHTTPClient, o.IPCertPrivate = acmeSrv.URL+"/dir", acmeSrv.Client(), true
		o.ChallengeAddr = func(uint32) string { return "127.0.0.1:" + strconv.Itoa(port) }
	})
	lb := r.addCertLBAt("lb-ip", http1, "http://127.0.0.1:"+strconv.Itoa(port), nil)

	var leaf *x509.Certificate
	waitUntil(t, "the address's certificate", 60*time.Second, func() bool {
		raw := lb.served()
		if raw == nil {
			return false
		}
		leaf, _ = x509.ParseCertificate(raw)
		return leaf != nil && len(leaf.IPAddresses) == 1 && leaf.IPAddresses[0].Equal(net.ParseIP("127.0.0.1"))
	})
	if life := leaf.NotAfter.Sub(leaf.NotBefore); life > 7*24*time.Hour {
		t.Fatalf("not short-lived: %v", life)
	}
	if lb.answers.Load() < 1 {
		t.Fatal("the challenge answer was not served by the server")
	}
	n := strconv.FormatUint(uint64(lb.id), 10)
	if sealed, _ := r.e.d.setting(r.ctx, settingIPKeyPf+n, ""); sealed == "" || bytes.Contains([]byte(sealed), []byte("PRIVATE KEY")) {
		t.Fatalf("stored key %q", sealed)
	}
	var v ServerView
	waitUntil(t, "its state", 10*time.Second, func() bool {
		var err error
		v, err = r.e.Server(r.ctx, lb.id)
		return err == nil && v.Cert != nil && v.Cert.State == "ok" && v.Cert.Served != nil
	})
	if v.Cert.Kind != "ip" || v.Cert.NotAfter == nil || !v.Cert.NotAfter.Equal(leaf.NotAfter) || v.Cert.Issuer == "" ||
		len(v.Cert.Served.Names) != 1 || v.Cert.Served.Names[0] != "127.0.0.1" {
		t.Fatalf("view %+v served %+v", v.Cert, v.Cert.Served)
	}
	// a short-lived certificate has a quarter of its life left late: no issue now
	for _, is := range v.Issues {
		if is.Kind == IssueCertExpiring || is.Kind == IssueCertFailed {
			t.Fatalf("issue %+v", is)
		}
	}
	// a panel started anew finds it in the database
	if c := r.e.loadIPCert(r.ctx, lb.id); c == nil || !bytes.Equal(c.leaf.Raw, leaf.Raw) {
		t.Fatal("not stored")
	}
	// a play domain: the address's certificate is no longer this server's
	if err := r.e.d.setSetting(r.ctx, settingPlayDomains, "localhost"); err != nil {
		t.Fatal(err)
	}
	r.e.ipCertCheck(r.ctx)
	if r.e.usesIPCert(lb.id) {
		t.Fatal("kept with a play domain")
	}
}

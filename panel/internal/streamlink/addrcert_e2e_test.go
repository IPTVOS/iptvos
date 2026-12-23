package streamlink

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/letsencrypt/pebble/v2/ca"
	pebbledb "github.com/letsencrypt/pebble/v2/db"
	"github.com/letsencrypt/pebble/v2/va"
	"github.com/letsencrypt/pebble/v2/wfe"
)

// pebbleRoot is pebble with its root certificate (PEM), so a test can
// verify what it issued.
func pebbleRoot(t *testing.T, httpPort int) (*httptest.Server, []byte) {
	t.Helper()
	t.Setenv("PEBBLE_VA_NOSLEEP", "1")
	logger := log.New(io.Discard, "", 0)
	store := pebbledb.NewMemoryStore()
	authority := ca.New(logger, store, "", "ecdsa", 0, 1, map[string]ca.Profile{"default": {Description: "test", ValidityPeriod: 0}})
	validator := va.New(logger, httpPort, 0, false, "", store)
	front := wfe.New(logger, store, validator, authority, nil, false, false, 0, 0)
	srv := httptest.NewTLSServer(front.Handler())
	t.Cleanup(srv.Close)
	return srv, authority.GetRootCert(0).PEM()
}

// TestAddressCertificate (#190): a domain among a server's play addresses
// gets its own certificate through that server (Pebble as the CA), stored
// with its key sealed, sent to the server, which serves it by its name;
// the address's check then passes its TLS step.
func TestAddressCertificate(t *testing.T) {
	http1 := listenBoth(t)
	acmeSrv, root := pebbleRoot(t, http1[0].Addr().(*net.TCPAddr).Port)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(root)
	addrs := &sync.Map{}
	dns := testDNS{"localhost": {"127.0.0.1"}}
	r := newRig(t, func(o *Options) {
		o.ACMEDirectory, o.ACMEHTTPClient, o.IPCertPrivate = acmeSrv.URL+"/dir", acmeSrv.Client(), true
		o.LookupHost, o.AddrRoots, o.AddrEvery = dns.lookup, roots, 300*time.Millisecond
		o.ChallengeAddr = func(lb uint32) string {
			if a, ok := addrs.Load(lb); ok {
				return a.(string)
			}
			return ""
		}
	})
	lb := r.addCertLBAt("named", http1, "http://127.0.0.1:1", nil)
	addrs.Store(lb.id, lb.httpAt)
	_, tlsPort, _ := net.SplitHostPort(lb.tlsAt)
	u := "https://localhost:" + tlsPort
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id),
		map[string]any{"addresses": []map[string]any{{"url": u, "enabled": true}}}, nil); c != http.StatusOK {
		t.Fatalf("set addresses: %d", c)
	}
	a := r.addrState(lb.id, u, AddrOK)
	if a.Cert == nil || a.Cert.State != "ok" || a.Cert.NotAfter == nil {
		t.Fatalf("its certificate: %+v", a.Cert)
	}
	var sealed, chain string
	if err := r.st.Pool().QueryRow(r.ctx, `SELECT cert_key_enc, cert_pem FROM engine_play_addresses WHERE id = $1`, a.ID).Scan(&sealed, &chain); err != nil {
		t.Fatal(err)
	}
	if sealed == "" || strings.Contains(sealed, "PRIVATE KEY") {
		t.Fatal("the key is not sealed")
	}
	// the server serves it for its name, and reports it
	conn, err := tls.Dial("tcp", lb.tlsAt, &tls.Config{ServerName: "localhost", RootCAs: roots})
	if err != nil {
		t.Fatalf("TLS for the address: %v", err)
	}
	leaf := conn.ConnectionState().PeerCertificates[0]
	conn.Close()
	stored, _ := leafOf([]byte(chain))
	if !leaf.Equal(stored) {
		t.Fatal("the server serves another certificate")
	}
	waitUntil(t, "named certificate in the report", 5*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		for _, c := range r.e.live[lb.id].rep.NamedCerts {
			if len(c.Names) == 1 && c.Names[0] == "localhost" {
				return true
			}
		}
		return false
	})
	// the address removed: the server stops serving its certificate
	if c := r.call("PUT", fmt.Sprintf("/api/admin/engine/servers/%d/addresses", lb.id),
		map[string]any{"addresses": []map[string]any{{"url": "http://127.0.0.1:1", "enabled": true}}}, nil); c != http.StatusOK {
		t.Fatalf("set addresses: %d", c)
	}
	waitUntil(t, "named certificate removed", 10*time.Second, func() bool {
		r.e.mu.Lock()
		defer r.e.mu.Unlock()
		return len(r.e.live[lb.id].rep.NamedCerts) == 0
	})
}

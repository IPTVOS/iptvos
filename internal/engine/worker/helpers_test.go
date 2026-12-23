package worker

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// shortDir is a temporary directory with room for Unix socket paths (about
// 100 bytes), which t.TempDir often does not leave.
func shortDir(t *testing.T) string {
	t.Helper()
	base := os.TempDir()
	if len(base) > 50 {
		base = "/tmp"
	}
	d, err := os.MkdirTemp(base, "iw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// tlsSource is an HTTPS test source with the synthetic test pattern; it
// counts the TCP connections it accepted.
type tlsSource struct {
	*httptest.Server
	conns  atomic.Int32
	caFile string
}

func newTLSSource(t *testing.T, h http.Handler) *tlsSource {
	t.Helper()
	s := &tlsSource{}
	s.Server = httptest.NewUnstartedServer(h)
	s.Server.Config.ConnState = func(_ net.Conn, st http.ConnState) {
		if st == http.StateNew {
			s.conns.Add(1)
		}
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	s.caFile = filepath.Join(t.TempDir(), "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	if err := os.WriteFile(s.caFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return s
}

func patternSource(t *testing.T) *tlsSource {
	return newTLSSource(t, tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
}

// readerFor trusts the test source's certificate.
func readerFor(s *tlsSource) *source.Reader {
	rd := source.NewReader()
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	rd.Client.Transport.(*http.Transport).TLSClientConfig = &tls.Config{RootCAs: roots}
	return rd
}

// collector is a sink that keeps what came.
type collector struct {
	mu  sync.Mutex
	got []byte
}

func (c *collector) sink(b []byte) {
	c.mu.Lock()
	c.got = append(c.got, b...)
	c.mu.Unlock()
	source.PutBatch(b)
}

func (c *collector) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.got)
}

func (c *collector) bytes() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.got...)
}

func waitFor(t *testing.T, d time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func stallOf(d time.Duration) func() time.Duration { return func() time.Duration { return d } }

// run starts a session in the background; the returned channel gets its end.
func run(p *Pool, ctx context.Context, ch string, spec source.Spec, c *collector) <-chan error {
	done := make(chan error, 1)
	go func() { done <- p.Run(ctx, ch, spec, stallOf(2*time.Second), c.sink) }()
	return done
}

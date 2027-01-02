package reachcheck

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// here takes this machine for the server's own: the test servers run on it.
var here = Checker{Own: map[netip.Addr]bool{netip.MustParseAddr("127.0.0.1"): true, netip.IPv6Loopback(): true}}

func target(t *testing.T, srv *httptest.Server, host string, tlsOn bool) Target {
	t.Helper()
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p, _ := strconv.Atoi(port)
	return Target{Host: host, Port: p, TLS: tlsOn}
}

func health(code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(code)
	})
}

func TestCheckPlain(t *testing.T) {
	srv := httptest.NewServer(health(200))
	defer srv.Close()
	r := here.Check(context.Background(), target(t, srv, "127.0.0.1", false))
	if !r.Fine() || r.Status != 200 || len(r.V4) != 1 || r.Cert != "" {
		t.Fatalf("a plain server that answers: %+v", r)
	}
	srv5 := httptest.NewServer(health(503))
	defer srv5.Close()
	if r := (here).Check(context.Background(), target(t, srv5, "127.0.0.1", false)); r.HTTP != BadCode || r.Fine() {
		t.Fatalf("a 503: %+v", r)
	}
	other := httptest.NewServer(http.NotFoundHandler()) // some other web server behind the name
	defer other.Close()
	if r := (here).Check(context.Background(), target(t, other, "127.0.0.1", false)); r.HTTP != BadCode || r.Status != 404 {
		t.Fatalf("another web server: %+v", r)
	}
}

func TestCheckPortClosed(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	r := here.Check(context.Background(), Target{Host: "127.0.0.1", Port: port})
	if r.DNS != OK || r.Port != Refused || r.HTTP != "" {
		t.Fatalf("nothing listens: %+v", r)
	}
}

func TestCheckNoAnswer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close() // takes the connection and says nothing
		}
	}()
	r := here.Check(context.Background(), Target{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port})
	if r.Port != OK || r.HTTP != NoAnswer {
		t.Fatalf("a port that says nothing: %+v", r)
	}
}

func TestCheckName(t *testing.T) {
	r := here.Check(context.Background(), Target{Host: "no-such-name.invalid", Port: 443, TLS: true})
	if r.DNS != NoName || r.Port != "" {
		t.Fatalf("a name that does not exist: %+v", r)
	}
	if r := (here).Check(context.Background(), Target{Host: "", Port: 443}); r.DNS != NoName {
		t.Fatalf("no host: %+v", r)
	}
}

func TestCheckCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(health(200)) // its certificate is for example.com and 127.0.0.1
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tg := target(t, srv, "127.0.0.1", true)
	if r := (Checker{Roots: roots, Own: here.Own}).Check(context.Background(), tg); !r.Fine() || r.NotAfter == nil {
		t.Fatalf("a valid certificate: %+v", r)
	}
	if r := (Checker{Roots: x509.NewCertPool(), Own: here.Own}).Check(context.Background(), tg); r.Cert != Untrusted || r.HTTP != "" || r.NotAfter == nil {
		t.Fatalf("an unknown issuer: %+v", r)
	}
	late := func() time.Time { return srv.Certificate().NotAfter.Add(time.Hour) }
	if r := (Checker{Roots: roots, Now: late, Own: here.Own}).Check(context.Background(), tg); r.Cert != Expired {
		t.Fatalf("after its end: %+v", r)
	}
	// the same server under a name its certificate does not carry
	tg.Host = "localhost"
	if r := (Checker{Roots: roots, Own: here.Own}).Check(context.Background(), tg); r.DNS == OK && r.Cert != WrongName {
		t.Fatalf("another name: %+v", r)
	}
}

// A play name may be a reseller's and lead to a service inside the network:
// nobody connects to it. An internal address is looked at only when Main
// knows it as the server's own.
func TestCheckInternal(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewUnstartedServer(health(200))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			hits.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()
	for _, host := range []string{"localhost", "127.0.0.1", "::ffff:127.0.0.1"} {
		r := Checker{}.Check(context.Background(), target(t, srv, host, false))
		if r.DNS != OK || r.Port != Internal || r.HTTP != "" || r.Fine() || hits.Load() != 0 {
			t.Errorf("%s: %+v, %d connections", host, r, hits.Load())
		}
	}
	if r := here.Check(context.Background(), target(t, srv, "localhost", false)); !r.Fine() || hits.Load() != 1 {
		t.Errorf("its own: %+v, %d connections", r, hits.Load())
	}
	for a, want := range map[string]bool{"10.1.2.3": true, "172.16.0.1": true, "192.168.1.1": true, "169.254.169.254": true, "100.64.0.1": true, "0.0.0.0": true,
		"::": true, "::1": true, "fe80::1": true, "fd00::1": true, "::ffff:10.0.0.1": true, "224.0.0.1": true, "198.51.100.7": false, "172.32.0.1": false, "2001:db8::1": false} {
		if IsInternal(netip.MustParseAddr(a)) != want {
			t.Errorf("%s: internal %v", a, !want)
		}
	}
}

// The connection goes to the addresses the name was found at, the next one
// when the first does not answer.
func TestDialOrder(t *testing.T) {
	srv := httptest.NewServer(health(200))
	defer srv.Close()
	port := target(t, srv, "", false).Port
	ctx, cancel := context.WithTimeout(context.Background(), stepWait)
	defer cancel()
	addrs := []netip.Addr{netip.IPv6Loopback(), netip.MustParseAddr("127.0.0.1")} // it listens on the second only
	c, err := dial(ctx, addrs, port)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got := c.RemoteAddr().(*net.TCPAddr).AddrPort().Addr(); got != addrs[1] {
		t.Errorf("connected to %s", got)
	}
	if _, err := dial(ctx, addrs[:1], port); err == nil {
		t.Error("nothing listens there")
	}
}

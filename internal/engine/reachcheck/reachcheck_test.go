package reachcheck

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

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
	r := Checker{}.Check(context.Background(), target(t, srv, "127.0.0.1", false))
	if !r.Fine() || r.Status != 200 || len(r.V4) != 1 || r.Cert != "" {
		t.Fatalf("a plain server that answers: %+v", r)
	}
	srv5 := httptest.NewServer(health(503))
	defer srv5.Close()
	if r := (Checker{}).Check(context.Background(), target(t, srv5, "127.0.0.1", false)); r.HTTP != BadCode || r.Fine() {
		t.Fatalf("a 503: %+v", r)
	}
	other := httptest.NewServer(http.NotFoundHandler()) // some other web server behind the name
	defer other.Close()
	if r := (Checker{}).Check(context.Background(), target(t, other, "127.0.0.1", false)); r.HTTP != BadCode || r.Status != 404 {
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
	r := Checker{}.Check(context.Background(), Target{Host: "127.0.0.1", Port: port})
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
	r := Checker{}.Check(context.Background(), Target{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port})
	if r.Port != OK || r.HTTP != NoAnswer {
		t.Fatalf("a port that says nothing: %+v", r)
	}
}

func TestCheckName(t *testing.T) {
	r := Checker{}.Check(context.Background(), Target{Host: "no-such-name.invalid", Port: 443, TLS: true})
	if r.DNS != NoName || r.Port != "" {
		t.Fatalf("a name that does not exist: %+v", r)
	}
	if r := (Checker{}).Check(context.Background(), Target{Host: "", Port: 443}); r.DNS != NoName {
		t.Fatalf("no host: %+v", r)
	}
}

func TestCheckCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(health(200)) // its certificate is for example.com and 127.0.0.1
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tg := target(t, srv, "127.0.0.1", true)
	if r := (Checker{Roots: roots}).Check(context.Background(), tg); !r.Fine() || r.NotAfter == nil {
		t.Fatalf("a valid certificate: %+v", r)
	}
	if r := (Checker{Roots: x509.NewCertPool()}).Check(context.Background(), tg); r.Cert != Untrusted || r.HTTP != "" || r.NotAfter == nil {
		t.Fatalf("an unknown issuer: %+v", r)
	}
	late := func() time.Time { return srv.Certificate().NotAfter.Add(time.Hour) }
	if r := (Checker{Roots: roots, Now: late}).Check(context.Background(), tg); r.Cert != Expired {
		t.Fatalf("after its end: %+v", r)
	}
	// the same server under a name its certificate does not carry
	tg.Host = "localhost"
	if r := (Checker{Roots: roots}).Check(context.Background(), tg); r.DNS == OK && r.Cert != WrongName {
		t.Fatalf("another name: %+v", r)
	}
}

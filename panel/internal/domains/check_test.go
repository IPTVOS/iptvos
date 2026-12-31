package domains

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

type names map[string][]string

func (n names) LookupHost(_ context.Context, host string) ([]string, error) {
	if ips := n[host]; len(ips) > 0 {
		return ips, nil
	}
	return nil, errors.New("no such host")
}
func (n names) LookupCNAME(context.Context, string) (string, error) { return "", errors.New("none") }

// TestCheck: a domain is OK when this panel answers on it – not when any
// server does, and also when Cloudflare is in front.
func TestCheck(t *testing.T) {
	const main, cdn, other = "203.0.113.5", "104.16.0.9", "198.51.100.4"
	page := func(code int, header string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if header != "" {
				w.Header().Set(header, "challenge")
			}
			w.WriteHeader(code)
		})
	}
	health := page(http.StatusOK, "")
	for name, c := range map[string]struct {
		ips    []string
		answer func(*Service) http.Handler // nil: nobody answers
		want   string
	}{
		"this panel":                          {[]string{main}, func(s *Service) http.Handler { return s.Middleware(health) }, StatusOK},
		"behind Cloudflare":                   {[]string{cdn}, func(s *Service) http.Handler { return s.Middleware(health) }, StatusOK},
		"behind another proxy":                {[]string{other}, func(s *Service) http.Handler { return s.Middleware(health) }, StatusOK},
		"no record":                           {nil, nil, StatusNoDNS},
		"another server's 404":                {[]string{main}, func(*Service) http.Handler { return page(404, "") }, StatusOther},
		"another server's 200":                {[]string{main}, func(*Service) http.Handler { return health }, StatusOther},
		"another panel":                       {[]string{main}, func(*Service) http.Handler { return New(nil, "").Middleware(health) }, StatusOther},
		"points elsewhere":                    {[]string{other}, func(*Service) http.Handler { return health }, StatusMismatch},
		"Cloudflare does not reach us":        {[]string{cdn}, func(*Service) http.Handler { return page(522, "") }, StatusDown},
		"Cloudflare asks the visitor first":   {[]string{cdn}, func(*Service) http.Handler { return page(403, "Cf-Mitigated") }, StatusOK},
		"another site at Cloudflare":          {[]string{cdn}, func(*Service) http.Handler { return page(404, "") }, StatusOther},
		"nobody answers":                      {[]string{main}, nil, StatusDown},
		"nobody answers, and it is elsewhere": {[]string{other}, nil, StatusMismatch},
		"nobody answers on this server":       {[]string{"127.0.1.1"}, nil, StatusDown},
	} {
		s := New(nil, "https://panel.example.com")
		s.resolver = names{"tv.example.com": c.ips, "panel.example.com": {cdn}}
		s.SetNetwork(func(ip string) bool { return ip == cdn }, func(context.Context) []string { return []string{main} })
		var srv *httptest.Server
		if c.answer != nil {
			srv = httptest.NewTLSServer(c.answer(s))
		}
		s.client.Transport = &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // the test server's own certificate
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				if srv == nil {
					return nil, errors.New("connection refused")
				}
				return (&net.Dialer{}).DialContext(ctx, "tcp", srv.Listener.Addr().String())
			}}
		got, detail, _ := s.Check(context.Background(), &store.Domain{Host: "tv.example.com"})
		if got != c.want {
			t.Errorf("%s: %s (%s), want %s", name, got, detail, c.want)
		}
		if srv != nil {
			srv.Close()
		}
	}
}

// The panel's code is only added to a domain check's question.
func TestCheckAnswerOnlyToChecks(t *testing.T) {
	s := New(nil, "")
	h := s.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for _, c := range []struct{ path, ask string }{{"/healthz", ""}, {"/healthz", "x"}, {"/", "0123456789abcdef0123456789abcdef"}} {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Header.Set(askHeader, c.ask)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Header().Get(answerHeader) != "" {
			t.Errorf("%+v answered", c)
		}
	}
}

// The check connects to public addresses and to this server's own – loopback
// too, where /etc/hosts may put the server's name, but only its HTTPS port –
// and to nothing else in its network.
func TestCheckConnectsOnlyOutside(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	s := New(nil, "")
	dial := func(addr string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		c, err := s.client.Transport.(*http.Transport).DialContext(ctx, "tcp", addr)
		if err == nil {
			c.Close()
		}
		return err
	}
	for _, addr := range []string{srv.Listener.Addr().String(), "10.255.255.1:443", "169.254.169.254:443", "[::1]:80", "[fe80::1]:443", "100.64.0.1:443"} {
		if err := dial(addr); !errors.Is(err, webhooks.ErrPrivate) {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"127.0.1.1:443", "127.0.0.1:443", "[::1]:443"} {
		if err := dial(addr); errors.Is(err, webhooks.ErrPrivate) {
			t.Errorf("%s: this server's own HTTPS port: %v", addr, err)
		}
	}
	s.local = func() []string { return []string{"127.0.0.1"} }
	if err := dial(srv.Listener.Addr().String()); err != nil {
		t.Errorf("this server's own address: %v", err)
	}
	if err := dial("203.0.113.5:443"); errors.Is(err, webhooks.ErrPrivate) {
		t.Errorf("a public address: %v", err)
	}
}

package adminauth

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

func TestTokenFrom(t *testing.T) {
	def, err := parseTokenFrom("")
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]bool{"127.0.0.1": true, "::1": true, "::ffff:127.0.0.1": true, "203.0.113.9": false, "10.0.0.2": false, "": false} {
		if got := def.allows(ip); got != want {
			t.Errorf("default allows(%q) = %v, want %v", ip, got, want)
		}
	}
	nets, err := parseTokenFrom("127.0.0.1, 10.0.0.0/8")
	if err != nil {
		t.Fatal(err)
	}
	if !nets.allows("10.1.2.3") || nets.allows("192.168.1.1") || nets.allows("::1") {
		t.Error("10.0.0.0/8 list")
	}
	anyNet, err := parseTokenFrom("any")
	if err != nil || !anyNet.allows("203.0.113.9") {
		t.Error("any")
	}
	if _, err := parseTokenFrom("127.0.0.1,example.com"); err == nil {
		t.Error("a host name is not an address")
	}
}

// TestAdminTokenOnlyLocal: the ADMIN_TOKEN works from the server itself
// (the host command), not through Caddy from the internet nor directly.
func TestAdminTokenOnlyLocal(t *testing.T) {
	if err := httpx.SetTrustedProxies("127.0.0.1,::1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = httpx.SetTrustedProxies("") })
	c, err := cache.New(context.Background(), cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	from, _ := parseTokenFrom("")
	s := &Service{cfg: &config.Config{AdminToken: "owner-token"}, c: c, b: b, tokenFrom: from,
		log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	cases := []struct {
		name, remote, xff, header, value string
		want                             error
	}{
		{"host command", "127.0.0.1:40000", "", "Authorization", "Bearer owner-token", nil},
		{"host command, X-Admin-Token", "[::1]:40000", "", "X-Admin-Token", "owner-token", nil},
		{"through Caddy", "127.0.0.1:40000", "203.0.113.9", "Authorization", "Bearer owner-token", errAdminTokenRemote},
		{"through Caddy, X-Admin-Token", "127.0.0.1:40000", "203.0.113.9", "X-Admin-Token", "owner-token", errAdminTokenRemote},
		{"direct", "203.0.113.9:40000", "", "Authorization", "Bearer owner-token", errAdminTokenRemote},
		{"faked forwarded header", "203.0.113.9:40000", "127.0.0.1", "Authorization", "Bearer owner-token", errAdminTokenRemote},
		{"wrong token", "127.0.0.1:40000", "", "Authorization", "Bearer other", errUnauthenticated},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("GET", "/api/admin/settings", nil)
		r.RemoteAddr = tc.remote
		if tc.xff != "" {
			r.Header.Set("X-Forwarded-For", tc.xff)
		}
		r.Header.Set(tc.header, tc.value)
		p, err := s.authenticate(r)
		if !errors.Is(err, tc.want) || (tc.want == nil && (p == nil || p.Role != "owner")) {
			t.Errorf("%s: got %v, %v; want %v", tc.name, p, err, tc.want)
		}
	}
	// no token configured: nothing matches, not even an empty one
	s.cfg.AdminToken = ""
	r := httptest.NewRequest("GET", "/api/admin/settings", nil)
	r.RemoteAddr = "127.0.0.1:40000"
	r.Header.Set("X-Admin-Token", " ")
	if _, err := s.authenticate(r); !errors.Is(err, errUnauthenticated) {
		t.Errorf("empty ADMIN_TOKEN: %v", err)
	}
}

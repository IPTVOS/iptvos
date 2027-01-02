package httpx

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
)

func TestClientIPTrustedProxy(t *testing.T) {
	if err := SetTrustedProxies("127.0.0.1, ::1, 10.0.0.0/8"); err != nil {
		t.Fatal(err)
	}
	defer SetTrustedProxies("")
	req := func(remote, xff, proto string) (string, bool) {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		if proto != "" {
			r.Header.Set("X-Forwarded-Proto", proto)
		}
		return ClientIP(r), IsHTTPS(r)
	}
	// Direct client: headers are ignored (cannot fake IP or HTTPS).
	if ip, tls := req("203.0.113.9:5000", "1.2.3.4", "https"); ip != "203.0.113.9" || tls {
		t.Fatalf("direct: %s %v", ip, tls)
	}
	// Through the local proxy: the client the proxy saw.
	if ip, tls := req("127.0.0.1:4000", "198.51.100.7", "https"); ip != "198.51.100.7" || !tls {
		t.Fatalf("proxied: %s %v", ip, tls)
	}
	// A client-supplied XFF entry in front is not trusted: right-most untrusted wins.
	if ip, _ := req("127.0.0.1:4000", "6.6.6.6, 198.51.100.7, 10.1.2.3", ""); ip != "198.51.100.7" {
		t.Fatalf("chain: %s", ip)
	}
	// IPv6 loopback proxy, missing header -> proxy address.
	if ip, _ := req("[::1]:4000", "", ""); ip != "::1" {
		t.Fatalf("no header: %s", ip)
	}
}

func TestSetTrustedProxiesInvalid(t *testing.T) {
	if err := SetTrustedProxies("not-an-ip"); err == nil {
		t.Fatal("expected error")
	}
	SetTrustedProxies("")
}

// TestErrorWithoutDetail: an error that knows nothing more shows no
// placeholder, in every language.
func TestErrorWithoutDetail(t *testing.T) {
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	said := func(lang string, args ...string) string {
		r := httptest.NewRequest("GET", "/api/admin/x", nil)
		w := httptest.NewRecorder()
		Error(w, r.WithContext(i18n.WithLang(r.Context(), lang)), b, 400, "error.bad_request", args...)
		var body errorBody
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Error.Message
	}
	for _, lang := range []string{"en", "tr", "de", "fr", "es"} {
		if m := said(lang); m == "" || strings.ContainsAny(m, "{:") || strings.TrimSpace(m) != m {
			t.Errorf("%s: %q", lang, m)
		}
	}
	if m := said("en", "detail", "no name"); m != "Bad request: no name" {
		t.Errorf("with a detail: %q", m)
	}
}

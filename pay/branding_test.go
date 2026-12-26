package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckoutAssets(t *testing.T) {
	s := newRig(t).s
	for _, raw := range []string{"", "http://example.test", "https://", "https://shop.test/x", "https://user@example.test", "https://example.test?x=1", "https://example.test#x", "https://:443"} {
		if validBrandOrigin(raw) {
			t.Fatalf("accepted %q", raw)
		}
	}
	if s.logoURL(false) != "" {
		t.Fatal("guessed an API host")
	}
	s.cfg.PublicOrigin = "https://api.example.test"
	h := s.handler()
	for path, fill := range map[string]string{"/console/brand/11pay.svg": "#2257DF", "/console/brand/11pay-dark.svg": "#96B6FF", "/console/brand/index.html": "", "/console/brand/unknown.svg": ""} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if fill == "" {
			if w.Code != 404 {
				t.Fatal("unexpected asset")
			}
			continue
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" || w.Header().Get("Set-Cookie") != "" || !strings.Contains(w.Body.String(), fill) || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatal("wrong artwork or headers")
		}
	}
}
func TestCheckoutBrand(t *testing.T) {
	r, b, _ := invitedOwner(t)
	logo := func() any { return r.f.stores["bs1"]["checkout_settings"].(map[string]any)["custom_logo_link"] }
	if logo() != "https://console.example.test/console/brand/11pay.svg" {
		t.Fatal("missing new store logo")
	}
	req := map[string]any{"name": "Example", "expiration": 15, "dark": true}
	b.call("settings", req, 204)
	if logo() != "https://console.example.test/console/brand/11pay-dark.svg" {
		t.Fatal("legacy save cleared logo")
	}
	for _, bad := range []string{"bogus", "custom"} {
		req["brand"] = bad
		b.call("settings", req, 422)
	}
	req["logo"] = "http://store.example.test/image"
	b.call("settings", req, 422)
	req["logo"] = "https://store.example.test/my-logo.svg"
	b.call("settings", req, 204)
	if logo() != req["logo"] {
		t.Fatal("lost merchant logo")
	}
	req["brand"] = "bitcart"
	b.call("settings", req, 422)
	delete(req, "logo")
	b.call("settings", req, 204)
	if logo() != "" {
		t.Fatal("Bitcart default unavailable")
	}
	req["brand"] = "11pay"
	r.s.cfg.PublicOrigin = "https://api.example.test"
	b.call("settings", req, 204)
	if logo() != "https://api.example.test/console/brand/11pay-dark.svg" {
		t.Fatal("wrong origin")
	}
}

func TestCheckoutOriginWithoutConsole(t *testing.T) {
	for _, origin := range []string{"", "https://api.example.test"} {
		r := newRig(t)
		r.s.cfg.PublicOrigin = origin
		_, k := r.store("Example")
		status, _ := r.call("PUT", "/v1/wallets", k, "", map[string]string{"coin": "BTC", "network": "bitcoin", "key": zpub})
		if status != 200 {
			t.Fatal(status)
		}
		expected := ""
		if origin != "" {
			expected = origin + "/console/brand/11pay.svg"
		}
		if r.f.stores["bs1"]["checkout_settings"].(map[string]any)["custom_logo_link"] != expected {
			t.Fatal("unexpected default")
		}
	}
}

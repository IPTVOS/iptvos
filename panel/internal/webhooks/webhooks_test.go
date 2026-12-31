package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSign(t *testing.T) {
	body := []byte(`{"event":"ping"}`)
	m := hmac.New(sha256.New, []byte("whsec_x"))
	m.Write(body)
	if got, want := Sign("whsec_x", body), "sha256="+hex.EncodeToString(m.Sum(nil)); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
}

func TestValidURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://shop.example.com/hooks/iptvos": true,
		"http://203.0.113.10:8080/hook":         true,
		"ftp://example.com/x":                   false,
		"https://localhost/x":                   false,
		"http://127.0.0.1/x":                    false,
		"http://192.168.1.10/x":                 false,
		"http://10.0.0.5/x":                     false,
		"https://user:pw@example.com/x":         false,
		"http://iptv-core:8081/internal":        true, // a name: its address is checked when delivering
	} {
		if got := ValidURL(raw); got != want {
			t.Errorf("ValidURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestGuardedClientRefusesPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	if _, err := GuardedClient(2 * time.Second).Get(srv.URL); err == nil || !strings.Contains(err.Error(), ErrPrivate.Error()) {
		t.Fatalf("loopback reached: %v", err)
	}
}

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"104.21.37.31": true, "1.1.1.1": true, "::ffff:104.21.37.31": true, "2606:4700::1": true,
		"127.0.0.1": false, "10.0.0.5": false, "172.17.0.2": false, "192.168.1.1": false, "169.254.169.254": false,
		"100.64.1.1": false, "0.0.0.0": false, "::1": false, "fd00::1": false, "::ffff:10.0.0.5": false, "64:ff9b::a00:1": false,
		"64:ff9b:1::a00:1": false, "2002:a00:1::1": false, "::a00:1": false, "fec0::1": false, "192.0.0.8": false, "240.0.0.1": false, "255.255.255.255": false,
		"192.0.1.1": true, "2001:4860:4860::8888": true, "239.255.255.250": false,
	} {
		if got := PublicIP(net.ParseIP(ip)); got != want {
			t.Errorf("PublicIP(%s) = %v, want %v", ip, got, want)
		}
	}
}

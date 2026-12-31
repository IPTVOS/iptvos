package netguard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"errors"
	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"strings"
)

type memKV map[string]string

func (m memKV) KVSet(_ context.Context, k, v string, _ time.Duration) error { m[k] = v; return nil }
func (m memKV) KVGet(_ context.Context, k string) (string, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}

func TestHosterName(t *testing.T) {
	for _, org := range []string{"DIGITALOCEAN-ASN", "Hetzner Online GmbH", "M247 Europe SRL", "Datacamp Limited", "OVH SAS", "Some VPN Services Ltd", "Amazon Technologies Inc."} {
		if !geoip.HosterName(org) {
			t.Errorf("%q should be a hoster", org)
		}
	}
	for _, org := range []string{"Deutsche Telekom AG", "Vodafone GmbH", "Turk Telekomunikasyon Anonim Sirketi", "Comcast Cable Communications, LLC", "Amazonas Telecom", "Telefonica Colombia"} {
		if geoip.HosterName(org) {
			t.Errorf("%q should not be a hoster", org)
		}
	}
}

func TestPublic(t *testing.T) {
	for ip, want := range map[string]bool{"8.8.8.8": true, "192.168.1.5": false, "10.0.0.1": false, "127.0.0.1": false, "::ffff:1.1.1.1": true, "x": false} {
		if public(ip) != want {
			t.Errorf("public(%q) = %v", ip, !want)
		}
	}
}

func TestProxycheck(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"status":"ok","5.6.7.8":{"asn":"AS9009","provider":"M247 Ltd","proxy":"yes","type":"VPN"}}`))
	}))
	defer srv.Close()
	s := &Service{kv: memKV{}, client: srv.Client(), base: srv.URL + "/"}
	a, err := s.proxycheck(context.Background(), "5.6.7.8")
	if err != nil || !a.VPN || a.ASN != 9009 || a.Reason != "proxycheck_vpn" {
		t.Fatalf("answer = %+v, %v", a, err)
	}
	if _, err := s.proxycheck(context.Background(), "5.6.7.8"); err != nil || calls != 1 {
		t.Fatalf("second lookup not cached: calls=%d err=%v", calls, err)
	}
}

// A key is tried before it is stored, and no error carries it.
func TestSetKeyIsTried(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "good-key" {
			_, _ = w.Write([]byte(`{"status":"denied","message":"unknown key"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","1.1.1.1":{"asn":"AS13335","provider":"x","proxy":"no"}}`))
	}))
	s := &Service{client: srv.Client(), base: srv.URL + "/"}
	if err := s.SetKey(context.Background(), "bad-key"); !errors.Is(err, ErrKeyRefused) || !strings.Contains(err.Error(), "unknown key") {
		t.Fatalf("a refused key: %v", err)
	}
	if _, err := s.ask(context.Background(), keyTestIP, "good-key"); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if err := s.SetKey(context.Background(), "secret-key"); err == nil || errors.Is(err, ErrKeyRefused) || strings.Contains(err.Error(), "secret-key") {
		t.Fatalf("not reachable: %v", err)
	}
}

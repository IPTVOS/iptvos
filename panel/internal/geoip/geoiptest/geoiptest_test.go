package geoiptest_test

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/geoip/geoiptest"
)

func TestWriteCountry(t *testing.T) {
	dir := t.TempDir()
	if err := geoiptest.WriteCountry(geoip.CountryFile(dir), map[string]string{
		"192.0.2.0/24": "DE", "198.51.100.0/25": "NL", "198.51.100.128/25": "FR", "203.0.113.7/32": "TR",
	}); err != nil {
		t.Fatal(err)
	}
	s := geoip.New(dir, nil)
	s.Load()
	if !s.Ready() {
		t.Fatalf("not loaded: %+v", s.Status())
	}
	for ip, want := range map[string]string{"192.0.2.1": "DE", "192.0.2.255": "DE", "198.51.100.5": "NL", "198.51.100.200": "FR",
		"203.0.113.7": "TR", "203.0.113.8": "", "10.0.0.1": "", "2001:db8::1": ""} {
		if got := s.Country(ip); got != want {
			t.Errorf("%s: %q, want %q", ip, got, want)
		}
	}
}

func TestWriteCountryOverlap(t *testing.T) {
	for _, nets := range []map[string]string{{"10.0.0.0/8": "DE", "10.1.0.0/16": "NL"}, {"10.1.0.0/16": "NL", "10.0.0.0/8": "DE"}, {"2001:db8::/32": "DE"}} {
		if err := geoiptest.WriteCountry(t.TempDir()+"/x.mmdb", nets); err == nil {
			t.Errorf("%v: no error", nets)
		}
	}
}

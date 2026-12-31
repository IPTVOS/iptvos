package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type fakeGeo map[string]string

func (f fakeGeo) Country(ip string) string { return f[ip] }
func (f fakeGeo) Ready() bool              { return f != nil }

func TestCheckClient(t *testing.T) {
	s := &Service{geo: fakeGeo{"1.2.3.4": "DE", "5.6.7.8": "TR", "9.9.9.9": "US"}}
	cases := []struct {
		name string
		u    store.User
		ip   string
		ua   string
		want error
	}{
		{"no rules", store.User{}, "9.9.9.9", "curl", nil},
		{"ip exact", store.User{AllowedIPs: []string{"1.2.3.4"}}, "1.2.3.4", "", nil},
		{"ip in network", store.User{AllowedIPs: []string{"10.0.0.0/8"}}, "10.20.30.40", "", nil},
		{"ip mapped v6", store.User{AllowedIPs: []string{"1.2.3.4"}}, "::ffff:1.2.3.4", "", nil},
		{"ip other", store.User{AllowedIPs: []string{"1.2.3.4", "10.0.0.0/8"}}, "5.6.7.8", "", ErrIPNotAllowed},
		{"ip invalid", store.User{AllowedIPs: []string{"1.2.3.4"}}, "", "", ErrIPNotAllowed},
		{"country ok", store.User{AllowedCountries: []string{"DE", "AT"}}, "1.2.3.4", "", nil},
		{"country case", store.User{AllowedCountries: []string{"tr"}}, "5.6.7.8", "", nil},
		{"country other", store.User{AllowedCountries: []string{"DE"}}, "9.9.9.9", "", ErrCountryNotAllowed},
		{"country unknown ip passes", store.User{AllowedCountries: []string{"DE"}}, "192.168.1.5", "", nil},
		{"ua ok", store.User{AllowedUAs: []string{"TiviMate"}}, "9.9.9.9", "TiviMate/4.7 (Android)", nil},
		{"ua case", store.User{AllowedUAs: []string{"smarters"}}, "9.9.9.9", "IPTVSmartersPro", nil},
		{"ua other", store.User{AllowedUAs: []string{"TiviMate"}}, "9.9.9.9", "VLC/3.0", ErrClientNotAllowed},
		{"ua unknown (stream server) passes", store.User{AllowedUAs: []string{"TiviMate"}}, "9.9.9.9", "", nil},
	}
	for _, c := range cases {
		u := c.u
		if got := s.CheckClient(context.Background(), &u, c.ip, c.ua); !errors.Is(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestCountryRulesWithoutDatabase(t *testing.T) {
	s := &Service{} // no GeoIP: country rules are not enforced
	u := store.User{AllowedCountries: []string{"DE"}}
	if err := s.CheckClient(context.Background(), &u, "9.9.9.9", ""); err != nil {
		t.Fatalf("got %v, want nil", err)
	}
}

type fakeNet struct {
	asn int64
	vpn bool
}

func (f fakeNet) Network(context.Context, string) (int64, string) { return f.asn, "ISP" }
func (f fakeNet) BlockedVPN(context.Context, string) bool         { return f.vpn }

func TestCheckNetwork(t *testing.T) {
	ctx := context.Background()
	s := &Service{}
	s.SetNetworkGuard(fakeNet{asn: 3320})
	u := store.User{ISPLock: true, ISPASN: 3320}
	if err := s.CheckClient(ctx, &u, "1.2.3.4", ""); err != nil {
		t.Fatalf("same provider refused: %v", err)
	}
	u.ISPASN = 6805
	if err := s.CheckClient(ctx, &u, "1.2.3.4", ""); !errors.Is(err, ErrISPNotAllowed) {
		t.Fatalf("other provider: %v", err)
	}
	s.SetNetworkGuard(fakeNet{vpn: true})
	v := store.User{}
	if err := s.CheckClient(ctx, &v, "1.2.3.4", ""); !errors.Is(err, ErrVPNNotAllowed) {
		t.Fatalf("VPN not blocked: %v", err)
	}
	v.AllowVPN = true
	if err := s.CheckClient(ctx, &v, "1.2.3.4", ""); err != nil {
		t.Fatalf("exempt line refused: %v", err)
	}
}

// A guide link knows the allowed addresses (of the same IP version) and
// countries only.
func TestCheckGuide(t *testing.T) {
	s := &Service{geo: fakeGeo{"1.2.3.4": "DE", "9.9.9.9": "US"}}
	s.SetNetworkGuard(fakeNet{asn: 6805, vpn: true})
	for _, c := range []struct {
		name string
		u    store.User
		ip   string
		want error
	}{
		{"provider, VPN and app rules do not count", store.User{ISPLock: true, ISPASN: 3320, AllowedUAs: []string{"SomeApp"}}, "1.2.3.4", nil},
		{"allowed address", store.User{AllowedIPs: []string{"1.2.3.4"}}, "1.2.3.4", nil},
		{"other address", store.User{AllowedIPs: []string{"1.2.3.0/24"}}, "9.9.9.9", ErrIPNotAllowed},
		{"IPv6, only IPv4 listed", store.User{AllowedIPs: []string{"1.2.3.4", "10.0.0.0/8"}}, "2001:db8::1", nil},
		{"IPv6, both listed", store.User{AllowedIPs: []string{"1.2.3.4", "2001:db8:1::/48"}}, "2001:db8:2::1", ErrIPNotAllowed},
		{"other country", store.User{AllowedCountries: []string{"DE"}}, "9.9.9.9", ErrCountryNotAllowed},
	} {
		u := c.u
		if got := s.CheckGuide(context.Background(), &u, c.ip, "curl"); !errors.Is(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

package domains

import (
	"context"
	"errors"
	"testing"
)

type fakeDNS struct {
	hosts map[string][]string
	cname map[string]string
}

func (f fakeDNS) LookupHost(_ context.Context, h string) ([]string, error) {
	if a, ok := f.hosts[h]; ok {
		return a, nil
	}
	return nil, errors.New("no such host")
}

func (f fakeDNS) LookupCNAME(_ context.Context, h string) (string, error) {
	if c, ok := f.cname[h]; ok {
		return c + ".", nil
	}
	if _, ok := f.hosts[h]; ok {
		return h + ".", nil // no CNAME: the name itself
	}
	return "", errors.New("no such host")
}

func TestCheckPointing(t *testing.T) {
	r := fakeDNS{
		hosts: map[string][]string{
			"main.example.com":   {"192.0.2.10"},
			"tv.reseller.test":   {"192.0.2.10"},
			"deep.reseller.test": {"192.0.2.10"},
			"a.reseller.test":    {"192.0.2.10"},
			"lb.reseller.test":   {"198.51.100.7"},
			"cdn.reseller.test":  {"203.0.113.9"},
		},
		cname: map[string]string{
			"tv.reseller.test":   "main.example.com",
			"deep.reseller.test": "edge.example.com", // a chain whose end is not Main's name: its addresses decide
			"cdn.reseller.test":  "x.cdn.test",
		},
	}
	targets, ips := []string{"main.example.com"}, []string{"192.0.2.10"}
	for _, c := range []struct {
		host, state, cname string
		targets, ips       []string
	}{
		{"tv.reseller.test", PointOK, "main.example.com", targets, nil},
		{"TV.Reseller.Test.", PointOK, "main.example.com", targets, ips},
		{"deep.reseller.test", PointOK, "edge.example.com", targets, nil},
		{"a.reseller.test", PointOK, "", nil, ips}, // an A record to Main's address (Main without a name)
		{"lb.reseller.test", PointWrong, "", targets, ips},
		{"cdn.reseller.test", PointWrong, "x.cdn.test", targets, ips},
		{"none.reseller.test", PointMissing, "", targets, ips},
		{"lb.reseller.test", PointUnknown, "", nil, nil},
	} {
		p := CheckPointing(context.Background(), r, c.host, c.targets, c.ips)
		if p.State != c.state || p.CNAME != c.cname || p.IPs == nil {
			t.Errorf("%s: %+v, want %s (CNAME %q)", c.host, p, c.state, c.cname)
		}
	}
}

func TestHostPort(t *testing.T) {
	for in, want := range map[string][2]string{
		"http://TV.example.com":         {"tv.example.com", ""},
		"https://tv.example.com/":       {"tv.example.com", ""},
		"http://tv.example.com:8080":    {"tv.example.com", "8080"},
		"tv.example.com:80":             {"tv.example.com", "80"},
		"http://[2001:db8::1]:8080/x?y": {"2001:db8::1", "8080"},
		"":                              {"", ""},
	} {
		if h, p := HostPort(in); h != want[0] || p != want[1] {
			t.Errorf("%q: %q %q, want %q", in, h, p, want)
		}
	}
}

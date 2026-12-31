package server

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeTargets struct{ names, ips []string }

func (f fakeTargets) MainTargets() ([]string, []string) { return f.names, f.ips }

type fakeResolver struct {
	hosts map[string][]string
	cname map[string]string
	asked int
}

func (f *fakeResolver) LookupHost(_ context.Context, h string) ([]string, error) {
	f.asked++
	if a, ok := f.hosts[h]; ok {
		return a, nil
	}
	return nil, errors.New("no such host")
}

func (f *fakeResolver) LookupCNAME(_ context.Context, h string) (string, error) {
	if c, ok := f.cname[h]; ok {
		return c + ".", nil
	}
	return h + ".", nil
}

// A reseller's domain is a CNAME to Main: the view names Main's names (or
// its address), whether the domain points there, a port Main does not
// answer on, and whether HTTPS comes by itself.
func TestMyDomainView(t *testing.T) {
	res := &fakeResolver{
		hosts: map[string][]string{"tv.example.test": {"192.0.2.10"}, "tv.reseller.test": {"192.0.2.10"}, "lb.reseller.test": {"198.51.100.7"}},
		cname: map[string]string{"tv.reseller.test": "tv.example.test"},
	}
	h := &myDomain{main: fakeTargets{names: []string{"tv.example.test"}, ips: []string{"192.0.2.10"}}, publicURL: "https://panel.example.test",
		resolver: res, cache: map[string]cachedPointing{}}
	ctx := context.Background()

	v := h.view(ctx, "http://TV.Reseller.Test", false)
	if v.Domain != "tv.reseller.test" || v.Check == nil || v.Check.State != "ok" || v.Check.CNAME != "tv.example.test" || !v.HTTPS ||
		strings.Join(v.Targets, " ") != "tv.example.test" || v.Port != "" {
		t.Fatalf("CNAME to Main: %+v %+v", v, v.Check)
	}
	asked := res.asked
	_ = h.view(ctx, "http://tv.reseller.test", false) // from the cache
	if res.asked != asked {
		t.Fatal("the check was not cached")
	}
	if v := h.view(ctx, "http://lb.reseller.test:8080", true); v.Check.State != "wrong" || v.Port != "8080" || !v.Inherited {
		t.Fatalf("pointing at a load balancer: %+v %+v", v, v.Check)
	}
	if v := h.view(ctx, "http://none.reseller.test:80", false); v.Check.State != "missing" || v.Port != "" {
		t.Fatalf("no record: %+v %+v", v, v.Check)
	}
	if v := h.view(ctx, "", true); v.Check != nil || v.Domain != "" || v.Inherited {
		t.Fatalf("no domain: %+v", v)
	}
	if v := h.view(ctx, "http://192.0.2.10", false); v.Check != nil {
		t.Fatalf("an IP address: %+v", v)
	}
	// Main's addresses are not shown while it has a name (it may sit behind
	// a CDN); names the panel's own resolver knows are not looked up
	if v := h.view(ctx, "http://tv.reseller.test", false); len(v.IPs) != 0 {
		t.Fatalf("Main's addresses shown beside its name: %+v", v)
	}
	asked = res.asked
	for _, d := range []string{"http://localhost", "http://postgres:5432", "http://x.localhost"} {
		if v := h.view(ctx, d, false); v.Check != nil {
			t.Fatalf("%s checked: %+v", d, v.Check)
		}
	}
	if res.asked != asked {
		t.Fatal("a local name was looked up")
	}

	// the engine off: the panel's own name; an IP-only panel: an A record, HTTP only
	h = &myDomain{publicURL: "https://panel.example.test", resolver: res, cache: map[string]cachedPointing{}}
	if v := h.view(ctx, "", false); strings.Join(v.Targets, " ") != "panel.example.test" || len(v.IPs) != 0 || !v.HTTPS {
		t.Fatalf("engine off: %+v", v)
	}
	h.publicURL = "http://203.0.113.5"
	if v := h.view(ctx, "", false); len(v.Targets) != 0 || strings.Join(v.IPs, " ") != "203.0.113.5" || v.HTTPS {
		t.Fatalf("IP-only panel: %+v", v)
	}
	// installed with Caddy: it gets the certificates also without a domain
	h.publicURL, h.caddy = "", true
	if v := h.view(ctx, "", false); !v.HTTPS {
		t.Fatalf("no domain, with Caddy: %+v", v)
	}
}

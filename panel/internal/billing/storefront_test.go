package billing

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPayMethods(t *testing.T) {
	o := Offer{Currency: "EUR", Pay11: true, Manual: true, ManualInfo: "IBAN"}
	payMethods(&o, &store.Storefront{})
	if !o.Pay11 || !o.Manual {
		t.Error("no pick: every method of the owner")
	}
	payMethods(&o, &store.Storefront{PayMethods: []string{"11pay"}})
	if !o.Pay11 || o.Manual || o.ManualInfo != "" {
		t.Errorf("11pay only: %+v", o)
	}
	o = Offer{Manual: true}
	payMethods(&o, &store.Storefront{PayMethods: []string{"11pay"}})
	if o.Pay11 || o.Manual {
		t.Error("a method the owner has not set up is not offered")
	}
}

func TestCleanAB(t *testing.T) {
	if cleanAB(nil) != nil {
		t.Error("nothing in, nothing out")
	}
	got := cleanAB(map[string]string{"hero-1": "b", "x": "c", "y": "a"})
	if len(got) != 2 || got["hero-1"] != "b" || got["y"] != "a" {
		t.Errorf("only variants a and b: %v", got)
	}
	big := map[string]string{}
	for _, k := range []string{"a", "b", "c", "d", "e", "f"} {
		big[k] = "a"
	}
	if len(cleanAB(big)) > 4 {
		t.Error("at most four tests")
	}
}

func TestValidPrices(t *testing.T) {
	got, err := ValidPrices(map[string]int{"usd": 1600, "EUR": 900, "GBP": 0}, "EUR")
	if err != nil || len(got) != 1 || got["USD"] != 1600 {
		t.Errorf("the base currency and zero prices are dropped: %v %v", got, err)
	}
	if _, err := ValidPrices(map[string]int{"XXX": 100}, "EUR"); err == nil {
		t.Error("unknown currency")
	}
	if _, err := ValidPrices(map[string]int{"USD": -5}, "EUR"); err == nil {
		t.Error("negative price")
	}
}

func TestValidCoupon(t *testing.T) {
	owner := int64(7)
	for _, c := range []struct {
		name  string
		in    store.Coupon
		owner *int64
		ok    bool
	}{
		{"operator percent", store.Coupon{Code: "save10", Kind: "percent", Value: 10, Scope: "all"}, nil, true},
		{"operator fixed, base currency", store.Coupon{Code: "FIVE", Kind: "fixed", Value: 500, Scope: "shop"}, nil, true},
		{"operator credits", store.Coupon{Code: "PACK", Kind: "percent", Value: 5, Scope: "credits"}, nil, true},
		{"reseller percent", store.Coupon{Code: "HELLO", Kind: "percent", Value: 15, Scope: "shop"}, &owner, true},
		{"reseller fixed needs a currency", store.Coupon{Code: "HELLO", Kind: "fixed", Value: 300, Scope: "shop"}, &owner, false},
		{"reseller fixed", store.Coupon{Code: "HELLO", Kind: "fixed", Value: 300, Scope: "shop", Currency: "usd"}, &owner, true},
		{"reseller cannot discount credits", store.Coupon{Code: "HELLO", Kind: "percent", Value: 5, Scope: "credits"}, &owner, false},
		{"bad code", store.Coupon{Code: "a b", Kind: "percent", Value: 5, Scope: "all"}, nil, false},
		{"over 100 percent", store.Coupon{Code: "TOOMUCH", Kind: "percent", Value: 101, Scope: "all"}, nil, false},
	} {
		in := c.in
		msg := validCoupon(&in, c.owner)
		if (msg == "") != c.ok {
			t.Errorf("%s: %q", c.name, msg)
		}
		if c.ok && c.owner != nil && (in.OwnerID == nil || *in.OwnerID != owner) {
			t.Errorf("%s: the coupon belongs to its seller", c.name)
		}
		if c.ok && in.Kind == "percent" && in.Currency != "" {
			t.Errorf("%s: a percentage has no currency", c.name)
		}
	}
	in := store.Coupon{Code: "x-1_", Kind: "fixed", Value: 100, Scope: "all", Currency: "usd"}
	if msg := validCoupon(&in, nil); msg != "" || in.Code != "X-1_" || in.Currency != "USD" {
		t.Errorf("normalised: %+v %q", in, msg)
	}
}

func TestResellerRole(t *testing.T) {
	for role, want := range map[string]bool{store.RoleReseller: true, "super_reseller": false, "subreseller": false, "admin": false, "owner": false, "": false} {
		if resellerRole(role) != want {
			t.Errorf("%q", role)
		}
	}
}

// An operator's storefront sells through another shop only in mode
// external; every line there renews in the other shop, restream too.
func TestExternalIn(t *testing.T) {
	s, ctx := &Service{}, t.Context()
	f := &store.Storefront{}
	f.Options.OrderVia.External.URL = "https://billing.example.com/cart.php"
	if s.ExternalIn(ctx, f) != nil || s.ExternalIn(ctx, nil) != nil {
		t.Error("addresses without the mode count")
	}
	f.Options.OrderVia.Mode = "external"
	if e := s.ExternalIn(ctx, f); e == nil || e.OrderURL(3) != "https://billing.example.com/cart.php" {
		t.Errorf("external: %+v", e)
	}
	if s.RenewURLFor(ctx, &store.User{Kind: "restream"}) != "" {
		t.Error("no storefront: the line renews here")
	}
}

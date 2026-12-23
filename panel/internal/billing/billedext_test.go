package billing

import (
	"context"
	"errors"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// externalFront is an operator's storefront that sells through WHMCS.
func externalFront() *store.Storefront {
	f := &store.Storefront{ID: 7, Status: "published"}
	f.Options.OrderVia.Mode = "external"
	f.Options.OrderVia.External = store.SFExternal{URL: "https://billing.example.com/cart.php",
		RenewURL: "https://billing.example.com/clientarea.php", PanelTrials: true}
	return f
}

// In a storefront billed by another shop the panel takes no money: every
// renewal (with a package change, with extra connections), every quote,
// every shop order – line packages and restream – is refused on the
// server with ErrBilledExternally, whatever the page shows.
func TestExternalModeTakesNoMoney(t *testing.T) {
	s := &Service{}
	ctx := storefront.With(context.Background(), externalFront())
	line := &store.User{ID: 1, Username: "harbor42", Kind: "line"}
	restream := &store.User{ID: 2, Username: "relay7", Kind: "restream"}
	buyer := &store.Customer{ID: 3, Email: "buyer@example.test"}
	pay := Pay{Method: "manual"}

	for name, call := range map[string]func() error{
		"renew":          func() error { _, err := s.Renew(ctx, line, CheckoutRequest{PackageID: 1}, pay, "", ""); return err },
		"package change": func() error { _, err := s.Renew(ctx, line, CheckoutRequest{PackageID: 2}, pay, "", ""); return err },
		"extras": func() error {
			_, err := s.Renew(ctx, line, CheckoutRequest{PackageID: 1, Extra: 2}, pay, "", "")
			return err
		},
		"restream renew": func() error { _, err := s.Renew(ctx, restream, CheckoutRequest{Months: 1}, pay, "", ""); return err },
		"renew quote":    func() error { _, err := s.Quote(ctx, nil, line, CheckoutRequest{PackageID: 1}); return err },
		"coupon quote": func() error {
			_, err := s.Quote(ctx, buyer, nil, CheckoutRequest{PackageID: 1, Coupon: "SAVE10"})
			return err
		},
		"shop order": func() error {
			_, err := s.ShopOrder(ctx, buyer, CheckoutRequest{Kind: "line", PackageID: 1}, pay, "", "")
			return err
		},
		"mag order": func() error {
			_, err := s.ShopOrder(ctx, buyer, CheckoutRequest{Kind: "mag", PackageID: 1, MAC: "00:1A:79:00:00:01"}, pay, "", "")
			return err
		},
		"restream order": func() error {
			_, err := s.ShopOrder(ctx, buyer, CheckoutRequest{Kind: "restream", PackageID: 1, Months: 1}, pay, "", "")
			return err
		},
		"restream quote": func() error {
			_, err := s.Quote(ctx, buyer, nil, CheckoutRequest{Kind: "restream", PackageID: 1, Months: 1})
			return err
		},
		"restream add-on": func() error {
			_, err := s.Quote(ctx, buyer, nil, CheckoutRequest{Kind: "restream", PackageID: 1, Months: 1, AddonID: 2})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrBilledExternally) {
			t.Errorf("%s: %v, want ErrBilledExternally", name, err)
		}
	}
	for _, u := range []*store.User{line, restream} {
		if s.CanRenewLine(ctx, u) {
			t.Errorf("%s: renews on the panel", u.Kind)
		}
		if !s.LineBilledExternally(ctx, u) {
			t.Errorf("%s: not billed externally", u.Kind)
		}
		if got := s.RenewURLFor(ctx, u); got != "https://billing.example.com/clientarea.php" {
			t.Errorf("%s: renew address %q", u.Kind, got)
		}
	}
	if list, err := s.PackagesForLine(ctx, line); err != nil || len(list) != 0 {
		t.Errorf("packages to renew with: %v %v", list, err)
	}
	if !s.OrderBilledExternally(ctx, &store.Order{Status: "pending"}) {
		t.Error("an open order of the storefront is still paid here")
	}
	// no client area: the shop itself
	f := externalFront()
	f.Options.OrderVia.External.RenewURL = ""
	if got := s.RenewURLFor(storefront.With(context.Background(), f), line); got != "https://billing.example.com/cart.php" {
		t.Errorf("manage address without a client area: %q", got)
	}
}

// A line a billing system made (external_ref, from API v1) is paid there in
// any mode: in a storefront the panel bills, its renewal, package change,
// extras and quote are refused too; the customer gets the shop's address,
// never the external_ref.
func TestExternalRefLineTakesNoMoney(t *testing.T) {
	s := &Service{}
	f := externalFront()
	f.Options.OrderVia.Mode = "" // the panel bills this storefront
	ctx := storefront.With(context.Background(), f)
	u := &store.User{ID: 1, Username: "harbor42", Kind: "line", ExternalRef: "whmcs-1234"}
	pay := Pay{Method: "manual"}
	for name, call := range map[string]func() error{
		"renew":          func() error { _, err := s.Renew(ctx, u, CheckoutRequest{PackageID: 1}, pay, "", ""); return err },
		"package change": func() error { _, err := s.Renew(ctx, u, CheckoutRequest{PackageID: 2}, pay, "", ""); return err },
		"extras": func() error {
			_, err := s.Renew(ctx, u, CheckoutRequest{PackageID: 1, Extra: 1}, pay, "", "")
			return err
		},
		"quote": func() error {
			_, err := s.Quote(ctx, nil, u, CheckoutRequest{PackageID: 1, Coupon: "SAVE10"})
			return err
		},
	} {
		if err := call(); !errors.Is(err, ErrBilledExternally) {
			t.Errorf("%s: %v, want ErrBilledExternally", name, err)
		}
	}
	if s.CanRenewLine(ctx, u) || !s.LineBilledExternally(ctx, u) {
		t.Error("the line renews on the panel")
	}
	if got := s.RenewURLFor(ctx, u); got != "https://billing.example.com/clientarea.php" {
		t.Errorf("manage address: %q", got)
	}
	// the panel's own lines of the storefront are not touched
	own := &store.User{ID: 2, Username: "quay9", Kind: "line"}
	if s.LineBilledExternally(ctx, own) || s.RenewURLFor(ctx, own) != "" || s.OrderBilledExternally(ctx, &store.Order{Status: "pending"}) {
		t.Error("a panel-billed line counts as billed externally")
	}
}

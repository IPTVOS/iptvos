package site

import (
	"context"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// kindsBilling is a shop with the given packages on sale.
type kindsBilling struct {
	pkgs []store.Package
	opt  store.ShopOptions
}

func (k kindsBilling) OfferIn(context.Context, *store.Storefront) billing.Offer {
	return billing.Offer{ShopEnabled: true, Currency: "EUR"}
}
func (k kindsBilling) PackagesIn(context.Context, *store.Storefront) ([]store.Package, error) {
	return k.pkgs, nil
}
func (k kindsBilling) TrialPackages(context.Context, *store.Storefront) []*store.Package { return nil }
func (k kindsBilling) ShopOptionsIn(context.Context, *store.Storefront) store.ShopOptions {
	return k.opt
}
func (k kindsBilling) TrialURLIn(context.Context, *store.Storefront) string { return "" }

// A shop whose packages are all for one kind of line shows only the devices
// of that kind; the shop's own switches stay in force.
func TestOfferFollowsWhatThePackagesAreFor(t *testing.T) {
	pkgs := func(kinds ...string) (out []store.Package) {
		for i, k := range kinds {
			out = append(out, store.Package{ID: i + 1, LineKinds: k})
		}
		return out
	}
	for name, c := range map[string]struct {
		pkgs         []store.Package
		opt          store.ShopOptions
		noMAG, noApp bool
	}{
		"nothing on sale":           {nil, store.ShopOptions{}, false, false},
		"a package for both":        {pkgs("line", "all"), store.ShopOptions{}, false, false},
		"one for each":              {pkgs("line", "mag"), store.ShopOptions{}, false, false},
		"for lines only":            {pkgs("line", "line"), store.ShopOptions{}, true, false},
		"for MAG lines only":        {pkgs("mag"), store.ShopOptions{}, false, true},
		"before the field (empty)":  {pkgs(""), store.ShopOptions{}, false, false},
		"the shop sells no boxes":   {pkgs("all"), store.ShopOptions{NoMAG: true}, true, false},
		"the shop sells boxes only": {pkgs("all"), store.ShopOptions{NoApp: true}, false, true},
	} {
		s := &storeSource{bill: kindsBilling{c.pkgs, c.opt}}
		if o := s.offer(context.Background(), &store.Storefront{Currency: "EUR"}); o.NoMAG != c.noMAG || o.NoApp != c.noApp {
			t.Errorf("%s: no MAG %v, no apps %v; want %v, %v", name, o.NoMAG, o.NoApp, c.noMAG, c.noApp)
		}
	}
}

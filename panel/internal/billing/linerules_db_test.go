package billing

import (
	"errors"
	"slices"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// TestSoldLinesTakePackageRules: a line bought in the shop, a free trial and
// a renewal with another package take the package's access rules; a renewal
// with the line's own package changes nothing; a package for the other kind
// of line is not offered.
func TestSoldLinesTakePackageRules(t *testing.T) {
	e := newSales(t)
	rules := func(id int, countries string, lock bool, kinds string) {
		e.exec(`UPDATE packages SET allowed_countries = $2::text[], isp_lock = $3, line_kinds = $4 WHERE id = $1`, id, countries, lock, kinds)
	}
	want := func(what string, u *store.User, countries []string, lock bool) {
		t.Helper()
		if !slices.Equal(u.AllowedCountries, countries) || u.ISPLock != lock || len(u.PackageRules) != len(store.RuleKeys) {
			t.Errorf("%s: countries %v, lock %v, from the package %v; want %v, %v, all", what, u.AllowedCountries, u.ISPLock, u.PackageRules, countries, lock)
		}
	}
	home := e.pkg("Home", 30, 1, 1000, 0)
	world := e.pkg("World", 30, 1, 2000, 0)
	rules(home, "{DE,AT}", true, "line")
	rules(world, "{}", false, "all")

	// bought in the shop
	o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: home}, Pay{Method: "manual"}, "", "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	bought := e.confirm(o)
	want("bought", e.user(*bought.UserID), []string{"DE", "AT"}, true)
	// the package's defaults change; a renewal with it leaves the line alone
	rules(home, "{DE}", true, "line")
	e.confirm(e.renew(e.user(*bought.UserID), CheckoutRequest{PackageID: home}))
	want("renewed with its package", e.user(*bought.UserID), []string{"DE", "AT"}, true)
	// a renewal with another package takes that one's
	e.confirm(e.renew(e.user(*bought.UserID), CheckoutRequest{PackageID: world}))
	want("renewed with another package", e.user(*bought.UserID), []string{}, false)

	// a package for lines only sells no MAG box
	if _, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "mag", MAC: "00:1A:79:10:20:30", PackageID: home}, Pay{Method: "manual"}, "", "198.51.100.9"); !errors.Is(err, ErrLineKind) {
		t.Errorf("a MAG box with a package for lines: %v", err)
	}

	// a renewal with another package: it has to be for the line's kind; the line's own always renews it
	boxes := e.pkg("Boxes", 30, 1, 1000, 0)
	rules(boxes, "{}", false, "mag")
	line := e.user(*bought.UserID) // in World by now
	if _, err := e.s.Renew(e.ctx, line, CheckoutRequest{PackageID: boxes}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9"); !errors.Is(err, ErrLineKind) {
		t.Errorf("a line renewed with a package for MAG lines: %v", err)
	}
	rules(world, "{}", false, "mag")
	e.confirm(e.renew(line, CheckoutRequest{PackageID: world}))
	rules(world, "{}", false, "all")

	// the free trial
	trial := e.pkg("Test", 1, 1, 0, 0)
	e.exec(`UPDATE packages SET is_trial = true, allowed_countries = '{FR}', isp_lock = true, line_kinds = 'line' WHERE id = $1`, trial)
	f := externalFront()
	f.TrialPackageIDs = []int{trial}
	ctx := storefront.With(e.ctx, f)
	if _, err := e.s.Trial(ctx, e.c, "mag", "00:1A:79:10:20:31", "198.51.100.61", 0); !errors.Is(err, ErrLineKind) {
		t.Errorf("a MAG trial with a package for lines: %v", err)
	}
	u, err := e.s.Trial(ctx, e.c, "line", "", "198.51.100.61", 0)
	if err != nil {
		t.Fatal(err)
	}
	want("trial", e.user(u.ID), []string{"FR"}, true)
}

// TestBoxesBuyNoExtraConnections: a MAG line is one box with one connection,
// so the shop sells it none on top, neither new nor at a renewal.
func TestBoxesBuyNoExtraConnections(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Extra", 30, 1, 1000, 0)
	e.exec(`UPDATE packages SET extra_conn_cents = 300, extra_conn_max = 3 WHERE id = $1`, pkg)
	order := func(req CheckoutRequest) (*store.Order, error) {
		req.PackageID = pkg
		return e.s.ShopOrder(e.ctx, e.c, req, Pay{Method: "manual"}, "", "198.51.100.9")
	}
	var input *InputError
	if _, err := order(CheckoutRequest{Kind: "mag", MAC: "00:1A:79:10:20:31", Extra: 1}); !errors.As(err, &input) {
		t.Errorf("a new box with an extra connection: %v", err)
	}
	o, err := order(CheckoutRequest{Kind: "mag", MAC: "00:1A:79:10:20:31"})
	if err != nil {
		t.Fatal(err)
	}
	box := e.user(*e.confirm(o).UserID)
	if _, err := e.s.Renew(e.ctx, box, CheckoutRequest{PackageID: pkg, Extra: 1}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9"); !errors.As(err, &input) {
		t.Errorf("a box renewed with an extra connection: %v", err)
	}
	if o, err = order(CheckoutRequest{Kind: "line", Extra: 2}); err != nil || o.ExtraConnections != 2 {
		t.Errorf("a line with two extra connections: %+v, %v", o, err)
	}
}

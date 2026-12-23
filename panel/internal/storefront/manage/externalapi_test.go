package manage

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The Reseller API's external-shop addresses: only the account's own
// storefronts, the editor's checks, the operator's switch for resellers.
func TestExternalShopAPI(t *testing.T) {
	s, st, ctx := fillService(t)
	s.bill = billing.New(st, nil, nil, nil, s.b, s.log, nil, "")
	run := strconv.FormatInt(time.Now().UnixNano(), 36) // packages and accounts stay in the database
	name, days := "Monthly "+run, 30
	pkg, err := st.SavePackage(ctx, 0, store.PackageInput{Name: &name, DurationDays: &days})
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(pkg.ID)
	mk := func(slug string, owner *int64, template bool) *store.Storefront {
		t.Helper()
		f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: slug, Name: slug, ThemeID: "clean", Landing: "ssr", DefaultLang: "en",
			Langs: []string{"en"}, Currency: "EUR", OwnerID: owner, IsTemplate: template})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	acct := func(name string) *store.Admin {
		t.Helper()
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + run, Email: name + run + "@example.com",
			PasswordHash: "x", Role: store.RoleReseller, Lang: "en"})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	shop, other := acct("shop"), acct("other")
	ops := mk("operator-shop", nil, false)
	mk("operator-template", nil, true)
	mine := mk("reseller-shop", &shop.ID, false)
	theirs := mk("other-shop", &other.ID, false)
	reseller := &adminauth.Principal{Admin: shop, Role: shop.Role, KeyID: 1}

	ids := func(p *adminauth.Principal) []int64 {
		t.Helper()
		list, err := s.ExternalShops(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, f := range list {
			out = append(out, f.ID)
		}
		return out
	}
	if got := ids(owner); len(got) != 1 || got[0] != ops.ID {
		t.Fatalf("the team's storefronts %v, want only %d (no template, no reseller's)", got, ops.ID)
	}
	if got := ids(reseller); len(got) != 1 || got[0] != mine.ID {
		t.Fatalf("the reseller's storefronts %v, want %d", got, mine.ID)
	}

	on, off := true, false
	if _, _, err := s.SetExternalShop(ctx, reseller, theirs.ID, &on, store.SFExternal{URL: "https://billing.example.com/cart.php"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("another account's storefront: %v", err)
	}
	if _, _, err := s.SetExternalShop(ctx, reseller, ops.ID, &on, store.SFExternal{URL: "https://billing.example.com/cart.php"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("the operator's storefront: %v", err)
	}
	for _, c := range []struct {
		on *bool
		e  store.SFExternal
	}{
		{&on, store.SFExternal{URL: "http://billing.example.com/cart.php"}},
		{&on, store.SFExternal{Packages: map[string]string{"999999": "https://billing.example.com/cart.php?pid=1"}}},
		{&on, store.SFExternal{}},
	} {
		if _, bad, err := s.SetExternalShop(ctx, reseller, mine.ID, c.on, c.e); err != nil || bad == "" {
			t.Errorf("%+v: accepted (%v)", c.e, err)
		}
	}

	// the operator has switched selling elsewhere off for resellers
	if err := st.SetSetting(ctx, store.ExternalShopSetting, "0"); err != nil {
		t.Fatal(err)
	}
	if _, bad, _ := s.SetExternalShop(ctx, reseller, mine.ID, &on, store.SFExternal{URL: "https://billing.example.com/cart.php"}); bad == "" {
		t.Fatal("a reseller storefront started selling elsewhere while it is switched off")
	}
	if err := st.SetSetting(ctx, store.ExternalShopSetting, "1"); err != nil {
		t.Fatal(err)
	}

	order := "https://billing.example.com/cart.php?a=add&pid=7"
	f, bad, err := s.SetExternalShop(ctx, reseller, mine.ID, &on, store.SFExternal{Packages: map[string]string{pid: order}, RenewURL: "https://billing.example.com/clientarea.php"})
	if err != nil || bad != "" {
		t.Fatalf("set: %v %s", err, bad)
	}
	if got, _ := st.StorefrontByID(ctx, f.ID); got.Options.OrderVia.Mode != "external" || got.Options.OrderVia.External.Packages[pid] != order ||
		got.Options.OrderVia.External.RenewURL != "https://billing.example.com/clientarea.php" {
		t.Fatalf("saved %+v", got.Options.OrderVia)
	}
	if x := f.Options.OrderVia.External; x.PanelLogin != store.PanelLoginReadonly {
		t.Errorf("panel_login defaults to readonly: %q", x.PanelLogin)
	}
	// the other shop bills everything: no client area, or a customer login other than readonly | off, is refused
	if _, bad, _ := s.SetExternalShop(ctx, reseller, mine.ID, nil, store.SFExternal{URL: "https://billing.example.com/store"}); bad == "" {
		t.Error("external without the client area was accepted")
	}
	if _, bad, _ := s.SetExternalShop(ctx, reseller, mine.ID, nil, store.SFExternal{URL: "https://billing.example.com/store",
		RenewURL: "https://billing.example.com/clientarea.php", PanelLogin: "full"}); bad == "" {
		t.Error("panel_login full was accepted")
	}
	// nil keeps the mode, the addresses are replaced; false goes back to the checkout
	if f, _, _ = s.SetExternalShop(ctx, reseller, mine.ID, nil, store.SFExternal{URL: "https://billing.example.com/store",
		RenewURL: "https://billing.example.com/clientarea.php", PanelLogin: store.PanelLoginOff}); f.Options.OrderVia.Mode != "external" ||
		len(f.Options.OrderVia.External.Packages) != 0 || f.Options.OrderVia.External.URL != "https://billing.example.com/store" || !f.Options.OrderVia.External.LoginOff() {
		t.Fatalf("replaced %+v", f.Options.OrderVia)
	}
	if f, _, _ = s.SetExternalShop(ctx, reseller, mine.ID, &off, store.SFExternal{URL: "https://billing.example.com/store"}); f.Options.OrderVia.Mode != "" {
		t.Fatalf("off: mode %q", f.Options.OrderVia.Mode)
	}
}

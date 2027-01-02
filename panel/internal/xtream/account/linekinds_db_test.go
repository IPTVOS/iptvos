package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestShopKnowsWhatAPackageIsFor: a plan of a package for one kind of line
// says so (the checkout offers no choice of device then), and a line is
// offered another package for its renewal only if that package is for its
// kind – its own always.
func TestShopKnowsWhatAPackageIsFor(t *testing.T) {
	p := newSelfPanel(t)
	p.h.bill = billing.New(p.h.st, p.c, nil, p.h.set, p.h.b, p.h.log, nil, "")
	ctx := context.Background()
	pool := p.h.st.Pool()
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET manual_enabled = true, shop_enabled = true, renew_enabled = true, currency = 'EUR', price_round = '' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	pkg := func(name, kinds string) (id int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, enabled, in_shop, price_cents, line_kinds)
			VALUES ($1, 30, 1, true, true, 1000, $2) RETURNING id`, name, kinds).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM packages WHERE id = $1`, id) })
		return id
	}
	any, apps, boxes := pkg("lk-any", "all"), pkg("lk-apps", "line"), pkg("lk-boxes", "mag")

	r := httptest.NewRequest(http.MethodGet, "/api/shop", nil)
	kinds := map[int]string{}
	for _, c := range p.h.shopCategories(r, true, false) {
		for _, pl := range c.Plans {
			kinds[pl.ID] = pl.LineKinds
		}
	}
	if kinds[any] != "" || kinds[apps] != "line" || kinds[boxes] != "mag" {
		t.Errorf("what the plans are for: %q %q %q", kinds[any], kinds[apps], kinds[boxes])
	}

	exp := time.Now().Add(72 * time.Hour)
	offered := func(name, kind string, mac []string, own int) map[int]bool {
		t.Helper()
		u, err := p.h.st.CreateUser(ctx, store.NewUser{Username: name, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1,
			Kind: kind, MACs: mac, PackageID: &own, ExpDate: &exp}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID) })
		out := map[int]bool{}
		for _, v := range p.h.linePackages(r, u) {
			out[v.ID] = true
		}
		return out
	}
	if got := offered("lk-line", "line", nil, apps); !got[any] || !got[apps] || got[boxes] {
		t.Errorf("a line is offered %v", got)
	}
	if got := offered("lk-box", "mag", []string{"00:1A:79:1C:00:01"}, boxes); !got[any] || got[apps] || !got[boxes] {
		t.Errorf("a MAG line is offered %v", got)
	}
	// a MAG line in a package that is for lines by now still renews with it
	if got := offered("lk-oldbox", "mag", []string{"00:1A:79:1C:00:02"}, apps); !got[any] || !got[apps] || !got[boxes] {
		t.Errorf("a MAG line in a package for lines is offered %v", got)
	}
}

package billing

import (
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// resellerFront is a published storefront of a new reseller with credits
// (tenths), and the context of a visitor there.
func (e *sales) resellerFront(credits int) (*store.Storefront, int64) {
	e.t.Helper()
	seller := e.reseller()
	e.exec(`UPDATE admins SET credits = $2 WHERE id = $1`, seller, credits)
	if err := e.s.st.SaveSellerBillingConfig(e.ctx, seller, &store.BillingConfig{Currency: "EUR", ManualEnabled: true, SellerShop: true}); err != nil {
		e.t.Fatal(err)
	}
	f, err := e.s.st.CreateStorefront(e.ctx, &store.Storefront{Slug: "la" + randomString(8, userChars), Name: "Add-on shop", OwnerID: &seller, ThemeID: "clean",
		DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		e.t.Fatal(err)
	}
	f.Status = "published"
	return f, seller
}

func (e *sales) credits(id int64) int {
	e.t.Helper()
	return e.num(`SELECT credits FROM admins WHERE id = $1`, id)
}

// TestLineAddonPaidInTheOtherOrder: an add-on ordered, the line renewed, the
// add-on ordered again to the new end, and both paid: whichever is paid
// first, the days the line gets twice are not kept without a word.
func TestLineAddonPaidInTheOtherOrder(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900)
	for _, c := range []struct {
		name                  string
		firstFirst            bool
		noteFirst, noteSecond string
	}{
		{"the older one first", true, "", "line_addon_overlap:300"},
		{"the newer one first", false, "line_addon_twice:300", ""},
	} {
		u := e.bline("oo"+randomString(6, userChars), pkg, shortly(9))
		first := e.buy(u, sports) // 10 days: 300
		e.confirm(e.renew(u, CheckoutRequest{PackageID: pkg}))
		second := e.buy(u, sports) // to the new end, from now: the first is not paid
		days := second.LineAddons[0].Days
		if second.AmountCents != days*30 {
			t.Fatalf("%s: %+v", c.name, second)
		}
		var a, b *store.Order
		if c.firstFirst {
			a = e.confirm(first)
			b = e.confirm(second)
		} else {
			b = e.confirm(second)
			a = e.confirm(first)
		}
		if a.DeliveryNote != c.noteFirst || b.DeliveryNote != c.noteSecond || e.ends(u, sports) != "line" {
			t.Errorf("%s: notes %q and %q, ends %s", c.name, a.DeliveryNote, b.DeliveryNote, e.ends(u, sports))
		}
	}
}

// TestLineAddonOtherPackage: a renewal with a package an add-on is not for
// ends it at once, and the summary says so, not the line's old end.
func TestLineAddonOtherPackage(t *testing.T) {
	e := newSales(t)
	pkg, other := e.pkg("Base", 30, 1, 1000, 0), e.pkg("Other", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900, pkg)
	u := e.bline("unfit", pkg, shortly(9))
	e.give(u, sports)
	q, err := e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: other})
	if err != nil || len(q.LineAddons) != 1 {
		t.Fatalf("%+v %v", q, err)
	}
	row := q.LineAddons[0]
	e.confirm(e.renew(u, CheckoutRequest{PackageID: other}))
	if got := e.ends(u, sports); got == "none" && row.Ends != nil || got != "none" && row.Ends == nil {
		t.Errorf("the summary said it ends %v; after payment: %s", row.Ends, got)
	}
}

// TestLineAddonResellerShop: in a reseller's storefront the customer pays the
// reseller and the reseller its credits for the days sold; it sells what it
// may and has the credits for, never under the minimum, and a balance that
// covers the line but not its add-ons still renews the line.
func TestLineAddonResellerShop(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	e.exec(`UPDATE packages SET credits = 50 WHERE id = $1`, pkg) // 5 credits
	sports, kids, off := e.addon("Sports", 900), e.addon("Kids", 300), e.addon("Off", 300)
	e.exec(`UPDATE packages SET min_prices = '{"EUR": 700}' WHERE id = $1`, sports)
	e.exec(`UPDATE packages SET enabled = false WHERE id = $1`, off)
	f, seller := e.resellerFront(1000)
	f.Periods.LineAddons = map[string]map[string]int{strconv.Itoa(sports): {"EUR": 600}, strconv.Itoa(off): {"EUR": 600}}
	ctx := storefront.With(e.ctx, f)
	u := e.bline("rsline", pkg, shortly(9))
	e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
	u = e.user(u.ID)
	v, err := e.s.LineAddons(ctx, u)
	if err != nil || len(v.Offers) != 2 || v.Offers[1].ID != sports || v.Offers[1].MonthCents != 700 || v.Offers[1].Cents != 234 { // 700 × 10 / 30
		t.Fatalf("offers %+v %v", v, err)
	}
	pay := Pay{Method: "manual"}
	if _, err := e.s.OrderLineAddons(ctx, u, []int{off}, pay, "", ""); !errors.Is(err, ErrNotOffered) {
		t.Errorf("one that is switched off: %v", err)
	}
	o, err := e.s.OrderLineAddons(ctx, u, []int{sports}, pay, "", "")
	if err != nil || o.SellerID == nil || *o.SellerID != seller || o.Credits != 10 || o.AmountCents != 234 {
		t.Fatalf("order %+v %v", o, err)
	}
	// the operator does not confirm a reseller's order
	if _, err := e.s.ConfirmManual(e.ctx, o.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("confirmed by another seller: %v", err)
	}
	if done := e.confirm(o); done.DeliveryNote != "" || e.credits(seller) != 990 {
		t.Errorf("delivered %+v, %d left", done, e.credits(seller))
	}
	// the renewal: 5 credits for the line, 3 for Sports
	r, err := e.s.Renew(ctx, e.user(u.ID), CheckoutRequest{PackageID: pkg}, pay, "", "")
	if err != nil || r.Credits != 80 || r.AmountCents != 1700 {
		t.Fatalf("renewal %+v %v", r, err)
	}
	if done := e.confirm(r); done.DeliveryNote != "" || done.Credits != 80 || e.credits(seller) != 910 || e.ends(u, sports) != "line" {
		t.Errorf("renewed %+v, %d left, ends %s", done, e.credits(seller), e.ends(u, sports))
	}
	// credits for the line only: it is renewed without, and the summary says so
	e.exec(`UPDATE admins SET credits = 60 WHERE id = $1`, seller)
	q, err := e.s.Quote(ctx, nil, e.user(u.ID), CheckoutRequest{PackageID: pkg})
	if err != nil || q.Total != 1000 || len(q.LineAddons) != 1 || q.LineAddons[0].Sold || q.LineAddons[0].Ends == nil {
		t.Errorf("with credits for the line only: %+v %v", q, err)
	}
	// it may not sell Sports any more
	e.exec(`UPDATE admins SET credits = 1000, rights_override = jsonb_build_object('packages', jsonb_build_array($2::int, $3::int)) WHERE id = $1`, seller, pkg, kids)
	v, _ = e.s.LineAddons(ctx, e.user(u.ID))
	if len(v.Offers) != 1 || v.Offers[0].ID != kids || len(v.Has) != 1 {
		t.Errorf("without the right for Sports: %+v", v)
	}
	if q, err := e.s.Quote(ctx, nil, e.user(u.ID), CheckoutRequest{PackageID: pkg}); err != nil || q.Total != 1000 || q.LineAddons[0].Sold {
		t.Errorf("the renewal without the right for Sports: %+v %v", q, err)
	}
	// another reseller's storefront does not sell to this line
	g, _ := e.resellerFront(1000)
	if v, err := e.s.LineAddons(storefront.With(e.ctx, g), e.user(u.ID)); err != nil || len(v.Offers) != 0 {
		t.Errorf("offers of another reseller's storefront: %+v %v", v.Offers, err)
	}
}

// TestLineAddonStaleChoice: the page names the add-ons of its last summary.
// One the chosen package is not for, or that is no longer sold, is priced as
// ending; the order refuses it, so that nobody pays for less than was shown.
func TestLineAddonStaleChoice(t *testing.T) {
	e := newSales(t)
	pkg, other := e.pkg("Base", 30, 1, 1000, 0), e.pkg("Other", 30, 1, 1000, 0)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 300, pkg)
	u := e.bline("stale", pkg, shortly(9))
	e.give(u, sports, kids)
	req := CheckoutRequest{PackageID: other, LineAddons: &[]int{kids}}
	q, err := e.s.Quote(e.ctx, nil, u, req)
	if err != nil || q.Total != 1000 || len(q.LineAddons) != 2 {
		t.Fatalf("the summary: %+v %v", q, err)
	}
	if _, err := e.s.Renew(e.ctx, u, req, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrNotOffered) {
		t.Errorf("the order: %v", err)
	}
	req.LineAddons = &[]int{999999}
	if _, err := e.s.Quote(e.ctx, nil, u, req); !errors.Is(err, ErrNotOffered) {
		t.Errorf("one the line does not have: %v", err)
	}
}

// TestLineAddonShopParallel: payments for a line's add-ons, its renewals and
// the team's changes at the same moment: every order is delivered once, an
// order confirmed twice charges once, the reseller's balance equals its
// ledger and every order says what it cost.
func TestLineAddonShopParallel(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	e.exec(`UPDATE packages SET credits = 50 WHERE id = $1`, pkg)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 300)
	f, seller := e.resellerFront(100000)
	ctx := storefront.With(e.ctx, f)
	pay := Pay{Method: "manual"}
	var orders []*store.Order
	var lines []*store.User
	for i := 0; i < 8; i++ {
		u := e.bline("sp"+randomString(6, userChars), pkg, shortly(9))
		e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
		u = e.user(u.ID)
		lines = append(lines, u)
		e.give(u, kids)
		for range 2 {
			a, err := e.s.OrderLineAddons(ctx, u, []int{sports}, pay, "", "")
			if err != nil {
				t.Fatal(err)
			}
			r, err := e.s.Renew(ctx, u, CheckoutRequest{PackageID: pkg}, pay, "", "")
			if err != nil {
				t.Fatal(err)
			}
			orders = append(orders, a, r)
		}
	}
	var wg sync.WaitGroup
	for _, o := range orders {
		for range 2 { // two workers: a notice of the payment server and the check
			wg.Go(func() {
				if err := e.s.fulfil(e.ctx, o); err != nil {
					t.Error(err)
				}
			})
		}
	}
	for i, u := range lines {
		if i%2 == 0 {
			wg.Go(func() {
				if _, err := e.s.st.RemoveLineAddon(e.ctx, u.ID, kids, 0, nil); err != nil && !errors.Is(err, store.ErrNotFound) {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	cost := 0
	for _, o := range orders {
		done, _ := e.s.st.OrderByID(e.ctx, o.ID)
		if done.Status != "paid" {
			t.Errorf("order %+v", done)
		}
		cost += int(done.Credits)
	}
	spent := e.num(`SELECT COALESCE(-sum(delta), 0)::int FROM credit_log WHERE account_id = $1`, seller)
	if spent != cost || e.credits(seller) != 100000-spent {
		t.Errorf("the orders cost %d, the ledger says %d, the balance %d", cost, spent, e.credits(seller))
	}
	for i, u := range lines {
		// each line: both renewals paid, Sports delivered once (the day it was bought to, or the line's end)
		got := e.num(`SELECT count(*)::int FROM credit_log WHERE line_id = $1 AND account_id IS NOT NULL AND reason = 'line_addon' AND note LIKE 'Sports%'`, u.ID)
		if got != 1 || e.ends(u, sports) == "none" {
			t.Errorf("line %d: Sports charged %d times, ends %s", i, got, e.ends(u, sports))
		}
		if left := time.Until(*e.user(u.ID).ExpDate); left < 66*24*time.Hour {
			t.Errorf("line %d runs %s", i, left)
		}
	}
}

// TestLineAddonCurrency: a storefront in another currency sells at the price
// set for it, else the converted one, and the order is in that currency.
func TestLineAddonCurrency(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 100)
	e.exec(`UPDATE packages SET prices = '{"USD": 1100}' WHERE id = $1`, sports)
	e.exec(`UPDATE billing_config SET fx = '{"USD": 1.1}' WHERE id = 1`)
	t.Cleanup(func() { e.exec(`UPDATE billing_config SET fx = '{}' WHERE id = 1`) })
	ctx := storefront.With(e.ctx, &store.Storefront{Currency: "USD", Status: "published"})
	u := e.bline("usd", pkg, shortly(9))
	q, err := e.s.QuoteLineAddons(ctx, u, []int{sports, kids}, false)
	if err != nil || q.Currency != "USD" || q.Total != 367+37 { // 1100 × 10 / 30; 110 × 10 / 30
		t.Errorf("%+v %v", q, err)
	}
}

// TestLineAddonEverywhere: an order of add-ons counts in the storefront's
// funnel,
// and a deleted add-on leaves no price behind in a storefront.
func TestLineAddonEverywhere(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900)
	f, seller := e.resellerFront(1000)
	ctx := storefront.With(e.ctx, f)
	u := e.bline("funnel", pkg, shortly(9))
	e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
	o, err := e.s.OrderLineAddons(ctx, e.user(u.ID), []int{sports}, Pay{Method: "manual"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	e.confirm(o)
	if c, err := e.s.st.StorefrontFunnel(e.ctx, f.ID, "sf:"+f.Slug, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), false); err != nil || c.Orders != 1 || c.Paid != 1 {
		t.Errorf("funnel %+v %v", c, err)
	}
	e.exec(`UPDATE storefronts SET periods = jsonb_build_object('line_addons', jsonb_build_object($2::text, '{"EUR": 800}'::jsonb, '1', '{"EUR": 500}'::jsonb)) WHERE id = $1`, f.ID, strconv.Itoa(sports))
	if _, err := e.s.st.RemoveLineAddon(e.ctx, u.ID, sports, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.s.st.DeleteAddon(e.ctx, sports); err != nil {
		t.Fatal(err)
	}
	if n := e.num(`SELECT count(*) FROM storefronts s, jsonb_object_keys(s.periods -> 'line_addons') k WHERE s.id = $1`, f.ID); n != 1 {
		t.Errorf("%d add-on prices left, want the other one's", n)
	}
}

// TestLineAddonLineStates: which lines can order, what the last hours cost,
// and what an order does whose line or whose state changed before the payment.
func TestLineAddonLineStates(t *testing.T) {
	e := newSales(t)
	pkg, other := e.pkg("Base", 30, 1, 1000, 0), e.pkg("Other", 30, 1, 1000, 0)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 300, pkg)
	pay := Pay{Method: "manual"}
	for name, set := range map[string]string{
		"expired":      `exp_date = now() - interval '1 minute'`,
		"a test line":  `is_trial = true`,
		"without end":  `exp_date = NULL`,
		"switched off": `status = 'disabled'`,
		"no package":   `package_id = NULL`,
	} {
		u := e.bline("st"+randomString(6, userChars), pkg, shortly(9))
		e.exec(`UPDATE users SET `+set+` WHERE id = $1`, u.ID)
		if o, err := e.s.OrderLineAddons(e.ctx, e.user(u.ID), []int{sports}, pay, "", ""); err == nil {
			t.Errorf("%s: ordered %+v", name, o)
		}
	}
	// ends today: one day
	soon := time.Now().Add(time.Hour)
	u := e.bline("today", pkg, &soon)
	if o := e.confirm(e.buy(u, sports)); o.AmountCents != 30 || o.DeliveryNote != "" || e.ends(u, sports) != "line" {
		t.Errorf("one hour left: %+v", o)
	}
	// another package before the payment: the one that still fits is delivered
	u = e.bline("moved", pkg, shortly(9))
	o := e.buy(u, sports, kids)
	e.exec(`UPDATE users SET package_id = $2 WHERE id = $1`, u.ID, other)
	if o = e.confirm(o); o.DeliveryNote != "line_addon_gone:100" || e.ends(u, sports) != "line" || e.ends(u, kids) != "none" {
		t.Errorf("another package meanwhile: note %q, Sports %s, Kids %s", o.DeliveryNote, e.ends(u, sports), e.ends(u, kids))
	}
	// cancelled, and the money came all the same: the seller confirms it once
	u = e.bline("cancelled", pkg, shortly(9))
	o = e.buy(u, sports)
	if err := e.s.CancelManual(e.ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if e.ends(u, sports) != "none" {
		t.Error("a cancelled order was delivered")
	}
	if o = e.confirm(o); o.Status != "paid" || o.DeliveryNote != "" || e.ends(u, sports) != "line" {
		t.Errorf("confirmed after it was cancelled: %+v", o)
	}
	// the line is gone: nothing is delivered and the order does not say so
	u = e.bline("deleted", pkg, shortly(9))
	o = e.buy(u, sports)
	if _, err := e.s.st.DeleteUser(e.ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := e.s.ConfirmManual(e.ctx, o.ID); err == nil && got.LineAddons[0].Delivered {
		t.Errorf("delivered to a deleted line: %+v", got)
	}
}

package billing

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// addon makes an add-on with a bouquet of its own: cents a month in the
// shop (0: not sold there), for the packages fits (none: every package).
func (e *sales) addon(name string, cents int, fits ...int) int {
	e.t.Helper()
	b := e.num(`INSERT INTO bouquets (name) VALUES ($1) ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`, "b-"+name)
	if fits == nil {
		fits = []int{}
	}
	id := e.num(`INSERT INTO packages (name, duration_days, max_connections, enabled, price_cents, credits, is_addon, fits_package_ids)
		VALUES ($1, 30, 1, true, $2, 30, true, $3) RETURNING id`, name, cents, fits)
	e.exec(`INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, id, b)
	return id
}

// bline is a line of the customer with a bouquet of its own (one without
// has every channel and takes no add-on) that ends at exp.
func (e *sales) bline(name string, pkg int, exp *time.Time) *store.User {
	e.t.Helper()
	u := e.line(name, pkg, 1, exp)
	b := e.num(`INSERT INTO bouquets (name) VALUES ('b-own') ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`)
	e.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, b)
	return u
}

// give puts add-ons on a line as the team does (nothing is charged).
func (e *sales) give(u *store.User, ids ...int) {
	e.t.Helper()
	pay := &store.AddonPayer{Prices: map[int]credit.Amount{}}
	for _, id := range ids {
		pay.Prices[id] = 0
	}
	if _, err := e.s.st.AddLineAddons(e.ctx, u.ID, ids, pay); err != nil {
		e.t.Fatal(err)
	}
}

// ends is when add-on id of a line ends: "line" with the line, "none" when
// the line does not have it, else the days from now (rounded).
func (e *sales) ends(u *store.User, id int) string {
	e.t.Helper()
	list, err := e.s.st.ShopLineAddons(e.ctx, u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, a := range list {
		if a.ID == id {
			if a.EndsAt == nil {
				return "line"
			}
			return itoaDays(time.Until(*a.EndsAt))
		}
	}
	return "none"
}

func itoaDays(d time.Duration) string {
	return time.Duration(d.Round(24 * time.Hour)).String()
}

func days(n int) string { return itoaDays(time.Duration(n) * 24 * time.Hour) }

func (e *sales) buy(u *store.User, ids ...int) *store.Order {
	e.t.Helper()
	o, err := e.s.OrderLineAddons(e.ctx, e.user(u.ID), ids, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

// shortly is a moment n days and some minutes from now: n+1 days have begun.
func shortly(n int) *time.Time {
	t := time.Now().Add(time.Duration(n)*24*time.Hour + 10*time.Minute)
	return &t
}

// TestLineAddonPrices: an add-on bought for a line costs its monthly price
// for the days the line still runs – every day that has begun, rounded up
// to the cent –, only add-ons with a price that fit the line's package are
// sold, and the paid order puts it on the line to the line's end.
func TestLineAddonPrices(t *testing.T) {
	e := newSales(t)
	pkg, other := e.pkg("Base", 30, 1, 1000, 0), e.pkg("Other", 30, 1, 1000, 0)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 100)
	unpriced, unfit := e.addon("Unpriced", 0), e.addon("Unfit", 500, other)
	for _, c := range []struct {
		exp          *time.Time
		days         int
		sports, kids int
	}{
		{shortly(9), 10, 300, 34},   // 900 × 10 / 30; 100 × 10 / 30 = 33.4 -> 34
		{shortly(0), 1, 30, 4},      // ten minutes are a day: 3.4 -> 4
		{shortly(29), 30, 900, 100}, // a month
		{shortly(44), 45, 1350, 150},
	} {
		u := e.bline("ap"+randomString(6, userChars), pkg, c.exp)
		v, err := e.s.LineAddons(e.ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int]LineAddonOffer{}
		for _, o := range v.Offers {
			got[o.ID] = o
		}
		if len(got) != 2 || got[sports].Cents != c.sports || got[kids].Cents != c.kids || got[sports].Days != c.days || v.Currency != "EUR" {
			t.Errorf("%d days: offers %+v", c.days, v.Offers)
		}
		q, err := e.s.QuoteLineAddons(e.ctx, u, []int{sports, kids}, false)
		if err != nil || q.Total != c.sports+c.kids || len(q.Items) != 2 || q.Items[0].Type != "line_addon" {
			t.Errorf("%d days: quote %+v %v", c.days, q, err)
		}
		for _, id := range []int{unpriced, unfit} {
			if _, err := e.s.QuoteLineAddons(e.ctx, u, []int{id}, false); !errors.Is(err, ErrNotOffered) {
				t.Errorf("an add-on that is not sold for the line: %v", err)
			}
		}
	}
	u := e.bline("apbuy", pkg, shortly(9))
	o := e.buy(u, sports)
	if o.Kind != "line_addons" || o.AmountCents != 300 || len(o.LineAddons) != 1 || o.LineAddons[0].Days != 10 || o.Status != "pending" {
		t.Fatalf("order %+v", o)
	}
	if e.ends(u, sports) != "none" {
		t.Error("on the line before it is paid")
	}
	if done := e.confirm(o); done.DeliveryNote != "" || !done.LineAddons[0].Delivered {
		t.Errorf("delivered: %+v", done)
	}
	if e.ends(u, sports) != "line" {
		t.Errorf("after payment it ends %s", e.ends(u, sports))
	}
	v, _ := e.s.LineAddons(e.ctx, e.user(u.ID))
	if len(v.Has) != 1 || !v.Has[0].WithLine || !v.Has[0].Until.Equal(*e.user(u.ID).ExpDate) || len(v.Offers) != 1 || v.Offers[0].ID != kids {
		t.Errorf("the line's add-ons after it: %+v", v)
	}
	// a line that takes none: no bouquets of its own, switched off, a test line
	all := e.line("apall", pkg, 1, shortly(9))
	if v, _ := e.s.LineAddons(e.ctx, all); len(v.Offers) != 0 {
		t.Errorf("offered to a line with every channel: %+v", v.Offers)
	}
	if _, err := e.s.OrderLineAddons(e.ctx, all, []int{sports}, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrNotOffered) {
		t.Errorf("ordered for a line with every channel: %v", err)
	}
	e.exec(`UPDATE users SET status = 'disabled' WHERE id = $1`, u.ID)
	if _, err := e.s.OrderLineAddons(e.ctx, e.user(u.ID), []int{kids}, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrLineOff) {
		t.Errorf("ordered for a line that is off: %v", err)
	}
}

// TestLineAddonRenewal: a renewal lists the line's add-ons with their price
// for the term and renews those that stay ticked; what is left out, or not
// sold in the shop, ends with the old term, and the summary says so.
func TestLineAddonRenewal(t *testing.T) {
	e := newSales(t)
	pkg, big := e.pkg("Base", 30, 1, 1000, 0), e.pkg("Quarter", 90, 1, 2700, 0)
	sports, kids, gift := e.addon("Sports", 900), e.addon("Kids", 250), e.addon("Gift", 0)
	u := e.bline("ren", pkg, shortly(9))
	e.give(u, sports, kids, gift)
	q, err := e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: pkg})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[int]LineAddonPrice{}
	for _, r := range q.LineAddons {
		rows[r.ID] = r
	}
	if q.Total != 1000+900+250 || len(rows) != 3 || !rows[sports].Picked || rows[sports].Cents != 900 || rows[kids].Cents != 250 ||
		rows[gift].Sold || rows[gift].Ends == nil || rows[sports].Ends == nil {
		t.Fatalf("quote %+v", q)
	}
	// three months cost three times the month
	if q, err := e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: big}); err != nil || q.Total != 2700+3*(900+250) {
		t.Errorf("a quarter: %+v %v", q, err)
	}
	// only Sports stays ticked
	only := []int{sports}
	q, err = e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: pkg, LineAddons: &only})
	if err != nil || q.Total != 1900 {
		t.Fatalf("one ticked: %+v %v", q, err)
	}
	for _, r := range q.LineAddons {
		if r.ID == kids && (r.Picked || r.Ends == nil || !r.Sold) {
			t.Errorf("the one left out: %+v", r)
		}
	}
	if _, err := e.s.Renew(e.ctx, u, CheckoutRequest{PackageID: pkg, LineAddons: &[]int{gift}}, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrNotOffered) {
		t.Errorf("renewed an add-on the shop does not sell: %v", err)
	}
	o := e.renew(u, CheckoutRequest{PackageID: pkg, LineAddons: &only})
	if o.AmountCents != 1900 || len(o.LineAddons) != 1 || o.LineAddons[0].Cents != 900 || o.LineAddons[0].Days != 30 {
		t.Fatalf("order %+v", o)
	}
	if done := e.confirm(o); done.DeliveryNote != "" {
		t.Errorf("note %q", done.DeliveryNote)
	}
	if left := time.Until(*e.user(u.ID).ExpDate).Round(24 * time.Hour); left < 37*24*time.Hour || left > 41*24*time.Hour { // a calendar month more
		t.Errorf("the line runs %s", left)
	}
	if e.ends(u, sports) != "line" || e.ends(u, kids) != days(9) || e.ends(u, gift) != days(9) {
		t.Errorf("after the renewal: sports %s, kids %s, gift %s", e.ends(u, sports), e.ends(u, kids), e.ends(u, gift))
	}
	// Kids ends sooner now: the next renewal does not renew it, the customer
	// can buy it again for the days between its end and the line's
	q, _ = e.s.Quote(e.ctx, nil, e.user(u.ID), CheckoutRequest{PackageID: pkg})
	if q.Total != 1900 {
		t.Errorf("the next renewal: %+v", q)
	}
	v, _ := e.s.LineAddons(e.ctx, e.user(u.ID))
	if i := slices.IndexFunc(v.Offers, func(o LineAddonOffer) bool { return o.ID == kids }); i < 0 || v.Offers[i].Days < 28 || v.Offers[i].Days > 31 ||
		v.Offers[i].Cents != int(store.AddonPrice(250, v.Offers[i].Days)) { // the shop renews by calendar months: the days between the two ends
		t.Errorf("Kids again: %+v", v.Offers)
	}
	again := e.buy(u, kids)
	e.confirm(again)
	if e.ends(u, kids) != "line" {
		t.Errorf("Kids bought again ends %s", e.ends(u, kids))
	}
	// an order without add-ons (as every order before them) ends them all
	plain := e.bline("renplain", pkg, shortly(9))
	e.give(plain, sports)
	e.confirm(e.renew(plain, CheckoutRequest{PackageID: pkg, LineAddons: &[]int{}}))
	if e.ends(plain, sports) != days(9) {
		t.Errorf("not renewed: ends %s", e.ends(plain, sports))
	}
}

// TestLineAddonOrderKeepsPrice: what was agreed when the order was made is
// what is delivered: a price changed since, or an add-on no longer sold,
// changes nothing of a paid order.
func TestLineAddonOrderKeepsPrice(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports, kids := e.addon("Sports", 900), e.addon("Kids", 300)
	u := e.bline("keep", pkg, shortly(9))
	e.give(u, sports)
	renewal, bought := e.renew(u, CheckoutRequest{PackageID: pkg}), e.buy(u, kids)
	e.exec(`UPDATE packages SET price_cents = 5000 WHERE id = $1`, sports)
	e.exec(`UPDATE packages SET price_cents = 0, enabled = false WHERE id = $1`, kids)
	if done := e.confirm(bought); done.AmountCents != 100 || done.DeliveryNote != "" || e.ends(u, kids) != "line" {
		t.Errorf("bought: %+v, ends %s", done, e.ends(u, kids))
	}
	if done := e.confirm(renewal); done.AmountCents != 1900 || done.DeliveryNote != "" || done.LineAddons[0].Cents != 900 || e.ends(u, sports) != "line" {
		t.Errorf("renewed: %+v, ends %s", done, e.ends(u, sports))
	}
	// Kids was bought to the old end: the renewal paid later did not renew it
	if e.ends(u, kids) != days(9) {
		t.Errorf("Kids after the renewal ends %s", e.ends(u, kids))
	}
	if q, _ := e.s.Quote(e.ctx, nil, e.user(u.ID), CheckoutRequest{PackageID: pkg}); q.Total != 1000+5000 {
		t.Errorf("the next renewal has the new price: %+v", q)
	}
}

// TestLineAddonLate: money that comes when the add-on can no longer be
// delivered as it was bought is never lost without a word and never buys a
// day that was not paid: the order is paid, nothing is put on the line and
// the seller is told how much was paid and why.
func TestLineAddonLate(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900)

	// paid after the line ended
	u := e.bline("late", pkg, shortly(9))
	o := e.buy(u, sports)
	e.exec(`UPDATE users SET exp_date = now() - interval '1 hour' WHERE id = $1`, u.ID)
	if done := e.confirm(o); done.DeliveryNote != "line_addon_late:300" || done.LineAddons[0].Delivered || e.ends(u, sports) != "none" {
		t.Errorf("after the end: %+v, ends %s", done, e.ends(u, sports))
	}

	// the line was renewed before the add-on was paid: it runs to the day it was paid to
	u = e.bline("laterenewed", pkg, shortly(9))
	o = e.buy(u, sports)
	e.confirm(e.renew(u, CheckoutRequest{PackageID: pkg}))
	if done := e.confirm(o); done.DeliveryNote != "" || e.ends(u, sports) != days(9) {
		t.Errorf("renewed meanwhile: note %q, ends %s", done.DeliveryNote, e.ends(u, sports))
	}

	// renewed and the old term over before the add-on was paid: nothing of it is left
	u = e.bline("lategone", pkg, shortly(9))
	o = e.buy(u, sports)
	e.exec(`UPDATE orders SET line_addons = jsonb_set(line_addons, '{0,until}', to_jsonb(now() - interval '1 hour')) WHERE id = $1`, o.ID)
	if done := e.confirm(o); done.DeliveryNote != "line_addon_late:300" || e.ends(u, sports) != "none" {
		t.Errorf("paid after its day: note %q, ends %s", done.DeliveryNote, e.ends(u, sports))
	}

	// the line no longer takes it: another package it does not fit
	other := e.pkg("Other", 30, 1, 1000, 0)
	u = e.bline("latefit", pkg, shortly(9))
	o = e.buy(u, sports)
	e.exec(`UPDATE packages SET fits_package_ids = $2 WHERE id = $1`, sports, []int{other})
	if done := e.confirm(o); done.DeliveryNote != "line_addon_gone:300" || e.ends(u, sports) != "none" {
		t.Errorf("does not fit any more: note %q", done.DeliveryNote)
	}
	e.exec(`UPDATE packages SET fits_package_ids = '{}' WHERE id = $1`, sports)

	// a renewal paid after the line ended: as the shop renews late – the new
	// term starts now, and the add-on runs with it
	u = e.bline("laterenewal", pkg, shortly(9))
	e.give(u, sports)
	r := e.renew(u, CheckoutRequest{PackageID: pkg})
	e.exec(`UPDATE users SET exp_date = now() - interval '2 days' WHERE id = $1`, u.ID)
	if done := e.confirm(r); done.DeliveryNote != "" || e.ends(u, sports) != "line" {
		t.Errorf("late renewal: note %q, ends %s", done.DeliveryNote, e.ends(u, sports))
	}
	if left := time.Until(*e.user(u.ID).ExpDate).Round(24 * time.Hour); left < 28*24*time.Hour || left > 31*24*time.Hour { // a calendar month from now
		t.Errorf("the late renewal runs %s", left)
	}

	// a renewal that renews an add-on the team took off meanwhile
	u = e.bline("latetaken", pkg, shortly(9))
	e.give(u, sports)
	r = e.renew(u, CheckoutRequest{PackageID: pkg})
	if _, err := e.s.st.RemoveLineAddon(e.ctx, u.ID, sports, 0, nil); err != nil {
		t.Fatal(err)
	}
	if done := e.confirm(r); done.DeliveryNote != "line_addon_gone:900" || e.ends(u, sports) != "none" {
		t.Errorf("taken off meanwhile: note %q, ends %s", done.DeliveryNote, e.ends(u, sports))
	}
	// with a percent coupon the buyer paid that much less of it
	u = e.bline("latecoupon", pkg, shortly(9))
	o = e.buy(u, sports)
	coupon := e.num(`INSERT INTO coupons (code, kind, value) VALUES ($1, 'percent', 10) RETURNING id`, "TENA"+strings.ToUpper(randomString(6, userChars)))
	e.exec(`UPDATE orders SET coupon_id = $2, coupon_percent = true, discount_cents = 30, amount_cents = 270 WHERE id = $1`, o.ID, coupon)
	e.exec(`UPDATE users SET exp_date = now() - interval '1 hour' WHERE id = $1`, u.ID)
	if done := e.confirm(o); done.DeliveryNote != "line_addon_late:270" {
		t.Errorf("with a coupon: note %q", done.DeliveryNote)
	}
}

// TestLineAddonPaidTwice: two orders for the same add-on, both paid: the
// line has it once, and the seller is told what the second paid. Two
// renewals are two terms, for the add-on as for the line; a renewal that
// wants an add-on an earlier one left out does not give the gap for free.
func TestLineAddonPaidTwice(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900)
	u := e.bline("twiceadd", pkg, shortly(9))
	a, b := e.buy(u, sports), e.buy(u, sports)
	if done := e.confirm(a); done.DeliveryNote != "" {
		t.Errorf("the first: %q", done.DeliveryNote)
	}
	if done := e.confirm(b); done.DeliveryNote != "line_addon_twice:300" || done.LineAddons[0].Delivered {
		t.Errorf("the second: %+v", done)
	}
	if n := e.num(`SELECT count(*) FROM line_addons WHERE user_id = $1`, u.ID); n != 1 {
		t.Errorf("%d rows", n)
	}
	// two renewals with the add-on
	r1, r2 := e.renew(u, CheckoutRequest{PackageID: pkg}), e.renew(u, CheckoutRequest{PackageID: pkg})
	if d1, d2 := e.confirm(r1), e.confirm(r2); d1.DeliveryNote != "" || d2.DeliveryNote != "" || e.ends(u, sports) != "line" {
		t.Errorf("two renewals: %q %q, ends %s", d1.DeliveryNote, d2.DeliveryNote, e.ends(u, sports))
	}
	// one without it, then one with it
	u = e.bline("twicegap", pkg, shortly(9))
	e.give(u, sports)
	with, without := e.renew(u, CheckoutRequest{PackageID: pkg}), e.renew(u, CheckoutRequest{PackageID: pkg, LineAddons: &[]int{}})
	e.confirm(without)
	if done := e.confirm(with); done.DeliveryNote != "line_addon_gone:900" || e.ends(u, sports) != days(9) {
		t.Errorf("after one without it: note %q, ends %s", done.DeliveryNote, e.ends(u, sports))
	}
	if left := time.Until(*e.user(u.ID).ExpDate).Round(24 * time.Hour); left < 66*24*time.Hour || left > 72*24*time.Hour { // two calendar months
		t.Errorf("both renewals extend the line: %s", left)
	}
}

// sellerOrder is an order for add-on id of a reseller's line as its
// storefront makes it: 300 cents, 1 credit for the reseller.
func (e *sales) sellerOrder(u *store.User, seller int64, id int) *store.Order {
	e.t.Helper()
	o, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line_addons", UserID: &u.ID, AmountCents: 300, Currency: "EUR", Method: "manual",
		SellerID: &seller, Credits: 10, Description: "Add-ons",
		LineAddons: []store.OrderLineAddon{{ID: id, Name: "Sports", Days: 10, Cents: 300, Credits: 10, Until: e.user(u.ID).ExpDate}}})
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

// TestLineAddonParallel: two payments for the same add-on of a line at the
// same moment deliver it once and charge the selling reseller once; a
// reseller without the credits delivers nothing until it has them.
func TestLineAddonParallel(t *testing.T) {
	e := newSales(t)
	pkg := e.pkg("Base", 30, 1, 1000, 0)
	sports := e.addon("Sports", 900)
	seller := e.reseller()
	e.exec(`UPDATE admins SET credits = 50 WHERE id = $1`, seller)
	charged := func() int {
		return e.num(`SELECT COALESCE(-sum(delta), 0)::int FROM credit_log WHERE account_id = $1 AND reason = 'line_addon'`, seller)
	}
	for round := 0; round < 5; round++ {
		before := charged()
		u := e.bline("par"+randomString(6, userChars), pkg, shortly(9))
		e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
		orders := []*store.Order{e.sellerOrder(u, seller, sports), e.sellerOrder(u, seller, sports), e.sellerOrder(u, seller, sports)}
		var wg sync.WaitGroup
		for _, o := range orders {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := e.s.fulfil(e.ctx, o); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		delivered, twice := 0, 0
		for _, o := range orders {
			done, _ := e.s.st.OrderByID(e.ctx, o.ID)
			switch {
			case done.Status == "paid" && done.DeliveryNote == "" && done.LineAddons[0].Delivered && done.Credits == 10:
				delivered++
			case done.Status == "paid" && done.DeliveryNote == "line_addon_twice:300" && done.Credits == 0:
				twice++
			default:
				t.Errorf("order %+v", done)
			}
		}
		if delivered != 1 || twice != 2 || charged()-before != 10 || e.ends(u, sports) != "line" {
			t.Fatalf("round %d: %d delivered, %d twice, %d tenths charged", round, delivered, twice, charged()-before)
		}
	}
	// no credits: paid, not delivered, nothing charged; delivered once it has them
	e.exec(`UPDATE admins SET credits = 0 WHERE id = $1`, seller)
	u := e.bline("parpoor", pkg, shortly(9))
	e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
	o := e.sellerOrder(u, seller, sports)
	before := charged()
	if err := e.s.fulfil(e.ctx, o); !errors.Is(err, store.ErrInsufficientCredits) {
		t.Fatalf("without credits: %v", err)
	}
	if done, _ := e.s.st.OrderByID(e.ctx, o.ID); done.Status != "failed" || e.ends(u, sports) != "none" || charged() != before {
		t.Errorf("without credits: %+v", done)
	}
	e.exec(`UPDATE admins SET credits = 50 WHERE id = $1`, seller)
	if done := e.confirm(o); done.DeliveryNote != "" || e.ends(u, sports) != "line" || charged()-before != 10 {
		t.Errorf("delivered again: %+v", done)
	}
	// the charge is the add-on's own in the ledger, and goes back with the refund window like one the reseller put on
	if ended, err := e.s.st.RemoveLineAddon(e.ctx, u.ID, sports, 60, nil); err != nil || ended.Refunded != 10 {
		t.Errorf("taken off within the refund window: %+v %v", ended, err)
	}
}

// TestSoldAddons: what a storefront asks for a month of an add-on – the
// panel's price, its own, a reseller's never under the operator's minimum –
// and that a reseller sells only what it may and what costs credits.
func TestSoldAddons(t *testing.T) {
	e := newSales(t)
	sports, free := e.addon("Sports", 900), e.addon("Free", 500)
	e.exec(`UPDATE packages SET credits = 0 WHERE id = $1`, free)
	e.exec(`UPDATE packages SET min_prices = '{"EUR": 700}' WHERE id = $1`, sports)
	price := func(f *store.Storefront) map[int]int {
		t.Helper()
		sold, err := e.s.soldAddons(e.ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]int{}
		for id, a := range sold {
			out[id] = a.cents
		}
		return out
	}
	if got := price(nil); got[sports] != 900 || got[free] != 500 {
		t.Errorf("the operator's shop: %v", got)
	}
	own := store.SFOfferPeriods{LineAddons: map[string]map[string]int{strconv.Itoa(sports): {"EUR": 1200}}}
	if got := price(&store.Storefront{Currency: "EUR", PriceAdjustPct: 10}); got[sports] != 990 {
		t.Errorf("with the storefront's percentage: %v", got)
	}
	if got := price(&store.Storefront{Currency: "EUR", Periods: own}); got[sports] != 1200 {
		t.Errorf("the storefront's own price: %v", got)
	}
	seller := e.reseller()
	f := &store.Storefront{Currency: "EUR", OwnerID: &seller}
	if got := price(f); len(got) != 1 || got[sports] != 900 {
		t.Errorf("a reseller's: %v", got)
	}
	f.Periods = store.SFOfferPeriods{LineAddons: map[string]map[string]int{strconv.Itoa(sports): {"EUR": 500}}}
	if got := price(f); got[sports] != 700 {
		t.Errorf("under the minimum: %v", got)
	}
	e.exec(`INSERT INTO reseller_prices (account_id, package_id, credits) VALUES ($1, $2, 12)`, seller, sports)
	if sold, _ := e.s.soldAddons(e.ctx, f); sold[sports].credits != 12 {
		t.Errorf("the reseller's own credits: %+v", sold[sports].credits)
	}
	e.exec(`UPDATE admins SET disabled = true WHERE id = $1`, seller)
	if got := price(f); len(got) != 0 {
		t.Errorf("a disabled reseller sells %v", got)
	}
}

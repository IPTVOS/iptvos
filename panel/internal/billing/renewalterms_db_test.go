package billing

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestSettledAtOrderedPrices: what a renewal owes when it is delivered is
// worked out with the prices it was ordered at. A deleted package, a new
// price or a small change of the line leave the ordered difference alone.
func TestSettledAtOrderedPrices(t *testing.T) {
	e := newSales(t)
	for i, c := range []struct {
		name   string
		change func(u *store.User, small, big int)
		note   string
	}{
		{"old package deleted", func(_ *store.User, small, _ int) { e.exec(`DELETE FROM packages WHERE id = $1`, small) }, ""},
		{"new package cheaper, line touched", func(u *store.User, _, big int) {
			e.exec(`UPDATE packages SET price_cents = 1500 WHERE id = $1`, big)
			e.exec(`UPDATE users SET exp_date = exp_date - interval '1 microsecond' WHERE id = $1`, u.ID)
		}, ""},
		{"old package dearer, line an hour longer", func(u *store.User, small, _ int) {
			e.exec(`UPDATE packages SET price_cents = 2400 WHERE id = $1`, small)
			e.exec(`UPDATE users SET exp_date = exp_date + interval '1 hour' WHERE id = $1`, u.ID)
		}, ""},
		{"old package dearer, line three days longer", func(u *store.User, small, _ int) {
			e.exec(`UPDATE packages SET price_cents = 2400 WHERE id = $1`, small)
			e.exec(`UPDATE users SET exp_date = exp_date + interval '3 days' WHERE id = $1`, u.ID)
		}, "more_time"},
		{"moved to the bigger package, which is cheaper now", func(u *store.User, _, big int) {
			e.exec(`UPDATE packages SET price_cents = 100 WHERE id = $1`, big)
			e.exec(`UPDATE users SET package_id = $2, max_connections = 3 WHERE id = $1`, u.ID, big)
		}, "too_much:15000"},
	} {
		small, big := e.pkg("Small"+strconv.Itoa(i), 30, 1, 1000, 0), e.pkg("Big"+strconv.Itoa(i), 30, 3, 2500, 0)
		u := e.line("settle"+strconv.Itoa(i), small, 1, inDays(300))
		o := e.renew(u, CheckoutRequest{PackageID: big})
		c.change(u, small, big)
		if done := e.confirm(o); done.DeliveryNote != c.note {
			t.Errorf("%s: note %q, want %q", c.name, done.DeliveryNote, c.note)
		}
	}
}

// TestDeletedPackageKeepsCredits: the reseller still pays the difference in
// credits when the package the line had was deleted meanwhile.
func TestDeletedPackageKeepsCredits(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	e.exec(`UPDATE admins SET credits = 10000 WHERE id = $1`, seller)
	u := e.line("delcr", small, 1, inDays(15))
	f := &store.Storefront{OwnerID: &seller, Currency: "EUR"}
	o := e.resellerRenewal(f, u, big)
	e.exec(`DELETE FROM packages WHERE id = $1`, small)
	in := store.RenewalPricing{Front: f, Cur: e.s.Currencies(e.ctx), Seller: &seller}
	done, _, err := e.s.st.FulfilOrder(e.ctx, o.ID, nil, nil, nil, in)
	if left := e.num(`SELECT credits FROM admins WHERE id = $1`, seller); err != nil || left != 10000-60-20 || done.DeliveryNote != "" {
		t.Errorf("balance %d, %+v, %v", left, done, err)
	}
}

// TestTooMuchWithCoupon: the part of the difference that was not due counts
// as the buyer paid it, whatever became of the coupon since; a fixed coupon
// is not shared out.
func TestTooMuchWithCoupon(t *testing.T) {
	e := newSales(t)
	for i, c := range []struct {
		kind, after string
		value       int
		note        string
	}{
		{"percent", "", 50, "too_much:7500"},
		{"percent", `UPDATE coupons SET value = 10 WHERE id = $1`, 50, "too_much:7500"},
		{"percent", `DELETE FROM coupons WHERE id = $1`, 50, "too_much:7500"},
		{"fixed", "", 500, "too_much:15000"},
		{"fixed", `DELETE FROM coupons WHERE id = $1`, 500, "too_much:15000"},
	} {
		small, big := e.pkg("Small"+strconv.Itoa(i), 30, 1, 1000, 0), e.pkg("Big"+strconv.Itoa(i), 30, 3, 2500, 0)
		code := "CP" + strings.ToUpper(randomString(8, userChars))
		coupon := e.num(`INSERT INTO coupons (code, kind, value, currency, once_per_buyer) VALUES ($1, $2, $3, CASE WHEN $2 = 'fixed' THEN 'EUR' ELSE '' END, false) RETURNING id`, code, c.kind, c.value)
		u := e.line("coupon"+strconv.Itoa(i), small, 1, inDays(300))
		var orders [2]*store.Order
		for j := range orders {
			o, err := e.s.Renew(e.ctx, u, CheckoutRequest{PackageID: big}, Pay{Method: "manual", Coupon: code}, "", "")
			if err != nil {
				t.Fatal(err)
			}
			orders[j] = o
		}
		e.confirm(orders[0])
		if c.after != "" {
			e.exec(c.after, coupon)
		}
		if done := e.confirm(orders[1]); done.DeliveryNote != c.note {
			t.Errorf("%s %d %q: note %q, want %q", c.kind, c.value, c.after, done.DeliveryNote, c.note)
		}
	}
}

// TestNeverExpiresNoCredits: a renewal that changed nothing cost the reseller
// nothing, and its order says so.
func TestNeverExpiresNoCredits(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	e.exec(`UPDATE admins SET credits = 1000 WHERE id = $1`, seller)
	u := e.line("nevercr", small, 1, inDays(30))
	o := e.resellerRenewal(&store.Storefront{OwnerID: &seller, Currency: "EUR"}, u, big)
	e.exec(`UPDATE users SET exp_date = NULL WHERE id = $1`, u.ID)
	done := e.confirm(o)
	if left := e.num(`SELECT credits FROM admins WHERE id = $1`, seller); done.DeliveryNote != "never_expires" || done.Credits != 0 || done.UpgradeCredits != 0 || left != 1000 {
		t.Errorf("note %q, order %s credits (difference %s), balance %d", done.DeliveryNote, done.Credits, done.UpgradeCredits, left)
	}
}

// TestCreditsOfUnsoldPackage: the package a line has costs credits but is not
// sold for money: the reseller pays what the panel's Change package takes,
// the customer the price the shop shows.
func TestCreditsOfUnsoldPackage(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 0, 0), e.pkg("Big", 30, 1, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	u := e.line("unsold", small, 1, inDays(300))
	pkg, err := e.s.st.PackageByID(e.ctx, big)
	if err != nil {
		t.Fatal(err)
	}
	panel, err := e.s.st.QuoteLines(e.ctx, nil, []int64{u.ID}, "package", pkg, seller, pkg.Credits)
	if err != nil || len(panel) != 1 {
		t.Fatal(panel, err)
	}
	cents, credits := e.upgradeOf(&store.Storefront{OwnerID: &seller, Currency: "EUR"}, u, big, &seller)
	if cents != 0 || credits != 400 || credits != int(panel[0].Upgrade) {
		t.Errorf("%d cents, %d tenths of a credit; the panel takes %d", cents, credits, panel[0].Upgrade)
	}
}

// TestMoreTimeCredits: the reseller pays the difference in credits for the
// time the line really has when the renewal is delivered, also when that is
// more than ordered; without enough credits the order waits for a top-up.
func TestMoreTimeCredits(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	u := e.line("morecr", small, 1, inDays(1))
	f := &store.Storefront{OwnerID: &seller, Currency: "EUR"}
	o := e.resellerRenewal(f, u, big)
	e.exec(`UPDATE users SET exp_date = exp_date + interval '360 days' WHERE id = $1`, u.ID) // twelve times the small package
	e.exec(`UPDATE admins SET credits = 100 WHERE id = $1`, seller)
	if err := e.s.fulfil(e.ctx, o); !errors.Is(err, store.ErrInsufficientCredits) {
		t.Fatalf("with 10 credits: %v", err)
	}
	if now := e.num(`SELECT max_connections FROM users WHERE id = $1`, u.ID); now != 1 {
		t.Errorf("not paid, but %d connections", now)
	}
	e.exec(`UPDATE admins SET credits = 1000 WHERE id = $1`, seller)
	done := e.confirm(o)
	want := 60 + (361*40+29)/30 // the period and 4 credits per 30 days, in tenths
	left := e.num(`SELECT credits FROM admins WHERE id = $1`, seller)
	if int(done.Credits) != want || 1000-left != want || done.AmountCents != o.AmountCents || done.DeliveryNote != "more_time" {
		t.Errorf("order %d, taken %d, want %d; amount %d (ordered %d), note %q", int(done.Credits), 1000-left, want, done.AmountCents, o.AmountCents, done.DeliveryNote)
	}
}

// TestCreditsOfFreePackage: a package without credits and without a price is
// still the package the line had: the difference is the whole new one, as
// in the panel.
func TestCreditsOfFreePackage(t *testing.T) {
	e := newSales(t)
	free, big := e.pkg("Free", 30, 1, 0, 0), e.pkg("Big", 30, 1, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 0 ELSE 60 END`, free)
	seller := e.reseller()
	u := e.line("freepkg", free, 1, inDays(300))
	pkg, err := e.s.st.PackageByID(e.ctx, big)
	if err != nil {
		t.Fatal(err)
	}
	panel, err := e.s.st.QuoteLines(e.ctx, nil, []int64{u.ID}, "extend", pkg, seller, pkg.Credits)
	if err != nil || len(panel) != 1 {
		t.Fatal(panel, err)
	}
	if _, credits := e.upgradeOf(&store.Storefront{OwnerID: &seller, Currency: "EUR"}, u, big, &seller); credits != 600 || credits != int(panel[0].Upgrade) {
		t.Errorf("%d tenths of a credit; the panel takes %d", credits, panel[0].Upgrade)
	}
}

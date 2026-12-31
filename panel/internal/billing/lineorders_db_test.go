package billing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type sales struct {
	t    *testing.T
	ctx  context.Context
	s    *Service
	pool *pgxpool.Pool
	c    *store.Customer
}

func newSales(t *testing.T) *sales {
	s, pool := dbService(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE billing_config SET manual_enabled = true, shop_enabled = true, renew_enabled = true, currency = 'EUR', price_round = '' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	c, err := s.st.CreateCustomer(ctx, "lines@example.test", "", "x", "en", true, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	return &sales{t, ctx, s, pool, c}
}

func (e *sales) pkg(name string, days, conns, cents, extraCents int) int {
	e.t.Helper()
	var id int
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO packages (name, duration_days, max_connections, enabled, in_shop, price_cents, extra_conn_cents, extra_conn_max)
		VALUES ($1, $2, $3, true, true, $4, $5, CASE WHEN $5 > 0 THEN 3 ELSE 0 END) RETURNING id`, name, days, conns, cents, extraCents).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *sales) line(name string, pkg, conns int, exp *time.Time) *store.User {
	e.t.Helper()
	u, err := e.s.st.CreateUser(e.ctx, store.NewUser{Username: name, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: conns,
		PackageID: &pkg, CustomerID: &e.c.ID, ExpDate: exp}, nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *sales) user(id int64) *store.User {
	e.t.Helper()
	u, err := e.s.st.UserByID(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *sales) renew(u *store.User, req CheckoutRequest) *store.Order {
	e.t.Helper()
	o, err := e.s.Renew(e.ctx, u, req, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

func inDays(n int) *time.Time {
	t := time.Now().Add(time.Duration(n) * 24 * time.Hour)
	return &t
}

// TestRenewUpgradePrice: a renewal with a bigger package or more extra
// connections shows and charges the difference for the time the line still
// has, and the order delivers exactly that.
func TestRenewUpgradePrice(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 300), e.pkg("Big", 30, 3, 2500, 0)
	unlimited := e.pkg("Unlimited", 30, 0, 4000, 500)
	year := e.pkg("Year", 360, 1, 6000, 0)
	upgrade := func(p *CheckoutPrice) int {
		for _, i := range p.Items {
			if i.Type == "upgrade" {
				return i.Cents
			}
		}
		return 0
	}
	for i, c := range []struct {
		name    string
		old     int
		conns   int
		exp     *time.Time
		req     CheckoutRequest
		upgrade int
		total   int
	}{
		{"same package", small, 1, inDays(300), CheckoutRequest{PackageID: small}, 0, 1000},
		{"bigger package, 15 days left", small, 1, inDays(15), CheckoutRequest{PackageID: big}, 750, 3250},
		{"bigger package, 300 days left", small, 1, inDays(300), CheckoutRequest{PackageID: big}, 15000, 17500},
		{"expired", small, 1, inDays(-3), CheckoutRequest{PackageID: big}, 0, 2500},
		{"smaller package", big, 3, inDays(60), CheckoutRequest{PackageID: small}, 0, 1000},
		{"an extra connection more, 15 days left", small, 1, inDays(15), CheckoutRequest{PackageID: small, Extra: 1}, 150, 1450},
		{"yearly renewed by a month", year, 1, inDays(60), CheckoutRequest{PackageID: small}, 0, 1000},
	} {
		u := e.line("up"+strconv.Itoa(i), c.old, c.conns, c.exp)
		q, err := e.s.Quote(e.ctx, nil, u, c.req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if upgrade(q) != c.upgrade || q.Total != c.total {
			t.Errorf("%s: difference %d, total %d; want %d, %d", c.name, upgrade(q), q.Total, c.upgrade, c.total)
		}
		o := e.renew(u, c.req)
		if o.AmountCents != q.Total || o.UpgradeCents != c.upgrade {
			t.Errorf("%s: shown %d, ordered %d (difference %d)", c.name, q.Total, o.AmountCents, o.UpgradeCents)
		}
		done, err := e.s.ConfirmManual(e.ctx, o.ID)
		if err != nil || done.DeliveryNote != "" {
			t.Fatalf("%s: %v, note %q", c.name, err, done.DeliveryNote)
		}
		base := time.Now()
		if c.exp.After(base) {
			base = *c.exp
		}
		if now := e.user(u.ID); now.ExpDate.Before(base.AddDate(0, 0, 27)) {
			t.Errorf("%s: ends %v", c.name, now.ExpDate)
		}
	}
	// an unlimited package takes no extra connections and stays unlimited
	u := e.line("unl", unlimited, 0, inDays(10))
	if _, err := e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: unlimited, Extra: 1}); err == nil {
		t.Error("extra connections were sold for an unlimited package")
	}
	nu, err := e.s.newLine(e.ctx, &store.Order{Kind: "line", LineKind: "line", PackageID: &unlimited, ExtraConnections: 2, Days: 30, Ref: "unlimited-order"})
	if err != nil || nu.MaxConnections != 0 {
		t.Errorf("an unlimited line of an order with extra connections: %d, %v", nu.MaxConnections, err)
	}
	// the line got a year between the order and the money: delivered, and the team is told
	u = e.line("late", small, 1, inDays(2))
	o := e.renew(u, CheckoutRequest{PackageID: big})
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET exp_date = now() + interval '1 year' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if done, err := e.s.ConfirmManual(e.ctx, o.ID); err != nil || done.Status != "paid" || done.DeliveryNote != "more_time" || e.user(u.ID).MaxConnections != 3 {
		t.Errorf("a line with more time than priced: %+v %v", done, err)
	}
}

// TestResellerRenewUpgrade: in a reseller's storefront the customer pays the
// difference at the reseller's prices and the reseller its own in credits.
func TestResellerRenewUpgrade(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small); err != nil {
		t.Fatal(err)
	}
	var seller int64
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO admins (username, email, password, role, group_id) VALUES ($1, $1 || '@example.test', 'x', 'reseller', (SELECT min(id) FROM reseller_groups)) RETURNING id`,
		"renewup"+strings.ToLower(randomToken(5))).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	u := e.line("resup", small, 1, inDays(15))
	cents, credits := e.upgradeOf(&store.Storefront{OwnerID: &seller, Currency: "EUR"}, u, big, &seller)
	if cents != 750 || credits != 20 { // (6 − 2) × 15/30 credits, in tenths
		t.Fatalf("%d cents, %d tenths of a credit; want 750, 20", cents, credits)
	}
}

// TestRenewRefused: a line that is switched off or never expires is not sold
// a renewal; one ordered before that is still delivered, with a note.
func TestRenewRefused(t *testing.T) {
	e := newSales(t)
	small := e.pkg("Small", 30, 1, 1000, 0)
	u := e.line("off", small, 1, inDays(5))
	o := e.renew(u, CheckoutRequest{PackageID: small})
	set := func(q string) *store.User {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, q, u.ID); err != nil {
			t.Fatal(err)
		}
		return e.user(u.ID)
	}
	for _, status := range []string{"disabled", "banned"} {
		now := set(`UPDATE users SET status = '` + status + `' WHERE id = $1`)
		if e.s.CanRenewLine(e.ctx, now) {
			t.Errorf("a %s line may be renewed", status)
		}
		if _, err := e.s.Quote(e.ctx, nil, now, CheckoutRequest{PackageID: small}); !errors.Is(err, ErrLineOff) {
			t.Errorf("quote of a %s line: %v", status, err)
		}
		if _, err := e.s.Renew(e.ctx, now, CheckoutRequest{PackageID: small}, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrLineOff) {
			t.Errorf("order of a %s line: %v", status, err)
		}
	}
	if done, err := e.s.ConfirmManual(e.ctx, o.ID); err != nil || done.Status != "paid" || done.DeliveryNote != "line_off" || e.user(u.ID).Status != "banned" {
		t.Errorf("paid for a line switched off meanwhile: %+v %v", done, err)
	}

	now := set(`UPDATE users SET status = 'active' WHERE id = $1`)
	o = e.renew(now, CheckoutRequest{PackageID: small})
	now = set(`UPDATE users SET exp_date = NULL WHERE id = $1`)
	if e.s.CanRenewLine(e.ctx, now) {
		t.Error("a line that never expires may be renewed")
	}
	if _, err := e.s.Renew(e.ctx, now, CheckoutRequest{PackageID: small}, Pay{Method: "manual"}, "", ""); !errors.Is(err, store.ErrNeverExpires) {
		t.Errorf("order of a line that never expires: %v", err)
	}
	if done, err := e.s.ConfirmManual(e.ctx, o.ID); err != nil || done.Status != "paid" || done.DeliveryNote != "never_expires" || e.user(u.ID).ExpDate != nil {
		t.Errorf("paid for a line that never expires now: %+v %v", done, err)
	}
}

// TestFirstOnlyAtPayment: two first orders at once are both delivered when
// both are paid – the money is never kept without a line –, the second with a
// note for the team.
func TestFirstOnlyAtPayment(t *testing.T) {
	e := newSales(t)
	welcome := e.pkg("Welcome", 30, 1, 100, 0)
	if _, err := e.pool.Exec(e.ctx, `UPDATE packages SET first_only = true WHERE id = $1`, welcome); err != nil {
		t.Fatal(err)
	}
	var orders []*store.Order
	for range 2 {
		o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: welcome}, Pay{Method: "manual"}, "", "198.51.100.9")
		if err != nil {
			t.Fatal(err)
		}
		orders = append(orders, o)
	}
	for i, want := range []string{"", "first_only"} {
		o, err := e.s.ConfirmManual(e.ctx, orders[i].ID)
		if err != nil || o.Status != "paid" || o.UserID == nil || o.DeliveryNote != want {
			t.Errorf("order %d: %+v %v, want note %q", i+1, o, err, want)
		}
	}
	if _, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: welcome}, Pay{Method: "manual"}, "", ""); !errors.Is(err, ErrFirstOnly) {
		t.Errorf("a third one: %v", err)
	}
}

// TestDeliverAgain: the team delivers its own paid order that failed again,
// once; an order of a reseller, an unpaid one and a delivered one are refused.
func TestDeliverAgain(t *testing.T) {
	e := newSales(t)
	small := e.pkg("Small", 30, 1, 1000, 0)
	deliver := func(id int64) (int, string) {
		r := httptest.NewRequest("POST", "/api/admin/billing/orders/x/deliver", nil)
		r.SetPathValue("id", strconv.FormatInt(id, 10))
		w := httptest.NewRecorder()
		e.s.deliverOrder(w, r)
		return w.Code, w.Body.String()
	}
	mac := "00:1A:79:00:52:01"
	mag := func() *store.Order {
		o, err := e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "mag", MAC: mac, PackageID: small}, Pay{Method: "manual"}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := mag()
	if c, _ := deliver(o.ID); c != http.StatusConflict {
		t.Errorf("an order that is not paid: %d", c)
	}
	// the box is taken while the order waits: paid, but not delivered
	taken, err := e.s.st.CreateUser(e.ctx, store.NewUser{Username: "takenbox", PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, Kind: "mag", MACs: []string{mac}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.ConfirmManual(e.ctx, o.ID); err == nil {
		t.Fatal("delivered a taken box")
	}
	if c, body := deliver(o.ID); c != http.StatusConflict || !strings.Contains(body, "stb_mac_taken") {
		t.Errorf("still taken: %d %s", c, body)
	}
	if _, err := e.s.st.DeleteUser(e.ctx, taken.ID); err != nil {
		t.Fatal(err)
	}
	if c, body := deliver(o.ID); c != http.StatusOK || !strings.Contains(body, `"status":"paid"`) {
		t.Fatalf("deliver again: %d %s", c, body)
	}
	if c, _ := deliver(o.ID); c != http.StatusConflict {
		t.Errorf("delivered twice: %d", c)
	}
	var lines int
	if err := e.pool.QueryRow(e.ctx, `SELECT count(*) FROM users WHERE customer_id = $1`, e.c.ID).Scan(&lines); err != nil || lines != 1 {
		t.Errorf("%d lines, %v", lines, err)
	}
	// the package is gone: the answer says why
	o, err = e.s.ShopOrder(e.ctx, e.c, CheckoutRequest{Kind: "line", PackageID: small}, Pay{Method: "manual"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE orders SET package_id = NULL, status = 'failed', error = 'paid, but not delivered' WHERE id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}
	if c, body := deliver(o.ID); c != http.StatusConflict || !strings.Contains(body, "the package of the order was deleted") {
		t.Errorf("a deleted package: %d %s", c, body)
	}
	// a reseller's sale is the reseller's
	var seller int64
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO admins (username, email, password, role, group_id) VALUES ($1, $1 || '@example.test', 'x', 'reseller', (SELECT min(id) FROM reseller_groups)) RETURNING id`,
		"deliver"+strings.ToLower(randomToken(5))).Scan(&seller); err != nil {
		t.Fatal(err)
	}
	theirs, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line", LineKind: "line", PackageID: &small, Days: 30, AmountCents: 1000, Currency: "EUR", Method: "manual", SellerID: &seller})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.st.SetOrderStatus(e.ctx, theirs.ID, "failed", "x"); err != nil {
		t.Fatal(err)
	}
	if c, _ := deliver(theirs.ID); c != http.StatusNotFound {
		t.Errorf("a reseller's order: %d", c)
	}
}

// TestManualOrdersClose: unpaid manual orders close after 7 days and give
// back what they held; orders paid at 11Pay are never touched; the money that
// comes late is still confirmed. The customer cancels its own open order.
func TestManualOrdersClose(t *testing.T) {
	e := newSales(t)
	small := e.pkg("Small", 30, 1, 1000, 0)
	coupon := 0
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO coupons (code, kind, value, max_uses) VALUES ($1, 'percent', 10, 1) RETURNING id`, "ONCE"+strings.ToUpper(randomString(6, userChars))).Scan(&coupon); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE customers SET reward_cents = 500 WHERE id = $1`, e.c.ID); err != nil {
		t.Fatal(err)
	}
	add := func(method string, rewards int, coupon *int, age time.Duration) *store.Order {
		t.Helper()
		o, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "line", LineKind: "line", PackageID: &small, Days: 30, AmountCents: 1000,
			Currency: "EUR", Method: method, CustomerID: &e.c.ID, RewardCents: rewards, CouponID: coupon})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(e.ctx, `UPDATE orders SET created_at = $2 WHERE id = $1`, o.ID, time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
		return o
	}
	status := func(o *store.Order) string {
		t.Helper()
		now, err := e.s.st.OrderByID(e.ctx, o.ID)
		if err != nil {
			t.Fatal(err)
		}
		return now.Status
	}
	const day = 24 * time.Hour
	old := add("manual", 200, &coupon, 7*day+time.Hour)
	fresh := add("manual", 0, nil, 7*day-time.Hour)
	invoice := add("btcpay", 0, nil, 30*day) // stands for an order with an invoice: 11pay needs a connection
	if _, err := e.pool.Exec(e.ctx, `UPDATE orders SET method = '11pay', invoice_id = 'open', pay11_connection = 'test' WHERE id = $1`, invoice.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.closeUnpaidManual(e.ctx); err != nil {
		t.Fatal(err)
	}
	if a, b, c := status(old), status(fresh), status(invoice); a != "expired" || b != "pending" || c != "pending" {
		t.Errorf("after 7 days: %s, before: %s, 11Pay: %s", a, b, c)
	}
	var rewards int
	if err := e.pool.QueryRow(e.ctx, `SELECT reward_cents FROM customers WHERE id = $1`, e.c.ID).Scan(&rewards); err != nil || rewards != 500 {
		t.Errorf("reward balance %d, want 500 back", rewards)
	}
	again := add("manual", 0, &coupon, 0) // the coupon is free again
	if o, err := e.s.ConfirmManual(e.ctx, old.ID); err != nil || o.Status != "paid" || o.UserID == nil {
		t.Errorf("paid late: %+v %v", o, err)
	}

	// the customer cancels
	if err := e.s.CancelOwn(e.ctx, again); err != nil || status(again) != "invalid" {
		t.Errorf("cancel: %v, %s", err, status(again))
	}
	if err := e.s.CancelOwn(e.ctx, again); !errors.Is(err, ErrNotOffered) {
		t.Errorf("cancel twice: %v", err)
	}
	if err := e.s.CancelOwn(e.ctx, invoice); !errors.Is(err, ErrNotOffered) || status(invoice) != "pending" {
		t.Errorf("cancel an order open at 11Pay: %v", err)
	}
	stale := *fresh // read before the team confirmed it
	if _, err := e.s.ConfirmManual(e.ctx, fresh.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.CancelOwn(e.ctx, &stale); !errors.Is(err, ErrNotOffered) || status(fresh) != "paid" {
		t.Errorf("cancel a paid order: %v, %s", err, status(fresh))
	}
}

func (e *sales) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *sales) num(q string, args ...any) (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.ctx, q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *sales) reseller() int64 {
	return int64(e.num(`INSERT INTO admins (username, email, password, role, group_id) VALUES ($1, $1 || '@example.test', 'x', 'reseller', (SELECT min(id) FROM reseller_groups)) RETURNING id`,
		"rs"+strings.ToLower(randomToken(6))))
}

func (e *sales) confirm(o *store.Order) *store.Order {
	e.t.Helper()
	err := e.s.fulfil(e.ctx, o)
	done, _ := e.s.st.OrderByID(e.ctx, o.ID)
	if err != nil || done.Status != "paid" {
		e.t.Fatalf("not delivered: %+v %v", done, err)
	}
	return done
}

// upgradeOf is the difference (cents, tenths of a credit) of renewing u with pkg.
func (e *sales) upgradeOf(f *store.Storefront, u *store.User, pkg int, seller *int64) (int, int) {
	e.t.Helper()
	due, err := e.s.st.RenewalDue(e.ctx, u.ID, store.RenewalWith{PackageID: &pkg}, store.RenewalPricing{Front: f, Cur: e.s.Currencies(e.ctx), Seller: seller}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return due.Cents, int(due.Credits)
}

// resellerRenewal is a renewal with pkg sold in the reseller's storefront f
// (6 credits for the period).
func (e *sales) resellerRenewal(f *store.Storefront, u *store.User, pkg int) *store.Order {
	e.t.Helper()
	at := time.Now().Truncate(time.Microsecond)
	due, err := e.s.st.RenewalDue(e.ctx, u.ID, store.RenewalWith{PackageID: &pkg}, store.RenewalPricing{Front: f, Cur: e.s.Currencies(e.ctx), Seller: f.OwnerID}, at)
	if err != nil {
		e.t.Fatal(err)
	}
	o, err := e.s.st.CreateOrder(e.ctx, &store.Order{Ref: randomToken(18), Kind: "renew", UserID: &u.ID, PackageID: &pkg, Days: 30, AmountCents: 2500 + due.Cents,
		Currency: "EUR", Method: "manual", SellerID: f.OwnerID, Credits: 60 + due.Credits, UpgradeCents: due.Cents, UpgradeCredits: due.Credits, PricedAt: &at, PricedLine: due.State, PricedTerms: due.Terms})
	if err != nil {
		e.t.Fatal(err)
	}
	return o
}

// TestTwoUpgradesPaid: two open renewals to the bigger package, both paid:
// both extend the line, and the seller is told how much of the second was
// the difference the first one had paid already.
func TestTwoUpgradesPaid(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	u := e.line("twice", small, 1, inDays(300))
	a, b := e.renew(u, CheckoutRequest{PackageID: big}), e.renew(u, CheckoutRequest{PackageID: big})
	if done := e.confirm(a); done.UpgradeCents != 15000 || done.DeliveryNote != "" {
		t.Errorf("the first: difference %d, note %q", done.UpgradeCents, done.DeliveryNote)
	}
	if done := e.confirm(b); done.DeliveryNote != "too_much:15000" {
		t.Errorf("the second: note %q, want too_much:15000", done.DeliveryNote)
	}
	if left := time.Until(*e.user(u.ID).ExpDate).Hours() / 24; left < 355 || left > 365 {
		t.Errorf("%.0f days left after both", left)
	}
	// with a percent coupon the buyer paid that much less of it
	coupon := e.num(`INSERT INTO coupons (code, kind, value) VALUES ($1, 'percent', 10) RETURNING id`, "TEN"+strings.ToUpper(randomString(6, userChars)))
	u = e.line("twicecoupon", small, 1, inDays(300))
	a, b = e.renew(u, CheckoutRequest{PackageID: big}), e.renew(u, CheckoutRequest{PackageID: big})
	e.exec(`UPDATE orders SET coupon_id = $2, coupon_percent = true, discount_cents = 1750, amount_cents = 15750 WHERE id = $1`, b.ID, coupon)
	e.confirm(a)
	if done := e.confirm(b); done.DeliveryNote != "too_much:13500" {
		t.Errorf("with a coupon: note %q, want too_much:13500", done.DeliveryNote)
	}
}

// TestUpgradeCreditsOnce: the reseller pays the difference in credits for the
// first of two such renewals only.
func TestUpgradeCreditsOnce(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	e.exec(`UPDATE admins SET credits = 10000 WHERE id = $1`, seller)
	u := e.line("oncecr", small, 1, inDays(15))
	e.exec(`UPDATE users SET owner_id = $2 WHERE id = $1`, u.ID, seller)
	f := &store.Storefront{OwnerID: &seller, Currency: "EUR"}
	var orders []*store.Order
	for range 2 {
		orders = append(orders, e.resellerRenewal(f, u, big))
	}
	balance := func() int { return e.num(`SELECT credits FROM admins WHERE id = $1`, seller) }
	in := store.RenewalPricing{Front: f, Cur: e.s.Currencies(e.ctx), Seller: &seller}
	if _, _, err := e.s.st.FulfilOrder(e.ctx, orders[0].ID, nil, nil, nil, in); err != nil || balance() != 10000-60-20 {
		t.Fatalf("after the first: %d, %v", balance(), err)
	}
	done, _, err := e.s.st.FulfilOrder(e.ctx, orders[1].ID, nil, nil, nil, in)
	if err != nil || balance() != 10000-60-20-60 || done.Credits != 60 || done.DeliveryNote != "too_much:750" {
		t.Errorf("after the second: %d, %+v, %v", balance(), done, err)
	}
	// also when the storefront is gone: the order kept its prices
	u = e.line("oncegone", small, 1, inDays(15))
	a, b := e.resellerRenewal(f, u, big), e.resellerRenewal(f, u, big)
	e.confirm(a)
	if done := e.confirm(b); balance() != 10000-3*60-20-60-20 || done.DeliveryNote != "too_much:750" {
		t.Errorf("without the storefront: %d, note %q", balance(), done.DeliveryNote)
	}
}

// TestMoreTimeNote: the note says that the difference would be higher now,
// whatever makes the package bigger; time that just passes until the money
// comes, or a changed price, leaves none.
func TestMoreTimeNote(t *testing.T) {
	e := newSales(t)
	small, big := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 1, 2500, 0)
	one, two := e.num(`INSERT INTO bouquets (name) VALUES ('one' || random()) RETURNING id`), e.num(`INSERT INTO bouquets (name) VALUES ('two' || random()) RETURNING id`)
	e.exec(`INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $3), ($2, $3), ($2, $4)`, small, big, one, two)
	line := func(name string, days int) *store.User {
		u := e.line(name, small, 1, inDays(days))
		e.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, one)
		return u
	}
	u := line("morebq", 1)
	o := e.renew(u, CheckoutRequest{PackageID: big})
	e.exec(`UPDATE users SET exp_date = now() + interval '1 year' WHERE id = $1`, u.ID)
	if done := e.confirm(o); done.DeliveryNote != "more_time" {
		t.Errorf("more channels for a year, paid %d for them: note %q", done.UpgradeCents, done.DeliveryNote)
	}
	// six days pass until the money comes
	for i, days := range []int{3, 20} {
		u = line("waits"+strconv.Itoa(i), days)
		o = e.renew(u, CheckoutRequest{PackageID: big})
		e.pass(o, 6)
		if done := e.confirm(o); done.DeliveryNote != "" {
			t.Errorf("%d days left, paid 6 days later: note %q", days, done.DeliveryNote)
		}
	}
	// the operator changes the price meanwhile: the buyer paid what was shown
	u = line("newprice", 20)
	o = e.renew(u, CheckoutRequest{PackageID: big})
	e.exec(`UPDATE packages SET price_cents = 9900 WHERE id = $1`, big)
	if done := e.confirm(o); done.DeliveryNote != "" {
		t.Errorf("a new price: note %q", done.DeliveryNote)
	}
}

// TestUnpricedOldPackage: a line whose package has no price in the shop
// counts as having the part of the new price its connections are for the
// customer's money; the reseller pays by the package's own credits.
func TestUnpricedOldPackage(t *testing.T) {
	e := newSales(t)
	small, big, wide := e.pkg("Small", 30, 1, 0, 0), e.pkg("Big", 30, 1, 2500, 0), e.pkg("Wide", 30, 2, 2500, 0)
	e.exec(`UPDATE packages SET credits = CASE id WHEN $1 THEN 20 ELSE 60 END`, small)
	seller := e.reseller()
	u := e.line("unpriced", small, 1, inDays(300))
	for pkg, want := range map[int][2]int{big: {0, 400}, wide: {12500, 400}} {
		cents, credits := e.upgradeOf(&store.Storefront{OwnerID: &seller, Currency: "EUR"}, u, pkg, &seller)
		if cents != want[0] || credits != want[1] {
			t.Errorf("package %d: %d cents, %d tenths of a credit; want %v", pkg, cents, credits, want)
		}
	}
}

// TestNeverExpiresUntouched: a paid renewal of a line that never expires
// (any more) changes nothing of the line.
func TestNeverExpiresUntouched(t *testing.T) {
	e := newSales(t)
	small := e.pkg("Small", 30, 1, 1000, 300)
	u := e.line("keepextra", small, 3, inDays(30))
	e.exec(`UPDATE users SET extra_connections = 2 WHERE id = $1`, u.ID)
	o := e.renew(e.user(u.ID), CheckoutRequest{PackageID: small})
	e.exec(`UPDATE users SET exp_date = NULL WHERE id = $1`, u.ID)
	done := e.confirm(o)
	if now := e.user(u.ID); done.DeliveryNote != "never_expires" || now.ExtraConnections != 2 || now.MaxConnections != 3 || now.ExpDate != nil {
		t.Errorf("note %q, extra %d, connections %d", done.DeliveryNote, now.ExtraConnections, now.MaxConnections)
	}
	s, b := e.restream(10, 1000), e.restream(500, 30000)
	u = e.restreamLineOf("keeprs", s, 10, 30)
	o = e.renew(u, CheckoutRequest{PackageID: b, Months: 1})
	e.exec(`UPDATE users SET exp_date = NULL WHERE id = $1`, u.ID)
	done = e.confirm(o)
	if now := e.user(u.ID); done.DeliveryNote != "never_expires" || now.MaxConnections != 10 || *now.RestreamPackageID != s {
		t.Errorf("restream: note %q, connections %d, package %d", done.DeliveryNote, now.MaxConnections, *now.RestreamPackageID)
	}
}

// pass lets days go by before an order is paid.
func (e *sales) pass(o *store.Order, days int) {
	e.exec(`UPDATE users SET exp_date = exp_date - make_interval(days => $2) WHERE id = $1`, *o.UserID, days)
	e.exec(`UPDATE orders SET created_at = created_at - make_interval(days => $2), priced_at = priced_at - make_interval(days => $2) WHERE id = $1`, o.ID, days)
}

func (e *sales) restream(conns, cents int) int {
	e.exec(`UPDATE billing_config SET restream_enabled = true WHERE id = 1`)
	id := e.num(`INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop) VALUES ('Restream ' || $1::int, $1, $2, true, true) RETURNING id`, conns, cents)
	e.t.Cleanup(func() { _, _ = e.pool.Exec(e.ctx, `UPDATE restream_packages SET enabled = false WHERE id = $1`, id) })
	return id
}

func (e *sales) restreamLineOf(name string, pkg, conns, days int) *store.User {
	u := e.line(name, e.pkg("Line "+name, 30, 1, 1000, 0), conns, inDays(days))
	e.exec(`UPDATE users SET kind = 'restream', package_id = NULL, restream_package_id = $2 WHERE id = $1`, u.ID, pkg)
	return e.user(u.ID)
}

// TestRestreamUpgrade: a restream line renewed with a bigger package pays the
// difference for the time left too, shown before the order; a smaller or the
// same one costs its price.
func TestRestreamUpgrade(t *testing.T) {
	e := newSales(t)
	s, b := e.restream(10, 1000), e.restream(500, 30000)
	one := e.num(`INSERT INTO bouquets (name) VALUES ('rs' || random()) RETURNING id`)
	some := e.restream(10, 2500)
	e.exec(`INSERT INTO restream_package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, some, one)
	every := e.restream(10, 4000)
	for i, c := range []struct {
		name          string
		old, conns    int
		new, months   int
		upgrade, sums int
	}{
		{"bigger", s, 10, b, 1, 29000 * 6, 30000 + 29000*6},
		{"the same", s, 10, s, 1, 0, 1000},
		{"smaller", b, 500, s, 1, 0, 1000},
		{"every channel instead of some", some, 10, every, 1, 1500 * 6, 4000 + 1500*6},
	} {
		u := e.restreamLineOf("rsup"+strconv.Itoa(i), c.old, c.conns, 180)
		if c.old == some {
			e.exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, u.ID, one)
		}
		req := CheckoutRequest{PackageID: c.new, Months: c.months}
		q, err := e.s.Quote(e.ctx, nil, u, req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		shown := 0
		for _, it := range q.Items {
			if it.Type == "upgrade" {
				shown = it.Cents
			}
		}
		o := e.renew(u, req)
		if shown != c.upgrade || q.Total != c.sums || o.AmountCents != q.Total || o.UpgradeCents != c.upgrade {
			t.Errorf("%s: shown %d of %d, ordered %d of %d; want %d of %d", c.name, shown, q.Total, o.UpgradeCents, o.AmountCents, c.upgrade, c.sums)
		}
		if done := e.confirm(o); done.DeliveryNote != "" || *e.user(u.ID).RestreamPackageID != c.new {
			t.Errorf("%s: note %q", c.name, done.DeliveryNote)
		}
	}
	// a trial that is renewed is a paid line from then on
	u := e.restreamLineOf("rstrial", s, 10, 5)
	e.exec(`UPDATE users SET is_trial = true WHERE id = $1`, u.ID)
	e.confirm(e.renew(e.user(u.ID), CheckoutRequest{PackageID: s, Months: 6}))
	if u = e.user(u.ID); u.IsTrial {
		t.Error("still a trial after a paid renewal")
	}
	if q, err := e.s.Quote(e.ctx, nil, u, CheckoutRequest{PackageID: b, Months: 1}); err != nil || q.Total < 150000 {
		t.Errorf("a renewed trial moves to the bigger package for %+v, %v", q, err)
	}
}

// TestFirstOnlyRace: two first orders confirmed at the same moment: one of
// them always carries the note.
func TestFirstOnlyRace(t *testing.T) {
	e := newSales(t)
	welcome := e.pkg("Welcome", 30, 1, 100, 0)
	e.exec(`UPDATE packages SET first_only = true WHERE id = $1`, welcome)
	missed := 0
	for i := range 20 {
		c, err := e.s.st.CreateCustomer(e.ctx, "race"+strconv.Itoa(i)+"@example.test", "", "x", "en", true, "198.51.100.9")
		if err != nil {
			t.Fatal(err)
		}
		var orders [2]*store.Order
		for j := range orders {
			if orders[j], err = e.s.ShopOrder(e.ctx, c, CheckoutRequest{Kind: "line", PackageID: welcome}, Pay{Method: "manual"}, "", ""); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		for _, o := range orders {
			wg.Go(func() {
				if _, err := e.s.ConfirmManual(e.ctx, o.ID); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n := e.num(`SELECT count(*) FROM orders WHERE customer_id = $1 AND delivery_note = 'first_only'`, c.ID); n != 1 {
			missed++
		}
	}
	if missed > 0 {
		t.Errorf("%d of 20 pairs without exactly one note", missed)
	}
}

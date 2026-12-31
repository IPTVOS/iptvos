package billing

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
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
	pkg, err := e.s.st.PackageByID(e.ctx, big)
	if err != nil {
		t.Fatal(err)
	}
	f := &store.Storefront{OwnerID: &seller, Currency: "EUR"}
	cents, credits, err := e.s.renewUpgrade(e.ctx, f, u, pkg, 0, e.s.Currencies(e.ctx), &seller)
	if err != nil || cents != 750 || credits != 20 { // (6 − 2) × 15/30 credits
		t.Fatalf("%d cents, %s credits, %v; want 750, 2", cents, credits, err)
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

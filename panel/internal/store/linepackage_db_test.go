package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func testPackage(t *testing.T, ctx context.Context, st *store.Store, pool *pgxpool.Pool, name string, days, conns, credits int) *store.Package {
	t.Helper()
	var id int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, enabled) VALUES ($1, $2, $3, $4, true) RETURNING id`,
		name, days, conns, int64(credit.Whole(int64(credits)))).Scan(&id); err != nil {
		t.Fatal(err)
	}
	p, err := st.PackageByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func testLine(t *testing.T, ctx context.Context, st *store.Store, name string, p *store.Package, left time.Duration, owner int64) *store.User {
	t.Helper()
	nu := store.NewUser{Username: name, PasswordHash: "x", Status: "active", LangPreference: "en", MaxConnections: 1, OwnerID: &owner}
	if p != nil {
		nu.PackageID, nu.MaxConnections, nu.BouquetIDs = &p.ID, p.MaxConnections, p.BouquetIDs
	}
	if left != 0 {
		exp := time.Now().Add(left)
		nu.ExpDate = &exp
	}
	u, err := st.CreateUser(ctx, nu, nil)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// TestExtendPaysTheUpgrade: a renewal with a bigger package costs its period
// and the difference for the time the line still has; the same package, a
// smaller one, an expired line and a trial cost the period only.
func TestExtendPaysTheUpgrade(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "upg-reseller", "reseller", nil, 1000000)
	small := testPackage(t, ctx, st, pool, "Small", 30, 1, 2)
	big := testPackage(t, ctx, st, pool, "Big", 30, 3, 6)
	year := testPackage(t, ctx, st, pool, "Year", 360, 1, 12)
	unlimited := testPackage(t, ctx, st, pool, "Unlimited", 30, 0, 10)
	const day = 24 * time.Hour
	pay := func(id int64, p *store.Package) credit.Amount {
		t.Helper()
		c := &store.LineCharge{AccountID: me, Credits: p.Credits, Reason: "line_extend", ActorID: &me}
		before := balance(t, ctx, pool, me)
		if _, err := st.ExtendUser(ctx, id, p.DurationDays, p, c); err != nil {
			t.Fatal(err)
		}
		if took := before - balance(t, ctx, pool, me); took != c.Credits {
			t.Errorf("the charge says %s, the account paid %s", c.Credits, took)
		}
		return c.Credits
	}
	for _, c := range []struct {
		name string
		old  *store.Package
		new  *store.Package
		left time.Duration
		want credit.Amount
	}{
		{"same package", small, small, 300 * day, credit.Whole(2)},
		{"bigger package, 15 days left", small, big, 15 * day, credit.Whole(6 + 2)},
		{"bigger package, 300 days left", small, big, 300 * day, credit.Whole(6 + 40)},
		{"bigger package, expired", small, big, -day, credit.Whole(6)},
		{"smaller package", big, small, 300 * day, credit.Whole(2)},
		{"yearly renewed by a month of the same", year, small, 60 * day, credit.Whole(2)},
		{"to unlimited", big, unlimited, 15 * day, credit.Whole(10 + 2)},
		{"from unlimited", unlimited, big, 15 * day, credit.Whole(6)},
		// no package to compare with: the connections the line has are its part of the new price
		{"no package, same connections", nil, small, 300 * day, credit.Whole(2)},
		{"no package, 1 of 3 connections", nil, big, 15 * day, credit.Whole(6 + 2)},
	} {
		u := testLine(t, ctx, st, "upg "+c.name, c.old, c.left, me)
		quote, err := st.QuoteLines(ctx, []int64{me}, []int64{u.ID}, "extend", c.new, me, c.new.Credits)
		if err != nil || len(quote) != 1 {
			t.Fatalf("%s: quote %v %v", c.name, quote, err)
		}
		got := pay(u.ID, c.new)
		if got != c.want {
			t.Errorf("%s: %s credits, want %s", c.name, got, c.want)
		}
		if quote[0].Total() != got {
			t.Errorf("%s: shown %s, paid %s", c.name, quote[0].Total(), got)
		}
	}

	// a trial that becomes a line: the period only
	u := testLine(t, ctx, st, "upg trial", small, 15*day, me)
	if _, err := pool.Exec(ctx, `UPDATE users SET is_trial = true WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if got := pay(u.ID, big); got != credit.Whole(6) {
		t.Errorf("trial: %s credits, want 6", got)
	}

	// too few credits for the difference: nothing changes
	poor := account(t, ctx, pool, "upg-poor", "reseller", nil, 70)
	u = testLine(t, ctx, st, "upg poor", small, 15*day, poor)
	if _, err := st.ExtendUser(ctx, u.ID, 30, big, &store.LineCharge{AccountID: poor, Credits: big.Credits, Reason: "line_extend"}); err != store.ErrInsufficientCredits {
		t.Errorf("7 credits for 8: %v", err)
	}
	if now, _ := st.UserByID(ctx, u.ID); now.MaxConnections != 1 || !now.ExpDate.Equal(*u.ExpDate) {
		t.Errorf("a refused renewal changed the line: %+v", now)
	}
}

func balance(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id int64) credit.Amount {
	t.Helper()
	var c credit.Amount
	if err := pool.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1`, id).Scan(&c); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestExtendNeverExpires: a line without an end date is not turned into one
// that ends.
func TestExtendNeverExpires(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "never-reseller", "reseller", nil, 1000)
	p := testPackage(t, ctx, st, pool, "Never", 30, 2, 2)
	u := testLine(t, ctx, st, "never-line", nil, 0, me)
	_, err := st.ExtendUser(ctx, u.ID, 30, p, &store.LineCharge{AccountID: me, Credits: p.Credits, Reason: "line_extend"})
	if err != store.ErrNeverExpires {
		t.Errorf("extend: %v", err)
	}
	now, _ := st.UserByID(ctx, u.ID)
	if now.ExpDate != nil || now.MaxConnections != 1 {
		t.Errorf("the line changed: %+v", now)
	}
	if b := balance(t, ctx, pool, me); b != credit.Whole(100) {
		t.Errorf("credits taken: %s left", b)
	}
}

// TestUnlimitedWithExtraConnections: a line of an unlimited package stays
// unlimited, whatever extra connections it carries.
func TestUnlimitedWithExtraConnections(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "unl-reseller", "reseller", nil, 1000)
	small := testPackage(t, ctx, st, pool, "Unl small", 30, 1, 2)
	unlimited := testPackage(t, ctx, st, pool, "Unl", 30, 0, 4)
	u := testLine(t, ctx, st, "unl-line", small, 24*time.Hour, me)
	if _, err := pool.Exec(ctx, `UPDATE users SET extra_connections = 2, max_connections = 3 WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if now, err := st.ExtendUser(ctx, u.ID, 30, unlimited, nil); err != nil || now.MaxConnections != 0 {
		t.Errorf("extended with an unlimited package: %d connections, %v", now.MaxConnections, err)
	}
	if now, err := st.ExtendUser(ctx, u.ID, 30, small, nil); err != nil || now.MaxConnections != 3 {
		t.Errorf("back to one plus two extra: %d connections, %v", now.MaxConnections, err)
	}
	if now, _, err := st.ChangeUserPackage(ctx, u.ID, unlimited, nil, 0, nil); err != nil || now.MaxConnections != 0 {
		t.Errorf("changed to an unlimited package: %d connections, %v", now.MaxConnections, err)
	}
}

// TestLedgerTotalsPerCurrency: money in different currencies is not added up.
func TestLedgerTotalsPerCurrency(t *testing.T) {
	st, pool, ctx := sfDB(t)
	me := account(t, ctx, pool, "cur-reseller", "reseller", nil, 0)
	for _, g := range []struct {
		cents int64
		cur   string
	}{{1000, "EUR"}, {250, "EUR"}, {4000, "TRY"}} {
		if _, err := st.AdjustCredits(ctx, me, store.Grant{Amount: credit.Whole(1), ValueCents: &g.cents, Currency: g.cur}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AdjustCredits(ctx, me, store.Grant{Amount: credit.Whole(1)}); err != nil { // a gift
		t.Fatal(err)
	}
	tot, err := st.LedgerTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tot.Values) != 2 || tot.Values[0] != (store.LedgerMoney{Currency: "TRY", Cents: 4000}) || tot.Values[1] != (store.LedgerMoney{Currency: "EUR", Cents: 1250}) {
		t.Fatalf("values: %+v", tot.Values)
	}
}

// TestOrderPages: the order list goes back past its first page.
func TestOrderPages(t *testing.T) {
	st, _, ctx := sfDB(t)
	for i := range 5 {
		if _, err := st.CreateOrder(ctx, &store.Order{Ref: "page-order-" + string(rune('a'+i)), Kind: "line", LineKind: "line", Days: 30, AmountCents: 100, Currency: "EUR", Method: "manual"}); err != nil {
			t.Fatal(err)
		}
	}
	var seen []int64
	before := int64(0)
	for range 4 {
		list, err := st.ListOrders(ctx, store.OrderFilter{Limit: 2, BeforeID: before})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 0 {
			break
		}
		for _, o := range list {
			if before != 0 && o.ID >= before {
				t.Fatalf("order %d after %d", o.ID, before)
			}
			seen, before = append(seen, o.ID), o.ID
		}
	}
	if len(seen) != 5 {
		t.Fatalf("saw %v", seen)
	}
}

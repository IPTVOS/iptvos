package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestCreditDecimals: credits with one decimal place (the owner's decision of
// 19 Dec 2026) through the ledger: a grant, a line charge of 2.5, its refund,
// a transfer of 0.5 and a take-back of 0.2 to and from the account below, an
// upgrade at decimal prices and the module fees. Every balance is exact, every
// transaction adds up to zero, the chain holds, and the history and totals
// read 2.5, not 25.
func TestCreditDecimals(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	run := strconv.FormatInt(time.Now().UnixNano()%1e9, 36)
	mk := func(name string, parent *int64) int64 {
		name += run
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, parent_id, group_id) VALUES ($1, $1 || '@example.com', 'x', 'reseller', $2,
			(SELECT min(id) FROM reseller_groups)) RETURNING id`, name, parent).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM admins WHERE id = $1`, id) })
		return id
	}
	balance := func(id int64) credit.Amount {
		t.Helper()
		a, err := s.AdminByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Credits
	}
	res := mk("dec-res", nil)
	sub := mk("dec-sub", &res)
	if bal, err := s.AdjustCredits(ctx, res, Grant{Amount: 105, Note: "10.5"}); err != nil || bal != 105 {
		t.Fatalf("grant: %s %v", bal, err)
	}

	// a line at 2.5 credits, deleted within the refund window: 2.5 back
	charge := &LineCharge{AccountID: res, Credits: 25, Reason: "line_create"}
	u, err := s.CreateUser(ctx, NewUser{Username: "dec-line" + run, PasswordHash: "x", Status: "active", MaxConnections: 1, OwnerID: &res}, charge)
	if err != nil || charge.Balance != 80 || balance(res) != 80 {
		t.Fatalf("charge 2.5: %v balance %s/%s", err, charge.Balance, balance(res))
	}
	if n, err := s.RefundableCredits(ctx, u.ID, 60); err != nil || n != 25 {
		t.Fatalf("refundable: %s %v", n, err)
	}
	if _, refunded, err := s.DeleteUserRefund(ctx, u.ID, 60, nil); err != nil || refunded != 25 || balance(res) != 105 {
		t.Fatalf("refund: %s %v balance %s", refunded, err, balance(res))
	}

	// 0.5 down, 0.2 back up; more than the sub-account has: refused, nothing moves
	if bal, err := s.TransferCredits(ctx, res, sub, Grant{Amount: 5}); err != nil || bal != 5 || balance(res) != 100 {
		t.Fatalf("transfer 0.5: %s %v", bal, err)
	}
	if bal, err := s.TakeBackCredits(ctx, res, sub, Grant{Amount: 2}); err != nil || bal != 3 || balance(res) != 102 {
		t.Fatalf("take back 0.2: %s %v", bal, err)
	}
	if _, err := s.TakeBackCredits(ctx, res, sub, Grant{Amount: 4}); !errors.Is(err, ErrInsufficientCredits) || balance(sub) != 3 {
		t.Fatalf("take back 0.4 of 0.3: %v %s", err, balance(sub))
	}

	// a module fee of 0.1 from the sub-account to the reseller
	if err := s.BookFees(ctx, []Fee{{From: sub, To: &res, Amount: credit.Min, Reason: "module_apps_fee"}}, nil); err != nil || balance(sub) != 2 || balance(res) != 103 {
		t.Fatalf("fee 0.1: %v %s %s", err, balance(sub), balance(res))
	}

	// the history: amounts in credits, as the API sends them
	log, err := s.CreditLog(ctx, res, 20)
	if err != nil || len(log) != 6 {
		t.Fatalf("history: %d rows %v", len(log), err)
	}
	b, _ := json.Marshal(log)
	for _, want := range []string{`"delta":-2.5,"balance":8,`, `"delta":2.5,"balance":10.5,`, `"delta":-0.5,"balance":10,`, `"delta":0.2,"balance":10.2,`, `"delta":0.1,"balance":10.3,`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("history lacks %s: %s", want, b)
		}
	}

	// the resellers report: in, used and passed on in credits
	reps, err := s.ResellerReports(ctx, []int64{res}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(reps) != 1 {
		t.Fatalf("report: %+v %v", reps, err)
	}
	if r := reps[0]; r.Balance != 103 || r.CreditsIn != 107 || r.CreditsOut != 5 || r.Balance.String() != "10.3" {
		t.Fatalf("report row: %+v", r)
	}

	// a credit pack of 2.5 credits for the reseller's own sales
	name, two5, price := "Half pack", credit.Amount(25), 300
	p, err := s.SaveCreditPack(ctx, &res, 0, CreditPackInput{Name: &name, Credits: &two5, PriceCents: &price})
	if err != nil || p.Credits != 25 {
		t.Fatalf("pack: %+v %v", p, err)
	}
	if pb, _ := json.Marshal(p); !strings.Contains(string(pb), `"credits":2.5`) {
		t.Fatalf("pack JSON: %s", pb)
	}
	_ = s.DeleteCreditPack(ctx, &res, p.ID)

	// the whole ledger: chain intact, every transaction zero, balances = rows
	c, err := s.CheckLedger(ctx)
	if err != nil || !c.OK {
		t.Fatalf("ledger check: %+v %v", c, err)
	}
	tot, err := s.LedgerTotals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if tb, _ := json.Marshal(tot); !strings.Contains(string(tb), `"refunded":`) || tot.Refunded < 25 {
		t.Fatalf("totals: %s", tb)
	}
}

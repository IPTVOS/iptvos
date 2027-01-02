package account

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestLineAddonsOfTheOwnLine: a line's login sees and buys add-ons of its own
// line only; the order shows the buyer what it paid, not what it costs a
// seller; somebody of the team who looks at the page orders nothing.
func TestLineAddonsOfTheOwnLine(t *testing.T) {
	p := newSelfPanel(t)
	ctx, pool := context.Background(), p.h.st.Pool()
	p.h.bill = billing.New(p.h.st, p.c, nil, p.h.set, p.h.b, p.h.log, nil, "")
	num := func(q string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE billing_config SET manual_enabled = true, renew_enabled = true, currency = 'EUR' WHERE id = 1`)
	sfx := words.Digits(9)
	own, extra := num(`INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "own"+sfx), num(`INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "extra"+sfx)
	pkg := num(`INSERT INTO packages (name, duration_days, max_connections, enabled, in_shop, price_cents) VALUES ($1, 30, 1, true, true, 1000) RETURNING id`, "Base"+sfx)
	sports := num(`INSERT INTO packages (name, duration_days, max_connections, enabled, price_cents, credits, is_addon) VALUES ($1, 30, 1, true, 900, 30, true) RETURNING id`, "Sports"+sfx)
	exec(`INSERT INTO package_bouquets (package_id, bouquet_id) VALUES ($1, $2)`, sports, extra)
	exp := time.Now().Add(9*24*time.Hour + time.Hour)
	other, err := p.h.st.CreateUser(ctx, store.NewUser{Username: "other" + sfx, PasswordHash: "x", Status: "active", MaxConnections: 1, PackageID: &pkg, ExpDate: &exp, BouquetIDs: []int{own}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec(`DELETE FROM orders WHERE user_id = ANY($1)`, []int64{p.u.ID, other.ID})
		exec(`DELETE FROM users WHERE id = $1`, other.ID)
		exec(`UPDATE users SET package_id = NULL WHERE id = $1`, p.u.ID)
		exec(`DELETE FROM packages WHERE id = ANY($1)`, []int{pkg, sports})
		exec(`DELETE FROM bouquets WHERE id = ANY($1)`, []int{own, extra})
	})
	exec(`UPDATE users SET package_id = $2, exp_date = $3 WHERE id = $1`, p.u.ID, pkg, exp)
	exec(`INSERT INTO user_bouquets (user_id, bouquet_id) VALUES ($1, $2)`, p.u.ID, own)
	_ = p.c.DropUser(ctx, p.u)

	body := `{"line_addon_ids":[` + strconv.Itoa(sports) + `],"method":"manual"}`
	var v struct {
		Offers []struct{ ID, Cents, Days int }
	}
	if w := p.do("GET", p.line("/line-addons"), ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil ||
		len(v.Offers) == 0 || strings.Contains(w.Body.String(), "credits") {
		t.Fatalf("what the line can buy: %d %s", w.Code, w.Body)
	}
	theirs := "/api/account/lines/" + strconv.FormatInt(other.ID, 10) + "/line-addons"
	if w := p.do("GET", theirs, ""); w.Code != http.StatusNotFound {
		t.Errorf("another line's add-ons: %d", w.Code)
	}
	for _, q := range []string{"", "?quote=1"} {
		if w := p.do("POST", theirs+q, body); w.Code != http.StatusNotFound {
			t.Errorf("add-ons for another line: %d %s", w.Code, w.Body)
		}
	}
	if w := p.do("POST", p.line("/line-addons?quote=1"), body); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total_cents":300`) {
		t.Errorf("the price: %d %s", w.Code, w.Body)
	}
	if n := num(`SELECT count(*) FROM orders WHERE user_id = $1`, p.u.ID); n != 0 {
		t.Errorf("%d orders after a price", n)
	}
	if w := p.do("POST", p.line("/line-addons"), body); w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"amount_cents":300`) || strings.Contains(w.Body.String(), "credits") {
		t.Errorf("the order: %d %s", w.Code, w.Body)
	}
	if w := p.do("POST", p.line("/line-addons"), `{"line_addon_ids":[]}`); w.Code < 400 || w.Code >= 500 {
		t.Errorf("an order for nothing: %d", w.Code)
	}
	// the team's view of the page
	if err := p.c.KVSet(ctx, accountByKey(p.cookie.Value), "ann", time.Hour); err != nil {
		t.Fatal(err)
	}
	if w := p.do("POST", p.line("/line-addons"), body); w.Code != http.StatusForbidden {
		t.Errorf("ordered by somebody who only looks: %d", w.Code)
	}
}

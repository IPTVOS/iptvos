package billing

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestQuoteCredits: a quote for credits says what buying them would: the
// packs of the seller above, the operator's coupons on the operator's packs.
func TestQuoteCredits(t *testing.T) {
	s, pool := dbService(t)
	ctx := context.Background()
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	acc := func(name string, parent *int64) *store.Admin {
		a, err := s.st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: store.RoleReseller, Lang: "en", ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	top := acc("top", nil)
	sub := acc("sub", &top.ID)
	code := "Q" + strconv.FormatInt(time.Now().UnixNano()%1e9, 10)
	pack := func(owner *int64) int {
		var id int
		if err := pool.QueryRow(ctx, `INSERT INTO credit_packs (name, credits, price_cents, owner_id) VALUES ('Q', $1, 500, $2) RETURNING id`, credit.Whole(10), owner).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	own, tops := pack(nil), pack(&top.ID)
	if _, err := pool.Exec(ctx, `INSERT INTO coupons (code, kind, value, scope) VALUES ($1, 'percent', 50, 'all')`, code); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM coupons WHERE code = $1`, code)
		_, _ = pool.Exec(ctx, `DELETE FROM credit_packs WHERE id IN ($1, $2)`, own, tops)
		_, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, sub.ID)
		_, _ = pool.Exec(ctx, `DELETE FROM admins WHERE id = $1`, top.ID)
	})
	for _, c := range []struct {
		name  string
		pack  int
		buyer *store.Admin
		want  Quote
	}{
		{"the operator's pack", own, top, Quote{Valid: true, Price: 500, Discount: 250, Total: 250}},
		{"the pack of the account above", tops, sub, Quote{Price: 500, Total: 500}},
		{"a pack of another seller", tops, top, Quote{}},
		{"the operator's pack below a reseller", own, sub, Quote{}},
	} {
		if q := s.QuoteCoupon(ctx, code, "credits", c.pack, store.Order{AccountID: &c.buyer.ID, SellerID: c.buyer.ParentID}); q != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, q, c.want)
		}
	}
}

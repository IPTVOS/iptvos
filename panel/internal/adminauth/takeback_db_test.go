package adminauth

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// accountEnv is the service on a test database, with a way to make accounts.
func accountEnv(t *testing.T) (context.Context, *pgxpool.Pool, *store.Store, *Service, func(string, string, *int64) *store.Admin) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	st := store.New(pool)
	s := &Service{st: st, b: b, log: i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))}
	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	return ctx, pool, st, s, func(name, role string, parent *int64) *store.Admin {
		a, err := st.CreateAdmin(ctx, store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en", ParentID: parent})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
}

// TestTakeBackIsNotUse: credits the account above takes back are neither spent
// nor passed on: the light, the margin and the report leave them out. What a
// reseller gives on still counts.
func TestTakeBackIsNotUse(t *testing.T) {
	ctx, pool, st, _, account := accountEnv(t)
	top := account("ttop", store.RoleReseller, nil)
	sub := account("tsub", store.RoleReseller, &top.ID)
	if _, err := st.AdjustCredits(ctx, top.ID, store.Grant{Amount: credit.Whole(200)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TransferCredits(ctx, top.ID, sub.ID, store.Grant{Amount: credit.Whole(100)}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.TakeBackCredits(ctx, top.ID, sub.ID, store.Grant{Amount: credit.Whole(95)}); err != nil {
		t.Fatal(err)
	}
	_, _ = pool.Exec(ctx, `UPDATE admins SET last_login_at = now() WHERE id = $1`, sub.ID)
	h, err := st.AccountHealthOf(ctx, []int64{sub.ID})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := st.SellerMarginOf(ctx, sub.ID)
	reps, _ := st.ResellerReports(ctx, []int64{sub.ID}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if x := h[sub.ID]; x.Light != "green" || m.Sold30 != 0 || reps[0].CreditsOut != 0 {
		t.Fatalf("an account that sold nothing: light %s %v, sold_30d %s, report 'to sub-resellers' %s", x.Light, x.Reasons, m.Sold30, reps[0].CreditsOut)
	}
	if h, err = st.AccountHealthOf(ctx, []int64{top.ID}); err != nil || h[top.ID].Passed30 != credit.Whole(100) {
		t.Errorf("the account above gave 100: %+v, %v", h[top.ID], err)
	}
}

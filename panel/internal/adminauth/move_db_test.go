package adminauth

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The team moves an account with its tree: its prices go, a pause above
// counts at once; not below itself, not with a plan of its own, and no
// reseller moves accounts.
func TestMoveAccount(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	st := store.New(pool)
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	s := &Service{st: st, b: b, log: log}
	planSvc := plans.New(st, nil, log)
	s.SetLinesPausedHook(planSvc.Refresh)

	sfx := strconv.FormatInt(time.Now().UnixNano(), 36)
	account := func(name, role string, parent *store.Admin) *store.Admin {
		t.Helper()
		in := store.NewAdmin{Username: name + sfx, Email: name + sfx + "@example.com", PasswordHash: "x", Role: role, Lang: "en"}
		if parent != nil {
			in.ParentID = &parent.ID
		}
		a, err := st.CreateAdmin(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	team := account("mv-admin", "admin", nil)
	a, other := account("mv-a", "reseller", nil), account("mv-b", "reseller", nil)
	mid := account("mv-mid", "reseller", a)
	low := account("mv-low", "reseller", mid)
	move := func(by, who *store.Admin, parent string) int {
		t.Helper()
		r := httptest.NewRequest("PUT", "/", strings.NewReader(`{"parent_id": `+parent+`}`))
		r.SetPathValue("id", strconv.FormatInt(who.ID, 10))
		w := httptest.NewRecorder()
		s.moveAccount(w, r.WithContext(WithPrincipal(r.Context(), &Principal{Admin: by, Role: by.Role})))
		return w.Code
	}
	id := func(x *store.Admin) string { return strconv.FormatInt(x.ID, 10) }
	above := func(x *store.Admin) string {
		t.Helper()
		ids, err := st.AncestorIDs(ctx, x.ID)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(ids)
	}
	want := func(name string, got, code int, tree string) {
		t.Helper()
		if got != code || above(low) != tree {
			t.Errorf("%s: %d, above the lowest %s; want %d, %s", name, got, above(low), code, tree)
		}
	}
	before := fmt.Sprint([]int64{mid.ID, a.ID})

	var pkg int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled)
		VALUES ($1, 30, 1, $2, false, true) RETURNING id`, "mv"+sfx, credit.Whole(10)).Scan(&pkg); err != nil {
		t.Fatal(err)
	}
	price := map[int]credit.Amount{pkg: credit.Whole(3)}
	for _, x := range []*store.Admin{mid, low} {
		if err := st.SetResellerPrices(ctx, x.ID, price); err != nil {
			t.Fatal(err)
		}
	}
	prices := func(x *store.Admin) int {
		p, _ := st.ResellerPrices(ctx, x.ID)
		return len(p)
	}

	want("by the reseller above", move(a, mid, id(other)), http.StatusForbidden, before)
	want("by itself", move(mid, mid, "null"), http.StatusNotFound, before)
	want("below itself", move(team, mid, id(mid)), http.StatusConflict, before)
	want("below its own tree", move(team, mid, id(low)), http.StatusConflict, before)
	want("below the team", move(team, mid, id(team)), http.StatusBadRequest, before)
	want("no account named", move(team, mid, `"x"`), http.StatusBadRequest, before)
	want("where it is", move(team, mid, id(a)), http.StatusOK, before)
	if prices(mid) != 1 {
		t.Error("prices went without a move")
	}
	if _, err := pool.Exec(ctx, `UPDATE admins SET lines_paused = true WHERE id = $1`, other.ID); err != nil {
		t.Fatal(err)
	}
	want("moved", move(team, mid, id(other)), http.StatusOK, fmt.Sprint([]int64{mid.ID, other.ID}))
	if prices(mid) != 0 || prices(low) != 1 {
		t.Errorf("prices: %d of the moved account, %d of the one below it", prices(mid), prices(low))
	}
	if !planSvc.Suspended(low.ID) {
		t.Error("the pause above does not count")
	}
	want("to the top", move(team, mid, "null"), http.StatusOK, fmt.Sprint([]int64{mid.ID}))
	if planSvc.Suspended(low.ID) {
		t.Error("still paused at the top")
	}
	var plan int
	if err := pool.QueryRow(ctx, `INSERT INTO unlimited_plans (name, max_lines, monthly_credits) VALUES ($1, 10, 1000) RETURNING id`, "mv"+sfx).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	if err := st.StartPlan(ctx, mid.ID, plan, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	want("with a plan of its own", move(team, mid, id(a)), http.StatusConflict, fmt.Sprint([]int64{mid.ID}))
}

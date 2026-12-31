package admin

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestReportDays: the days of the reseller report are the panel's calendar
// days, amounts of different currencies stay apart, and the months count the
// same credits as the table.
func TestReportDays(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st = store.New(pool)
	h.set = settings.New(h.st)
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	was := h.set.Get().Timezone
	if _, err := h.set.Update(ctx, map[string]any{"timezone": "Europe/Istanbul"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = h.set.Update(ctx, map[string]any{"timezone": was}) })

	name := "rep" + strconv.FormatInt(time.Now().UnixNano(), 36)
	a, err := h.st.CreateAdmin(ctx, store.NewAdmin{Username: name, Email: name + "@example.com", PasswordHash: "x", Role: store.RoleReseller, Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	// 1 March 01:00 in Istanbul is still February in UTC
	first := time.Date(2026, 3, 1, 1, 0, 0, 0, h.tz())
	for i, o := range []struct {
		cents int
		cur   string
		at    time.Time
	}{{3000, "EUR", first}, {1200, "USD", first}, {9900, "EUR", first.Add(-2 * time.Hour)}, {500, "EUR", time.Date(2026, 3, 31, 23, 30, 0, 0, h.tz())}, {700, "EUR", time.Date(2026, 4, 1, 0, 30, 0, 0, h.tz())}} {
		if _, err := pool.Exec(ctx, `INSERT INTO orders (ref, kind, status, description, amount_cents, currency, account_id, method, paid_at) VALUES ($1, 'credits', 'paid', 'Pack', $2, $3, $4, 'manual', $5)`,
			name+strconv.Itoa(i), o.cents, o.cur, a.ID, o.at); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.st.AdjustCredits(ctx, a.ID, store.Grant{Amount: 100}); err != nil {
		t.Fatal(err)
	}
	plan, err := h.st.SaveUnlimitedPlan(ctx, 0, store.UnlimitedPlan{Name: name, MaxLines: 10, MonthlyCredits: 30, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.st.EndPlan(ctx, a.ID); _ = h.st.DeleteUnlimitedPlan(ctx, plan.ID) })
	if err := h.st.StartPlan(ctx, a.ID, plan.ID, true, time.Now().AddDate(0, 1, 0), nil); err != nil {
		t.Fatal(err)
	}
	months, err := h.st.CreditMonths(ctx, []int64{a.ID}, 2, h.tz().String())
	if err != nil || len(months) != 2 || months[1].Used != 30 || months[1].Month != time.Now().In(h.tz()).Format("2006-01") {
		t.Errorf("months: %+v %v", months, err)
	}

	r := httptest.NewRequest("GET", "/api/admin/reseller-reports?from=2026-03-01&to=2026-03-31", nil)
	w := httptest.NewRecorder()
	h.resellerReports(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "owner", APIKey: true})))
	var rep struct {
		From, To  string
		Resellers []store.ResellerReport
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatalf("%v %s", err, w.Body)
	}
	if rep.From != "2026-03-01" || rep.To != "2026-03-31" {
		t.Errorf("period %s – %s", rep.From, rep.To)
	}

	// the CSV has a line per currency: the amounts are numbers, the other figures stand once
	w = httptest.NewRecorder()
	r = httptest.NewRequest("GET", "/api/admin/reseller-reports?from=2026-03-01&to=2026-03-31&format=csv", nil)
	h.resellerReports(w, r.WithContext(adminauth.WithPrincipal(ctx, &adminauth.Principal{Role: "owner", APIKey: true})))
	table, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var paid []string
	for _, x := range table[1:] {
		if _, err := strconv.ParseFloat(x[10], 64); err != nil {
			t.Errorf("paid is not a number: %v", x)
		}
		if x[0] == name {
			paid = append(paid, x[10]+" "+x[11]+" total "+x[9])
		}
	}
	if strings.Join(paid, ", ") != "35.00 EUR total 0, 12.00 USD total " {
		t.Errorf("CSV: %q", paid)
	}
	for _, x := range rep.Resellers {
		if x.AccountID == a.ID {
			if len(x.Paid) != 2 || x.Paid[0] != (store.MoneySum{Currency: "EUR", Cents: 3500}) || x.Paid[1] != (store.MoneySum{Currency: "USD", Cents: 1200}) {
				t.Errorf("paid in March: %+v", x.Paid)
			}
			return
		}
	}
	t.Error("the reseller is not in the report")
}

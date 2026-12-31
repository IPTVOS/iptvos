package billing

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// TestPlanSellerSellsFree: the storefront of a reseller on an unlimited plan
// sells, renews and gives trials without credits, also for an account with
// none; a plan that is full or not paid sells nothing, as in the panel. An
// order keeps the credits it was made with.
func TestPlanSellerSellsFree(t *testing.T) {
	e := newSales(t)
	seller := e.reseller()
	small, big, trial := e.pkg("Small", 30, 1, 1000, 0), e.pkg("Big", 30, 3, 2500, 0), e.pkg("Trial", 1, 1, 0, 0)
	e.exec(`UPDATE packages SET credits = 20 WHERE id = $1`, small)
	e.exec(`UPDATE packages SET credits = 60 WHERE id = $1`, big)
	e.exec(`UPDATE packages SET credits = 10, is_trial = true WHERE id = $1`, trial)
	if err := e.s.st.SaveSellerBillingConfig(e.ctx, seller, &store.BillingConfig{Currency: "EUR", ManualEnabled: true, SellerShop: true}); err != nil {
		t.Fatal(err)
	}
	p, err := e.s.st.SaveUnlimitedPlan(e.ctx, 0, store.UnlimitedPlan{Name: "Seller plan", MaxLines: 2, MonthlyCredits: credit.Whole(1), Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.st.StartPlan(e.ctx, seller, p.ID, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	f, err := e.s.st.CreateStorefront(e.ctx, &store.Storefront{Slug: "plan" + randomString(8, userChars), Name: "Plan shop", OwnerID: &seller, ThemeID: "clean",
		DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	f.Status, f.TrialPackageIDs = "published", []int{trial}
	ctx := storefront.With(e.ctx, f)
	left := func() int { return e.num(`SELECT credits FROM admins WHERE id = $1`, seller) }
	renew := func(u *store.User, pkg int) (*store.Order, error) {
		return e.s.Renew(ctx, u, CheckoutRequest{PackageID: pkg}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	}
	buy := func() (*store.Order, error) {
		return e.s.ShopOrder(ctx, e.c, CheckoutRequest{Kind: "line", PackageID: small}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	}

	if prices, err := e.s.st.SellerPrices(e.ctx, seller); err != nil || prices[small] != 0 || len(prices) == 0 {
		t.Errorf("what a line costs the seller: %v %v", prices, err)
	}
	o, err := buy()
	if err != nil || o.Credits != 0 {
		t.Fatalf("a new line without a credit left: %+v, %v", o, err)
	}
	line := e.user(*e.confirm(o).UserID)
	tr, err := e.s.Trial(ctx, e.c, "line", "", "198.51.100.9", 0)
	if err != nil {
		t.Fatalf("trial: %v", err)
	}
	// the plan is full now: no new line, no expired one again; a running line goes on
	if _, err := buy(); !errors.Is(err, ErrNotOffered) {
		t.Errorf("a new line on a full plan: %v", err)
	}
	old := e.line("planexpired", small, 1, inDays(-2))
	e.exec(`UPDATE users SET owner_id = $1 WHERE id = $2`, seller, old.ID)
	if _, err := renew(e.user(old.ID), small); !errors.Is(err, ErrNotOffered) {
		t.Errorf("an expired line on a full plan: %v", err)
	}
	if o, err = renew(line, big); err != nil || o.Credits != 0 || o.UpgradeCredits != 0 || o.UpgradeCents == 0 {
		t.Fatalf("a bigger package: %+v, %v", o, err)
	}
	// the line got more time meanwhile: worked out again, still for nothing
	e.exec(`UPDATE users SET exp_date = exp_date + interval '60 days' WHERE id = $1`, line.ID)
	if done := e.confirm(o); done.Credits != 0 || left() != 0 {
		t.Errorf("delivered: %s credits on the order, %d left", done.Credits, left())
	}

	// not paid: nothing at all
	if err := e.s.st.SetPlanStatus(e.ctx, seller, "overdue"); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET status = 'disabled' WHERE id = $1`, tr.ID)
	if _, err := renew(e.user(line.ID), small); !errors.Is(err, ErrNotOffered) {
		t.Errorf("a renewal with the plan overdue: %v", err)
	}
	if _, err := buy(); !errors.Is(err, ErrNotOffered) {
		t.Errorf("a new line with the plan overdue: %v", err)
	}

	// an order placed before the plan keeps its credits
	if err := e.s.st.EndPlan(e.ctx, seller); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE admins SET credits = 1000 WHERE id = $1`, seller)
	if o, err = renew(e.user(old.ID), small); err != nil || o.Credits != 20 {
		t.Fatalf("without a plan: %+v, %v", o, err)
	}
	if err := e.s.st.StartPlan(e.ctx, seller, p.ID, false, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if e.confirm(o); left() != 980 {
		t.Errorf("%d tenths of a credit left, want 980", left())
	}
}

// TestSellerShortPeriod: a period shorter than the package's own term needs
// the credits of that period, not of the whole term.
func TestSellerShortPeriod(t *testing.T) {
	e := newSales(t)
	seller := e.reseller()
	year := e.pkg("Year", 360, 1, 12000, 0)
	e.exec(`UPDATE packages SET credits = 120 WHERE id = $1`, year)
	e.exec(`UPDATE admins SET credits = 50 WHERE id = $1`, seller) // 5 credits; the year costs 12, a month 1
	if err := e.s.st.SaveSellerBillingConfig(e.ctx, seller, &store.BillingConfig{Currency: "EUR", ManualEnabled: true, SellerShop: true}); err != nil {
		t.Fatal(err)
	}
	f, err := e.s.st.CreateStorefront(e.ctx, &store.Storefront{Slug: "short" + randomString(8, userChars), Name: "Shop", OwnerID: &seller, ThemeID: "clean",
		DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
	if err != nil {
		t.Fatal(err)
	}
	f.Status, f.Periods.Line = "published", store.SFPeriods{strconv.Itoa(year): {"1": {}, "12": {}}}
	ctx := storefront.With(e.ctx, f)
	buy := func(months int) (*store.Order, error) {
		return e.s.ShopOrder(ctx, e.c, CheckoutRequest{Kind: "line", PackageID: year, Months: months}, Pay{Method: "manual"}, "https://shop.example.test", "198.51.100.9")
	}
	if o, err := buy(1); err != nil || o.Credits != 10 {
		t.Errorf("a month: %+v, %v", o, err)
	}
	if _, err := buy(12); !errors.Is(err, ErrNotOffered) {
		t.Errorf("the year: %v", err)
	}
}

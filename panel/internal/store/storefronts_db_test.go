package store_test

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Storefronts against a real database: the default storefront, as many
// storefronts as an account likes (no slots), closing and restoring, a
// reseller's sale charging its credits. Needs a PostgreSQL server (works in its own database
// iptvos_test_sf, dropped and migrated each run):
// IPTVOS_TEST_DATABASE_URL=postgres://postgres:x@127.0.0.1:55432/postgres go test ./internal/store/ -run Storefront
func sfDB(t *testing.T) (*store.Store, *pgxpool.Pool, context.Context) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(cancel)
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = admin.Exec(ctx, `CREATE DATABASE iptvos_test_sf`) // exists: fine
	admin.Close()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Database = "iptvos_test_sf"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return store.New(pool), pool, ctx
}

func account(t *testing.T, ctx context.Context, pool *pgxpool.Pool, name, role string, parent *int64, credits int) int64 {
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO admins (username, email, password, role, parent_id, credits, group_id)
		VALUES ($1, $1 || '@example.com', 'x', $2, $3, $4, CASE WHEN $2::text = 'reseller' THEN (SELECT min(id) FROM reseller_groups) END) RETURNING id`, name, role, parent, credits).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestStorefrontsUnlimitedAndSales(t *testing.T) {
	st, pool, ctx := sfDB(t)

	// a new panel starts without a storefront: its owner creates the first
	if list, err := st.ListStorefronts(ctx, store.StorefrontFilter{}); err != nil || len(list) != 0 {
		t.Fatalf("a new panel has storefronts: %+v %v", list, err)
	}
	if _, err := st.DefaultStorefront(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a new panel has a default storefront: %v", err)
	}

	// the shop of before is the default storefront
	if err := st.EnsureDefaultStorefront(ctx, "My Panel", "en"); err != nil {
		t.Fatal(err)
	}
	def, err := st.DefaultStorefront(ctx)
	if err != nil || !def.IsDefault || def.Landing != "spa" || def.Status != "published" || def.OwnerID != nil {
		t.Fatalf("default storefront: %+v %v", def, err)
	}
	if err := st.SetStorefrontStatus(ctx, def.ID, "disabled", nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the default storefront cannot be closed: %v", err)
	}
	if err := st.DeleteStorefront(ctx, def.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the default storefront cannot be deleted: %v", err)
	}

	// storefronts are free and open (K-97, K-128, #152): no slots, no limit –
	// the operator and every reseller account create as many as they like
	super := account(t, ctx, pool, "super", "reseller", nil, 100)
	res := account(t, ctx, pool, "res", "reseller", &super, 10)
	mk := func(owner *int64, slug string) *store.Storefront {
		f, err := st.CreateStorefront(ctx, &store.Storefront{Slug: slug, Name: slug, OwnerID: owner, ThemeID: "clean",
			DefaultLang: "en", Langs: []string{"en"}, Currency: "EUR"})
		if err != nil {
			t.Fatalf("create %s: %v", slug, err)
		}
		return f
	}
	for i := 0; i < 7; i++ { // more than the five the panel once allowed
		mk(nil, "operator-"+strconv.Itoa(i))
	}
	own := mk(&super, "super-shop")
	shop := mk(&res, "res-shop")
	for i := 0; i < 6; i++ { // a reseller account, too, has no limit
		mk(&res, "res-extra-"+strconv.Itoa(i))
	}
	if list, err := st.ListStorefronts(ctx, store.StorefrontFilter{NotClosed: true}); err != nil || len(list) != 16 {
		t.Fatalf("every storefront is there: %d %v", len(list), err)
	}

	// closing and restoring needs no free place either
	if err := st.SetStorefrontStatus(ctx, shop.ID, "disabled", &super); err != nil {
		t.Fatal(err)
	}
	closed, err := st.StorefrontByID(ctx, shop.ID)
	if err != nil || closed.Status != "disabled" || closed.DisabledAt == nil || closed.DisabledBy == nil || *closed.DisabledBy != super {
		t.Fatalf("closed: %+v %v", closed, err)
	}
	if err := st.RestoreStorefront(ctx, own.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("an open storefront is not restored: %v", err)
	}
	if err := st.RestoreStorefront(ctx, shop.ID); err != nil {
		t.Fatal(err)
	}
	if back, err := st.StorefrontByID(ctx, shop.ID); err != nil || back.Status != "draft" || back.DisabledAt != nil {
		t.Fatalf("restored as a draft: %+v %v", back, err)
	}
	if err := st.SetStorefrontStatus(ctx, shop.ID, "disabled", &super); err != nil {
		t.Fatal(err)
	}
	// a closed storefront is purged only after 30 days
	if n, err := st.PurgeClosedStorefronts(ctx); err != nil || n != 0 {
		t.Fatalf("purge too early: %d %v", n, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE storefronts SET disabled_at = now() - interval '31 days' WHERE id = $1`, shop.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.PurgeClosedStorefronts(ctx); err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}

	// pages: the home page stays, sections round-trip, copies are marked
	page, err := st.SaveStorefrontPage(ctx, &store.StorefrontPage{StorefrontID: own.ID, Path: "", Kind: "home", Enabled: true,
		Title: map[string]string{"en": "Home"}, Sections: []store.SFSection{{Type: "hero", ID: "hero-1", Data: []byte(`{"headline":{"en":"Hello"}}`)}}})
	if err != nil || len(page.Sections) != 1 {
		t.Fatalf("page: %+v %v", page, err)
	}
	if err := st.DeleteStorefrontPage(ctx, own.ID, ""); !errors.Is(err, store.ErrConflict) {
		t.Errorf("the home page stays: %v", err)
	}
	if err := st.CopyStorefrontPages(ctx, own.ID, def.ID); err != nil {
		t.Fatal(err)
	}
	if pages, _ := st.StorefrontPages(ctx, def.ID, false); len(pages) != 1 || !pages[0].Sections[0].Copied {
		t.Errorf("copied pages are marked: %+v", pages)
	}

	// a sale in the top-level reseller's storefront: the line is its line and
	// costs it the package's credits
	var pkgID int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, credits, price_cents, in_shop) VALUES ('Month', 30, 4, 1000, true) RETURNING id`).Scan(&pkgID); err != nil {
		t.Fatal(err)
	}
	o, err := st.CreateOrder(ctx, &store.Order{Ref: "ref-sf-1", Kind: "line", LineKind: "line", PackageID: &pkgID, Days: 30, Credits: 4,
		AmountCents: 1500, Currency: "EUR", Email: "buyer@example.com", SellerID: &super, StorefrontID: &own.ID, Method: "manual",
		AB: map[string]string{"hero-1": "b"}})
	if err != nil || !o.BySeller || o.StorefrontID == nil || o.StorefrontName != "super-shop" || o.AB["hero-1"] != "b" {
		t.Fatalf("order: %+v %v", o, err)
	}
	exp := time.Now().Add(30 * 24 * time.Hour)
	nu := &store.NewUser{Username: "sfline1", PasswordHash: "x", Status: "active", ExpDate: &exp, MaxConnections: 1, PackageID: &pkgID, Kind: "line"}
	paid, u, err := st.FulfilOrder(ctx, o.ID, nu, nil, nil, store.RenewalPricing{})
	if err != nil || paid.Status != "paid" || u == nil || u.OwnerID == nil || *u.OwnerID != super {
		t.Fatalf("fulfil: %+v %+v %v", paid, u, err)
	}
	var credits int
	if err := pool.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1`, super).Scan(&credits); err != nil || credits != 96 {
		t.Fatalf("credits after the sale: %d %v", credits, err)
	}
	// without the balance nothing is delivered and nothing is charged
	if _, err := pool.Exec(ctx, `UPDATE admins SET credits = 1 WHERE id = $1`, super); err != nil {
		t.Fatal(err)
	}
	o2, err := st.CreateOrder(ctx, &store.Order{Ref: "ref-sf-2", Kind: "line", LineKind: "line", PackageID: &pkgID, Days: 30, Credits: 4,
		AmountCents: 1500, Currency: "EUR", SellerID: &super, StorefrontID: &own.ID, Method: "manual"})
	if err != nil {
		t.Fatal(err)
	}
	nu.Username = "sfline2"
	if _, _, err := st.FulfilOrder(ctx, o2.ID, nu, nil, nil, store.RenewalPricing{}); !errors.Is(err, store.ErrInsufficientCredits) {
		t.Fatalf("no credits: %v", err)
	}
	if again, _ := st.OrderByID(ctx, o2.ID); again.Status != "pending" {
		t.Errorf("the order stays unpaid: %s", again.Status)
	}

	// domains: the first bound one is the main address, lists carry the hosts
	d1, err := st.SaveDomain(ctx, 0, store.Domain{Host: "shop-one.example.com", Roles: []string{"shop"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := st.SaveDomain(ctx, 0, store.Domain{Host: "shop-two.example.com", Roles: []string{"shop"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindStorefrontDomain(ctx, d1, own.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := st.BindStorefrontDomain(ctx, d2, own.ID, false); err != nil {
		t.Fatal(err)
	}
	if f, _ := st.StorefrontByID(ctx, own.ID); len(f.Hosts) != 2 || f.PrimaryHost != "shop-one.example.com" {
		t.Fatalf("hosts: %+v", f)
	}
	if err := st.BindStorefrontDomain(ctx, d2, own.ID, true); err != nil {
		t.Fatal(err)
	}
	if f, _ := st.StorefrontByID(ctx, own.ID); f.PrimaryHost != "shop-two.example.com" {
		t.Fatalf("new main address: %+v", f)
	}
	if hosts, err := st.StorefrontHosts(ctx); err != nil || len(hosts) != 2 {
		t.Fatalf("storefront hosts: %+v %v", hosts, err)
	}
	if list, err := st.ListDomains(ctx); err != nil || len(list) != 2 || list[0].StorefrontID == nil {
		t.Fatalf("domains carry their storefront: %+v %v", list, err)
	}
	if err := st.BindStorefrontDomain(ctx, d1, 0, false); err != nil {
		t.Fatal(err)
	}
	if list, err := st.ListStorefronts(ctx, store.StorefrontFilter{Owned: true, OwnerID: &super, NotClosed: true}); err != nil || len(list) != 1 || len(list[0].Hosts) != 1 {
		t.Fatalf("the reseller's storefronts: %+v %v", list, err)
	}
	if list, err := st.ListStorefronts(ctx, store.StorefrontFilter{}); err != nil || len(list) != 15 || !list[0].IsDefault {
		t.Fatalf("all storefronts, the default first: %d %v", len(list), err)
	}
	// saving keeps what the editor sends and nothing else
	own.Name, own.Tokens = "Super Shop", map[string]string{"primary": "#112233"}
	own.Periods.Line = store.SFPeriods{"1": {"1": {"EUR": 1500}, "12": {}}}
	own.Options.Reviews, own.Support.WhatsApp = true, "4915100000000"
	saved, err := st.SaveStorefront(ctx, own)
	if err != nil || saved.Name != "Super Shop" || saved.Tokens["primary"] != "#112233" || saved.Periods.Line["1"]["1"]["EUR"] != 1500 || saved.Periods.Line["1"]["12"] == nil || !saved.Options.Reviews || saved.Support.WhatsApp == "" {
		t.Fatalf("save: %+v %v", saved, err)
	}

	// posts and reviews
	post, err := st.SaveStorefrontPost(ctx, store.StorefrontPost{StorefrontID: own.ID, Kind: "blog", Slug: "hello", Lang: "en", Title: "Hello", Body: "<p>Hi</p>", Status: "published"})
	if err != nil || post.PublishedAt == nil {
		t.Fatalf("post: %+v %v", post, err)
	}
	if p, err := st.StorefrontPostBySlug(ctx, own.ID, "blog", "hello", "en", false); err != nil || p.Body != "<p>Hi</p>" {
		t.Fatalf("post by slug: %+v %v", p, err)
	}
	if list, err := st.StorefrontPosts(ctx, own.ID, store.PostFilter{Published: true}); err != nil || len(list) != 1 || list[0].Body != "" {
		t.Fatalf("post list (no bodies): %+v %v", list, err)
	}
	if fresh, err := st.InviteReview(ctx, own.ID, nil, o.ID, "hash-1", "en"); err != nil || !fresh {
		t.Fatalf("invite: %v %v", fresh, err)
	}
	if fresh, _ := st.InviteReview(ctx, own.ID, nil, o.ID, "hash-2", "en"); fresh {
		t.Error("an order is asked once")
	}
	rev, err := st.ReviewByToken(ctx, "hash-1")
	if err != nil || rev.Status != "invited" {
		t.Fatalf("review by token: %+v %v", rev, err)
	}
	if err := st.WriteReview(ctx, rev.ID, 5, "Sam", "Works well.", "en"); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.StorefrontReviews(ctx, own.ID, true, false, 10); len(list) != 0 {
		t.Error("a review waits for the owner's look")
	}
	if err := st.ModerateReview(ctx, own.ID, rev.ID, "published", nil); err != nil {
		t.Fatal(err)
	}
	if list, _ := st.StorefrontReviews(ctx, own.ID, true, false, 10); len(list) != 1 || list[0].Stars == nil || *list[0].Stars != 5 {
		t.Errorf("published reviews: %+v", list)
	}
	if err := st.WriteReview(ctx, rev.ID, 1, "Sam", "Changed my mind.", "en"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a published review is not rewritten: %v", err)
	}

	// demo posts and reviews: in the preview only, until rewritten or deleted
	demo, err := st.SaveStorefrontPost(ctx, store.StorefrontPost{StorefrontID: own.ID, Kind: "help", Slug: "demo", Lang: "en", Title: "Demo", Body: "<p>Demo</p>", Status: "published", Sample: true})
	if err != nil || !demo.Sample {
		t.Fatalf("demo post: %+v %v", demo, err)
	}
	if err := st.AddSampleReview(ctx, own.ID, 4, "Mara K.", "Demo review.", "en", "hash-demo", time.Now()); err != nil {
		t.Fatal(err)
	}
	if n, r, err := st.SampleContent(ctx, own.ID); err != nil || n != 1 || r != 1 {
		t.Errorf("sample content: %d %d %v", n, r, err)
	}
	if list, _ := st.StorefrontPosts(ctx, own.ID, store.PostFilter{Published: true}); len(list) != 1 {
		t.Errorf("the live site lists a demo post: %d", len(list))
	}
	if list, _ := st.StorefrontPosts(ctx, own.ID, store.PostFilter{Published: true, Samples: true}); len(list) != 2 {
		t.Errorf("the preview misses the demo post: %d", len(list))
	}
	if _, err := st.StorefrontPostBySlug(ctx, own.ID, "help", "demo", "en", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the live site opens a demo post: %v", err)
	}
	if _, err := st.StorefrontPostBySlug(ctx, own.ID, "help", "demo", "en", true); err != nil {
		t.Errorf("the preview does not open a demo post: %v", err)
	}
	if list, _ := st.StorefrontReviews(ctx, own.ID, true, false, 10); len(list) != 1 {
		t.Errorf("the live site shows a demo review: %d", len(list))
	}
	if list, _ := st.StorefrontReviews(ctx, own.ID, true, true, 10); len(list) != 2 {
		t.Errorf("the preview misses the demo review: %d", len(list))
	}
	demo.Status = "draft"
	if again, err := st.SaveStorefrontPost(ctx, *demo); err != nil || !again.Sample {
		t.Errorf("a demo post saved unchanged stays one: %+v %v", again, err)
	}
	demo.Body = "<p>Our own words.</p>"
	if again, err := st.SaveStorefrontPost(ctx, *demo); err != nil || again.Sample {
		t.Errorf("a rewritten demo post is still one: %+v %v", again, err)
	}
	if f, err := st.StorefrontFunnel(ctx, own.ID, "sf:super-shop", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), false); err != nil || f.Orders != 2 || f.Paid != 1 {
		t.Errorf("funnel: %+v %v", f, err)
	}
	// the funnel's first steps are visitors of the storefront's site: who chose a package, who opened the
	// checkout (its event or its page); visits from data-centre networks only when asked for; nothing outside the period
	for _, h := range [][]any{{"v1", "/", "view", false, 0}, {"v1", "/", "package", false, 0}, {"v1", "/shop/checkout", "view", false, 0},
		{"v2", "/pricing", "view", false, 0}, {"v2", "/shop", "checkout", false, 0}, {"v3", "/", "view", false, 0},
		{"v4", "/", "package", true, 0}, {"v5", "/", "package", false, 3}} {
		if _, err := pool.Exec(ctx, `INSERT INTO hits (site, visitor, path, event, dc, at) VALUES ('sf:super-shop', $1, $2, $3, $4, now() - $5 * interval '1 hour')`, h...); err != nil {
			t.Fatal(err)
		}
	}
	if f, err := st.StorefrontFunnel(ctx, own.ID, "sf:super-shop", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), false); err != nil || f.Visitors != 3 || f.Package != 1 || f.Checkout != 2 {
		t.Errorf("funnel of the site's hits: %+v %v", f, err)
	}
	if f, err := st.StorefrontFunnel(ctx, own.ID, "sf:super-shop", time.Now().Add(-time.Hour), time.Now().Add(time.Hour), true); err != nil || f.Visitors != 4 || f.Package != 2 {
		t.Errorf("funnel with data-centre visits: %+v %v", f, err)
	}
	if n, err := st.StorefrontVisitorsSince(ctx, []string{"sf:super-shop"}, time.Now().Add(-time.Hour)); err != nil || n["sf:super-shop"] != 3 {
		t.Errorf("visitors of the list: %v %v", n, err)
	}

	// coupons belong to their seller: the same code twice, each finds its own
	if _, err := st.SaveCoupon(ctx, 0, store.Coupon{Code: "WELCOME", Kind: "percent", Value: 10, Scope: "all", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCoupon(ctx, 0, store.Coupon{Code: "WELCOME", Kind: "fixed", Value: 300, Scope: "shop", Enabled: true, OwnerID: &super, Currency: "EUR"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveCoupon(ctx, 0, store.Coupon{Code: "WELCOME", Kind: "percent", Value: 5, Scope: "all", Enabled: true}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a code is unique per seller: %v", err)
	}
	if c, err := st.CouponByCode(ctx, "WELCOME"); err != nil || c.Kind != "percent" || c.OwnerID != nil {
		t.Errorf("the operator's coupon: %+v %v", c, err)
	}
	if c, err := st.CouponByCodeOf(ctx, &super, "WELCOME"); err != nil || c.Kind != "fixed" || c.Currency != "EUR" {
		t.Errorf("the reseller's coupon: %+v %v", c, err)
	}
	if list, _ := st.ListCoupons(ctx); len(list) != 1 {
		t.Errorf("the operator lists its own coupons: %d", len(list))
	}

	// A/B counts and sales figures
	if err := st.CountAB(ctx, own.ID, "hero-1", "b", 3, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := st.CountAB(ctx, own.ID, "hero-1", "b", 2, 0, 1); err != nil {
		t.Fatal(err)
	}
	if r, err := st.ABResults(ctx, own.ID); err != nil || len(r) != 1 || r[0].Views != 5 || r[0].Clicks != 1 || r[0].Orders != 1 {
		t.Errorf("A/B: %+v %v", r, err)
	}
	if s, err := st.StorefrontSalesSince(ctx, time.Now().Add(-time.Hour), nil); err != nil || len(s) != 1 || s[0].Orders != 1 || s[0].Cents != 1500 {
		t.Errorf("sales: %+v %v", s, err)
	}
}

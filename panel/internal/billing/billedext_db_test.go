package billing

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// dbService: payments on a migrated database (IPTVOS_TEST_DATABASE_URL).
func dbService(t *testing.T) (*Service, *pgxpool.Pool) {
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
	if _, err := pool.Exec(ctx, `TRUNCATE customers, users, packages, orders CASCADE`); err != nil {
		t.Fatal(err)
	}
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	log := i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil)))
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewBox("billing-test-secret-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	return New(st, c, box, set, b, log, nil, ""), pool
}

// The free trials stay on the panel when PanelTrials is on: in a storefront
// billed by WHMCS a customer still gets the trial line here, while every
// paid order is refused. With PanelTrials off the trial is not offered here.
func TestExternalModeKeepsPanelTrials(t *testing.T) {
	s, pool := dbService(t)
	ctx := context.Background()
	var trialID int
	if err := pool.QueryRow(ctx, `INSERT INTO packages (name, duration_days, max_connections, is_trial, enabled) VALUES ('Trial', 1, 1, true, true) RETURNING id`).Scan(&trialID); err != nil {
		t.Fatal(err)
	}
	c, err := s.st.CreateCustomer(ctx, "trial-buyer@example.test", "", "x", "en", true, "198.51.100.7")
	if err != nil {
		t.Fatal(err)
	}
	f := externalFront()
	f.TrialPackageIDs = []int{trialID}
	ctx = storefront.With(ctx, f)

	if !s.OfferIn(ctx, f).Trial {
		t.Fatal("the storefront offers no trial")
	}
	if off := s.OfferIn(ctx, f); off.RenewEnabled || off.Restream || !off.BilledExternally || off.ManageURL != f.Options.OrderVia.External.RenewURL {
		t.Errorf("offer of a storefront billed by WHMCS: %+v", off)
	}
	if _, err := s.ShopOrder(ctx, c, CheckoutRequest{Kind: "line", PackageID: trialID}, Pay{}, "", ""); !errors.Is(err, ErrBilledExternally) {
		t.Errorf("shop order: %v", err)
	}
	u, err := s.Trial(ctx, c, "line", "", "198.51.100.7", 0)
	if err != nil {
		t.Fatalf("trial with PanelTrials: %v", err)
	}
	if !u.IsTrial || u.PackageID == nil || *u.PackageID != trialID || u.CustomerID == nil || *u.CustomerID != c.ID {
		t.Errorf("trial line: %+v", u)
	}

	f.Options.OrderVia.External.PanelTrials = false
	if list := s.TrialPackages(ctx, f); len(list) != 0 {
		t.Errorf("PanelTrials off: trials here %v", list)
	}

	// The customer sign-in closed (off): a trial needs a customer account,
	// so it is asked for in the other shop even with PanelTrials on.
	f.Options.OrderVia.External.PanelTrials, f.Options.OrderVia.External.PanelLogin = true, store.PanelLoginOff
	f.Options.OrderVia.External.Packages = map[string]string{strconv.Itoa(trialID): "https://billing.example.com/cart.php?a=add&pid=9"}
	if list := s.TrialPackages(ctx, f); len(list) != 0 {
		t.Errorf("PanelLogin off: trials here %v", list)
	}
	if u := s.TrialURLIn(ctx, f); u != "https://billing.example.com/cart.php?a=add&pid=9" {
		t.Errorf("PanelLogin off: trial address %q", u)
	}
	if _, err := s.Trial(ctx, c, "line", "", "198.51.100.8", 0); !errors.Is(err, ErrNotOffered) {
		t.Errorf("PanelLogin off: trial %v", err)
	}
}

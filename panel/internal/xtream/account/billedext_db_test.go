package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// PanelLogin off ends the sessions that are open on the storefront: the
// next request of a signed-in customer finds no session (and the session
// is gone for good); read-only keeps it.
func TestLoginOffEndsSessions(t *testing.T) {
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
	if _, err := pool.Exec(ctx, `TRUNCATE customers CASCADE`); err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	set := settings.New(st)
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := billedHandler(t)
	h.st, h.c, h.set = st, c, set
	cu, err := st.CreateCustomer(ctx, "signed-in@example.test", "", "hash-1", "en", true, "198.51.100.8")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := h.newSession(ctx, customerValue(cu), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	get := func(f *store.Storefront) *session {
		r := httptest.NewRequest(http.MethodGet, "/api/account/session", nil)
		r.AddCookie(&http.Cookie{Name: accountCookie, Value: tok})
		r = r.WithContext(storefront.With(r.Context(), f))
		s, err := h.session(r)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := get(whmcsFront(store.PanelLoginReadonly)); s == nil || s.Customer == nil || s.Customer.ID != cu.ID {
		t.Fatalf("read-only: session %+v", s)
	}
	if s := get(whmcsFront(store.PanelLoginOff)); s != nil {
		t.Fatalf("off: the session is still open: %+v", s)
	}
	if s := get(nil); s != nil {
		t.Error("the ended session came back on another storefront")
	}
}

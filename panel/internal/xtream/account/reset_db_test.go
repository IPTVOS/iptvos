package account

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// TestCustomerResetLinks: of several links sent to a customer one sets the
// password; the others end with it.
func TestCustomerResetLinks(t *testing.T) {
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
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := billedHandler(t)
	h.st, h.c, h.set = store.New(pool), c, settings.New(store.New(pool))
	if err := h.set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	b, _ := i18n.Load("en")
	h.xc = xtream.New(&config.Config{}, b, i18n.NewLogger(b, "en", slog.New(slog.NewTextHandler(io.Discard, nil))), auth.NewService(h.st, c), h.st, c, h.set, nil, nil)
	cu, err := h.st.CreateCustomer(ctx, "links-"+strconv.FormatInt(time.Now().UnixNano(), 36)+"@example.test", "", "hash-1", "en", true, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	for tok, v := range map[string]string{"first": resetValue(cu), "second": resetValue(cu), "before-update": strconv.FormatInt(cu.ID, 10), "before-update 2": strconv.FormatInt(cu.ID, 10)} {
		if err := c.KVSet(ctx, "cust:reset:"+stbHash(tok), v, time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	use := func(tok string) int {
		w := httptest.NewRecorder()
		h.customerReset(w, billedRequest(nil, http.MethodPost, "/api/account/reset", `{"token":"`+tok+`","password":"new-password-1"}`))
		return w.Code
	}
	if code := use("before-update"); code != http.StatusNoContent {
		t.Fatalf("a link sent before the update: %d", code)
	}
	cu, _ = h.st.CustomerByID(ctx, cu.ID)
	for _, tok := range []string{"second", "twin"} {
		if err := c.KVSet(ctx, "cust:reset:"+stbHash(tok), resetValue(cu), time.Hour); err != nil {
			t.Fatal(err)
		}
	}
	codes := make(chan int, 2) // two links used at the same moment
	for _, tok := range []string{"second", "twin"} {
		go func() { codes <- use(tok) }()
	}
	if one, two := <-codes, <-codes; one+two != http.StatusNoContent+http.StatusBadRequest {
		t.Fatalf("two links at once: %d and %d", one, two)
	}
	if code := use("first"); code != http.StatusBadRequest {
		t.Errorf("an older link still works after the password was set: %d", code)
	}
	if code := use("before-update 2"); code != http.StatusBadRequest {
		t.Errorf("a link sent before the update works after the password was set: %d", code)
	}
}

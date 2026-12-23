package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestDeleteCategoryFlushesAccess runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL) and an in-process Redis: deleting a category
// drops the cached stream entitlements, as deleting a bouquet does, so a line
// doesn't keep the category's channels until the acl:* entries expire.
func TestDeleteCategoryFlushesAccess(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = store.New(pool), c

	cat, err := h.st.CreateCategory(ctx, "ACL flush test", "live", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	c.PutAccess(ctx, 1, "aclflush", true)
	if _, cached := c.Access(ctx, 1, "aclflush"); !cached {
		t.Fatal("access entry not cached")
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/admin/categories/"+strconv.Itoa(cat.ID), nil)
	req.SetPathValue("id", strconv.Itoa(cat.ID))
	rr := httptest.NewRecorder()
	h.deleteCategory(rr, req)
	if rr.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rr.Code, rr.Body)
	}
	if _, cached := c.Access(ctx, 1, "aclflush"); cached {
		t.Error("access entry still cached after the category was deleted")
	}
}

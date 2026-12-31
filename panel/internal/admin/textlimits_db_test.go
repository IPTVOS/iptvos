package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestTextLimitsCountCharacters: a limit of 80 characters is 80 letters in
// every language, not 80 bytes ("ü" and "ş" have two).
func TestTextLimitsCountCharacters(t *testing.T) {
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
	save := func(n int) int {
		w := httptest.NewRecorder()
		h.saveTicketCategory(w, httptest.NewRequest("POST", "/api/admin/tickets/categories", strings.NewReader(`{"name":"`+strings.Repeat("ş", n)+`","enabled":true}`)), 0)
		return w.Code
	}
	if code := save(80); code != http.StatusOK {
		t.Errorf("80 letters: %d", code)
	}
	if code := save(81); code != http.StatusBadRequest {
		t.Errorf("81 letters: %d", code)
	}
}

package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestPackageTextLimits: the names and texts of packages, unlimited plans and
// restream packages are measured in letters, not in bytes.
func TestPackageTextLimits(t *testing.T) {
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
	t.Cleanup(func() {
		for _, table := range []string{"packages", "unlimited_plans", "restream_packages"} {
			if _, err := pool.Exec(ctx, `DELETE FROM `+table+` WHERE name LIKE 'şş%'`); err != nil {
				t.Error(err)
			}
		}
	})
	h := testHandler(t)
	h.st = store.New(pool)
	if h.c, err = cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute}); err != nil {
		t.Fatal(err)
	}
	save := func(fn func(http.ResponseWriter, *http.Request, int), body string) (bool, string) {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest("POST", "/", strings.NewReader(body)), 0)
		return w.Code < http.StatusBadRequest, w.Body.String()
	}
	for _, c := range []struct {
		name, text int
		ok         bool
	}{{100, 2000, true}, {101, 1, false}, {5, 2001, false}} {
		name, text := strings.Repeat("ş", c.name), strings.Repeat("ü", c.text)
		if ok, msg := save(h.savePlan, `{"name":"`+name+`","description":"`+text+`","max_lines":10,"monthly_credits":5}`); ok != c.ok {
			t.Errorf("plan %d/%d: %s", c.name, c.text, msg)
		}
		if ok, msg := save(h.saveRestreamPackage, `{"name":"`+name+`","features":"`+text+`","max_connections":10,"price_cents":100}`); ok != c.ok {
			t.Errorf("restream package %d/%d: %s", c.name, c.text, msg)
		}
	}
	for _, c := range []struct {
		badge, tagline, features int
		ok                       bool
	}{{40, 160, 2000, true}, {41, 1, 1, false}, {1, 161, 1, false}, {1, 1, 2001, false}} {
		if ok, msg := save(h.savePackage, `{"name":"şş `+strings.Repeat("x", c.badge)+`","duration_days":30,"badge":"`+strings.Repeat("ö", c.badge)+
			`","tagline":"`+strings.Repeat("ü", c.tagline)+`","features":"`+strings.Repeat("ç", c.features)+`"}`); ok != c.ok {
			t.Errorf("package %d/%d/%d: %s", c.badge, c.tagline, c.features, msg)
		}
	}
}

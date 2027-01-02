package catalog

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestWorksIsServedWhileItIsRebuilt: only the first list waits for the index
// of the works. After a change the lists get the index there is, one rebuild
// runs beside them, and no second one starts within worksEvery.
func TestWorksIsServedWhileItIsRebuilt(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	c := New(store.New(pool))
	first, err := c.Works(ctx)
	if err != nil || first == nil {
		t.Fatal("the first load:", err)
	}
	current := func() *store.WorkIndex {
		c.catMu.Lock()
		defer c.catMu.Unlock()
		return c.works.idx
	}
	// titles changed right after the index was read: it is served, and not read again yet
	c.Invalidate()
	if got, _ := c.Works(ctx); got != first {
		t.Fatal("a list waited for a new index")
	}
	time.Sleep(150 * time.Millisecond)
	if current() != first {
		t.Fatal("the index was rebuilt twice within the interval")
	}
	// the interval is over: the list still gets the old one at once, and a new one is there soon
	c.catMu.Lock()
	c.works.at = time.Now().Add(-2 * worksEvery)
	c.catMu.Unlock()
	if got, _ := c.Works(ctx); got != first {
		t.Fatal("a list waited for the rebuild")
	}
	deadline := time.Now().Add(10 * time.Second)
	for current() == first {
		if time.Now().After(deadline) {
			t.Fatal("the index was not rebuilt")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// nothing changed since: no rebuild
	second := current()
	if got, _ := c.Works(ctx); got != second {
		t.Fatal("not the rebuilt index")
	}
	time.Sleep(100 * time.Millisecond)
	if current() != second {
		t.Fatal("rebuilt although nothing changed")
	}
	// old: renewed beside the lists as well
	c.catMu.Lock()
	c.works.at = time.Now().Add(-2 * worksTTL)
	c.catMu.Unlock()
	if got, _ := c.Works(ctx); got != second {
		t.Fatal("a list waited for the renewal")
	}
	for current() == second {
		if time.Now().After(deadline) {
			t.Fatal("an old index was not renewed")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

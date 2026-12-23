package admin

import (
	"context"
	"encoding/json"
	"fmt"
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

// TestBulkVODPlayback runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): Direct / Through the server switch the playback
// of the selected VOD titles, keep the rest of their delivery, refuse a live
// channel, and Live leaves a VOD title on demand (IPT-322).
func TestBulkVODPlayback(t *testing.T) {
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
	st := store.New(pool)
	c, err := cache.New(ctx, cache.Options{Addr: miniredis.RunT(t).Addr(), UserTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	h := testHandler(t)
	h.st, h.c = st, c
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'bulkvod%'`) }
	clean()
	defer clean()

	mk := func(slug, typ string) int64 {
		s, err := st.CreateStream(ctx, store.NewStream{Name: "Title", Slug: slug, SourceURL: "http://source.example/" + slug, StreamType: typ, Category: "Bulk VOD test"})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	vod, live := mk("bulkvod1", "vod"), mk("bulkvod2", "live")
	if _, err := st.UpdateStream(ctx, vod, store.StreamPatch{Delivery: &store.StreamDelivery{HLSMode: "llhls"}}); err != nil {
		t.Fatal(err)
	}
	bulk := func(action string) bulkResult {
		t.Helper()
		rr := httptest.NewRecorder()
		body := fmt.Sprintf(`{"ids":[%d,%d],"action":%q}`, vod, live, action)
		h.bulkStreams(rr, httptest.NewRequest(http.MethodPost, "/api/admin/streams/bulk", strings.NewReader(body)))
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", action, rr.Code, rr.Body)
		}
		var res bulkResult
		if err := json.Unmarshal(rr.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	res := bulk("vod_direct")
	if res.OK != 1 || len(res.Failed) != 1 || res.Failed[0].ID != live || !strings.Contains(res.Failed[0].Message, "VOD") {
		t.Fatalf("vod_direct: %+v", res)
	}
	s, err := st.StreamByID(ctx, vod)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Delivery.Direct || s.Delivery.HLSMode != "llhls" {
		t.Errorf("after vod_direct: delivery %+v", s.Delivery)
	}
	if res := bulk("vod_proxy"); res.OK != 1 {
		t.Fatalf("vod_proxy: %+v", res)
	}
	if s, _ = st.StreamByID(ctx, vod); s.Delivery.Direct || s.Delivery.HLSMode != "llhls" {
		t.Errorf("after vod_proxy: delivery %+v", s.Delivery)
	}
}

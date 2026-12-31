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

// TestBulkCatchupAndHeaders runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): catch-up days, user agent and referer of many
// channels change alone, everything else stays; a VOD title and a channel
// whose recording is off are named and left as they are.
func TestBulkCatchupAndHeaders(t *testing.T) {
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
	clean := func() { _, _ = pool.Exec(ctx, `DELETE FROM streams WHERE stream_slug LIKE 'bulkcu%'`) }
	clean()
	defer clean()

	mk := func(slug, typ string) int64 {
		s, err := st.CreateStream(ctx, store.NewStream{Name: "Title", Slug: slug, SourceURL: "http://source.example/" + slug, StreamType: typ, Category: "Bulk catch-up test"})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	one, off, vod := mk("bulkcu1", "live"), mk("bulkcu2", "live"), mk("bulkcu3", "vod")
	opts := store.DefaultChannelOptions()
	opts.AllowRecording = false
	ref := "http://ref.example/"
	if _, err := st.UpdateStream(ctx, one, store.StreamPatch{SourceReferer: &ref}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateStream(ctx, off, store.StreamPatch{EngineOptions: &opts}); err != nil {
		t.Fatal(err)
	}
	bulk := func(code int, extra string) (res bulkResult) {
		t.Helper()
		rr := httptest.NewRecorder()
		h.bulkStreams(rr, httptest.NewRequest(http.MethodPost, "/api/admin/streams/bulk", strings.NewReader(fmt.Sprintf(`{"ids":[%d,%d,%d],%s}`, one, off, vod, extra))))
		if rr.Code != code {
			t.Fatalf("%s: %d %s", extra, rr.Code, rr.Body)
		}
		_ = json.Unmarshal(rr.Body.Bytes(), &res)
		return res
	}
	get := func(id int64) *store.Stream {
		t.Helper()
		s, err := st.StreamByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	res := bulk(http.StatusOK, `"action":"archive_days","archive_days":7`)
	if res.OK != 1 || len(res.Failed) != 2 || res.Failed[0].ID != off || res.Failed[1].ID != vod {
		t.Fatalf("archive_days: %+v", res)
	}
	if a, b, c := get(one).ArchiveDays, get(off).ArchiveDays, get(vod).ArchiveDays; a != 7 || b != 0 || c != 0 {
		t.Errorf("catch-up days %d %d %d", a, b, c)
	}
	if res := bulk(http.StatusOK, `"action":"archive_days","archive_days":0`); res.OK != 2 || get(one).ArchiveDays != 0 { // off is always allowed
		t.Errorf("catch-up off: %+v", res)
	}
	if res := bulk(http.StatusOK, `"action":"user_agent","source_user_agent":" Player/1 "`); res.OK != 2 {
		t.Errorf("user agent: %+v", res)
	}
	if s := get(one); s.SourceUserAgent != "Player/1" || s.SourceReferer != ref {
		t.Errorf("after user_agent: %q %q", s.SourceUserAgent, s.SourceReferer)
	}
	if res := bulk(http.StatusOK, `"action":"referer","source_referer":""`); res.OK != 2 {
		t.Errorf("referer: %+v", res)
	}
	if s := get(one); s.SourceUserAgent != "Player/1" || s.SourceReferer != "" {
		t.Errorf("after referer: %q %q", s.SourceUserAgent, s.SourceReferer)
	}
	for _, bad := range []string{`"action":"archive_days"`, `"action":"archive_days","archive_days":31`, `"action":"user_agent"`, `"action":"referer"`} {
		bulk(http.StatusBadRequest, bad)
	}
}

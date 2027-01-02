package xtream

import (
	"context"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/modules"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

var _ modules.LineContent = (*Handler)(nil)

// TestLineContent runs against a throwaway database (IPTVOS_TEST_DATABASE_URL):
// a module's app gets the line's channels and films (and nothing of another
// bouquet), play links only for the line's own titles, and a catch-up link
// that names the range.
func TestLineContent(t *testing.T) {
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
	tag := words.Digits(8)
	stream := func(name, typ string, archive int) int64 {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO streams (name, stream_slug, source_url, stream_type, archive_days, engine_options, epg_channel_id)
			VALUES ($1, $2, 'https://src.example.com/x.ts', $3, $4, '{"allow_recording": true}', $5) RETURNING id`,
			name+" "+tag, strings.ToLower(name)+"-"+tag, typ, archive, "guide-"+tag).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE id = $1`, id) })
		return id
	}
	bouquet := func(name string, ids ...int64) int {
		var bq int
		if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+" "+tag).Scan(&bq); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM bouquets WHERE id = $1`, bq) })
		for _, id := range ids {
			if _, err := pool.Exec(ctx, `INSERT INTO bouquet_streams (bouquet_id, stream_id) VALUES ($1, $2)`, bq, id); err != nil {
				t.Fatal(err)
			}
		}
		return bq
	}
	line := func(name string, bq int) *store.User {
		u, err := st.CreateUser(ctx, store.NewUser{Username: name + tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bq}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })
		return u
	}
	news, film, other := stream("News", "live", 3), stream("Film", "vod", 0), stream("Other", "live", 0)
	in := line("in", bouquet("Mine", news, film))
	out := line("out", bouquet("Theirs", other))

	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewPlayBox("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{st: st, b: b, vod: catalog.New(st), links: box}
	req := httptest.NewRequest("GET", "https://panel.example.com/api/m/apps/v1/catalog", nil)

	cat, err := h.LineCatalog(req, in)
	if err != nil {
		t.Fatal(err)
	}
	ids := func(section string) map[int64]map[string]any {
		got := map[int64]map[string]any{}
		for _, e := range cat[section].(map[string]any)["streams"].([]map[string]any) {
			got[e["stream_id"].(int64)] = e
		}
		return got
	}
	live, vod := ids("live"), ids("vod")
	if live[news] == nil || vod[film] == nil || live[other] != nil || len(live) != 1 {
		t.Fatalf("the line's catalogue: live %v vod %v", live, vod)
	}
	if live[news]["archive_days"] != 3 || live[news]["has_epg"] != true {
		t.Fatalf("archive and guide of a live entry: %v", live[news])
	}
	if _, ok := live[news]["play_url"]; ok {
		t.Fatal("the catalogue carries no play links")
	}

	if link, ok := h.LinePlayURL(req, in, "live", news, ""); !ok || !strings.HasPrefix(link, "https://panel.example.com/play/") || !strings.HasSuffix(link, "/ts") {
		t.Fatalf("live link: %q %v", link, ok)
	}
	if _, ok := h.LinePlayURL(req, in, "live", other, "ts"); ok {
		t.Fatal("a channel of another bouquet got a link")
	}
	// ids above the library's offsets are library titles, checked when the link opens (an XUI import in
	// another test of this package may have moved the sequence up there)
	if film < movieOffset {
		if _, ok := h.LinePlayURL(req, out, "vod", film, ""); ok {
			t.Fatal("a film of another bouquet got a link")
		}
		if _, ok := h.LinePlayURL(req, in, "vod", news, ""); ok {
			t.Fatal("a channel as a film got a link")
		}
	}
	if link, ok := h.LinePlayURL(req, in, "vod", film, "m3u8"); !ok || !strings.HasSuffix(link, "/m3u8") {
		t.Fatalf("film link: %q %v", link, ok)
	}

	// the formats an app may ask for
	if f := h.LineFormats(in); !slices.Equal(f, []string{"m3u8", "ts"}) {
		t.Fatalf("formats of a line without a rule: %v", f)
	}
	hlsOnly := *in
	hlsOnly.OutFormats = []string{store.FormatHLS}
	if f := h.LineFormats(&hlsOnly); !slices.Equal(f, []string{"m3u8"}) {
		t.Fatalf("formats of a line with HLS alone: %v", f)
	}
	if link, ok := h.LinePlayURL(req, &hlsOnly, "live", news, "ts"); !ok || !strings.HasSuffix(link, "/m3u8") {
		t.Fatalf("live link of a line with HLS alone: %q %v", link, ok)
	}

	s, err := st.StreamForUser(ctx, in.ID, news)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if since := h.ArchiveSince(s, now); !since.Before(now.Add(-71 * time.Hour)) {
		t.Fatalf("archive since: %v", since)
	}
	start := now.Add(-2 * time.Hour).Truncate(time.Second)
	link := h.CatchupURL(req, in, s, start, 45, "")
	tok, ok := strings.CutPrefix(link, "https://panel.example.com/play/")
	if !ok || !strings.HasSuffix(tok, "/ts") {
		t.Fatalf("catch-up link: %q", link)
	}
	got, err := box.Open(strings.TrimSuffix(tok, "/ts"))
	if err != nil || got.Kind != secure.PlayCatchup || got.ID != news || got.LineID != in.ID || got.Start != start.Unix() || got.Minutes != 45 ||
		got.PassFP != secure.PasswordFingerprint(in.PasswordHash) {
		t.Fatalf("catch-up token: %+v %v", got, err)
	}
}

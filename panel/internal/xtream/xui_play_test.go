package xtream

import (
	"context"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestXUIPlayByOldID runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): a movie and an episode an XUI import wrote play
// under their XUI ids (/movie/…/<xui id>.mkv) for a line of the bouquet, and
// not for a line without it.
func TestXUIPlayByOldID(t *testing.T) {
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
	src := "xui.one:test-play-" + tag
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM vod_libraries WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = 'library')`, src)
		_, _ = pool.Exec(c, `DELETE FROM categories WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = 'category')`, src)
		_, _ = pool.Exec(c, `DELETE FROM bouquets WHERE name LIKE $1`, "%"+tag)
		_, _ = pool.Exec(c, `DELETE FROM xui_import_map WHERE source = $1`, src)
		_, _ = pool.Exec(c, `DELETE FROM xui_imports WHERE source = $1`, src)
	})
	movieURL, episodeURL := "https://vod.example.com/"+tag+".mkv", "https://vod.example.com/"+tag+"e.mkv"
	_, err = st.ImportXUICatalog(ctx, store.XUICatalog{
		Source: src, Sections: []string{"categories", "movies", "series", "bouquets"},
		Categories: []store.XUICategory{{XUIID: 2, Name: "Films " + tag, Type: "vod"}, {XUIID: 3, Name: "Shows " + tag, Type: "series"}},
		Movies:     []store.XUITitle{{XUIID: 10, Categories: []int{2}, Title: store.RemoteTitle{Title: "Film " + tag, URL: movieURL}}},
		Series: []store.XUITitle{{XUIID: 1, Categories: []int{3}, EpisodeIDs: []int64{20},
			Title: store.RemoteTitle{Title: "Show " + tag, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: episodeURL}}}}},
		Bouquets: []store.XUIBouquet{{XUIID: 1, Name: "Full " + tag, Movies: []int64{10}, Series: []int64{1}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	full, err := st.XUIMapped(ctx, store.XUIKindBouquet, 1)
	if err != nil {
		t.Fatal(err)
	}
	var other int
	if err := pool.QueryRow(ctx, `INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, "Other "+tag).Scan(&other); err != nil {
		t.Fatal(err)
	}
	line := func(name string, bouquet int) *store.User {
		u, err := st.CreateUser(ctx, store.NewUser{Username: name + tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bouquet}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })
		return u
	}
	in, out := line("in", int(full)), line("out", other)

	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.NewPlayBox(secure.RandomToken(32))
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st) // whether links expire
	if err := set.Load(ctx); err != nil {
		t.Fatal(err)
	}
	h := &Handler{st: st, b: b, vod: catalog.New(st), links: box, set: set}
	play := func(u *store.User, kind string, id int64) (int, string) {
		rec := httptest.NewRecorder()
		// kf: a keyframe ask, so no play is counted (no cache in this test)
		h.sendStream(rec, httptest.NewRequest("GET", "/movie/x/y/1.mkv?kf=1", nil), u, kind, id)
		return rec.Code, rec.Header().Get("Location")
	}
	if code, loc := play(in, "vod", 10); code != http.StatusFound || !relayTarget(t, h, loc, in.ID, movieURL) {
		t.Fatalf("movie by XUI id: %d %q", code, loc)
	}
	if code, loc := play(in, "series", 20); code != http.StatusFound || !relayTarget(t, h, loc, in.ID, episodeURL) {
		t.Fatalf("episode by XUI id: %d %q", code, loc)
	}
	if code, _ := play(out, "vod", 10); code != http.StatusNotFound {
		t.Fatalf("a line without the bouquet: %d", code)
	}
	if code, _ := play(in, "vod", 987654321); code != http.StatusNotFound {
		t.Fatalf("an unknown id: %d", code)
	}

	// a second XUI panel with a movie 10 too, in a bouquet the line does not have:
	// the line still gets its own movie 10
	src2 := src + "-2"
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM vod_libraries WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = 'library')`, src2)
		_, _ = pool.Exec(c, `DELETE FROM categories WHERE id IN (SELECT local_id FROM xui_import_map WHERE source = $1 AND kind = 'category')`, src2)
		_, _ = pool.Exec(c, `DELETE FROM xui_import_map WHERE source = $1`, src2)
		_, _ = pool.Exec(c, `DELETE FROM xui_imports WHERE source = $1`, src2)
	})
	if _, err := st.ImportXUICatalog(ctx, store.XUICatalog{
		Source: src2, Sections: []string{"categories", "movies", "bouquets"},
		Categories: []store.XUICategory{{XUIID: 2, Name: "Other films " + tag, Type: "vod"}},
		Movies:     []store.XUITitle{{XUIID: 10, Categories: []int{2}, Title: store.RemoteTitle{Title: "Other film " + tag, URL: movieURL + "2"}}},
		Bouquets:   []store.XUIBouquet{{XUIID: 1, Name: "Second " + tag, Movies: []int64{10}}},
	}); err != nil {
		t.Fatal(err)
	}
	if code, loc := play(in, "vod", 10); code != http.StatusFound || !relayTarget(t, h, loc, in.ID, movieURL) {
		t.Fatalf("movie 10 with two sources: %d %q", code, loc)
	}

	// a channel whose XUI id is taken here by a channel the line cannot watch: the old id finds the import
	taken := int64(970000000) + int64(len(tag))
	if _, err := pool.Exec(ctx, `INSERT INTO streams (id, name, stream_slug, source_url) VALUES ($1, $2, $3, 'https://other.example.com/x.ts')`,
		taken, "Taken "+tag, "taken-"+tag); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM streams WHERE stream_slug = $1 OR id IN (SELECT local_id FROM xui_import_map WHERE source = $2 AND kind = 'stream')`, "taken-"+tag, src)
	})
	if _, err := st.ImportXUICatalog(ctx, store.XUICatalog{
		Source: src, Sections: []string{"live", "bouquets"}, MaxChannelID: taken,
		Channels: []store.XUIChannel{{XUIID: taken, Name: "XUI " + tag, Sources: []string{"https://live.example.com/" + tag + ".ts"}, ProviderIDs: []int{0}}},
		Bouquets: []store.XUIBouquet{{XUIID: 1, Name: "Full " + tag, Channels: []int64{taken}}},
	}); err != nil {
		t.Fatal(err)
	}
	if s := h.xuiChannel(ctx, in, taken); s == nil || s.ID == taken || s.Name != "XUI "+tag {
		t.Fatalf("channel by XUI id: %+v", s)
	}
	if s := h.xuiChannel(ctx, out, taken); s != nil {
		t.Fatalf("a line without the bouquet got %+v", s)
	}
}

package xtream

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestImportedSeriesOutput runs against a throwaway database
// (IPTVOS_TEST_DATABASE_URL): episodes the M3U import put into a remote
// series library (admin importSeries: the library, a series category in the
// line's bouquet) come out of get_series_categories / get_series /
// get_series_info as an XC player (TiviMate, IPTV Smarters) reads them, and
// not out of get_vod_streams; a film of the same import stays there.
func TestImportedSeriesOutput(t *testing.T) {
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

	// what the import stores: a film stream and, for a group imported as series, a series category in the bouquet …
	films, series := "Filmler "+tag, "Diziler "+tag
	bouquet := "Bouquet " + tag
	res, err := st.Import(ctx, []store.ImportEntry{{Name: "A Film " + tag, Group: films, Type: "vod", URL: "http://src.example/movie/u/p/" + tag + ".mp4"}},
		store.ImportOptions{Bouquets: map[string][]store.CategoryRef{bouquet: {{Name: films, Type: "vod"}, {Name: series, Type: "series"}}}})
	if err != nil || res.Created != 1 {
		t.Fatalf("import: %+v %v", res, err)
	}
	// … and the episodes in the remote series library
	name, kind, source, mode := "Series "+tag, "series", "remote", "relay"
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source, RemoteMode: &mode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteLibrary(context.Background(), lib.ID) })
	key := store.RemoteKey("Show "+tag, 2019)
	rr, err := st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{{Key: key, Title: "Show " + tag, Year: 2019, Episodes: []store.RemoteEpisode{
		{Season: 1, Episode: 1, URL: "http://src.example/movie/u/p/" + tag + "1.mkv"},
		{Season: 1, Episode: 2, URL: "http://src.example/movie/u/p/" + tag + "2.mkv"},
		{Season: 2, Episode: 1, Title: "Back", URL: "http://src.example/movie/u/p/" + tag + "3.mkv"},
	}}})
	if err != nil || rr.Episodes != 3 {
		t.Fatalf("series: %+v %v", rr, err)
	}
	cats, err := st.ListCategories(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catID := map[string]int{}
	for _, c := range cats {
		catID[c.Type+"|"+c.Name] = c.ID
	}
	seriesCat := catID["series|"+series]
	if _, err := st.SetItemsCategory(ctx, []int64{rr.ItemIDs[key]}, seriesCat); err != nil {
		t.Fatal(err)
	}
	var bid int
	if err := pool.QueryRow(ctx, `SELECT id FROM bouquets WHERE name = $1`, bouquet).Scan(&bid); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteBouquet(context.Background(), bid) })
	u, err := st.CreateUser(ctx, store.NewUser{Username: "line" + tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bid}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })

	h := &Handler{st: st, vod: catalog.New(st)}
	// get_series_categories / get_series
	var gotCat bool
	for _, c := range h.seriesCategories(ctx, u) {
		gotCat = gotCat || c.CategoryID == strconv.Itoa(seriesCat) && c.CategoryName == series
	}
	if !gotCat {
		t.Fatalf("get_series_categories: no %q in %+v", series, h.seriesCategories(ctx, u))
	}
	list := h.seriesList(ctx, "", u, strconv.Itoa(seriesCat))
	if len(list) != 1 || list[0]["name"] != "Show "+tag+" (2019)" || list[0]["category_id"] != strconv.Itoa(seriesCat) {
		t.Fatalf("get_series: %+v", list)
	}
	sid, _ := list[0]["series_id"].(int64)

	// get_series_info: two seasons, episodes by season with ids in the episode range
	rec := httptest.NewRecorder()
	h.seriesInfo(rec, httptest.NewRequest("GET", "/player_api.php?action=get_series_info&series_id="+strconv.FormatInt(sid, 10), nil), u, sid)
	var info struct {
		Seasons []struct {
			SeasonNumber int `json:"season_number"`
			EpisodeCount int `json:"episode_count"`
		} `json:"seasons"`
		Episodes map[string][]struct {
			ID         string `json:"id"`
			EpisodeNum int    `json:"episode_num"`
			Title      string `json:"title"`
			Container  string `json:"container_extension"`
		} `json:"episodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Seasons) != 2 || len(info.Episodes["1"]) != 2 || len(info.Episodes["2"]) != 1 || info.Episodes["2"][0].Title != "S02E01 - Back" {
		t.Fatalf("get_series_info: %s", rec.Body)
	}
	if id, _ := strconv.ParseInt(info.Episodes["1"][0].ID, 10, 64); id <= episodeOffset || info.Episodes["1"][0].Container != "mkv" {
		t.Errorf("episode id / container: %+v", info.Episodes["1"][0])
	}

	// get_vod_streams: the film, never the episodes
	flat, err := st.StreamsForUser(ctx, u.ID, "vod")
	if err != nil {
		t.Fatal(err)
	}
	if len(flat) != 1 || flat[0].Name != "A Film "+tag {
		t.Errorf("get_vod_streams streams: %+v", flat)
	}
	if lv := h.libraryVODStreams(ctx, "", u, "", len(flat)); len(lv) != 0 {
		t.Errorf("get_vod_streams library titles: %+v", lv)
	}
}

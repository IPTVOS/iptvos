package xtream

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// TestEditedDetailsReachPlayers: what an operator typed for a series, a
// season and an episode is what get_series and get_series_info give the
// apps, also after the next metadata fetch; an uploaded picture has a whole
// address.
func TestEditedDetailsReachPlayers(t *testing.T) {
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // after the other clean-ups, which need it
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	tag := words.Digits(8)
	name, kind, source := "Own recordings "+tag, "series", "remote"
	lib, err := st.SaveLibrary(ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteLibrary(context.Background(), lib.ID) })
	key := "own:" + tag
	rr, err := st.UpsertRemoteTitles(ctx, lib.ID, []store.RemoteTitle{{Key: key, Title: "Recording " + tag, Episodes: []store.RemoteEpisode{
		{Season: 1, Episode: 1, URL: "http://src.example/rec/" + tag + "1.mkv"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	id := rr.ItemIDs[key]
	cat, err := st.CreateCategory(ctx, "Own "+tag, "series", nil, false, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteCategory(context.Background(), cat.ID) })
	if _, err := st.SetItemsCategory(ctx, []int64{id}, cat.ID); err != nil {
		t.Fatal(err)
	}
	bname := "Own " + tag
	bq, err := st.SaveBouquet(ctx, 0, &bname, nil, []int{cat.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteBouquet(context.Background(), bq.ID) })
	u, err := st.CreateUser(ctx, store.NewUser{Username: "own" + tag, Status: "active", MaxConnections: 1, BouquetIDs: []int{bq.ID}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DeleteUser(context.Background(), u.ID) })

	str := func(s string) *string { return &s }
	year, runtime, rating := 2026, 95, float32(8.5)
	if err := st.EditItem(ctx, id, store.ItemEdit{Title: str("Cup Final " + tag), Year: &year, ReleaseDate: str("2026-05-30"), Overview: str("Typed by hand."),
		Genres: &[]string{"Sport"}, Actors: str("A. Keeper, B. Striker"), Director: str("C. Referee"), Runtime: &runtime, Rating: &rating,
		Country: str("Norway"), Trailer: str("abcdefghijk"), Poster: str("/logos/own/titles/poster.jpg"), Backdrop: str("https://img.example/back.jpg")}); err != nil {
		t.Fatal(err)
	}
	eps, _ := st.ItemEpisodes(ctx, id)
	if err := st.EditEpisode(ctx, id, eps[0].ID, store.EpisodeEdit{Title: str("First half"), Overview: str("Kick-off."), AirDate: str("2026-05-30"), Still: str("/logos/own/titles/still.jpg")}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSeason(ctx, id, store.Season{Season: 1, Name: "The final", Overview: "One evening.", Poster: "/logos/own/titles/season.jpg"}); err != nil {
		t.Fatal(err)
	}
	// the next fetch finds another title's details: the players keep the operator's
	if err := st.SaveItemMetadata(ctx, id, store.ItemMetadata{TMDB: 900040, Title: "Found", Overview: "Found.", Poster: "https://img.example/found.jpg", Genres: []string{"Drama"},
		GenreIDs: []int{18}, Rating: 5, Runtime: 50, Director: "Found", Actors: "Found", Trailer: "foundfound1"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveEpisodeMeta(ctx, id, []store.EpisodeMeta{{Season: 1, Episode: 1, Title: "Found", Overview: "Found.", Still: "https://img.example/e.jpg"}}); err != nil {
		t.Fatal(err)
	}

	h := &Handler{st: st, vod: catalog.New(st)}
	const base = "http://panel.example"
	list := h.seriesList(ctx, base, u, "")
	if len(list) != 1 {
		t.Fatalf("get_series: %+v", list)
	}
	for k, want := range map[string]any{"title": "Cup Final " + tag, "year": "2026", "plot": "Typed by hand.", "genre": "Sport", "cast": "A. Keeper, B. Striker",
		"director": "C. Referee", "releaseDate": "2026-05-30", "rating": "8.5", "youtube_trailer": "abcdefghijk", "episode_run_time": "95",
		"cover": base + "/logos/own/titles/poster.jpg"} {
		if list[0][k] != want {
			t.Errorf("get_series %s: %v, want %v", k, list[0][k], want)
		}
	}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", base+"/player_api.php?action=get_series_info", nil)
	h.seriesInfo(rec, r, u, id)
	var info struct {
		Seasons []struct{ Name, Overview, Cover string }
		Info    struct {
			Plot     string
			Backdrop []string `json:"backdrop_path"`
		}
		Episodes map[string][]struct {
			Title string
			Info  struct {
				Name, Plot, Releasedate string
				Image                   string `json:"movie_image"`
			}
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if len(info.Seasons) != 1 || info.Seasons[0].Name != "The final" || info.Seasons[0].Overview != "One evening." || info.Seasons[0].Cover != base+"/logos/own/titles/season.jpg" {
		t.Errorf("season: %+v", info.Seasons)
	}
	if info.Info.Plot != "Typed by hand." || len(info.Info.Backdrop) != 1 || info.Info.Backdrop[0] != "https://img.example/back.jpg" {
		t.Errorf("info: %+v", info.Info)
	}
	if e := info.Episodes["1"]; len(e) != 1 || e[0].Title != "S01E01 - First half" || e[0].Info.Plot != "Kick-off." || e[0].Info.Releasedate != "2026-05-30" ||
		e[0].Info.Image != base+"/logos/own/titles/still.jpg" {
		t.Errorf("episode: %+v", info.Episodes)
	}
}

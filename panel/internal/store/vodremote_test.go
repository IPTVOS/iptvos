package store

import (
	"context"
	"os"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

// TestRemoteTitles: a remote library takes series and movies whose files are
// URLs; they show up in the catalog and in the library's counts, play by
// their URL, and a second call with the same key adds episodes instead of
// a second title.
func TestRemoteTitles(t *testing.T) {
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
	s := New(pool)
	name, kind, source := "Remote series test", "series", "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	if lib.Source != "remote" || lib.ScanEvery != 0 || lib.RemoteMode != "direct" {
		t.Fatalf("library %+v", lib)
	}
	relay := "relay"
	if lib, err = s.SaveLibrary(ctx, lib.ID, LibraryInput{RemoteMode: &relay}); err != nil || lib.RemoteMode != "relay" {
		t.Fatalf("relay mode %+v %v", lib, err)
	}
	// a scanned library refuses URLs
	fname, fkind := "Files test", "series"
	flib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &fname, Kind: &fkind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, flib.ID) }()
	if _, err := s.UpsertRemoteTitles(ctx, flib.ID, []RemoteTitle{{Title: "X", Episodes: []RemoteEpisode{{Season: 1, Episode: 1, URL: "http://h/1.mkv"}}}}); err != ErrNotRemote {
		t.Fatalf("files library took URLs: %v", err)
	}

	show := RemoteTitle{Key: "xui:series:7", Title: "The Show", Year: 2020, TMDB: 1234, Overview: "o", Poster: "https://img/p.jpg", Genres: []string{"Drama"},
		Episodes: []RemoteEpisode{
			{Season: 1, Episode: 1, Title: "Pilot", URL: "http://old.panel/series/u/p/100.mkv"},
			{Season: 1, Episode: 2, URL: "http://old.panel/series/u/p/101.mp4?x=1", Container: "mp4"},
		}}
	res, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	if res.Titles != 1 || res.Created != 1 || res.Episodes != 2 {
		t.Fatalf("result %+v", res)
	}
	items, err := s.CatalogItems(ctx, lib.ID)
	if err != nil || len(items) != 1 || items[0].Title != "The Show" || items[0].Files != 2 {
		t.Fatalf("catalog %+v %v", items, err)
	}
	it := items[0]
	eps, err := s.ItemEpisodes(ctx, it.ID)
	if err != nil || len(eps) != 2 || eps[0].Title != "Pilot" || eps[0].Container != "mkv" || eps[1].Container != "mp4" || eps[0].Files != 1 {
		t.Fatalf("episodes %+v %v", eps, err)
	}
	// playing: the URL, no server
	pf, err := s.BestFile(ctx, 0, eps[1].ID)
	if err != nil || pf.SourceURL != "http://old.panel/series/u/p/101.mp4?x=1" || pf.NodeID != 0 || pf.LibraryID != lib.ID || pf.RemoteMode != "relay" {
		t.Fatalf("best file %+v %v", pf, err)
	}
	if _, err := s.BestFile(ctx, 0, eps[0].ID+1_000_000); err == nil {
		t.Fatal("an unknown episode played")
	}
	// the admin's file list carries the link
	files, err := s.ItemFiles(ctx, it.ID)
	if err != nil || len(files) != 2 || files[0].SourceURL == "" || files[0].NodeName != "" {
		t.Fatalf("files %+v %v", files, err)
	}
	// the library counts its links
	lib2, _ := s.LibraryByID(ctx, lib.ID)
	if lib2.Items != 1 || lib2.Files != 2 || lib2.Unmatched != 0 {
		t.Fatalf("counts %+v", lib2)
	}
	// again with one more episode and a changed URL of the first: same title, three files, title kept
	show.Title = "The Show (renamed)"
	show.Episodes = []RemoteEpisode{{Season: 1, Episode: 1, URL: "http://new.panel/series/u/p/100.mkv"}, {Season: 2, Episode: 1, URL: "http://old.panel/series/u/p/200.mkv"}}
	res, err = s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{show})
	if err != nil || res.Created != 0 || res.Episodes != 2 {
		t.Fatalf("second result %+v %v", res, err)
	}
	items, _ = s.CatalogItems(ctx, lib.ID)
	if len(items) != 1 || items[0].Files != 4 || items[0].Title != "The Show (renamed)" {
		t.Fatalf("after second call %+v", items)
	}
	eps, _ = s.ItemEpisodes(ctx, it.ID)
	if len(eps) != 3 || eps[0].Files != 2 || eps[0].Title != "Pilot" {
		t.Fatalf("episodes after second call %+v", eps)
	}
	// a remote movie library
	mname, mkind := "Remote movies test", "movie"
	mlib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &mname, Kind: &mkind, Source: &source})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, mlib.ID) }()
	res, err = s.UpsertRemoteTitles(ctx, mlib.ID, []RemoteTitle{{Title: "Movie", Year: 2001, URL: "http://old.panel/movie/u/p/5.mkv", Runtime: 90}, {Title: "No URL", Year: 1999}})
	if err != nil || res.Titles != 2 || res.Created != 2 {
		t.Fatalf("movies %+v %v", res, err)
	}
	items, _ = s.CatalogItems(ctx, mlib.ID)
	if len(items) != 1 || items[0].Title != "Movie" || items[0].Folder != "movie (2001)" {
		t.Fatalf("movie catalog %+v", items)
	}
	pf, err = s.BestFile(ctx, items[0].ID, 0)
	if err != nil || pf.SourceURL != "http://old.panel/movie/u/p/5.mkv" || pf.Container != "mkv" || pf.DurationMS != 90*60_000 {
		t.Fatalf("movie play %+v %v", pf, err)
	}
	if err := s.DeleteRemoteTitle(ctx, items[0].ID); err != nil {
		t.Fatal(err)
	}
	if items, _ = s.CatalogItems(ctx, mlib.ID); len(items) != 0 {
		t.Fatalf("deleted title still listed %+v", items)
	}
	// not for scanned titles
	var scanned int64
	if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title) VALUES ($1, 'series', 'f', 'F') RETURNING id`, flib.ID).Scan(&scanned); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRemoteTitle(ctx, scanned); err != ErrNotFound {
		t.Fatalf("scanned title deleted as remote: %v", err)
	}
}

// A series whose name ends in a number of the future was stored as a title of
// that year: the next import finds it all the same.
func TestFindSeriesOnceReadWithAFutureYear(t *testing.T) {
	s, ctx := vodTestStore(t)
	lib := vodTestLibrary(t, s, ctx, "Future year test", "series")
	eps := []RemoteEpisode{{Season: 1, Episode: 1, URL: "http://203.0.113.5/series/u/p/90211.mkv"}}
	old, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{{Key: "harbour (2049)", Title: "Harbour", Year: 2049, Episodes: eps}})
	if err != nil {
		t.Fatal(err)
	}
	now := []RemoteTitle{{Key: "harbour 2049", Title: "Harbour 2049", Episodes: eps}}
	if err := s.FindSeries(ctx, lib.ID, now); err != nil || now[0].Item != old.ItemIDs["harbour (2049)"] {
		t.Fatalf("item %d, want %d (%v)", now[0].Item, old.ItemIDs["harbour (2049)"], err)
	}
}

// What TMDB does not know about a title stays as the playlist gave it; the
// details of a wrong match go with it.
func TestMetadataKeepsWhatItLacks(t *testing.T) {
	s, ctx := vodTestStore(t)
	lib := vodTestLibrary(t, s, ctx, "Metadata test", "series")
	r, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{{Key: "k", Title: "Quiet Valley", Year: 2001, Overview: "A valley.", Poster: "http://203.0.113.5/p.jpg", Genres: []string{"Drama"}, Runtime: 45, Rating: 7,
		Episodes: []RemoteEpisode{{Season: 1, Episode: 1, Title: "Arrival", Still: "http://203.0.113.5/s.jpg", Runtime: 44, URL: "http://203.0.113.5/series/u/p/90221.mkv"}}}})
	if err != nil {
		t.Fatal(err)
	}
	id := r.ItemIDs["k"]
	state := func() (out string) {
		t.Helper()
		if err := s.pool.QueryRow(ctx, `SELECT concat_ws('|', i.title, i.year, i.overview, i.poster, array_to_string(i.genres, ','), array_to_string(i.genre_ids, ','), i.rating, i.runtime, e.title, e.overview, e.still, e.runtime)
			FROM vod_items i JOIN vod_episodes e ON e.item_id = i.id WHERE i.id = $1`, id).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	save := func(m ItemMetadata, e EpisodeMeta) {
		t.Helper()
		if m.Genres == nil {
			m.Genres = []string{}
		}
		e.Season, e.Episode = 1, 1
		if err := s.SaveItemMetadata(ctx, id, m); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveEpisodeMeta(ctx, id, []EpisodeMeta{e}); err != nil {
			t.Fatal(err)
		}
	}
	save(ItemMetadata{TMDB: 9001, Title: "The Quiet Valley"}, EpisodeMeta{Overview: "They arrive."})
	if got := state(); got != "The Quiet Valley|2001|A valley.|http://203.0.113.5/p.jpg|Drama||7|45|Arrival|They arrive.|http://203.0.113.5/s.jpg|44" {
		t.Errorf("without a poster at TMDB: %s", got)
	}
	save(ItemMetadata{TMDB: 9001, Title: "The Quiet Valley", Poster: "https://tmdb.example/9001.jpg", Genres: []string{"Crime"}, GenreIDs: []int{80}, Rating: 8}, EpisodeMeta{Title: "One"})
	if got := state(); got != "The Quiet Valley|2001|A valley.|https://tmdb.example/9001.jpg|Crime|80|8|45|One|They arrive.|http://203.0.113.5/s.jpg|44" {
		t.Errorf("with one: %s", got)
	}
	if _, err := s.ResetMetadata(ctx, id, 0, 9002); err != nil {
		t.Fatal(err)
	}
	save(ItemMetadata{TMDB: 9002, Title: "Silent Valley"}, EpisodeMeta{})
	if got := state(); got != "Silent Valley|2001|||||0|0||||0" {
		t.Errorf("matched with another title: %s", got)
	}
}

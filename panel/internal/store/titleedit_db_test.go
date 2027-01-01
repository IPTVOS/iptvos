package store

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

func ptr[T any](v T) *T { return &v }

// TestEditItem: a field typed by hand stays through a metadata fetch, another
// match and an import; what was found for it is kept and given back.
func TestEditItem(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 12})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	name, kind, remote := "Edit test", "series", "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	show := RemoteTitle{Key: "edit:1", Title: "Harbour Nights", Year: 2019, Episodes: []RemoteEpisode{{Season: 1, Episode: 1, URL: "http://files.test/e1.mkv"}}}
	res, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{show})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ItemIDs[show.Ref()]
	released := time.Date(2019, 3, 1, 0, 0, 0, 0, time.UTC)
	fetched := ItemMetadata{TMDB: 900001, Title: "Harbour Nights (found)", Overview: "Found text.", Poster: "https://img.test/found.jpg", Genres: []string{"Drama"}, GenreIDs: []int{18},
		Rating: 7.5, Runtime: 50, ReleaseDate: &released, Year: 2019, Director: "Found Director", Trailer: "foundkey01"}
	if err := s.SaveItemMetadata(ctx, id, fetched); err != nil {
		t.Fatal(err)
	}

	// typed by hand: the plot, the genres, no trailer; the director as it is (not an edit)
	if err := s.EditItem(ctx, id, ItemEdit{Overview: ptr("My own text."), Genres: &[]string{"Harbour", "Crime"}, Trailer: ptr(""), Director: ptr("Found Director")}); err != nil {
		t.Fatal(err)
	}
	it, err := s.ItemByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(it.OwnFields)
	if !slices.Equal(it.OwnFields, []string{"genres", "overview", "trailer"}) || it.Overview != "My own text." || len(it.GenreIDs) != 0 || it.Trailer != "" {
		t.Fatalf("after the edit: own %v, %q, genre ids %v, trailer %q", it.OwnFields, it.Overview, it.GenreIDs, it.Trailer)
	}
	own, err := s.ItemOwn(ctx, id)
	if err != nil || own.Found["overview"] != "Found text." || own.Found["trailer"] != "foundkey01" {
		t.Fatalf("what was found is not kept: %v %v", own.Found, err)
	}

	// a reload finds other values: the own fields stay, the others follow
	fetched.Overview, fetched.Director, fetched.Genres, fetched.GenreIDs, fetched.Trailer = "Found again.", "Another Director", []string{"Drama", "Mystery"}, []int{18, 9648}, "foundkey02"
	if err := s.SaveItemMetadata(ctx, id, fetched); err != nil {
		t.Fatal(err)
	}
	it, _ = s.ItemByID(ctx, id)
	if it.Overview != "My own text." || !slices.Equal(it.Genres, []string{"Harbour", "Crime"}) || len(it.GenreIDs) != 0 || it.Trailer != "" || it.Director != "Another Director" {
		t.Fatalf("a reload wrote over the edit: %+v", it)
	}

	// an import of the same title fills nothing the operator emptied
	show.Overview, show.Trailer = "The playlist's text.", "listkey0001"
	if _, err := s.UpsertRemoteTitles(ctx, lib.ID, []RemoteTitle{show}); err != nil {
		t.Fatal(err)
	}
	if it, _ = s.ItemByID(ctx, id); it.Overview != "My own text." || it.Trailer != "" {
		t.Fatalf("an import wrote over the edit: %q %q", it.Overview, it.Trailer)
	}

	// given back: the newest found value, and the genres' ids with them
	if err := s.EditItem(ctx, id, ItemEdit{Release: []string{"overview", "genres"}}); err != nil {
		t.Fatal(err)
	}
	it, _ = s.ItemByID(ctx, id)
	if it.Overview != "Found again." || !slices.Equal(it.Genres, []string{"Drama", "Mystery"}) || !slices.Equal(it.GenreIDs, []int{18, 9648}) || !slices.Equal(it.OwnFields, []string{"trailer"}) {
		t.Fatalf("given back: %q %v %v own %v", it.Overview, it.Genres, it.GenreIDs, it.OwnFields)
	}

	// another match: its details go, the own ones stay
	if err := s.EditItem(ctx, id, ItemEdit{Poster: ptr("/logos/own/titles/abc.jpg")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResetMetadata(ctx, id, 0, 900002); err != nil {
		t.Fatal(err)
	}
	it, _ = s.ItemByID(ctx, id)
	if it.Poster != "/logos/own/titles/abc.jpg" || it.Overview != "" || it.Trailer != "" || it.MetadataAt != nil {
		t.Fatalf("after another match: %+v", it)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Release: []string{"poster"}}); err != nil {
		t.Fatal(err)
	}
	if it, _ = s.ItemByID(ctx, id); it.Poster != "" { // the old match's poster is not the new one's
		t.Fatalf("the other title's poster came back: %q", it.Poster)
	}

	// episodes
	eps, _ := s.ItemEpisodes(ctx, id)
	if len(eps) != 1 {
		t.Fatal("episodes", len(eps))
	}
	if err := s.EditEpisode(ctx, id, eps[0].ID, EpisodeEdit{Title: ptr("The Quay"), AirDate: ptr("2019-03-08")}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEpisodeMeta(ctx, id, []EpisodeMeta{{Season: 1, Episode: 1, Title: "Pilot", Overview: "Found episode text.", Still: "https://img.test/e1.jpg"}}); err != nil {
		t.Fatal(err)
	}
	eps, _ = s.ItemEpisodes(ctx, id)
	if e := eps[0]; e.Title != "The Quay" || e.Overview != "Found episode text." || e.AirDate == nil || e.AirDate.Format(time.DateOnly) != "2019-03-08" || len(e.OwnFields) != 2 {
		t.Fatalf("episode after a reload: %+v", e)
	}
	if err := s.EditEpisode(ctx, id, eps[0].ID, EpisodeEdit{Release: []string{"title", "air_date"}}); err != nil {
		t.Fatal(err)
	}
	if eps, _ = s.ItemEpisodes(ctx, id); eps[0].Title != "Pilot" || eps[0].AirDate != nil || len(eps[0].OwnFields) != 0 {
		t.Fatalf("episode given back: %+v", eps[0])
	}
	if err := s.EditEpisode(ctx, id+1_000_000, eps[0].ID, EpisodeEdit{Title: ptr("x")}); err != ErrNotFound {
		t.Fatal("an episode of another title:", err)
	}

	// seasons
	if err := s.SetSeason(ctx, id, Season{Season: 1, Name: "The first winter"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSeason(ctx, id, Season{Season: 7, Name: "None"}); err != ErrNotFound {
		t.Fatal("a season without episodes:", err)
	}
	if m, _ := s.ItemSeasonDetails(ctx, id); m[1].Name != "The first winter" {
		t.Fatal(m)
	}
	if err := s.SetSeason(ctx, id, Season{Season: 1}); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.ItemSeasonDetails(ctx, id); len(m) != 0 {
		t.Fatal("an emptied season keeps its row")
	}
}

// TestEditItemRace: metadata fetches that end while the operator saves never
// write over what he typed, whichever comes first.
func TestEditItemRace(t *testing.T) {
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 12})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	name, kind := "Edit race test", "movie"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteLibrary(ctx, lib.ID) }()
	for round := range 20 {
		var id int64
		if err := pool.QueryRow(ctx, `INSERT INTO vod_items (library_id, kind, folder, title, overview) VALUES ($1, 'movie', $2, 'Race', 'first') RETURNING id`,
			lib.ID, "race-"+string(rune('a'+round))).Scan(&id); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make(chan error, 9)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs <- s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: 900010, Title: "Found title", Overview: "found", Runtime: 90, Rating: 6})
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs <- s.EditItem(ctx, id, ItemEdit{Title: ptr("My title"), Overview: ptr("mine"), Runtime: ptr(123)})
		}()
		close(start)
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatal(err)
			}
		}
		it, err := s.ItemByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if it.Title != "My title" || it.Overview != "mine" || it.Runtime != 123 || it.Rating != 6 {
			t.Fatalf("round %d: the edit is gone: %q %q %d %v", round, it.Title, it.Overview, it.Runtime, it.Rating)
		}
	}
}

// TestMatchRules: a rule is found by the title without case, accents and punctuation.
func TestMatchRules(t *testing.T) {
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
	m, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "Cup Final: Éast v West", TMDB: 900020})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteMatchRule(ctx, m.ID) }()
	if _, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "cup final east v west", SearchTitle: "x"}); err != ErrConflict {
		t.Fatal("the same title twice:", err)
	}
	if _, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "…", SearchTitle: "x"}); err != ErrInvalid {
		t.Fatal("a title without letters:", err)
	}
	if r := s.MatchRuleFor(ctx, "movie", "CUP FINAL - East v West", 0); r == nil || r.TMDB != 900020 {
		t.Fatal("the rule is not found", r)
	}
	if s.MatchRuleFor(ctx, "series", "Cup Final East v West", 0) != nil || s.MatchRuleFor(ctx, "movie", "Cup Final", 0) != nil {
		t.Fatal("a rule for another kind or title")
	}
	// what the operator types is a file or playlist name; the title it is compared with is the import's
	for _, typed := range []string{"Quiet Valley (2018)", "Quiet.Valley.2018.1080p.mkv", "DE | Quiet Valley (2018)"} {
		r, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: typed, SearchTitle: "1917"})
		if err != nil {
			t.Fatal(typed, err)
		}
		if got := s.MatchRuleFor(ctx, "movie", "Quiet Valley", 2018); got == nil || got.ID != r.ID || got.SearchTitle != "1917" || got.Title != typed {
			t.Fatalf("%q does not match the imported title: %+v", typed, got)
		}
		if s.MatchRuleFor(ctx, "movie", "Quiet Valley", 0) == nil || s.MatchRuleFor(ctx, "movie", "Quiet Valley", 1975) != nil {
			t.Fatalf("%q: a year that is not known matches, another film's does not", typed)
		}
		if _, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "quiet valley 2018", TMDB: 5}); err != ErrConflict {
			t.Fatal(typed, "the same film twice:", err)
		}
		if err := s.DeleteMatchRule(ctx, r.ID); err != nil {
			t.Fatal(err)
		}
	}
	any, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "Quiet Valley", TMDB: 7})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteMatchRule(ctx, any.ID) }()
	year, err := s.SaveMatchRule(ctx, MatchRule{Kind: "movie", Title: "Quiet Valley (1975)", TMDB: 8})
	if err != nil {
		t.Fatal("a rule per year:", err)
	}
	defer func() { _ = s.DeleteMatchRule(ctx, year.ID) }()
	if a, b := s.MatchRuleFor(ctx, "movie", "Quiet Valley", 1975), s.MatchRuleFor(ctx, "movie", "Quiet Valley", 2018); a == nil || a.TMDB != 8 || b == nil || b.TMDB != 7 {
		t.Fatalf("the rule of the year first: %+v %+v", a, b)
	}
	show, err := s.SaveMatchRule(ctx, MatchRule{Kind: "series", Title: "DE | Harbour.Nights.S01E02.720p.mkv", TMDB: 9})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.DeleteMatchRule(ctx, show.ID) }()
	if r := s.MatchRuleFor(ctx, "series", "Harbour Nights", 2019); r == nil || r.TMDB != 9 {
		t.Fatal("a series typed as one of its episodes", r)
	}
	for _, typed := range []string{"…", " - ", "()"} {
		if _, err := s.SaveMatchRule(ctx, MatchRule{Kind: "series", Title: typed, TMDB: 9}); err != ErrInvalid {
			t.Fatalf("%q has no title: %v", typed, err)
		}
	}
	if err := s.DeleteMatchRule(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMatchRule(ctx, m.ID); err != ErrNotFound {
		t.Fatal(err)
	}
}

// TestEditKeepsGenreIDs: the genres' ids (the automatic categories give the
// operator's own genres theirs) stay when another field is edited, and go
// when the genres are.
func TestEditKeepsGenreIDs(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	film := RemoteTitle{Key: "ids:1", Title: "Quiet Valley", Year: 2018, URL: "http://files.test/ids1.mkv"}
	res, err := s.UpsertRemoteTitles(ctx, lib, []RemoteTitle{film})
	if err != nil {
		t.Fatal(err)
	}
	id := res.ItemIDs[film.Ref()]
	if err := s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: 900031, Title: "Quiet Valley", Genres: []string{"Drama"}, GenreIDs: []int{18}}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Genres: &[]string{"Crime", "Harbour"}}); err != nil {
		t.Fatal(err)
	}
	ids := func() string {
		var out string
		if err := s.pool.QueryRow(ctx, `SELECT genre_ids::text || ' ' || COALESCE(found->>'genre_ids', '-') FROM vod_items WHERE id = $1`, id).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := ids(); got != "{} [18]" {
		t.Fatal("own genres have no ids yet:", got)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE vod_items SET genre_ids = '{80}' WHERE id = $1`, id); err != nil { // as the automatic categories do for "Crime"
		t.Fatal(err)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Director: ptr("Somebody"), Genres: &[]string{"Crime", "Harbour"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Actors: ptr("Somebody Else")}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "{80} [18]" {
		t.Fatal("an edit of another field took the ids:", got)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Genres: &[]string{"Harbour"}}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "{} [18]" {
		t.Fatal("other genres keep the old ids:", got)
	}
	if err := s.EditItem(ctx, id, ItemEdit{Release: []string{"genres"}}); err != nil {
		t.Fatal(err)
	}
	if got := ids(); got != "{18} -" {
		t.Fatal("the found genres come back with their ids:", got)
	}
}

// TestMergeKeepsOwnFields: the copy of a film that is folded into another
// title gives it what the operator typed for it, where that title has
// nothing of its own.
func TestMergeKeepsOwnFields(t *testing.T) {
	s, ctx, lib := editLibrary(t, "movie")
	a, b := RemoteTitle{Key: "merge:a", Title: "Quiet Valley", Year: 2018, URL: "http://files.test/ma.mkv"}, RemoteTitle{Key: "merge:b", Title: "Quiet Valley", Year: 2018, URL: "http://files.test/mb.mkv"}
	res, err := s.UpsertRemoteTitles(ctx, lib, []RemoteTitle{a, b})
	if err != nil {
		t.Fatal(err)
	}
	keep, gone := res.ItemIDs[a.Ref()], res.ItemIDs[b.Ref()]
	for _, id := range []int64{keep, gone} {
		if err := s.SaveItemMetadata(ctx, id, ItemMetadata{TMDB: 900041, Title: "Quiet Valley", Overview: "Found text.", Poster: "https://img.test/found.jpg",
			Genres: []string{"Drama"}, GenreIDs: []int{18}, Director: "Found Director"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.EditItem(ctx, keep, ItemEdit{Overview: ptr("Kept text."), Country: ptr("Nowhere")}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditItem(ctx, gone, ItemEdit{Overview: ptr("Copy text."), Poster: ptr("/logos/own/titles/0123456789abcdef01234567.jpg"), Genres: &[]string{"Harbour"},
		Director: ptr(""), Trailer: ptr("ownkey00001")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO vod_seasons (item_id, season, name) VALUES ($1, 1, 'Part one')`, gone); err != nil {
		t.Fatal(err)
	}
	var file int64
	if err := s.pool.QueryRow(ctx, `SELECT id FROM vod_files WHERE item_id = $1`, gone).Scan(&file); err != nil {
		t.Fatal(err)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var out SourceSync
	if err := mergeItems(ctx, tx, []titleMerge{{from: gone, to: keep, file: file}}, &out); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := s.pool.QueryRow(ctx, `SELECT array_to_string(ARRAY(SELECT unnest(own_fields) ORDER BY 1), ',') || ' | ' || overview || ' | ' || country || ' | ' || poster || ' | ' ||
			array_to_string(genres, ',') || genre_ids::text || ' | ' || director || ' | ' || trailer || ' | ' || found::text || ' | ' ||
			(SELECT count(*) FROM vod_items WHERE id = $2) || (SELECT name FROM vod_seasons WHERE item_id = $1)
		FROM vod_items WHERE id = $1`, keep, gone).Scan(&got); err != nil {
		t.Fatal(err)
	}
	want := `country,director,genres,overview,poster,trailer | Kept text. | Nowhere | /logos/own/titles/0123456789abcdef01234567.jpg | Harbour{} |  | ownkey00001 | ` +
		`{"genres": ["Drama"], "poster": "https://img.test/found.jpg", "director": "Found Director", "overview": "Found text.", "genre_ids": [18]} | 0Part one`
	if got != want {
		t.Fatalf("after the merge\n got %s\nwant %s", got, want)
	}
	// a fetch leaves them, and giving one back shows what was found
	if err := s.SaveItemMetadata(ctx, keep, ItemMetadata{TMDB: 900041, Title: "Quiet Valley", Poster: "https://img.test/new.jpg", Genres: []string{"Drama"}, GenreIDs: []int{18}, Director: "New Director"}); err != nil {
		t.Fatal(err)
	}
	if err := s.EditItem(ctx, keep, ItemEdit{Release: []string{"director"}}); err != nil {
		t.Fatal(err)
	}
	it, err := s.ItemByID(ctx, keep)
	if err != nil || it.Poster != "/logos/own/titles/0123456789abcdef01234567.jpg" || it.Director != "New Director" || !slices.Equal(it.Genres, []string{"Harbour"}) {
		t.Fatalf("after a fetch: %+v %v", it, err)
	}
}

// editLibrary: a remote library for a test, gone with it.
func editLibrary(t *testing.T, kind string) (*Store, context.Context, int) {
	t.Helper()
	url := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	s := New(pool)
	name, remote := "Edit "+t.Name(), "remote"
	lib, err := s.SaveLibrary(ctx, 0, LibraryInput{Name: &name, Kind: &kind, Source: &remote})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DeleteLibrary(ctx, lib.ID) })
	return s, ctx, lib.ID
}

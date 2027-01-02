package xtream

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// vodRig is a handler on a throwaway database (IPTVOS_TEST_DATABASE_URL).
type vodRig struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	st   *store.Store
	h    *Handler
	tag  string
}

func newVODRig(t *testing.T) *vodRig {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	return &vodRig{t: t, ctx: ctx, pool: pool, st: st, h: &Handler{st: st, vod: catalog.New(st)}, tag: words.Digits(8)}
}

func (r *vodRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.ctx, sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *vodRig) id(sql string, args ...any) int64 {
	r.t.Helper()
	var id int64
	if err := r.pool.QueryRow(r.ctx, sql, args...).Scan(&id); err != nil {
		r.t.Fatal(err)
	}
	return id
}

func (r *vodRig) library(kind string) int {
	name, source := kind+" "+words.Digits(8), "remote"
	lib, err := r.st.SaveLibrary(r.ctx, 0, store.LibraryInput{Name: &name, Kind: &kind, Source: &source})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = r.st.DeleteLibrary(context.Background(), lib.ID) })
	return lib.ID
}

func (r *vodRig) titles(lib int, list ...store.RemoteTitle) map[string]int64 {
	r.t.Helper()
	res, err := r.st.UpsertRemoteTitles(r.ctx, lib, list)
	if err != nil {
		r.t.Fatal(err)
	}
	r.h.vod.Invalidate()
	return res.ItemIDs
}

func (r *vodRig) line(name string, bouquets ...int) *store.User {
	r.t.Helper()
	u, err := r.st.CreateUser(r.ctx, store.NewUser{Username: name + r.tag, Status: "active", MaxConnections: 1, BouquetIDs: bouquets}, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _, _ = r.st.DeleteUser(context.Background(), u.ID) })
	return u
}

func (r *vodRig) bouquet(name string) int {
	id := int(r.id(`INSERT INTO bouquets (name) VALUES ($1) RETURNING id`, name+" "+r.tag))
	r.t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM bouquets WHERE id = $1`, id) })
	return id
}

func (r *vodRig) category(name, typ string, adult bool, auto *store.AutoRule) int {
	r.t.Helper()
	var id int
	if auto != nil {
		var err error
		if id, err = r.st.CreateAutoCategory(r.ctx, name+" "+r.tag, typ, "k"+name+r.tag, *auto, "lib"); err != nil {
			r.t.Fatal(err)
		}
	} else {
		id = int(r.id(`INSERT INTO categories (name, category_type, is_adult) VALUES ($1, $2, $3) RETURNING id`, name+" "+r.tag, typ, adult))
	}
	r.t.Cleanup(func() { _, _ = r.pool.Exec(context.Background(), `DELETE FROM categories WHERE id = $1`, id) })
	return id
}

// TestListedIsPlayable: for every kind of bouquet, a line may open exactly
// the titles its lists name.
func TestListedIsPlayable(t *testing.T) {
	r := newVODRig(t)
	films, off := r.library("movie"), r.library("movie")
	drama, hand, adult := store.RemoteTitle{Key: "drama", Title: "Drama One", URL: "http://src.example/1.mkv"},
		store.RemoteTitle{Key: "hand", Title: "Hand Two", URL: "http://src.example/2.mp4"},
		store.RemoteTitle{Key: "adult", Title: "Adult Three", URL: "http://src.example/3.ts"}
	ids := r.titles(films, drama, hand, adult)
	offIDs := r.titles(off, store.RemoteTitle{Key: "off", Title: "Switched Off", URL: "http://src.example/4.mp4"})
	r.exec(`UPDATE vod_libraries SET enabled = false WHERE id = $1`, off)
	r.exec(`UPDATE vod_items SET genre_ids = '{18}', genres = '{Drama}' WHERE id = $1`, ids["drama"])
	auto := r.category("Drama", "vod", false, &store.AutoRule{Library: films, Type: "genre", Genre: 18})
	manual, adultCat := r.category("Hand", "vod", false, nil), r.category("XX", "vod", true, nil)
	for id, cat := range map[int64]int{ids["hand"]: manual, ids["adult"]: adultCat} {
		if _, err := r.st.SetItemsCategory(r.ctx, []int64{id}, cat); err != nil {
			t.Fatal(err)
		}
	}
	bqAuto, bqHand, bqLib, bqNone := r.bouquet("auto"), r.bouquet("hand"), r.bouquet("lib"), r.bouquet("none")
	r.exec(`INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2), ($3, $4)`, bqAuto, auto, bqHand, manual)
	r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, bqLib, films)
	r.h.vod.Invalidate()
	hide := r.line("hide", bqLib)
	r.exec(`UPDATE users SET adult_mode = 'hide' WHERE id = $1`, hide.ID)
	hide.AdultMode = "hide"
	for _, c := range []struct {
		name string
		u    *store.User
		want []string
	}{
		{"automatic category", r.line("a", bqAuto), []string{"drama"}},
		{"manual category", r.line("b", bqHand), []string{"hand"}},
		{"library", r.line("c", bqLib), []string{"drama", "hand", "adult"}},
		{"adult hidden", hide, []string{"drama", "hand"}},
		{"other bouquet", r.line("d", bqNone), nil},
		{"no bouquet", r.line("e"), []string{"drama", "hand", "adult"}},
	} {
		want := map[int64]bool{}
		for _, k := range c.want {
			want[ids[k]] = true
		}
		listed := map[int64]bool{}
		for _, m := range r.h.libraryVODStreams(r.ctx, "", c.u, "", 0) {
			listed[m["stream_id"].(int64)-movieOffset] = true
		}
		for k, id := range ids {
			_, _, info := r.h.findLibraryItem(r.ctx, c.u, "movie", id)
			if play := r.h.libraryAccess(r.ctx, c.u, id, 0); listed[id] != want[id] || play != want[id] || info != want[id] {
				t.Errorf("%s: %s listed %v, playable %v, info %v, want %v", c.name, k, listed[id], play, info, want[id])
			}
		}
		if r.h.libraryAccess(r.ctx, c.u, offIDs["off"], 0) {
			t.Errorf("%s: a title of a library that is off is playable", c.name)
		}
	}
}

// TestTitleInSeveralCategories: a film placed in two categories by hand is
// named once in "all" with its main category, in each of its categories when
// one is asked for, and a line with either category in a bouquet may play it.
func TestTitleInSeveralCategories(t *testing.T) {
	r := newVODRig(t)
	films := r.library("movie")
	ids := r.titles(films, store.RemoteTitle{Key: "two", Title: "In Two", URL: "http://src.example/1.mkv"},
		store.RemoteTitle{Key: "none", Title: "In None", URL: "http://src.example/2.mkv"})
	first, second := r.category("First", "vod", false, nil), r.category("Second", "vod", false, nil)
	if err := r.st.SetItemCategories(r.ctx, ids["two"], nil, []int{first, second}, second); err != nil {
		t.Fatal(err)
	}
	bqFirst, bqLib := r.bouquet("first"), r.bouquet("lib")
	r.exec(`INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2)`, bqFirst, first)
	r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2)`, bqLib, films)
	r.h.vod.Invalidate()
	whole, part := r.line("whole", bqLib), r.line("part", bqFirst)
	rows := func(u *store.User, cat string) []map[string]any {
		var out []map[string]any
		for _, m := range r.h.libraryVODStreams(r.ctx, "", u, cat, 0) {
			if m["stream_id"].(int64)-movieOffset == ids["two"] {
				out = append(out, m)
			}
		}
		return out
	}
	all := rows(whole, "")
	if len(all) != 1 || all[0]["category_id"] != strconv.Itoa(second) || !slices.Equal(all[0]["category_ids"].([]int), []int{second, first}) {
		t.Fatalf("all: %v", all)
	}
	for _, cat := range []int{first, second} {
		if in := rows(whole, strconv.Itoa(cat)); len(in) != 1 || in[0]["category_id"] != strconv.Itoa(cat) {
			t.Errorf("category %d: %v", cat, in)
		}
	}
	// the category that is not its main one grants it as well, and only it
	if in := rows(part, ""); len(in) != 1 || !r.h.libraryAccess(r.ctx, part, ids["two"], 0) {
		t.Errorf("a line with the second category: listed %d", len(in))
	}
	if r.h.libraryAccess(r.ctx, part, ids["none"], 0) {
		t.Error("a title outside the category is playable")
	}
	var names []string
	for _, c := range libraryCategories(r.h.libraries(r.ctx, whole, "movie"), nil) {
		names = append(names, c.CategoryID)
	}
	if !slices.Contains(names, strconv.Itoa(first)) || !slices.Contains(names, strconv.Itoa(second)) {
		t.Errorf("categories %v, want both", names)
	}
}

// TestContainerExtension: apps are told what a film is: its own type, HLS
// only when it is HLS, mp4 when the address does not say.
func TestContainerExtension(t *testing.T) {
	for url, want := range map[string]string{
		"http://h.example/movie/u/p/1.mkv": "mkv", "http://h.example/movie/u/p/1.mp4?x=1": "mp4", "http://h.example/1.ts": "ts",
		"http://h.example/film/index.m3u8": "m3u8", "http://h.example/film/12": "mp4",
	} {
		s := store.Stream{ID: 1, StreamType: "vod", SourceURL: url}
		if got := (&Handler{}).streamEntry("", 1, s, "0", ageLock{})["container_extension"]; got != want {
			t.Errorf("%s: %v, want %s", url, got, want)
		}
	}
	r := newVODRig(t)
	lib := r.library("movie")
	ids := r.titles(lib, store.RemoteTitle{Key: "a", Title: "No Extension", URL: "http://h.example/film/12"})
	rec := httptest.NewRecorder()
	r.h.libraryVODInfo(rec, httptest.NewRequest("GET", "/", nil), r.line("x"), movieOffset+ids["a"])
	var out struct {
		Data map[string]any `json:"movie_data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Data["container_extension"] != "mp4" {
		t.Fatalf("library film: %s %v", rec.Body, err)
	}
}

// TestNewEpisode: an episode added to a series that has its metadata asks
// TMDB for it, and the series counts as updated.
func TestNewEpisode(t *testing.T) {
	r := newVODRig(t)
	lib := r.library("series")
	show := store.RemoteTitle{Key: "show", Title: "Show " + r.tag, Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://h.example/1.mkv"}}}
	id := r.titles(lib, show, store.RemoteTitle{Key: "newer", Title: "Newer " + r.tag, Episodes: show.Episodes})["show"]
	r.exec(`UPDATE vod_items SET tmdb_id = 77, metadata_at = now(), genre_ids = '{18}', title = 'Matched', added_at = now() - interval '90 days', content_at = now() - interval '90 days' WHERE id = $1`, id)
	r.exec(`UPDATE vod_episodes SET added_at = now() - interval '90 days' WHERE item_id = $1`, id)
	r.exec(`UPDATE vod_items SET content_at = now() - interval '1 day' WHERE library_id = $1 AND id <> $2`, lib, id)
	pending := func() bool {
		return r.id(`SELECT count(*) FROM vod_items WHERE id = $1 AND metadata_at IS NULL`, id) == 1
	}
	r.titles(lib, show) // nothing new
	if pending() {
		t.Fatal("the same episodes asked TMDB again")
	}
	show.Episodes = append(show.Episodes, store.RemoteEpisode{Season: 1, Episode: 2, URL: "http://h.example/2.mkv"})
	r.titles(lib, show)
	if !pending() {
		t.Fatal("a new episode does not ask TMDB")
	}
	u := r.line("n")
	var list []map[string]any // those of this library
	for _, s := range r.h.seriesList(r.ctx, "", u, "") {
		if s["category_id"] == strconv.Itoa(libCatID(lib, 0)) {
			list = append(list, s)
		}
	}
	if len(list) != 2 || list[0]["series_id"] != id || list[0]["title"] != "Matched" {
		t.Fatalf("the updated series is not the first: %v", list)
	}
	fresh := func(v any) bool {
		n, _ := strconv.ParseInt(v.(string), 10, 64)
		return time.Since(time.Unix(n, 0)) < time.Hour
	}
	if !fresh(list[0]["last_modified"]) {
		t.Fatalf("last_modified %v", list[0]["last_modified"])
	}
	rec := httptest.NewRecorder()
	r.h.seriesInfo(rec, httptest.NewRequest("GET", "/", nil), u, id)
	var out struct {
		Episodes map[string][]map[string]any `json:"episodes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Episodes["1"]) != 2 ||
		fresh(out.Episodes["1"][0]["added"]) || !fresh(out.Episodes["1"][1]["added"]) {
		t.Fatalf("episodes %s %v", rec.Body, err)
	}
}

// TestTitlePosterAndAdultFlag: apps get a poster kept in the panel as a whole
// address, and series say they are adult as films do (the PIN lock).
func TestTitlePosterAndAdultFlag(t *testing.T) {
	r := newVODRig(t)
	const poster = "http://panel.example/logos/a.png"
	req := httptest.NewRequest("GET", "http://panel.example/player_api.php", nil)
	u := r.line("adult")
	late := map[string]int{"movie": r.category("Late movie", "vod", true, nil), "series": r.category("Late series", "series", true, nil)} // before the categories are read (kept 30 s)
	for _, kind := range []string{"movie", "series"} {
		lib := r.library(kind)
		title := store.RemoteTitle{Key: "a", Title: "Poster " + r.tag, URL: "http://h.example/1.mkv", Poster: "/logos/a.png"}
		if kind == "series" {
			title.URL, title.Episodes = "", []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://h.example/s1.mkv"}}
		}
		id := r.titles(lib, title)["a"]
		for _, adult := range []string{"0", "1"} {
			if adult == "1" {
				r.exec(`INSERT INTO vod_item_categories (item_id, category_id) VALUES ($1, $2)`, id, late[kind])
				r.h.vod.Invalidate()
			}
			var entry, data map[string]any
			rec := httptest.NewRecorder()
			var info struct {
				Info    map[string]any   `json:"info"`
				Movie   map[string]any   `json:"movie_data"`
				Seasons []map[string]any `json:"seasons"`
			}
			if kind == "movie" {
				for _, m := range r.h.libraryVODStreams(r.ctx, panelBase(req), u, "", 0) {
					if m["stream_id"] == movieOffset+id {
						entry = m
					}
				}
				r.h.libraryVODInfo(rec, req, u, movieOffset+id)
			} else {
				for _, m := range r.h.seriesList(r.ctx, panelBase(req), u, "") {
					if m["series_id"] == id {
						entry = m
					}
				}
				r.h.seriesInfo(rec, req, u, id)
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
				t.Fatal(err)
			}
			listed, big := entry["stream_icon"], info.Info["cover_big"]
			data = info.Movie
			if kind == "series" {
				listed, big, data = entry["cover"], info.Info["cover"], info.Info
				if info.Seasons[0]["cover"] != poster {
					t.Errorf("season cover %v", info.Seasons[0]["cover"])
				}
			}
			if listed != poster || big != poster {
				t.Errorf("%s: poster %v, %v", kind, listed, big)
			}
			if entry["is_adult"] != adult || data["is_adult"] != adult {
				t.Errorf("%s adult %s: listed %v, info %v", kind, adult, entry["is_adult"], data["is_adult"])
			}
		}
	}
	movies, _, _, err := r.h.stalkerMovies(req, u)
	series, _, _ := r.h.stalkerSeries(req, u)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range append(movies, series...) {
		if m.name == "Poster "+r.tag {
			n++
			if m.pic != poster {
				t.Errorf("box portal: %s", m.pic)
			}
		}
	}
	if n != 2 {
		t.Fatalf("box portal lists %d of 2", n)
	}
}

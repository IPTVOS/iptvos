package xtream

import (
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestPlaylistLibraryEntries(t *testing.T) {
	year := 2021
	cats := []store.Category{
		{ID: 3, Name: "Movies DE", Type: "vod"},
		{ID: 8, Name: "Adult", Type: "vod", IsAdult: true},
	}
	lc := &libCats{assign: map[int64][]int{1: {3}, 3: {8}}, cats: map[int]store.Category{}, ordered: cats, granted: map[int]bool{}, hideAdult: true, now: time.Now()}
	for _, c := range cats {
		lc.cats[c.ID] = c
	}
	movies := newLibraryView(store.Library{ID: 1, Name: "Films", Kind: "movie"}, fakeLib{items: []store.VODItem{
		{ID: 1, Title: "Example One", Year: &year, Poster: "/p/1.jpg", Container: "MKV"},
		{ID: 2, Title: "Example Two"},              // no category: the library's catch-all, mp4 by default
		{ID: 3, Title: "Hidden", Container: "mp4"}, // adult category, the line hides adult titles
	}}, true, lc)
	got := libraryMovieEntries([]libraryView{movies})
	if len(got) != 2 {
		t.Fatalf("movies: %+v", got)
	}
	if e := got[0]; e.kind != secure.PlayMovie || e.id != movieOffset+1 || e.name != "Example One (2021)" || e.group != "Movies DE" || e.ext != "mkv" || e.logo != "/p/1.jpg" {
		t.Errorf("first movie: %+v", e)
	}
	if e := got[1]; e.group != "Films" || e.ext != "mp4" {
		t.Errorf("second movie: %+v", e)
	}

	series := newLibraryView(store.Library{ID: 2, Name: "Shows", Kind: "series"}, fakeLib{items: []store.VODItem{
		{ID: 10, Title: "Example Show"},
		{ID: 11, Title: "No episodes"},
	}}, true, lc)
	if ids := seriesItemIDs([]libraryView{series}); len(ids) != 2 {
		t.Fatalf("series ids: %v", ids)
	}
	eps := map[int64][]store.VODEpisode{10: {{ID: 5, Season: 1, Episode: 2, Container: "ts"}}}
	se := librarySeriesEntries([]libraryView{series}, eps)
	if len(se) != 1 || se[0].kind != secure.PlaySeries || se[0].id != episodeOffset+5 || se[0].name != "Example Show S01 E02" || se[0].group != "Shows" || se[0].ext != "ts" {
		t.Errorf("episodes: %+v", se)
	}
}

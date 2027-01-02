package xtream

import (
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// TestForeignCategory: a title is in two categories by hand, the primary one
// in none of the line's bouquets. The line is shown the title in its own
// category only, in every list; a line with the whole library in both.
func TestForeignCategory(t *testing.T) {
	r := newVODRig(t)
	films, shows := r.library("movie"), r.library("series")
	ids := r.titles(films, store.RemoteTitle{Key: "both", Title: "Both", URL: "http://src.example/1.mkv"}, store.RemoteTitle{Key: "main", Title: "Primary only", URL: "http://src.example/2.mkv"})
	show := r.titles(shows, store.RemoteTitle{Key: "both", Title: "Show", Episodes: []store.RemoteEpisode{{Season: 1, Episode: 1, URL: "http://src.example/3.mkv"}}})["both"]
	premium, kids, premiumS, kidsS := r.category("Premium", "vod", true, nil), r.category("Kids", "vod", false, nil), r.category("Premium S", "series", false, nil), r.category("Kids S", "series", false, nil)
	part, whole := r.bouquet("kids"), r.bouquet("whole")
	r.exec(`INSERT INTO bouquet_categories (bouquet_id, category_id) VALUES ($1, $2), ($1, $3)`, part, kids, kidsS)
	r.exec(`INSERT INTO bouquet_libraries (bouquet_id, library_id) VALUES ($1, $2), ($1, $3)`, whole, films, shows)
	for id, cats := range map[int64][2]int{ids["both"]: {premium, kids}, show: {premiumS, kidsS}} {
		if err := r.st.SetItemCategories(r.ctx, id, nil, cats[:], cats[0]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.st.ChangeItemsCategory(r.ctx, []int64{ids["main"]}, premium, store.CategoryReplace); err != nil {
		t.Fatal(err)
	}
	r.h.vod.Invalidate()
	req := httptest.NewRequest("GET", "http://panel.example/", nil)
	for _, c := range []struct {
		name                string
		u                   *store.User
		main, mainS         int
		cats, catsS, listed []int // the title's category_ids, the series', the movie categories the line has
	}{
		{"one category", r.line("kid", part), kids, kidsS, []int{kids}, []int{kidsS}, []int{kids}},
		{"the whole library", r.line("whole", whole), premium, premiumS, []int{premium, kids}, []int{premiumS, kidsS}, []int{premium, kids}},
	} {
		movies := map[int64]map[string]any{}
		for _, m := range r.h.libraryVODStreams(r.ctx, "", c.u, "", 0) {
			movies[m["stream_id"].(int64)-movieOffset] = m
		}
		both := movies[ids["both"]]
		if both == nil || both["category_id"] != strconv.Itoa(c.main) || !slices.Equal(both["category_ids"].([]int), c.cats) || both["is_adult"] != "1" {
			t.Errorf("%s: %v, want category %d of %v, adult", c.name, both, c.main, c.cats)
		}
		if _, there := movies[ids["main"]]; there != (len(c.cats) == 2) {
			t.Errorf("%s: a title of the primary category alone listed: %v", c.name, there)
		}
		var listed []int
		for _, x := range r.h.libraryVODCategories(r.ctx, c.u, nil) {
			id, _ := strconv.Atoi(x.CategoryID)
			listed = append(listed, id)
		}
		slices.Sort(listed)
		if want := slices.Sorted(slices.Values(c.listed)); !slices.Equal(listed, want) {
			t.Errorf("%s: categories %v, want %v", c.name, listed, want)
		}
		if n := len(r.h.libraryVODStreams(r.ctx, "", c.u, strconv.Itoa(premium), 0)); n != 2*(len(c.cats)-1) {
			t.Errorf("%s: %d titles asked for by the primary category", c.name, n)
		}
		for _, s := range r.h.seriesList(r.ctx, "", c.u, "") {
			if s["series_id"] == show && (s["category_id"] != strconv.Itoa(c.mainS) || !slices.Equal(s["category_ids"].([]int), c.catsS)) {
				t.Errorf("%s: series %v of %v, want %d of %v", c.name, s["category_id"], s["category_ids"], c.mainS, c.catsS)
			}
		}
		groups := map[int64]string{}
		for _, e := range r.h.libraryM3U(req, c.u) {
			groups[e.id] = e.group
		}
		if want := map[int]string{kids: "Kids ", premium: "Premium "}[c.main] + r.tag; groups[movieOffset+ids["both"]] != want {
			t.Errorf("%s: playlist group %q, want %q", c.name, groups[movieOffset+ids["both"]], want)
		}
		boxes, _, _, err := r.h.stalkerMovies(req, c.u)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range boxes {
			if m.id == movieOffset+ids["both"] && (m.catID != strconv.Itoa(c.main) || !slices.Equal(m.catIDs, catStrings(c.cats)) || !m.adult) {
				t.Errorf("%s: a box is told %s of %v, adult %v", c.name, m.catID, m.catIDs, m.adult)
			}
		}
	}
	// hide mode: the adult category counts although the line is not shown it
	hide := r.line("hide", part)
	hide.AdultMode = "hide"
	if list := r.h.libraryVODStreams(r.ctx, "", hide, "", 0); len(list) != 0 {
		t.Errorf("a title of an adult category on a line that hides them: %v", list)
	}
}

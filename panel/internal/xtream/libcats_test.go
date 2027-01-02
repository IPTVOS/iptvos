package xtream

import (
	"strconv"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

type fakeLib struct {
	items  []store.VODItem
	genres []string
}

func (f fakeLib) Items() []store.VODItem { return f.items }
func (f fakeLib) Genres() []string       { return f.genres }
func (f fakeLib) Item(id int64) (*store.VODItem, bool) {
	for i := range f.items {
		if f.items[i].ID == id {
			return &f.items[i], true
		}
	}
	return nil, false
}

func catIDs(cs []category) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.CategoryID + " " + c.CategoryName
	}
	return out
}

func TestLibraryManualCategories(t *testing.T) {
	cats := []store.Category{
		{ID: 7, Name: "Netflix", Type: "series"},
		{ID: 5, Name: "Türk Dizileri", Type: "series", SortOrder: 2},
		{ID: 9, Name: "Adult", Type: "series", IsAdult: true},
		{ID: 3, Name: "Movies DE", Type: "vod"},
		// automatic categories of library 2: the genre Comedy (TMDB 35) and recently added
		{ID: 20, Name: "DE | Comedy", Type: "series", SortOrder: 4, Auto: &store.AutoRule{Library: 2, Type: "genre", Genre: 35}},
		{ID: 21, Name: "DE | Recently added", Type: "series", SortOrder: 1, Auto: &store.AutoRule{Library: 2, Type: "smart", Smart: "recent"}},
	}
	newLC := func(assign map[int64][]int) *libCats {
		lc := &libCats{assign: assign, cats: map[int]store.Category{}, ordered: cats, granted: map[int]bool{}, now: time.Now()} // the titles were added long ago: not "recent"
		for _, c := range cats {
			lc.cats[c.ID] = c
		}
		return lc
	}
	lib := fakeLib{genres: []string{"Drama", "Comedy"}, items: []store.VODItem{
		{ID: 1, Title: "Dark", Genres: []string{"Drama"}},
		{ID: 2, Title: "Kurtlar Vadisi", Genres: []string{"Drama"}},
		{ID: 3, Title: "Friends", LibraryID: 2, Genres: []string{"Comedy"}, GenreIDs: []int{35}},
		{ID: 4, Title: "No genre", LibraryID: 2},
		{ID: 5, Title: "Late night", LibraryID: 2, Genres: []string{"Comedy"}, GenreIDs: []int{35}},
	}}
	l := store.Library{ID: 2, Name: "Series", Kind: "series", Prefix: "DE"}

	// 1 → Netflix (main) and Türk Dizileri, 2 → Türk Dizileri, 3 into a movie category (ignored), 5 → adult
	lc := newLC(map[int64][]int{1: {7, 5}, 2: {5}, 3: {3}, 5: {9}})
	v := newLibraryView(l, lib, true, lc)
	got := catIDs(libraryCategories([]libraryView{v}, nil))
	// panel order as listed in cats (manual and automatic alike), then the catch-all for titles matching nothing
	want := []string{"7 Netflix", "5 Türk Dizileri", "9 Adult", "20 DE | Comedy", strconv.Itoa(libCatID(2, 0)) + " Series"}
	if len(got) != len(want) {
		t.Fatalf("categories %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("categories %v, want %v", got, want)
		}
	}
	// the main category skips smart rows (here listed first)
	top := newLC(map[int64][]int{})
	top.ordered = []store.Category{cats[5], cats[4]}
	tv := newLibraryView(l, lib, true, top)
	recent := store.VODItem{ID: 6, Title: "New", LibraryID: 2, GenreIDs: []int{35}, ContentAt: time.Now()}
	if c := tv.itemCats(&recent); len(c) != 2 || c[0] != 21 || tv.itemCat(&recent) != 20 {
		t.Fatalf("new title in %v main %d, want [21 20] main 20", c, tv.itemCat(&recent))
	}
	// Drama only had assigned series: no automatic Drama category any more.
	if it, _ := lib.Item(1); v.itemCat(it) != 7 {
		t.Fatalf("Dark in %d, want 7", v.itemCat(it))
	}
	// in two by hand: the main one first, and that is what a one-category app is told
	if it, _ := lib.Item(1); len(v.itemCats(it)) != 2 || v.itemCats(it)[0] != 7 || v.itemCats(it)[1] != 5 {
		t.Fatalf("Dark in %v, want [7 5]", v.itemCats(it))
	}
	if it, _ := lib.Item(1); len(inCats(v.itemCats(it), v.itemCat(it), "")) != 1 || len(inCats(v.itemCats(it), v.itemCat(it), "5")) != 1 {
		t.Fatal("Dark is listed once without a filter and once in its second category")
	}
	if it, _ := lib.Item(3); v.itemCat(it) != 20 {
		t.Fatalf("Friends in %d, want its genre category", v.itemCat(it))
	}
	// Late night: adult by hand and Comedy by genre – in both
	if it, _ := lib.Item(5); len(v.itemCats(it)) != 2 || v.itemCats(it)[0] != 9 || v.itemCats(it)[1] != 20 {
		t.Fatalf("Late night in %v, want [9 20]", v.itemCats(it))
	}
	// unfiltered lists name a title once (its main category), a filter keeps the one asked for
	if got := inCats([]int{9, 20}, 9, ""); len(got) != 1 || got[0] != 9 {
		t.Fatalf("inCats all %v", got)
	}
	if got := inCats([]int{9, 20}, 9, "20"); len(got) != 1 || got[0] != 20 {
		t.Fatalf("inCats filter %v", got)
	}
	// Manual category ids never collide with the automatic ones.
	if libCatID(1, 0) <= 999_999 {
		t.Fatal("automatic ids overlap panel category ids")
	}

	// an XXX library: every title is adult; a line in hide mode sees none of them
	xl := l
	xl.Adult = true
	xv := newLibraryView(xl, lib, true, lc)
	if it, _ := lib.Item(1); !xv.adult(it) {
		t.Fatal("title of an XXX library is not adult")
	}
	lc.hideAdult = true
	if it, _ := lib.Item(1); xv.visible(it) {
		t.Fatal("title of an XXX library visible in hide mode")
	}
	lc.hideAdult = false
	if xl.Prefix = "Adult"; newLibraryView(xl, lib, true, lc).catchAllName() != "Adult | Scenes" && newLibraryView(xl, lib, true, lc).catchAllName() != "Adult | Movies" {
		t.Fatal(newLibraryView(xl, lib, true, lc).catchAllName())
	}

	// hide-mode line: titles of adult categories are gone (and their category).
	lc.hideAdult = true
	v = newLibraryView(l, lib, true, lc)
	if it, _ := lib.Item(5); v.visible(it) {
		t.Fatal("adult title visible in hide mode")
	}
	for _, c := range libraryCategories([]libraryView{v}, nil) {
		if c.CategoryID == "9" {
			t.Fatal("adult category listed in hide mode")
		}
	}

	// Library outside the line's bouquets: only titles of granted categories.
	lc = newLC(map[int64][]int{1: {7}, 2: {5}})
	lc.granted[7] = true
	v = newLibraryView(l, lib, false, lc)
	items := v.items()
	if len(items) != 1 || items[0].ID != 1 {
		t.Fatalf("restricted items %v, want only Dark", items)
	}
	got = catIDs(libraryCategories([]libraryView{v}, nil))
	if len(got) != 1 || got[0] != "7 Netflix" {
		t.Fatalf("restricted categories %v", got)
	}

	// Movies: a manual VOD category already listed for streams is not repeated.
	ml := store.Library{ID: 3, Name: "Filme", Kind: "movie"}
	mv := newLibraryView(ml, fakeLib{items: []store.VODItem{{ID: 3, Title: "Movie"}}}, true, newLC(map[int64][]int{3: {3}}))
	if got := libraryCategories([]libraryView{mv}, []category{{CategoryID: "3", CategoryName: "Movies DE"}}); len(got) != 0 {
		t.Fatalf("movie categories %v, want none (already listed)", catIDs(got))
	}
	if got := catIDs(libraryCategories([]libraryView{mv}, nil)); len(got) != 1 || got[0] != "3 Movies DE" {
		t.Fatalf("movie categories %v", got)
	}
}

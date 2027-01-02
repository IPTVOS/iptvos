package xtream

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mediainfo"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
)

// Library ids in the XC API live in their own ranges so they never collide
// with channel / legacy VOD stream ids or category ids.
const (
	movieOffset   = store.MovieIDBase   // vod stream_id = offset + item id
	episodeOffset = store.EpisodeIDBase // episode id    = offset + episode id

	MovieOffset   = movieOffset // for the line API of package account
	EpisodeOffset = episodeOffset
	libCatBase    = 1_000_000 // category id   = base + library*1000 + genre index
)

func libCatID(lib, genre int) int { return libCatBase + lib*1000 + genre }

// libCats: the categories of library titles as one line sees them – the
// manual ones (vod_item_categories: a title placed by hand) and the
// automatic ones of the libraries (store.AutoRule: genre, years, smart rows).
type libCats struct {
	assign    map[int64][]int        // item → manual categories, the main one first
	cats      map[int]store.Category // by id
	ordered   []store.Category       // panel order
	granted   map[int]bool           // in the line's bouquets: titles visible even without their library
	foreign   map[int]bool           // filled by hand and in none of the line's bouquets (listCats)
	hideAdult bool                   // adult_mode hide: titles of adult categories are left out
	age       ageLock                // the line's age lock (agelock.go); the zero value: none
	now       time.Time
}

func (h *Handler) libCats(ctx context.Context, u *store.User) *libCats {
	g, err := h.st.LibraryCategoryGrants(ctx, u.ID)
	if err != nil {
		g = map[int]bool{}
	}
	lc := newLibCats(ctx, h.st, g, u.AdultMode == "hide")
	lc.age = lineAgeLock(ctx, u)
	return lc
}

func newLibCats(ctx context.Context, st *store.Store, granted map[int]bool, hideAdult bool) *libCats {
	lc := libCatsOf(ctx, st, granted, hideAdult, nil)
	if a, err := st.ItemCategoryAssignments(ctx); err == nil {
		lc.assign = a
	}
	return lc
}

// libCatsOf is newLibCats with the manual categories given.
func libCatsOf(ctx context.Context, st *store.Store, granted map[int]bool, hideAdult bool, assign map[int64][]int) *libCats {
	lc := &libCats{assign: assign, cats: map[int]store.Category{}, granted: granted, foreign: map[int]bool{}, hideAdult: hideAdult, now: time.Now()}
	if cs, err := st.CachedCategories(ctx); err == nil {
		lc.ordered = cs
		for _, c := range cs {
			lc.cats[c.ID] = c
			if c.Auto == nil && !granted[c.ID] {
				lc.foreign[c.ID] = true
			}
		}
	}
	return lc
}

// manual returns the title's manual categories of type catType, the main one first.
func (lc *libCats) manual(id int64, catType string) []int {
	all := lc.assign[id]
	for i, cid := range all {
		if c, ok := lc.cats[cid]; !ok || c.Type != catType { // rare: a category the cache does not know yet
			out := append([]int{}, all[:i]...)
			for _, cid := range all[i+1:] {
				if c, ok := lc.cats[cid]; ok && c.Type == catType {
					out = append(out, cid)
				}
			}
			return out
		}
	}
	return all
}

// libraryView is one library with titles the line may see.
type libraryView struct {
	lib store.Library
	cat interface {
		Items() []store.VODItem
		Genres() []string
		Item(int64) (*store.VODItem, bool)
	}
	auto    []store.Category // the library's automatic categories, panel order
	full    bool             // the line sees the whole library (else only titles of granted categories)
	lc      *libCats         // never nil
	catType string           // vod | series
	memo    map[int64][]int  // item → its categories (worked out once per view)
	// shown: the titles the line's lists hold when they name every work once
	// (onePerWork, versions.go); nil: every visible title.
	shown *[]store.VODItem
	// others: for a title listed for its work, the other versions the line may see.
	others map[int64][]int64
	// otherTitles: what those are called, where not as the listed one.
	otherTitles map[int64][]string
}

func catTypeOf(kind string) string {
	if kind == "movie" {
		return "vod"
	}
	return kind
}

func (h *Handler) libraries(ctx context.Context, u *store.User, kind string) []libraryView {
	if h.vod == nil {
		return nil
	}
	libs, err := h.st.LibrariesForUser(ctx, u.ID)
	if err != nil {
		return nil
	}
	views := libraryViews(ctx, h.st, h.vod, libs, h.libCats(ctx, u), kind)
	if h.perWork(u) {
		onePerWork(views, h.versionPref(ctx, u))
	}
	return views
}

// libraryViews: the libraries of kind a line sees whole (libs) and those
// holding titles of its granted categories.
func libraryViews(ctx context.Context, st *store.Store, vod *catalog.Catalog, libs []store.Library, lc *libCats, kind string) []libraryView {
	full := map[int]bool{}
	for _, l := range libs {
		full[l.ID] = true
	}
	// Libraries outside the line's bouquets that hold titles of categories in them.
	if len(lc.granted) > 0 {
		ids := make([]int, 0, len(lc.granted))
		for id := range lc.granted {
			ids = append(ids, id)
		}
		if extra, err := st.LibrariesOfCategories(ctx, ids); err == nil {
			for _, l := range extra {
				if !full[l.ID] {
					libs = append(libs, l)
				}
			}
		}
	}
	var out []libraryView
	for _, l := range libs {
		if l.Kind != kind {
			continue
		}
		c, err := vod.Library(ctx, l.ID)
		if err != nil {
			continue
		}
		out = append(out, newLibraryView(l, c, full[l.ID], lc))
	}
	return out
}

func newLibraryView(l store.Library, c interface {
	Items() []store.VODItem
	Genres() []string
	Item(int64) (*store.VODItem, bool)
}, full bool, lc *libCats) libraryView {
	v := libraryView{lib: l, cat: c, full: full, lc: lc, catType: catTypeOf(l.Kind), memo: map[int64][]int{}}
	for _, cat := range lc.ordered {
		if cat.Auto != nil && cat.Auto.Library == l.ID && cat.Type == v.catType {
			v.auto = append(v.auto, cat)
		}
	}
	return v
}

func (v libraryView) manual(it *store.VODItem) []int { return v.lc.manual(it.ID, v.catType) }

// itemCats: every category the title is in – its manual ones first (the main
// one before the others), then the automatic ones it matches in panel order;
// none: the library's catch-all.
func (v libraryView) itemCats(it *store.VODItem) []int {
	if ids, ok := v.memo[it.ID]; ok {
		return ids
	}
	ids := slices.Clip(v.manual(it)) // shared with other titles: appending makes a list of its own
	for _, c := range v.auto {
		if c.ID != 0 && c.Auto.Match(it, v.lc.now) && !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		ids = []int{libCatID(v.lib.ID, 0)}
	}
	v.memo[it.ID] = ids
	return ids
}

// listCats: the categories the line's lists show the title in. A line that
// has the title through a category in its bouquets is not shown the other
// ones somebody placed it in by hand: they are not the line's. (adult and
// visible ask itemCats: an adult category counts whoever it belongs to.)
func (v libraryView) listCats(it *store.VODItem) []int {
	ids := v.itemCats(it)
	if v.full || len(ids) == 1 || !slices.ContainsFunc(ids, v.foreign) { // alone it is what the title is listed in
		return ids
	}
	if out := slices.DeleteFunc(slices.Clone(ids), v.foreign); len(out) > 0 {
		return out
	}
	return ids
}

func (v libraryView) foreign(id int) bool { return v.lc.foreign[id] }

// itemCat: the title's main category – its main manual one, else its first
// automatic one that is not a smart row (rows like "Recently added" change;
// a genre stays). A line that has the title through a category in its
// bouquets gets one of those where there is one.
// Unfiltered lists and single-category outputs list it there.
func (v libraryView) itemCat(it *store.VODItem) int {
	cats, first := v.listCats(it), 0
	if len(cats) == 1 {
		return cats[0]
	}
	for _, id := range cats {
		if c, ok := v.lc.cats[id]; ok && c.Auto != nil && c.Auto.Type == "smart" {
			continue
		}
		if v.full || v.lc.granted[id] {
			return id
		}
		if first == 0 {
			first = id
		}
	}
	if first != 0 {
		return first
	}
	return cats[0]
}

// adult: the title is in an adult category or an adult library.
func (v libraryView) adult(it *store.VODItem) bool {
	if v.lib.Adult {
		return true
	}
	for _, id := range v.itemCats(it) {
		if v.lc.cats[id].IsAdult {
			return true
		}
	}
	return false
}

// visible: the line may see the title (its library, or a granted category;
// never a title of an adult category for hide-mode lines).
func (v libraryView) visible(it *store.VODItem) bool {
	if v.lc.hideAdult && v.adult(it) {
		return false
	}
	if v.full {
		return true
	}
	for _, id := range v.itemCats(it) {
		if v.lc.granted[id] {
			return true
		}
	}
	return false
}

// items returns the titles the line may see.
func (v libraryView) items() []store.VODItem {
	if v.shown != nil {
		return *v.shown
	}
	all := v.cat.Items()
	out := make([]store.VODItem, 0, len(all))
	for i := range all {
		if v.visible(&all[i]) && !v.leftOut(&all[i]) {
			out = append(out, all[i])
		}
	}
	return out
}

func (v libraryView) catchAllName() string {
	if v.lib.Adult && v.lib.Prefix != "" { // "Adult | Movies"
		if v.lib.Kind == "movie" {
			return v.lib.Prefix + " | Movies"
		}
		return v.lib.Prefix + " | Scenes"
	}
	return v.lib.Name
}

// libraryCategories: the categories with visible titles – manual and
// automatic in panel order (skipping ids already listed), then the
// catch-alls of libraries whose titles match no category.
func libraryCategories(views []libraryView, have []category) []category {
	if len(views) == 0 {
		return nil
	}
	lc := views[0].lc
	used := map[int]bool{}
	for _, v := range views {
		for _, it := range v.items() {
			for _, id := range v.listCats(&it) {
				used[id] = true
			}
		}
	}
	listed := map[string]bool{}
	for _, c := range have {
		listed[c.CategoryID] = true
	}
	var out []category
	for _, c := range lc.ordered {
		if used[c.ID] && c.Type == views[0].catType && !listed[strconv.Itoa(c.ID)] {
			out = append(out, category{CategoryID: strconv.Itoa(c.ID), CategoryName: c.Name})
		}
	}
	for _, v := range views {
		if id := libCatID(v.lib.ID, 0); used[id] {
			out = append(out, category{CategoryID: strconv.Itoa(id), CategoryName: v.catchAllName()})
		}
	}
	return out
}

// inCats: the categories a title is listed under – the one asked for, or
// (no filter) its main one only: a title appears once in "All", and
// category_ids names the others (apps that know it place it in each; the
// rest ask per category, where the title is in every one of its categories).
func inCats(cats []int, main int, filter string) []int {
	if filter == "" {
		return []int{main}
	}
	for _, id := range cats {
		if strconv.Itoa(id) == filter {
			return []int{id}
		}
	}
	return nil
}

// listedUnder is inCats for a title of the view, listed in cats.
func (v libraryView) listedUnder(it *store.VODItem, cats []int, filter string) []int {
	if filter != "" {
		return inCats(cats, 0, filter)
	}
	return []int{v.itemCat(it)}
}

func displayName(it *store.VODItem) string {
	if it.Year != nil && *it.Year > 0 {
		return fmt.Sprintf("%s (%d)", it.Title, *it.Year)
	}
	return it.Title
}

func ratingStr(r float32) string { return strconv.FormatFloat(float64(r), 'f', 1, 32) }

func dateStr(it *store.VODItem) string {
	if it.ReleaseDate != nil {
		return it.ReleaseDate.Format("2006-01-02")
	}
	return ""
}

func durationStr(min int) string { return fmt.Sprintf("%02d:%02d:00", min/60, min%60) }

func backdrops(base string, it *store.VODItem) []string {
	if it.Backdrop == "" {
		return []string{}
	}
	return []string{logo(base, it.Backdrop)}
}

// ---- movies ----------------------------------------------------------------------

// libraryVODCategories appends the library movie categories to the ones of
// the VOD streams (a manual category with both is listed once).
func (h *Handler) libraryVODCategories(ctx context.Context, u *store.User, have []category) []category {
	return append(have, libraryCategories(h.libraries(ctx, u, "movie"), have)...)
}

func (h *Handler) libraryVODStreams(ctx context.Context, base string, u *store.User, catFilter string, start int) []map[string]any {
	var out []map[string]any
	for _, v := range h.libraries(ctx, u, "movie") {
		items := v.items()
		for i := range items {
			it := &items[i]
			cats := v.listCats(it)
			for _, cat := range v.listedUnder(it, cats, catFilter) {
				e := map[string]any{
					"num": start + len(out) + 1, "name": displayName(it), "title": it.Title, "year": yearStr(it),
					"stream_type": "movie", "stream_id": movieOffset + it.ID, "stream_icon": logo(base, it.Poster),
					"rating": ratingStr(it.Rating), "rating_5based": float64(int(it.Rating*5)) / 10,
					"added": strconv.FormatInt(it.AddedAt.Unix(), 10), "is_adult": adultFlag(v.adult(it)),
					"category_id": strconv.Itoa(cat), "category_ids": cats,
					"container_extension": containerExt(it.Container), "custom_sid": "", "direct_source": "", "tmdb": tmdbStr(it),
				}
				v.ageFields(e, it)
				v.otherVersions(e, it.ID, movieOffset)
				out = append(out, e)
			}
		}
	}
	return out
}

func yearStr(it *store.VODItem) string {
	if it.Year != nil && *it.Year > 0 {
		return strconv.Itoa(*it.Year)
	}
	return ""
}

func tmdbStr(it *store.VODItem) string {
	if it.TMDB != nil && *it.TMDB > 0 { // Adult Content: a studio has a negative stand-in
		return strconv.Itoa(*it.TMDB)
	}
	return ""
}

// lineTitle is one title (itemID, or the series of episodeID) when the line
// may see it, by the same rule as the lists (libraryView.visible). It reads
// that title alone, never a whole library.
func (h *Handler) lineTitle(ctx context.Context, u *store.User, itemID, episodeID int64) (*store.VODItem, libraryView, bool) {
	t, err := h.st.LineTitle(ctx, u.ID, itemID, episodeID)
	if err != nil {
		return nil, libraryView{}, false
	}
	granted, err := h.st.LibraryCategoryGrants(ctx, u.ID)
	if err != nil {
		return nil, libraryView{}, false
	}
	assign := map[int64][]int{}
	if len(t.Categories) > 0 {
		assign[t.Item.ID] = t.Categories
	}
	lc := libCatsOf(ctx, h.st, granted, u.AdultMode == "hide", assign)
	lc.age = lineAgeLock(ctx, u)
	v := newLibraryView(t.Library, nil, t.Whole, lc)
	return t.Item, v, v.visible(t.Item)
}

// findLibraryItem returns a visible library item of a kind.
func (h *Handler) findLibraryItem(ctx context.Context, u *store.User, kind string, id int64) (*store.VODItem, libraryView, bool) {
	it, v, ok := h.lineTitle(ctx, u, id, 0)
	return it, v, ok && it.Kind == kind
}

// mergedFilm is the title a film's id leads to: itself, or the one a second
// copy was merged into (Store.SyncProviderFiles) – apps keep the copy's id.
func (h *Handler) mergedFilm(ctx context.Context, u *store.User, itemID int64) int64 {
	if itemID > 0 && !h.libraryAccess(ctx, u, itemID, 0) {
		if item, episode, ok := h.movedStream(ctx, u, movieOffset+itemID); ok && episode == 0 {
			return item
		}
	}
	return itemID
}

// ReportedFilm is what a line means with the id of a film (requests kinds):
// the library title, also by the id of a copy merged into it or of the VOD
// stream it was, or a VOD stream of the channel list.
func (h *Handler) ReportedFilm(ctx context.Context, u *store.User, id int64) (kind string, target int64) {
	if id > movieOffset {
		return "movie", h.mergedFilm(ctx, u, id-movieOffset)
	}
	if item, episode, ok := h.movedStream(ctx, u, id); ok {
		if episode > 0 {
			return "episode", episode
		}
		return "movie", item
	}
	return "channel", id
}

func (h *Handler) libraryVODInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64) {
	it, v, ok := h.findLibraryItem(r.Context(), u, "movie", h.mergedFilm(r.Context(), u, id-movieOffset))
	if !ok {
		httpx.JSON(w, http.StatusOK, map[string]any{"info": []any{}, "movie_data": map[string]any{}})
		return
	}
	poster := logo(panelBase(r), it.Poster)
	vs, def := h.lineVersions(r.Context(), u, it, v, h.categoryLang(r.Context(), r.Form.Get("category_id")))
	versions := make([]map[string]any, len(vs))
	for i, x := range vs {
		versions[i] = versionEntry(x, def, it.ID)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"work_key": workKey(it), "versions": versions,
		"info": map[string]any{
			"tmdb_id": tmdbStr(it), "name": it.Title, "o_name": it.OriginalTitle, "cover_big": poster, "movie_image": poster,
			"releasedate": dateStr(it), "youtube_trailer": it.Trailer, "director": it.Director, "actors": it.Actors, "cast": it.Actors,
			"description": it.Overview, "plot": it.Overview, "age": ageStr(it), "mpaa_rating": mpaaStr(it), "age_rating": it.AgeText, "country": it.Country, "genre": strings.Join(it.Genres, ", "),
			"backdrop_path": backdrops(panelBase(r), it), "duration_secs": it.Runtime * 60, "duration": durationStr(it.Runtime),
			"rating": ratingStr(it.Rating), "year": yearStr(it),
		},
		"movie_data": map[string]any{
			"stream_id": id, "name": displayName(it), "added": strconv.FormatInt(it.AddedAt.Unix(), 10),
			"category_id": strconv.Itoa(v.itemCat(it)), "container_extension": containerExt(it.Container), "custom_sid": "", "direct_source": "",
			"is_adult": adultFlag(v.adult(it)), "age_lock": v.ageLockFlag(it),
		},
	})
}

// ---- series ------------------------------------------------------------------------

func (h *Handler) seriesCategories(ctx context.Context, u *store.User) []category {
	return append([]category{}, libraryCategories(h.libraries(ctx, u, "series"), nil)...)
}

func (h *Handler) seriesEntry(base string, num int, v libraryView, it *store.VODItem, cat int) map[string]any {
	e := map[string]any{
		"num": num, "name": displayName(it), "title": it.Title, "year": yearStr(it), "series_id": it.ID, "cover": logo(base, it.Poster),
		"plot": it.Overview, "cast": it.Actors, "director": it.Director, "genre": strings.Join(it.Genres, ", "),
		"releaseDate": dateStr(it), "release_date": dateStr(it), "last_modified": strconv.FormatInt(it.ContentAt.Unix(), 10),
		"rating": ratingStr(it.Rating), "rating_5based": float64(int(it.Rating*5)) / 10, "backdrop_path": backdrops(base, it),
		"youtube_trailer": it.Trailer, "episode_run_time": strconv.Itoa(it.Runtime),
		"category_id": strconv.Itoa(cat), "category_ids": v.listCats(it), "tmdb": tmdbStr(it),
		"is_adult": adultFlag(v.adult(it)),
	}
	v.ageFields(e, it)
	return e
}

func (h *Handler) seriesList(ctx context.Context, base string, u *store.User, catFilter string) []map[string]any {
	out := []map[string]any{}
	for _, v := range h.libraries(ctx, u, "series") {
		items := v.items()
		for i := range items {
			it := &items[i]
			for _, cat := range v.listedUnder(it, v.listCats(it), catFilter) {
				e := h.seriesEntry(base, len(out)+1, v, it, cat)
				v.otherVersions(e, it.ID, 0)
				out = append(out, e)
			}
		}
	}
	return out
}

// seriesInfo answers get_series_info: the series with the seasons and
// episodes this title has, and "versions" (versionEntry).
//
// Versions of a series do not hold the same episodes. A line whose lists name
// every work once sees only one of them, so for such a line the episodes the
// asked version lacks are filled in from the other versions it may see (the
// default one first): they are ordinary entries with that version's episode
// id, marked with "version" (its series_id), and play like any other. A line
// that lists every language gets each version as it is, as before.
func (h *Handler) seriesInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64) {
	empty := map[string]any{"seasons": []any{}, "info": map[string]any{}, "episodes": map[string]any{}}
	it, v, ok := h.findLibraryItem(r.Context(), u, "series", id)
	if !ok {
		httpx.JSON(w, http.StatusOK, empty)
		return
	}
	eps, err := h.st.ItemEpisodes(r.Context(), it.ID)
	if err != nil {
		httpx.JSON(w, http.StatusOK, empty)
		return
	}
	seasonWord := "Season"
	if strings.HasPrefix(v.lib.Language, "de") {
		seasonWord = "Staffel"
	}
	episodes := map[string][]map[string]any{}
	count := map[int]int{}
	type slot struct{ season, episode int }
	have := map[slot]bool{}
	var seasonOrder []int
	add := func(e store.VODEpisode, from int64) {
		if count[e.Season] == 0 {
			seasonOrder = append(seasonOrder, e.Season)
		}
		count[e.Season]++
		have[slot{e.Season, e.Episode}] = true
		title := e.Title
		if title == "" {
			title = fmt.Sprintf("%s %d", "Episode", e.Episode)
		}
		display := fmt.Sprintf("S%02dE%02d - %s", e.Season, e.Episode, title)
		if v.lib.Adult { // XXX: the date is in the title
			display = title
		}
		air := ""
		if e.AirDate != nil {
			air = e.AirDate.Format("2006-01-02")
		}
		key := strconv.Itoa(e.Season)
		entry := map[string]any{
			"id": strconv.FormatInt(episodeOffset+e.ID, 10), "episode_num": e.Episode,
			"title": display, "container_extension": containerExt(e.Container),
			"info": map[string]any{"movie_image": logo(panelBase(r), e.Still), "plot": e.Overview, "releasedate": air, "rating": 0, "name": title,
				"duration_secs": e.Runtime * 60, "duration": durationStr(e.Runtime)},
			"custom_sid": "", "added": strconv.FormatInt(e.AddedAt.Unix(), 10), "season": e.Season, "direct_source": "",
		}
		if from != 0 {
			entry["version"] = from
		}
		episodes[key] = append(episodes[key], entry)
	}
	for _, e := range eps {
		if e.Files == 0 || e.Reused {
			continue
		}
		add(e, 0)
	}
	vs, def := h.lineVersions(r.Context(), u, it, v, h.categoryLang(r.Context(), r.Form.Get("category_id")))
	versions := make([]map[string]any, len(vs))
	fill := h.perWork(u)
	filled := false
	for i, x := range vs {
		xe := eps
		if x.it.ID != it.ID {
			if xe, err = h.st.ItemEpisodes(r.Context(), x.it.ID); err != nil {
				xe = nil
			}
		}
		held := map[string][]map[string]any{}
		for _, e := range xe {
			if e.Files == 0 || e.Reused {
				continue
			}
			key := strconv.Itoa(e.Season)
			held[key] = append(held[key], map[string]any{"episode_num": e.Episode, "id": strconv.FormatInt(episodeOffset+e.ID, 10),
				"container_extension": containerExt(e.Container)})
			// (never an episode from behind the line's PIN into a series that is not)
			if fill && !have[slot{e.Season, e.Episode}] && (!needsPIN(u, x.v, x.it) || needsPIN(u, v, it)) {
				add(e, x.it.ID)
				filled = true
			}
		}
		versions[i] = versionEntry(x, def, it.ID)
		versions[i]["episodes"] = held
	}
	if filled {
		sort.Ints(seasonOrder)
		for _, list := range episodes {
			sort.SliceStable(list, func(i, j int) bool { return list[i]["episode_num"].(int) < list[j]["episode_num"].(int) })
		}
	}
	poster := logo(panelBase(r), it.Poster)
	own, _ := h.st.ItemSeasonDetails(r.Context(), it.ID) // a season's name, text and picture typed by hand
	seasons := make([]map[string]any, 0, len(seasonOrder))
	for _, n := range seasonOrder {
		name := fmt.Sprintf("%s %d", seasonWord, n)
		if v.lib.Adult { // XXX: a season is a year
			name = strconv.Itoa(n)
		}
		if n == 0 {
			name = "Specials"
		}
		cover := poster
		if own[n].Name != "" {
			name = own[n].Name
		}
		if own[n].Poster != "" {
			cover = logo(panelBase(r), own[n].Poster)
		}
		seasons = append(seasons, map[string]any{"id": n, "season_number": n, "name": name, "episode_count": count[n],
			"overview": own[n].Overview, "air_date": "", "cover": cover, "cover_big": cover})
	}
	info := h.seriesEntry(panelBase(r), 1, v, it, v.itemCat(it))
	delete(info, "num")
	httpx.JSON(w, http.StatusOK, map[string]any{"seasons": seasons, "info": info, "episodes": episodes, "work_key": workKey(it), "versions": versions})
}

// ---- playback -------------------------------------------------------------------------

// libraryRedirect sends the player to the title's file: on the stream
// servers (engine2_vod.go), or a remote title's source
// through the panel's relay.
func (h *Handler) libraryRedirect(w http.ResponseWriter, r *http.Request, u *store.User, itemID, episodeID int64) {
	ctx := r.Context()
	if !h.libraryAccess(ctx, u, itemID, episodeID) {
		film, episode, ok := h.movedStream(ctx, u, movieOffset+itemID) // a second copy that was merged, or an episode once read as a film
		if itemID == 0 || !ok {
			httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
			return
		}
		itemID, episodeID = film, episode
	}
	if h.engine2VOD(w, r, u, itemID, episodeID) { // a file on the stream servers (engine2_vod.go)
		return
	}
	f, err := h.st.BestFile(ctx, itemID, episodeID)
	if err == nil && f.SourceURL != "" && !strings.HasPrefix(f.SourceURL, "engine://") {
		if link := h.relayLink(r, u, itemID, episodeID, f.Container); link != "" {
			w.Header().Set("Cache-Control", "no-store")
			h.played(r, u)
			http.Redirect(w, r, link, http.StatusFound)
			return
		}
	}
	httpx.Text(w, r, h.b, http.StatusNotFound, "error.stream_not_found")
}

// libraryAccess: the title or episode exists and the line may play it.
func (h *Handler) libraryAccess(ctx context.Context, u *store.User, itemID, episodeID int64) bool {
	_, _, ok := h.lineTitle(ctx, u, itemID, episodeID)
	return ok
}

// Track is an audio or subtitle track of the file a title plays (web player).
type Track struct {
	Index    int    `json:"index"` // among the file's tracks of its kind
	Lang     string `json:"lang"`
	Codec    string `json:"codec"`
	Channels int    `json:"channels,omitempty"`
	Default  bool   `json:"default,omitempty"`
	Forced   bool   `json:"forced,omitempty"`
	Text     bool   `json:"text,omitempty"` // a subtitle the browser can show (not a picture subtitle)
}

// playTracks answers action=get_play_tracks&stream_id= for a library movie
// or episode: the audio and subtitle tracks of the file it plays.
func (h *Handler) playTracks(ctx context.Context, u *store.User, id int64) map[string]any {
	out := map[string]any{"duration": 0, "audio": []Track{}, "subs": []Track{}}
	var itemID, episodeID int64
	switch {
	case id > episodeOffset:
		episodeID = id - episodeOffset
	case id > movieOffset:
		itemID = h.mergedFilm(ctx, u, id-movieOffset)
	default:
		return out
	}
	if !h.libraryAccess(ctx, u, itemID, episodeID) {
		return out
	}
	f, err := h.st.PlayingFile(ctx, itemID, episodeID)
	if err != nil {
		return out
	}
	if !f.HLS { // no HLS of ours to carry them: the web player loads the added subtitles beside the film
		out["ext"] = h.addedSubs(ctx, itemID, episodeID)
	}
	var mi mediainfo.Info
	if len(f.Media) == 0 || json.Unmarshal(f.Media, &mi) != nil {
		return out
	}
	audio, subs := []Track{}, []Track{}
	for i, a := range mi.Audio {
		audio = append(audio, Track{Index: i, Lang: a.Lang, Codec: a.Codec, Channels: a.Channels, Default: a.Default})
	}
	for i, s := range mi.Subs {
		text := s.Codec == "srt" || s.Codec == "ass" || s.Codec == "webvtt" || s.Codec == "tx3g"
		subs = append(subs, Track{Index: i, Lang: s.Lang, Codec: s.Codec, Forced: s.Forced, Text: text})
	}
	out["audio"], out["subs"] = audio, subs
	out["duration"] = float64(mi.DurationMS) / 1000
	out["container"] = mi.Container
	out["hls"] = f.HLS // …/<id>.m3u8 plays it with its subtitles
	if mi.Video != nil {
		out["video"] = mi.Video.Codec
	}
	return out
}

// countPlay counts a play of a movie or series for the statistics (once per
// line and title within a few hours: seeking requests the title again).
func (h *Handler) countPlay(uid, itemID, episodeID int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if episodeID > 0 {
		id, err := h.st.EpisodeItemID(ctx, episodeID)
		if err != nil {
			return
		}
		itemID = id
	}
	if itemID <= 0 || !h.c.FirstPlay(ctx, uid, itemID) {
		return
	}
	now := time.Now().In(h.loc())
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	_ = h.sink.AddVODPlay(ctx, day, itemID)
	_ = h.c.AddViewers(ctx, now.Format("20060102"), map[string][]int64{"v:" + strconv.FormatInt(itemID, 10): {uid}})
}

// movedStream is the library title a VOD stream id became (#516: a film
// moved into Movies; an episode into Series, with its episode), when the line
// may watch it.
func (h *Handler) movedStream(ctx context.Context, u *store.User, streamID int64) (item, episode int64, ok bool) {
	item, episode, err := h.st.MovedStream(ctx, streamID)
	if err != nil || !h.libraryAccess(ctx, u, item, episode) {
		return 0, 0, false
	}
	return item, episode, true
}

// ExtSub is a subtitle added to a title, for a player that loads it beside
// the film (action=get_subtitle&stream_id=&sub=).
type ExtSub struct {
	ID     int64  `json:"id"`
	Lang   string `json:"lang"`
	Forced bool   `json:"forced,omitempty"`
}

func (h *Handler) addedSubs(ctx context.Context, itemID, episodeID int64) []ExtSub {
	out := []ExtSub{}
	rows, err := h.st.Pool().Query(ctx, `SELECT id, lang, forced FROM title_subtitles
		WHERE ($2 > 0 AND episode_id = $2) OR ($2 = 0 AND item_id = $1 AND episode_id IS NULL) ORDER BY lang, forced`, itemID, episodeID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var s ExtSub
		if rows.Scan(&s.ID, &s.Lang, &s.Forced) == nil {
			out = append(out, s)
		}
	}
	return out
}

// subtitle answers action=get_subtitle&stream_id=&sub=: an added subtitle of
// a library movie or episode the line may watch, as WebVTT.
func (h *Handler) subtitle(w http.ResponseWriter, r *http.Request, u *store.User, id, sub int64) {
	ctx := r.Context()
	var itemID, episodeID int64
	switch {
	case id > episodeOffset:
		episodeID = id - episodeOffset
	case id > movieOffset:
		itemID = h.mergedFilm(ctx, u, id-movieOffset)
	}
	var gz []byte
	var key string
	if (itemID > 0 || episodeID > 0) && h.libraryAccess(ctx, u, itemID, episodeID) {
		_ = h.st.Pool().QueryRow(ctx, `SELECT key, vtt_gz FROM title_subtitles WHERE id = $3
			AND (($2 > 0 AND episode_id = $2) OR ($2 = 0 AND item_id = $1 AND episode_id IS NULL))`, itemID, episodeID, sub).Scan(&key, &gz)
	}
	if len(gz) == 0 {
		http.NotFound(w, r)
		return
	}
	// a subtitle that is replaced keeps its address: a player asks each time
	// whether its copy is still the one (the ETag names the text)
	etag := `"` + key + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if m := r.Header.Get("If-None-Match"); m == etag || m == "W/"+etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	vtt, err := subtitles.Unpack(gz)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(vtt)
}

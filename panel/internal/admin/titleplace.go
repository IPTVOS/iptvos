package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Where the players find library titles:
//
//	GET /api/admin/vod/preview?kind=&bouquet_ids=1,2&user_id=   the categories a line sees (with titles)
//	GET /api/admin/vod/items/{id}/play?episode_id=              watch the title (vodplay.go)
//
// and per title in the list and on its page: its categories (manual first, the main one before the others,
// then the automatic ones it matches, in panel order) and bouquets.

func (h *Handler) registerTitlePlaces(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/vod/preview", h.protect(h.vodPreview))
	mux.HandleFunc("GET /api/admin/vod/items/{id}/play", h.protect(h.playItem))
	mux.HandleFunc("GET /api/admin/vod/items/{id}/preview", h.protect(h.previewItem))
}

// placer works out titles' categories and bouquets (one per request).
type placer struct {
	assign  map[int64][]int // manual categories, the main one first
	ordered []store.Category
	cats    map[int]store.Category
	byLib   map[int][]int
	byCat   map[int][]int
	bqNames map[int]string
	libs    []store.Library
	libName map[int]string
	now     time.Time
}

func (h *Handler) newPlacer(ctx context.Context) (*placer, error) {
	p, err := h.newPlaces(ctx)
	if err != nil {
		return nil, err
	}
	if p.assign, err = h.st.ItemCategoryAssignments(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// newPlaces is a placer without the titles' manual categories (assign).
func (h *Handler) newPlaces(ctx context.Context) (*placer, error) {
	p := &placer{cats: map[int]store.Category{}, libName: map[int]string{}, now: time.Now()}
	var err error
	if p.ordered, err = h.st.CachedCategories(ctx); err != nil {
		return nil, err
	}
	for _, c := range p.ordered {
		p.cats[c.ID] = c
	}
	if p.byLib, p.byCat, p.bqNames, err = h.st.BouquetPlaces(ctx); err != nil {
		return nil, err
	}
	if p.libs, err = h.st.LibraryHeads(ctx); err != nil {
		return nil, err
	}
	for _, l := range p.libs {
		p.libName[l.ID] = l.Name
	}
	return p, nil
}

// place: the title's categories (none matching: the library's catch-all, id 0) and bouquets.
func (p *placer) place(it *store.VODItem, kind string) (cats, bouquets []store.TitlePlace) {
	typ := "vod"
	if kind == "series" {
		typ = "series"
	}
	cats = []store.TitlePlace{}
	var ids []int
	for _, cid := range p.assign[it.ID] {
		if p.cats[cid].Type == typ {
			ids = append(ids, cid)
			cats = append(cats, store.TitlePlace{ID: cid, Name: p.cats[cid].Name, Main: len(ids) == 1})
		}
	}
	for _, c := range p.ordered {
		if c.Auto != nil && c.Type == typ && c.Auto.Match(it, p.now) && !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
			cats = append(cats, store.TitlePlace{ID: c.ID, Name: c.Name, Auto: true})
		}
	}
	if len(cats) == 0 {
		cats = append(cats, store.TitlePlace{Name: p.libName[it.LibraryID], Auto: true})
	}
	bq := slices.Clone(p.byLib[it.LibraryID])
	for _, id := range ids {
		bq = append(bq, p.byCat[id]...)
	}
	slices.Sort(bq)
	bouquets = []store.TitlePlace{}
	for _, b := range slices.Compact(bq) {
		bouquets = append(bouquets, store.TitlePlace{ID: b, Name: p.bqNames[b]})
	}
	return cats, bouquets
}

// autoTitles are the movies and series of the bouquets that hold an automatic
// category, as last counted: every title is held against the rules, so they
// are counted once per state of the catalogs, categories and bouquets.
type autoTitles struct {
	mu    sync.Mutex
	state string
	libs  []*catalog.Lib
	count map[int][2]int // bouquet → movies, series
	runs  int            // how often they were counted
}

// countAutoTitles counts the movies and series of the bouquets that hold an
// automatic category: its rule decides, which the store's count does not
// know (movie_count, series_count).
func (h *Handler) countAutoTitles(ctx context.Context, bqs ...*store.Bouquet) {
	if h.vod == nil {
		return
	}
	p, err := h.newPlaces(ctx)
	if err != nil {
		return
	}
	type rule struct {
		ID   int
		Type string
		Auto *store.AutoRule
	}
	var rules []rule
	auto := map[int]bool{}
	for _, c := range p.ordered {
		if c.Auto == nil {
			continue
		}
		rules = append(rules, rule{c.ID, c.Type, c.Auto})
		for _, b := range p.byCat[c.ID] {
			auto[b] = true
		}
	}
	if !slices.ContainsFunc(bqs, func(b *store.Bouquet) bool { return auto[b.ID] }) {
		return
	}
	libs := make([]*catalog.Lib, len(p.libs))
	for i, l := range p.libs {
		if libs[i], err = h.vod.Library(ctx, l.ID); err != nil {
			return
		}
	}
	mark, err := h.st.ItemCategoryMark(ctx)
	if err != nil {
		return
	}
	state, _ := json.Marshal([]any{rules, p.byLib, p.byCat, mark})

	t := &h.autoTitles
	t.mu.Lock() // several pages asking at once count once
	defer t.mu.Unlock()
	if t.count == nil || t.state != string(state) || !slices.Equal(t.libs, libs) {
		if p.assign, err = h.st.ItemCategoryAssignments(ctx); err != nil {
			return
		}
		count := map[int][2]int{}
		for i, l := range p.libs {
			typ, k := "vod", 0
			if l.Kind == "series" {
				typ, k = "series", 1
			}
			var of []rule // the ones this library's titles can match
			for _, r := range rules {
				if r.Type == typ && r.Auto.Library == l.ID {
					of = append(of, r)
				}
			}
			n := map[int]int{}
			var in []int
			items := libs[i].Items()
			for x := range items {
				it := &items[x]
				in = append(in[:0], p.byLib[l.ID]...)
				for _, cid := range p.assign[it.ID] {
					if p.cats[cid].Type == typ {
						in = append(in, p.byCat[cid]...)
					}
				}
				for _, r := range of {
					if r.Auto.Match(it, p.now) {
						in = append(in, p.byCat[r.ID]...)
					}
				}
				slices.Sort(in)
				for _, b := range slices.Compact(in) {
					n[b]++
				}
			}
			for b, titles := range n {
				c := count[b]
				c[k] += titles
				count[b] = c
			}
		}
		t.state, t.libs, t.count = string(state), libs, count
		t.runs++
	}
	for _, b := range bqs {
		if auto[b.ID] {
			b.MovieCount, b.SeriesCount = t.count[b.ID][0], t.count[b.ID][1]
		}
	}
}

// placeTitles fills the list rows' stream, categories and bouquets.
func (h *Handler) placeTitles(ctx context.Context, list []store.Title) {
	if h.vod == nil {
		return
	}
	var ids []int64
	for _, t := range list {
		if t.ItemID != nil {
			ids = append(ids, *t.ItemID)
		}
	}
	if len(ids) == 0 {
		return
	}
	streams, _ := h.st.TitleStreams(ctx, ids)
	p, err := h.newPlacer(ctx)
	if err != nil {
		return
	}
	for i := range list {
		t := &list[i]
		if t.ItemID == nil {
			continue
		}
		if s, ok := streams[*t.ItemID]; ok {
			t.Stream = &s
		}
		lib, err := h.vod.Library(ctx, t.LibraryID)
		if err != nil {
			continue
		}
		if it, ok := lib.Item(*t.ItemID); ok {
			t.Categories, t.Bouquets = p.place(it, t.Kind)
		}
	}
}

func (h *Handler) vodPreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	if kind != "movie" && kind != "series" {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	if h.vod == nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"categories": []any{}})
		return
	}
	var bq []int
	for _, s := range strings.Split(q.Get("bouquet_ids"), ",") {
		if id, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && id > 0 {
			bq = append(bq, id)
		}
	}
	hideAdult := q.Get("adult") == "hide"
	// how the previewed line lists a title in several languages: its own way and language, else the panel's and its bouquets'
	listing := xtream.PreviewListing{PerWork: h.set.Get().VODListing == "work"}
	line := false
	if uid, err := strconv.ParseInt(q.Get("user_id"), 10, 64); err == nil && uid > 0 { // a line: its bouquets and adult mode
		u, err := h.st.UserByID(r.Context(), uid)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if bq, err = h.st.LineWatchBouquetIDs(r.Context(), uid); err != nil { // with its add-ons'
			h.fail(w, r, err)
			return
		}
		hideAdult = u.AdultMode == "hide"
		line = true
		listing.Line = u
		if u.VODListing != "" {
			listing.PerWork = u.VODListing == "work"
		}
		own, err := h.st.LineVODLanguages(r.Context(), uid)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		listing.Languages = append([]string{u.VODLanguage}, own...)
	}
	if !line && len(bq) > 0 {
		all, err := h.st.ListBouquets(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, b := range all { // in the panel's bouquet order, as for a line
			if slices.Contains(bq, b.ID) && b.VODLanguage != "" {
				listing.Languages = append(listing.Languages, b.VODLanguage)
			}
		}
	}
	cats, err := xtream.LibraryPreview(r.Context(), h.st, h.vod.Catalog, bq, hideAdult, kind, listing)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	mode := "each"
	if listing.PerWork {
		mode = "work"
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"categories": cats, "listing": mode})
}

package admin

import (
	"cmp"
	"context"
	"hash/maphash"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Pick from a provider: single films and series of the providers' playlists,
// found by name and added like an import adds them.
//
//	GET  /api/admin/titles/pick?kind=movie|series&q=&provider_id=&limit=
//	     {titles: [{provider_id, key, title, year, poster, quality, language, group, seasons, episodes, in_library}],
//	      total, providers: [{id, name, loaded, fetched_at}]}
//	POST /api/admin/titles/pick {kind, picks: [{provider_id, key}], category_id, library_id}
//	     {movies, streams, series, series_had, episodes, already, gone, rejected, library_kept}
//
// The search reads the playlists the panel holds in memory (provider.Cached):
// nothing is downloaded for it, and a provider whose playlist is not loaded
// is named as such. A key is a hash: an address with credentials never
// leaves the panel here.

const (
	pickLimit    = 50  // titles in one answer
	pickMost     = 200 // titles in one addition
	pickLinksTTL = time.Minute
)

// pickTitle is a film or a series of a playlist.
type pickTitle struct {
	key      string
	title    string
	year     int
	fold     string // lower case, with the year: what the search reads
	poster   string
	quality  string
	language string
	group    string
	entries  []int32 // its entries in the playlist (a film: one)
	seasons  int
}

// pickGroup is what the name of a playlist group says of its titles.
type pickGroup struct{ language, quality string }

// pickIndex is what can be picked from one playlist.
type pickIndex struct {
	movies, series []pickTitle
}

var pickQualityRe = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(4k|uhd|2160p|1080p|fhd|720p|hd|sd|480p)(?:[^\pL\pN]|$)`)

// pickQuality is the quality a playlist name or a group says ("" = nothing).
func pickQuality(name string) string {
	m := pickQualityRe.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	switch strings.ToLower(m[1]) {
	case "4k", "uhd", "2160p":
		return "4K"
	case "1080p", "fhd":
		return "1080p"
	case "720p", "hd":
		return "720p"
	}
	return "SD"
}

func pickKey(s string) string { return strconv.FormatUint(shortHash(s), 36) }

// buildPickIndex reads a playlist's VOD entries as films and series, the way
// the import tells them apart (seriesEpisode).
func buildPickIndex(entries []store.ImportEntry) *pickIndex {
	groups := map[string]pickGroup{} // a group's name is read once
	for i := range entries {
		if e := &entries[i]; e.Type == "vod" {
			if _, ok := groups[e.Group]; !ok {
				groups[e.Group] = pickGroup{vodparse.ShortLanguage(vodparse.GroupLanguage(e.Group)), pickQuality(e.Group)}
			}
		}
	}
	idx := &pickIndex{}
	seriesAt := map[string]int{}
	seasons := map[int]map[int]bool{}
	for i := range entries {
		e := &entries[i]
		if e.Type != "vod" {
			continue
		}
		g := groups[e.Group]
		if ep, ok := seriesEpisode(*e, e.Name); ok {
			k := e.Group + "\x00" + store.RemoteKey(ep.Show, ep.Year)
			at, seen := seriesAt[k]
			if !seen {
				at = len(idx.series)
				seriesAt[k] = at
				seasons[at] = map[int]bool{}
				idx.series = append(idx.series, pickTitle{key: pickKey("s" + k), title: ep.Show, year: ep.Year, group: e.Group,
					language: g.language, quality: cmp.Or(pickQuality(e.Name), g.quality)})
			}
			t := &idx.series[at]
			if t.poster == "" && validLogo(e.Logo) {
				t.poster = e.Logo
			}
			t.entries = append(t.entries, int32(i))
			seasons[at][ep.Season] = true
			continue
		}
		title, year := vodparse.MovieName(e.Name)
		t := pickTitle{key: pickKey("m" + e.URL), title: title, year: year, group: e.Group, language: g.language,
			quality: cmp.Or(pickQuality(e.Name), g.quality), entries: []int32{int32(i)}}
		if validLogo(e.Logo) {
			t.poster = e.Logo
		}
		idx.movies = append(idx.movies, t)
	}
	for at := range idx.series {
		idx.series[at].seasons = len(seasons[at])
	}
	for _, list := range [2][]pickTitle{idx.movies, idx.series} {
		for i := range list {
			list[i].fold = strings.ToLower(list[i].title)
			if list[i].year > 0 {
				list[i].fold += " " + strconv.Itoa(list[i].year)
			}
		}
	}
	return idx
}

func (x *pickIndex) of(kind string) []pickTitle {
	if kind == "series" {
		return x.series
	}
	return x.movies
}

// pickWords are the words of a search, lower case.
func pickWords(q string) []string { return strings.Fields(strings.ToLower(q)) }

// search appends the titles that have every word to hits, and says how many
// there are in all. A title that begins with the search comes first.
func (x *pickIndex) search(kind string, words []string, provider int64, hits []pickHit) ([]pickHit, int) {
	list := x.of(kind)
	n := 0
next:
	for i := range list {
		t := &list[i]
		for _, w := range words {
			if !strings.Contains(t.fold, w) {
				continue next
			}
		}
		n++
		hits = append(hits, pickHit{t: t, provider: provider, starts: strings.HasPrefix(t.fold, words[0])})
	}
	return hits, n
}

type pickHit struct {
	t        *pickTitle
	provider int64
	starts   bool
}

// pickBest orders the hits (beginning with the search, shorter title, name,
// year) and keeps the first limit.
func pickBest(hits []pickHit, limit int) []pickHit {
	sort.SliceStable(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		switch {
		case a.starts != b.starts:
			return a.starts
		case len(a.t.title) != len(b.t.title):
			return len(a.t.title) < len(b.t.title)
		case a.t.fold != b.t.fold:
			return a.t.fold < b.t.fold
		}
		return a.provider < b.provider
	})
	return hits[:min(len(hits), limit)]
}

// pickCache keeps the index of each playlist in memory, and for a minute
// which addresses the panel has.
type pickCache struct {
	mu    sync.Mutex
	index map[int64]pickCached
	seed  maphash.Seed
	links map[uint64]bool // address → only a VOD stream has it, no title of the library
	at    time.Time
}

type pickCached struct {
	pl  *provider.Playlist
	idx *pickIndex
}

// pickIndexOf is the index of a provider's playlist in memory (nil: none is
// loaded), built once per download.
func (h *Handler) pickIndexOf(id int64) (*pickIndex, *provider.Playlist) {
	pl := h.prov.Cached(id)
	h.pick.mu.Lock()
	defer h.pick.mu.Unlock()
	if pl == nil {
		delete(h.pick.index, id) // it holds the playlist the provider let go of
		return nil, nil
	}
	if c, ok := h.pick.index[id]; ok && c.pl == pl {
		return c.idx, pl
	}
	if h.pick.index == nil {
		h.pick.index = map[int64]pickCached{}
	}
	idx := buildPickIndex(pl.Entries)
	h.pick.index[id] = pickCached{pl, idx}
	return idx, pl
}

// pickInLibrary says which of the addresses the panel plays already: as a
// title of the library, or a film as a VOD stream (some stay one, keepReason).
// An episode that is a VOD stream can still be picked: its series takes it in.
func (h *Handler) pickInLibrary(ctx context.Context, series bool) (func(url string) bool, error) {
	h.pick.mu.Lock()
	defer h.pick.mu.Unlock()
	if h.pick.links == nil || time.Since(h.pick.at) > pickLinksTTL {
		urls, err := h.st.RemoteFileURLs(ctx)
		if err != nil {
			return nil, err
		}
		streams, err := h.st.VODStreamURLs(ctx, nil)
		if err != nil {
			return nil, err
		}
		h.pick.seed = maphash.MakeSeed()
		links := make(map[uint64]bool, len(urls)+len(streams))
		for _, u := range streams {
			links[maphash.String(h.pick.seed, u)] = true
		}
		for _, u := range urls {
			links[maphash.String(h.pick.seed, u)] = false
		}
		h.pick.links, h.pick.at = links, time.Now()
	}
	links, seed := h.pick.links, h.pick.seed
	return func(u string) bool {
		stream, ok := links[maphash.String(seed, u)]
		return ok && !(stream && series)
	}, nil
}

// pickKeep drops the index of a provider that is gone.
func (h *Handler) pickKeep(provs []store.Provider) {
	h.pick.mu.Lock()
	defer h.pick.mu.Unlock()
	for id := range h.pick.index {
		if !slices.ContainsFunc(provs, func(p store.Provider) bool { return p.ID == id }) {
			delete(h.pick.index, id)
		}
	}
}

func (h *Handler) pickForget() {
	h.pick.mu.Lock()
	h.pick.links = nil
	h.pick.mu.Unlock()
}

func (h *Handler) registerProviderPick(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/titles/pick", h.protect(h.pickSearch))
	mux.HandleFunc("POST /api/admin/titles/pick", h.guard.Protect("admin", h.pickAdd))
}

func (h *Handler) pickSearch(w http.ResponseWriter, r *http.Request) {
	if !principal(r).Sees("channels") { // the providers' playlists belong to that area
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	ctx, q := r.Context(), r.URL.Query()
	kind := q.Get("kind")
	if kind != "movie" && kind != "series" {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	only, _ := strconv.ParseInt(q.Get("provider_id"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > pickLimit {
		limit = pickLimit
	}
	provs, err := h.st.ListProviders(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	words := pickWords(q.Get("q"))
	if len(strings.Join(words, "")) < 2 {
		words = nil // too short to search: only the providers
	}
	type provView struct {
		ID        int64      `json:"id"`
		Name      string     `json:"name"`
		Loaded    bool       `json:"loaded"`
		FetchedAt *time.Time `json:"fetched_at"`
	}
	provOut := make([]provView, 0, len(provs))
	var hits []pickHit
	total := 0
	lists := map[int64]*provider.Playlist{}
	for i := range provs {
		p := &provs[i]
		idx, pl := h.pickIndexOf(p.ID)
		v := provView{ID: p.ID, Name: p.Name, Loaded: idx != nil}
		if pl != nil {
			v.FetchedAt = &pl.FetchedAt
		}
		provOut = append(provOut, v)
		if idx == nil || words == nil || only > 0 && only != p.ID {
			continue
		}
		lists[p.ID] = pl
		var n int
		hits, n = idx.search(kind, words, p.ID, hits)
		total += n
	}
	h.pickKeep(provs)
	hits = pickBest(hits, limit)
	titles := make([]map[string]any, 0, len(hits))
	if len(hits) > 0 {
		has, err := h.pickInLibrary(ctx, kind == "series")
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, x := range hits {
			t, entries := x.t, lists[x.provider].Entries
			in := slices.ContainsFunc(t.entries, func(i int32) bool { return has(entries[i].URL) })
			row := map[string]any{"provider_id": x.provider, "key": t.key, "title": t.title, "year": t.year, "poster": t.poster, "quality": t.quality,
				"language": t.language, "group": t.group, "in_library": in}
			if kind == "series" {
				row["seasons"], row["episodes"] = t.seasons, len(t.entries)
			}
			titles = append(titles, row)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"titles": titles, "total": total, "providers": provOut})
}

type pickRequest struct {
	Kind  string `json:"kind"`
	Picks []struct {
		ProviderID int64  `json:"provider_id"`
		Key        string `json:"key"`
	} `json:"picks"`
	CategoryID int `json:"category_id"`
	LibraryID  int `json:"library_id"` // 0: the library an import uses
}

// pickResult is what an addition did.
type pickResult struct {
	Movies      int `json:"movies"`
	Streams     int `json:"streams"`    // those of the movies that stay VOD streams, as after an import (keepReason)
	Series      int `json:"series"`     // new to the library
	SeriesHad   int `json:"series_had"` // in the library already: they got these episodes and the category
	Episodes    int `json:"episodes"`
	Already     int `json:"already"`      // in the library already
	Gone        int `json:"gone"`         // not in the playlist any more (it was loaded again since the search)
	Rejected    int `json:"rejected"`     // an address or name the library does not take
	LibraryKept int `json:"library_kept"` // films that stayed in the import's library: the chosen one has the title
}

func (h *Handler) pickAdd(w http.ResponseWriter, r *http.Request) {
	if !principal(r).Writes("channels") { // as an import from the provider
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in pickRequest
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, "invalid JSON")
		return
	}
	series := in.Kind == "series"
	if in.Kind != "movie" && !series {
		h.badRequest(w, r, "kind must be movie or series")
		return
	}
	if len(in.Picks) == 0 || len(in.Picks) > pickMost {
		h.badRequest(w, r, "picks: 1 to "+strconv.Itoa(pickMost)+" titles")
		return
	}
	ctx := context.WithoutCancel(r.Context()) // a closed tab does not leave half of the titles
	cats, err := h.st.ListCategories(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	catType := "vod"
	if series {
		catType = "series"
	}
	at := slices.IndexFunc(cats, func(c store.Category) bool { return c.ID == in.CategoryID })
	if at < 0 || cats[at].Type != catType || cats[at].Auto != nil {
		h.badRequest(w, r, "category_id must be a category of this kind that is filled by hand")
		return
	}
	cat := cats[at]
	var lib *store.Library
	if in.LibraryID != 0 {
		if lib, err = h.st.LibraryByID(ctx, in.LibraryID); err != nil || lib.Kind != in.Kind || lib.Source != "remote" || lib.Adult {
			h.badRequest(w, r, "library_id must be a library of this kind for titles of providers")
			return
		}
	}
	byProv := map[int64][]string{}
	var order []int64
	for _, p := range in.Picks {
		if _, ok := byProv[p.ProviderID]; !ok {
			order = append(order, p.ProviderID)
		}
		byProv[p.ProviderID] = append(byProv[p.ProviderID], p.Key)
	}
	res := &pickResult{}
	for _, id := range order {
		if err := h.pickFrom(ctx, id, byProv[id], series, cat, lib, res); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	h.pickForget()
	h.log.Info("log.titles_picked", "movies", strconv.Itoa(res.Movies), "series", strconv.Itoa(res.Series), "episodes", strconv.Itoa(res.Episodes),
		"category", cat.Name, "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, res)
}

// pickFrom adds the picked titles of one provider with the import's own
// steps: planImport, then the films as the import stores and moves them, the
// series as it builds them.
func (h *Handler) pickFrom(ctx context.Context, providerID int64, keys []string, series bool, cat store.Category, lib *store.Library, res *pickResult) error {
	p, err := h.st.ProviderByID(ctx, providerID)
	if err != nil {
		res.Gone += len(keys)
		return nil //nolint:nilerr // deleted since the search
	}
	defer h.lockProvider(p.ID)()
	idx, pl := h.pickIndexOf(p.ID)
	if idx == nil {
		res.Gone += len(keys)
		return nil
	}
	kind := "movie"
	if series {
		kind = "series"
	}
	byKey := map[string]*pickTitle{}
	list := idx.of(kind)
	for i := range list {
		byKey[list[i].key] = &list[i]
	}
	links, err := h.st.LibraryLinks(ctx)
	if err != nil {
		return err
	}
	var entries []store.ImportEntry
	seen := map[string]bool{}
	for _, k := range keys {
		t := byKey[k]
		if t == nil {
			res.Gone++
			continue
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		n := 0
		for _, i := range t.entries {
			e := pl.Entries[i]
			if links.Has(&e) {
				continue
			}
			if !store.ValidSourceURL(e.URL) {
				res.Rejected++
				continue
			}
			entries = append(entries, e)
			n++
		}
		if n == 0 {
			res.Already++
		}
	}
	if len(entries) == 0 {
		return nil
	}
	cats, err := h.st.ListCategories(ctx)
	if err != nil {
		return err
	}
	targets := map[gkey]importTarget{}
	for i := range entries {
		k := gkey{entries[i].Group, entries[i].Type}
		if _, ok := targets[k]; ok {
			continue
		}
		t := importTarget{ref: store.CategoryRef{Name: cat.Name, Type: "vod"}, asSeries: series}
		if series {
			t.seriesRef = store.CategoryRef{Name: cat.Name, Type: "series"}
			t.language = groupLanguage(k.name, t.seriesRef, cats, "")
		} else {
			t.language = groupLanguage(k.name, t.ref, cats, "")
		}
		targets[k] = t
	}
	existing, err := h.st.ListStreams(ctx)
	if err != nil {
		return err
	}
	plan := planImport(entries, matchExisting(entries, existing, p.ID), targets, nil, nil, true)
	opt := store.ImportOptions{ProviderID: &p.ID, DefaultLanguage: h.defaultContentLanguage()}
	if !series && len(plan.create) > 0 {
		ir, err := h.storeImport(ctx, plan.create, opt)
		if err != nil {
			return err
		}
		want := map[int64]bool{}
		for _, id := range ir.CreatedIDs {
			want[id] = true
		}
		if ir.Movies < len(ir.CreatedIDs) && len(want) > 0 { // another move was running: wait for ours
			if _, err := h.moveToMovies(ctx, want, false); err != nil {
				return err
			}
		}
		urls := make([]string, len(plan.create))
		for i := range plan.create {
			urls[i] = plan.create[i].URL
		}
		placed, err := h.st.TitleOfURLs(ctx, urls)
		if err != nil {
			return err
		}
		moved := map[int64]bool{}
		for _, ref := range placed {
			if moved[ref.ID] {
				continue
			}
			moved[ref.ID] = true
			res.Movies++
			if lib != nil {
				if err := h.st.MoveTitle(ctx, ref.ID, lib.ID); err != nil {
					res.LibraryKept++ // the chosen library has the title, or the title is there already
				}
			}
		}
		// what is no title is there as a VOD stream: a film for adults, one whose address needs a user agent …
		rest := slices.DeleteFunc(urls, func(u string) bool { _, ok := placed[u]; return ok })
		streams, err := h.st.VODStreamURLs(ctx, rest)
		if err != nil {
			return err
		}
		for _, u := range rest {
			if slices.Contains(streams, u) {
				res.Movies++
				res.Streams++
			} else {
				res.Rejected++
			}
		}
	}
	res.Already += plan.skipped
	if series && len(plan.series) > 0 {
		libID := 0
		if lib != nil {
			libID = lib.ID
		} else {
			l, _, err := h.seriesLibrary(ctx, "")
			if err != nil {
				return err
			}
			libID = l.ID
		}
		ir := &store.ImportResult{}
		stored, err := h.importSeries(ctx, libID, plan.series, nil, opt, ir)
		if err != nil {
			return err
		}
		h.dropMoved(ctx, plan.moved, stored)
		// a series that was there keeps its categories and is in the chosen one as well
		if _, err := h.st.ChangeItemsCategory(ctx, ir.SeriesIDs, cat.ID, store.CategoryAdd); err != nil {
			return err
		}
		res.Series += ir.SeriesCreated
		res.SeriesHad += ir.Series - ir.SeriesCreated
		res.Episodes += ir.Episodes
		res.Rejected += ir.Rejected
	}
	if err := h.st.RecordSourceNames(ctx, entries); err != nil {
		h.log.Warn("log.request_failed", "method", "POST", "path", "/api/admin/titles/pick", "error", err.Error()) // learned at the next download
	}
	if h.vod != nil {
		h.vod.Invalidate()
	}
	h.c.FlushAccessCache(ctx)
	return nil
}

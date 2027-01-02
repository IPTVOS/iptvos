package xtream

import (
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Search over what a line can watch, for clients that cannot hold the whole
// list (the panel's own portal on a set-top box):
//
//	GET /api/line/search?q=<text>&limit=<n>   → {channels: […], movies: […], series: […]}
//
// with the entries of get_live_streams, get_vod_streams and get_series, at
// most limit (1–20, default 8) of each. Upper and lower case and accents make
// no difference; names that begin with the text come first. Adult entries
// are only found by a line that shows them without a PIN.

const (
	searchMin     = 2
	searchMax     = 64
	searchDefault = 8
	searchLimit   = 20
)

// searchFold makes a name comparable: lower case, no accents.
func searchFold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		out = strings.ToLower(s)
	}
	return strings.NewReplacer("ı", "i", "ß", "ss", "ø", "o", "æ", "ae").Replace(out)
}

// searchHits collects up to limit entries, those whose name begins with the
// text (or has a word that does) before those that only contain it.
type searchHits struct {
	q      string
	limit  int
	first  []map[string]any
	others []map[string]any
	seen   map[int64]bool
}

func newSearchHits(q string, limit int) *searchHits {
	return &searchHits{q: q, limit: limit, seen: map[int64]bool{}}
}

// match reports where name matches: 0 not, 1 inside a word, 2 at the start of one.
func (s *searchHits) match(name string) int {
	n := searchFold(name)
	i := strings.Index(n, s.q)
	for from := 0; i >= 0; {
		at := from + i
		if prev, _ := utf8.DecodeLastRuneInString(n[:at]); at == 0 || !unicode.IsLetter(prev) && !unicode.IsDigit(prev) {
			return 2
		}
		from = at + 1
		i = strings.Index(n[from:], s.q)
		if i < 0 {
			return 1
		}
	}
	return 0
}

func (s *searchHits) full() bool { return len(s.first) >= s.limit }

// add takes the entry entry() makes when name matches and id is new.
func (s *searchHits) add(id int64, name string, entry func() map[string]any) {
	if s.seen[id] || s.full() {
		return
	}
	switch s.match(name) {
	case 2:
		s.first = append(s.first, entry())
	case 1:
		if len(s.others) >= s.limit {
			return
		}
		s.others = append(s.others, entry())
	default:
		return
	}
	s.seen[id] = true
}

func (s *searchHits) list() []map[string]any {
	out := append(s.first, s.others...)
	if len(out) > s.limit {
		out = out[:s.limit]
	}
	if out == nil {
		out = []map[string]any{}
	}
	return out
}

func (h *Handler) lineSearch(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx, base := r.Context(), panelBase(r)
	q := searchFold(strings.TrimSpace(r.Form.Get("q")))
	if n := utf8.RuneCountInString(q); n < searchMin || n > searchMax {
		httpx.JSON(w, http.StatusOK, map[string]any{"channels": []any{}, "movies": []any{}, "series": []any{}})
		return
	}
	limit, _ := strconv.Atoi(r.Form.Get("limit"))
	if limit < 1 {
		limit = searchDefault
	}
	limit = min(limit, searchLimit)
	adult := adultMode(u) == "allow"

	channels, movies, series := newSearchHits(q, limit), newSearchHits(q, limit), newSearchHits(q, limit)
	cats, _ := h.st.CachedCategories(ctx)
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	adultCat := map[int]bool{}
	for _, c := range cats {
		if c.IsAdult {
			adultCat[c.ID] = true
		}
	}
	for typ, hits := range map[string]*searchHits{"live": channels, "vod": movies} {
		streams, err := h.st.StreamsForUser(ctx, u.ID, typ)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		for _, p := range place(streams, cats, ord) {
			if !adult && (p.s.IsAdult || adultCat[p.catID]) {
				continue
			}
			hits.add(p.s.ID, p.s.Name, func() map[string]any { return h.streamEntry(base, p.num, *p.s, strconv.Itoa(p.catID)) })
		}
	}
	for kind, hits := range map[string]*searchHits{"movie": movies, "series": series} {
		for _, v := range h.libraries(ctx, u, kind) {
			items := v.items()
			for i := range items {
				it := &items[i]
				if hits.full() {
					break
				}
				if !adult && v.adult(it) {
					continue
				}
				id, name := it.ID, displayName(it)
				if kind == "movie" {
					id += movieOffset
				}
				hits.add(id, name+" "+it.Title, func() map[string]any {
					if kind == "series" {
						return h.seriesEntry(base, 0, v, it, v.itemCat(it))
					}
					return map[string]any{"name": name, "title": it.Title, "year": yearStr(it), "stream_type": "movie", "stream_id": id,
						"stream_icon": logo(base, it.Poster), "rating": ratingStr(it.Rating), "is_adult": adultFlag(v.adult(it)),
						"category_id": strconv.Itoa(v.itemCat(it)), "container_extension": containerExt(it.Container)}
				})
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": channels.list(), "movies": movies.list(), "series": series.list()})
}

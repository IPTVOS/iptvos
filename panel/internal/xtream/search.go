package xtream

import (
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"weak"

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
// most limit (1–20, default 8) of each; "num" is 0, a search does not number
// the list. Upper and lower case and accents make no difference; names with
// a word that begins with the text come first. Adult entries are only found
// by a line that shows them without a PIN, titles the line's age lock holds
// (agelock.go) only with unlocked=1: the player was given the PIN. A line may
// ask searchPerMinute times a minute.
//
// The names are made comparable once per list, not per request: the lists a
// line sees are shared and replaced as a whole when something changes
// (store.StreamsForUser, the library catalog), and the folded names live as
// long as their list does (nameIndex). A request then is one pass over one
// string per list, and only what matches is looked at further.

const (
	searchMin       = 2
	searchMax       = 64
	searchDefault   = 8
	searchLimit     = 20
	searchPerMinute = 60
)

var searchFolder = sync.Pool{New: func() any {
	return transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
}}

var searchLetters = strings.NewReplacer("ı", "i", "ß", "ss", "ø", "o", "æ", "ae", "\n", " ")

// searchFold makes a name comparable: lower case, no accents, one line. Most
// names are plain ASCII and cost one pass.
func searchFold(s string) string {
	upper, other := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		upper = upper || 'A' <= c && c <= 'Z'
		other = other || c >= utf8.RuneSelf || c == '\n'
	}
	if upper || other {
		s = strings.ToLower(s)
	}
	if !other {
		return s
	}
	t := searchFolder.Get().(transform.Transformer)
	if out, _, err := transform.String(t, s); err == nil {
		s = out
	}
	searchFolder.Put(t)
	return searchLetters.Replace(s)
}

// nameIndex holds the folded names of a list in one string, each ended by a
// line break: about the length of the names plus five bytes per name.
type nameIndex struct {
	once sync.Once
	n    int
	blob string
	ends []uint32 // where the name after this one begins
}

// nameIndexes: list → its nameIndex, by the list's first element. The key does
// not keep the list alive; when the list is dropped, so is its index.
var nameIndexes sync.Map

// namesOf is the index of the names of a shared list.
func namesOf[T any](list []T, name func(*T) string) *nameIndex {
	if len(list) == 0 {
		return &nameIndex{}
	}
	key := weak.Make(&list[0])
	v, loaded := nameIndexes.LoadOrStore(key, &nameIndex{n: len(list)})
	x := v.(*nameIndex)
	if x.n != len(list) { // another cut of the same list
		return buildNames(list, name)
	}
	if !loaded {
		runtime.AddCleanup(&list[0], func(k weak.Pointer[T]) { nameIndexes.Delete(k) }, key)
	}
	x.once.Do(func() {
		b := buildNames(list, name)
		x.blob, x.ends = b.blob, b.ends
	})
	return x
}

func buildNames[T any](list []T, name func(*T) string) *nameIndex {
	var b strings.Builder
	b.Grow(len(list) * 24)
	ends := make([]uint32, len(list))
	for i := range list {
		n, ascii := name(&list[i]), true
		for j := 0; j < len(n) && ascii; j++ {
			ascii = n[j] < utf8.RuneSelf && n[j] != '\n'
		}
		if !ascii {
			b.WriteString(searchFold(n))
		}
		for j := 0; j < len(n) && ascii; j++ { // the usual name: lower case, byte by byte
			c := n[j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		}
		b.WriteByte('\n')
		ends[i] = uint32(b.Len())
	}
	return &nameIndex{n: len(list), blob: b.String(), ends: ends}
}

// find calls hit for every name that contains q (folded, one line), in the
// order of the list, with whether a word of the name begins with q; hit
// returns false to stop.
func (x *nameIndex) find(q string, hit func(i int, wordStart bool) bool) {
	for pos := 0; pos < len(x.blob); {
		k := strings.Index(x.blob[pos:], q)
		if k < 0 {
			return
		}
		at := pos + k
		i := sort.Search(len(x.ends), func(i int) bool { return int(x.ends[i]) > at })
		from, to := 0, int(x.ends[i])
		if i > 0 {
			from = int(x.ends[i-1])
		}
		start := false
		for ; at >= 0 && !start; at = next(x.blob[:to], q, at+1) {
			prev, _ := utf8.DecodeLastRuneInString(x.blob[from:at])
			start = at == from || !unicode.IsLetter(prev) && !unicode.IsDigit(prev)
		}
		if !hit(i, start) {
			return
		}
		pos = to
	}
}

// next is where q comes next in s from position from on, -1: nowhere.
func next(s, q string, from int) int {
	if from >= len(s) {
		return -1
	}
	if k := strings.Index(s[from:], q); k >= 0 {
		return from + k
	}
	return -1
}

// searchHits collects up to limit entries, those with a word that begins
// with the text before those that only contain it.
type searchHits struct {
	limit  int
	first  []map[string]any
	others []map[string]any
}

// add takes the entry; false: enough.
func (s *searchHits) add(wordStart bool, entry map[string]any) bool {
	if wordStart {
		s.first = append(s.first, entry)
	} else if len(s.others) < s.limit {
		s.others = append(s.others, entry)
	}
	return len(s.first) < s.limit
}

// wants tells whether a match of this kind still has room.
func (s *searchHits) wants(wordStart bool) bool { return wordStart || len(s.others) < s.limit }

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

func streamName(s *store.Stream) string { return s.Name }

func (h *Handler) lineSearch(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx, base := r.Context(), panelBase(r)
	q := searchFold(strings.TrimSpace(r.Form.Get("q")))
	if n := utf8.RuneCountInString(q); n < searchMin || n > searchMax {
		httpx.JSON(w, http.StatusOK, map[string]any{"channels": []any{}, "movies": []any{}, "series": []any{}})
		return
	}
	if n, err := h.c.Hit(ctx, "rl:search:"+strconv.FormatInt(u.ID, 10), time.Minute); err == nil && n > searchPerMinute {
		w.Header().Set("Retry-After", "60")
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.rate_limited")
		return
	}
	limit, _ := strconv.Atoi(r.Form.Get("limit"))
	if limit < 1 {
		limit = searchDefault
	}
	limit = min(limit, searchLimit)
	adult, unlocked := adultMode(u) == "allow", r.Form.Get("unlocked") == "1"

	channels, movies, series := &searchHits{limit: limit}, &searchHits{limit: limit}, &searchHits{limit: limit}
	lock := lineAgeLock(ctx, u)
	cats, _ := h.st.CachedCategories(ctx)
	adultCat := map[int]bool{}
	for _, c := range cats {
		if c.IsAdult {
			adultCat[c.ID] = true
		}
	}
	for _, l := range []struct {
		typ  string
		hits *searchHits
	}{{"live", channels}, {"vod", movies}} {
		streams, err := h.st.StreamsForUser(ctx, u.ID, l.typ) // the shared list: its names are folded once
		if err != nil {
			h.authError(w, r, err)
			return
		}
		namesOf(streams, streamName).find(q, func(i int, wordStart bool) bool {
			s, cat := &streams[i], 0
			if !l.hits.wants(wordStart) {
				return true
			}
			if len(s.CategoryIDs) > 0 {
				cat = s.CategoryIDs[0]
			}
			if !adult && (s.IsAdult || slicesAny(s.CategoryIDs, adultCat)) || !unlocked && lock.holdsStream(s) {
				return true
			}
			return l.hits.add(wordStart, h.streamEntry(base, 0, *s, strconv.Itoa(cat), lock))
		})
	}
	for _, l := range []struct {
		kind string
		hits *searchHits
	}{{"movie", movies}, {"series", series}} {
		for _, v := range h.libraries(ctx, u, l.kind) {
			if len(l.hits.first) >= limit {
				break
			}
			all := v.cat.Items()
			namesOf(all, displayName).find(q, func(i int, wordStart bool) bool {
				it := &all[i]
				if !l.hits.wants(wordStart) || !v.visible(it) || !adult && v.adult(it) || !unlocked && v.ageLocked(it) {
					return true
				}
				if l.kind == "series" {
					return l.hits.add(wordStart, h.seriesEntry(base, 0, v, it, v.itemCat(it)))
				}
				return l.hits.add(wordStart, map[string]any{"name": displayName(it), "title": it.Title, "year": yearStr(it), "stream_type": "movie",
					"stream_id": it.ID + movieOffset, "stream_icon": logo(base, it.Poster), "rating": ratingStr(it.Rating), "is_adult": adultFlag(v.adult(it)), "age": ageStr(it), "age_lock": v.ageLockFlag(it),
					"category_id": strconv.Itoa(v.itemCat(it)), "container_extension": containerExt(it.Container)})
			})
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": channels.list(), "movies": movies.list(), "series": series.list()})
}

func slicesAny(ids []int, in map[int]bool) bool {
	for _, id := range ids {
		if in[id] {
			return true
		}
	}
	return false
}

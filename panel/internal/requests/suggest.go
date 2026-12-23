package requests

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

// Suggestions for the "find a title" screens (panel and web player): lists
// of TMDB in the library's language, with their state on this panel.
//
//	requested  titles of open requests, the most asked first (panel only)
//	trending   trending on TMDB this week
//	new        movies released digitally / on disc in the last 60 days;
//	           series with episodes aired in the last 30 days (older clients)
//	new_shows    series that started in the last 60 days
//	new_seasons  series whose second or later season started in the last 60 days
//	popular    popular titles made in the library's language

var ErrBadSource = errors.New("unknown suggestion list")

const (
	suggestTTL    = 6 * time.Hour
	newSeriesDays = 60
)

type suggestCache struct {
	mu   sync.Mutex
	list map[string]suggestEntry
}

type suggestEntry struct {
	at  time.Time
	val any
}

func (c *suggestCache) get(key string, load func() (any, error)) (any, error) {
	c.mu.Lock()
	if c.list == nil {
		c.list = map[string]suggestEntry{}
	}
	if e, ok := c.list[key]; ok && time.Since(e.at) < suggestTTL {
		c.mu.Unlock()
		return e.val, nil
	}
	c.mu.Unlock()
	v, err := load()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.list[key] = suggestEntry{at: time.Now(), val: v}
	c.mu.Unlock()
	return v, nil
}

func tmdbLanguage(lang string) string {
	if l := map[string]string{"de": "de-DE", "en": "en-US", "tr": "tr-TR", "es": "es-ES", "fr": "fr-FR"}[lang]; l != "" {
		return l
	}
	return "en-US"
}

// Suggest lists one suggestion list; lines (panel=false) get no request list.
func (s *Service) Suggest(ctx context.Context, kind, lang, source string, panel bool) ([]Hit, error) {
	if source == "requested" {
		if !panel {
			return nil, ErrBadSource
		}
		return s.suggestRequested(ctx, kind, lang)
	}
	if source != "trending" && source != "new" && source != "popular" && !(kind == "series" && (source == "new_shows" || source == "new_seasons")) {
		return nil, ErrBadSource
	}
	c := s.vod.TMDB(ctx)
	if c == nil {
		return nil, ErrNoTMDB
	}
	tv, tmLang := kind == "series", tmdbLanguage(lang)
	v, err := s.sugg.get(kind+"|"+lang+"|"+source, func() (any, error) { return fetchSuggestions(ctx, c, tv, lang, tmLang, source) })
	if err != nil {
		return nil, err
	}
	res := v.([]tmdb.SearchResult)
	genres := map[int]string{}
	if g, err := s.sugg.get(kind+"|"+lang+"|genres", func() (any, error) { return c.GenreList(ctx, tv, tmLang) }); err == nil {
		for _, x := range g.([]tmdb.Genre) {
			genres[x.ID] = x.Name
		}
	}
	ids := make([]int, len(res))
	for i, x := range res {
		ids[i] = x.ID
	}
	state, err := s.st.MediaState(ctx, kind, lang, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(res))
	for _, x := range res {
		st := state[x.ID]
		h := Hit{ID: x.ID, Title: x.DisplayTitle(), Year: x.Year(), Poster: x.PosterURL(), Overview: x.Overview, Rating: x.Vote,
			InLibrary: st.ItemID > 0, ItemID: st.ItemID, Requested: st.Requested}
		for _, g := range x.GenreIDs {
			if n := genres[g]; n != "" {
				h.Genres = append(h.Genres, n)
			}
		}
		out = append(out, h)
	}
	return out, nil
}

func fetchSuggestions(ctx context.Context, c *tmdb.Client, tv bool, lang, tmLang, source string) (any, error) {
	today := time.Now().UTC()
	day := func(d int) string { return today.AddDate(0, 0, -d).Format("2006-01-02") }
	var pages []func(page int) ([]tmdb.SearchResult, error)
	switch source {
	case "trending":
		pages = append(pages, func(p int) ([]tmdb.SearchResult, error) { return c.Trending(ctx, tv, tmLang, p) })
	default:
		q := url.Values{"sort_by": {"popularity.desc"}}
		switch {
		case source == "new_shows":
			q.Set("first_air_date.gte", day(newSeriesDays))
			q.Set("first_air_date.lte", day(0))
			q.Set("vote_count.gte", "3")
		case source == "new_seasons":
			q.Set("air_date.gte", day(newSeriesDays))
			q.Set("air_date.lte", day(0))
			q.Set("first_air_date.lte", day(newSeriesDays))
			q.Set("vote_count.gte", "10")
		case source == "new" && tv:
			q.Set("air_date.gte", day(30))
			q.Set("air_date.lte", day(0))
			q.Set("vote_count.gte", "10")
		case source == "new":
			q.Set("with_release_type", "4|5") // digital, physical: out for home viewing
			q.Set("release_date.gte", day(60))
			q.Set("release_date.lte", day(0))
			q.Set("vote_count.gte", "10")
		case tv:
			q.Set("with_original_language", lang)
			q.Set("vote_count.gte", "20")
		default:
			q.Set("with_original_language", lang)
			q.Set("vote_count.gte", "50")
		}
		if tv {
			q.Set("without_genres", "10763,10767") // news, talk shows
		}
		pages = append(pages, func(p int) ([]tmdb.SearchResult, error) {
			q2 := url.Values{}
			for k, v := range q {
				q2[k] = v
			}
			q2.Set("page", strconv.Itoa(p))
			return c.Discover(ctx, tv, tmLang, q2)
		})
	}
	out := []tmdb.SearchResult{}
	seen := map[int]bool{}
	last := 3 // 60 titles: enough left after hiding the library's
	if source == "new_seasons" {
		last = 5 // many only have a new episode
	}
	for p := 1; p <= last; p++ {
		list, err := pages[0](p)
		if err != nil {
			if p == 1 {
				return nil, err
			}
			break
		}
		for _, x := range list {
			if !x.Adult && x.Poster != "" && !seen[x.ID] {
				seen[x.ID] = true
				out = append(out, x)
			}
		}
		if len(list) < 20 {
			break
		}
	}
	if source == "new_seasons" {
		return withNewSeason(ctx, c, out, today), nil
	}
	return out, nil
}

// withNewSeason keeps the series with a season started lately; discover only
// knows that an episode aired.
func withNewSeason(ctx context.Context, c *tmdb.Client, list []tmdb.SearchResult, now time.Time) []tmdb.SearchResult {
	keep := make([]bool, len(list))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	for i, x := range list {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			seasons, err := c.Seasons(ctx, x.ID)
			keep[i] = err == nil && newSeason(seasons, now)
		}()
	}
	wg.Wait()
	out := []tmdb.SearchResult{}
	for i, x := range list {
		if keep[i] && len(out) < 60 {
			out = append(out, x)
		}
	}
	return out
}

func newSeason(seasons []tmdb.SeasonInfo, now time.Time) bool {
	for _, x := range seasons {
		d, err := time.Parse("2006-01-02", x.AirDate)
		if err == nil && x.Number >= 2 && !d.After(now) && now.Sub(d) <= newSeriesDays*24*time.Hour {
			return true
		}
	}
	return false
}

func (s *Service) suggestRequested(ctx context.Context, kind, lang string) ([]Hit, error) {
	list, err := s.st.RequestedTitles(ctx, kind, lang, 60)
	if err != nil {
		return nil, err
	}
	ids := make([]int, len(list))
	for i, x := range list {
		ids[i] = x.TMDB
	}
	state, err := s.st.MediaState(ctx, kind, lang, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Hit, 0, len(list))
	for _, x := range list {
		st := state[x.TMDB]
		out = append(out, Hit{ID: x.TMDB, Title: x.Title, Year: x.Year, Poster: x.Poster, Requests: x.Count,
			InLibrary: st.ItemID > 0, ItemID: st.ItemID, Requested: true})
	}
	return out, nil
}

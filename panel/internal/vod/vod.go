// Package vod runs the VOD library on the main server: metadata from TMDB
// and the libraries' automatic categories. The titles come from the 2.0
// stream servers' imports and from remote libraries (URLs); the player API
// reads them through package catalog.
package vod

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/lastuse"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
	"github.com/IPTVOS/iptvos/panel/internal/vod/catalog"
)

const (
	tmdbKeyField = "tmdb_api_key_enc"
	// metadataShown: how often a running fetch renews what the players see
	// (every renewal reads the libraries again).
	metadataShown = 30 * time.Second
)

type Service struct {
	st   *store.Store
	box  *secure.Box
	log  *i18n.Logger
	http *http.Client

	tmMu   sync.Mutex
	tm     *tmdb.Client
	tmKey  string
	tmRate int
	// limits: TMDB requests per second and the periodic refresh in days
	// (Settings; nil: 10 per second, no refresh)
	limits  atomic.Pointer[func() (rate, refreshDays int)]
	country atomic.Pointer[func() string] // whose age ratings count (Settings; nil: none asked for)
	wake    chan struct{}
	uses    *lastuse.Tracker // nil: not kept
	meta    atomic.Int64     // items processed by the current metadata run

	*catalog.Catalog // what the player API reads: catalogs and play links
}

func New(st *store.Store, box *secure.Box, log *i18n.Logger) *Service {
	return &Service{Catalog: catalog.New(st), st: st, box: box, log: log, http: &http.Client{Timeout: 30 * time.Second}, wake: make(chan struct{}, 1)}
}

func (s *Service) Seal(v string) string { return s.box.Seal(v) }

// errNoMatch is final: TMDB knows nothing under this title / id. Everything
// else (network, 5xx, 429) is temporary and retried.
var errNoMatch = errors.New("no TMDB match")

// ---- metadata -----------------------------------------------------------------------------

func (s *Service) client(ctx context.Context) *tmdb.Client {
	sealed, _ := s.st.Setting(ctx, tmdbKeyField, "")
	key := ""
	if sealed != "" {
		key, _ = s.box.Open(sealed)
	}
	rate, _ := s.Limits()
	s.tmMu.Lock()
	defer s.tmMu.Unlock()
	if key != s.tmKey || rate != s.tmRate {
		if s.tm != nil {
			s.tm.Close() // workers still holding the old client finish their calls (Close does not block them)
			s.tm = nil
		}
		s.tmKey, s.tmRate = key, rate
		if key != "" {
			s.tm = tmdb.New(key, rate)
			s.tm.Watch(s.noteTMDB)
		}
	}
	return s.tm
}

// SetRatingCountry gives the country whose age ratings the titles get (Settings).
func (s *Service) SetRatingCountry(f func() string) { s.country.Store(&f) }

// RatingCountry: that country ("" before it is set: the next best one of each title).
func (s *Service) RatingCountry() string {
	if f := s.country.Load(); f != nil {
		return (*f)()
	}
	return ""
}

// RatingCountryOf is the rating country of a panel that has not chosen one:
// the country of its default content language ("de-DE"), else the one its
// interface language is mostly spoken in.
func RatingCountryOf(contentLanguage, panelLanguage string) string {
	if _, c, ok := strings.Cut(contentLanguage, "-"); ok && len(c) == 2 {
		return strings.ToUpper(c)
	}
	switch panelLanguage {
	case "de":
		return "DE"
	case "tr":
		return "TR"
	case "fr":
		return "FR"
	case "es":
		return "ES"
	}
	return "US"
}

// SetLimits gives the TMDB rate and the periodic refresh (Settings).
func (s *Service) SetLimits(f func() (rate, refreshDays int)) { s.limits.Store(&f) }

// Limits: TMDB requests per second (default 10) and the refresh in days (0 = off).
func (s *Service) Limits() (rate, refreshDays int) {
	rate = 10
	if f := s.limits.Load(); f != nil {
		r, d := (*f)()
		if r > 0 {
			rate = r
		}
		refreshDays = d
	}
	return rate, refreshDays
}

// SetTMDBKey validates and stores the API key ("" removes it).
func (s *Service) SetTMDBKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if key != "" {
		c := tmdb.New(key, 5)
		defer c.Close()
		if err := c.Check(ctx); err != nil {
			return err
		}
		key = s.box.Seal(key)
	}
	if err := s.st.SetSetting(ctx, tmdbKeyField, key); err != nil {
		return err
	}
	s.uses.Forget(ctx, lastuse.TMDB)
	s.Wake()
	return nil
}

// SetUses keeps how TMDB answered last, for Settings › Integrations.
func (s *Service) SetUses(t *lastuse.Tracker) { s.uses = t }

func (s *Service) noteTMDB(err error) {
	problem := ""
	if errors.Is(err, tmdb.ErrUnauthorized) {
		problem = "key"
	}
	s.uses.Note(lastuse.TMDB, err, problem)
}

func (s *Service) TMDBConfigured(ctx context.Context) bool { return s.client(ctx) != nil }

// TMDB returns the client for searches from the panel (nil without key).
func (s *Service) TMDB(ctx context.Context) *tmdb.Client { return s.client(ctx) }

// Wake starts the metadata worker now.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) MetadataProcessed() int64 { return s.meta.Load() }

// RunMetadata fills metadata for new items (8 in parallel, rate-limited).
func (s *Service) RunMetadata(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var refreshed time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		c := s.client(ctx)
		if c == nil {
			continue
		}
		// the optional periodic refresh: titles fetched more than N days ago, hourly
		if _, days := s.Limits(); days > 0 && time.Since(refreshed) >= time.Hour {
			refreshed = time.Now()
			if _, err := s.st.QueueStaleMetadata(ctx, days); err != nil {
				s.log.Warn("log.metadata_refresh_failed", "error", err.Error())
			}
		}
		shown, before := time.Now(), s.meta.Load()
		for ctx.Err() == nil {
			items, err := s.st.PendingMetadata(ctx, 64)
			if err != nil || len(items) == 0 {
				break
			}
			var wg sync.WaitGroup
			work := make(chan store.PendingItem)
			stop := atomic.Bool{}
			var settled atomic.Int64 // items that got metadata or a final "no match"
			for range 8 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for it := range work {
						err := s.fill(ctx, c, it)
						switch {
						case err == nil, errors.Is(err, tmdb.ErrNotFound), errors.Is(err, errNoMatch):
							settled.Add(1)
							if err != nil {
								_ = s.st.ItemMetadataFailed(ctx, it.ID, err.Error())
							}
						case errors.Is(err, tmdb.ErrUnauthorized):
							stop.Store(true)
							continue
						default:
							// Timeouts, 5xx, rate limits: the item stays pending and is
							// tried again later; the text is shown meanwhile.
							_ = s.st.ItemMetadataRetry(ctx, it.ID, err.Error())
						}
						s.meta.Add(1)
					}
				}()
			}
			for _, it := range items {
				work <- it
			}
			close(work)
			wg.Wait()
			// the same film in another language is a version of one work: once for
			// the whole batch, not per title (store/titleworks.go)
			ids := make([]int64, len(items))
			for i, it := range items {
				ids[i] = it.ID
			}
			if err := s.st.GroupWorks(ctx, ids); err != nil {
				s.log.Warn("log.title_works_failed", "error", err.Error())
			}
			if time.Since(shown) >= metadataShown { // a long run: the players see it now and then, not after every 64 titles
				shown = time.Now()
				s.Invalidate()
			}
			if stop.Load() {
				s.log.Warn("log.tmdb_key_invalid")
				break
			}
			if settled.Load() == 0 {
				break // TMDB is not answering: wait for the next tick instead of hammering it
			}
		}
		if s.meta.Load() != before {
			s.Invalidate()
		}
	}
}

func (s *Service) fill(ctx context.Context, c *tmdb.Client, it store.PendingItem) error {
	tv := it.Kind == "series"
	id := it.TMDB
	var err error
	if id == 0 { // a title not matched yet: the operator's matching rule says what it is, or what to look for
		if rule := s.st.MatchRuleFor(ctx, it.Kind, it.Title, it.Year); rule != nil {
			id = rule.TMDB
			if rule.SearchTitle != "" {
				it.Title, it.IMDB, it.TVDB = rule.SearchTitle, "", 0
			}
		}
	}
	if id == 0 && it.IMDB != "" {
		id, err = c.Find(ctx, it.IMDB, "imdb_id", tv)
	}
	if id == 0 && it.TVDB > 0 { // a film's TVDB id as well: TMDB knows those of many
		id, err = c.Find(ctx, fmt.Sprint(it.TVDB), "tvdb_id", tv)
	}
	if id == 0 {
		var res []tmdb.SearchResult
		res, err = c.Search(ctx, it.Title, it.Year, tv, it.Language)
		if err != nil {
			return err
		}
		// With a year TMDB leaves out the films of the year before and after:
		// look among all before a hit counts for its year alone.
		if it.Year > 0 && !slices.ContainsFunc(res, func(r tmdb.SearchResult) bool {
			return store.TitlesAlike(r.DisplayTitle(), it.Title) || store.TitlesAlike(r.OriginalTitle(), it.Title)
		}) {
			if all, err := c.Search(ctx, it.Title, 0, tv, it.Language); err == nil {
				res = append(res, all...)
			}
		}
		id = pick(res, it.Title, it.Year)
	}
	if id == 0 {
		if err == nil || errors.Is(err, tmdb.ErrNotFound) {
			err = errNoMatch
		}
		return err
	}
	d, err := c.Details(ctx, id, tv, it.Language)
	if err != nil {
		return err
	}
	m := store.ItemMetadata{TMDB: d.ID, IMDB: d.IMDB, TVDB: d.TVDB, Title: d.Title, OriginalTitle: d.OriginalTitle,
		Overview: d.Overview, Poster: d.Poster, Backdrop: d.Backdrop, Genres: d.Genres, GenreIDs: d.GenreIDs, Rating: d.Rating, Runtime: d.Runtime,
		Actors: strings.Join(d.Actors, ", "), Director: d.Director, Trailer: d.Trailer}
	if m.Genres == nil {
		m.Genres = []string{}
	}
	if t, err := time.Parse("2006-01-02", d.ReleaseDate); err == nil {
		m.ReleaseDate = &t
		m.Year = t.Year()
	}
	if c, ok := tmdb.PickCertification(d.Certifications, s.RatingCountry()); ok {
		m.Age, m.AgeText = &c.Age, c.Label()
	}
	if err := s.st.SaveItemMetadata(ctx, it.ID, m); err != nil {
		return err
	}
	if tv {
		numbers, err := s.st.ItemEpisodeNumbers(ctx, it.ID)
		if err != nil {
			return s.again(ctx, it.ID, err)
		}
		seasons := slices.Sorted(maps.Keys(numbers))
		var missed error // a season that did not come: the series is tried again
		if through, ok := numberedThrough(numbers, d.SeasonEpisodes); ok {
			// files numbered 1, 2, 3 … over all seasons: each gets the episode TMDB has at that place
			if err := s.fillThrough(ctx, c, it, d, through, numbers[through]); err != nil {
				missed = err
			}
			seasons = slices.DeleteFunc(seasons, func(n int) bool { return n == through })
		}
		for _, n := range seasons {
			eps, err := c.Season(ctx, d.ID, n, it.Language)
			if err != nil {
				if !errors.Is(err, tmdb.ErrNotFound) { // TMDB does not have this season: nothing to wait for
					missed = err
				}
				continue
			}
			metas := make([]store.EpisodeMeta, 0, len(eps))
			for _, e := range eps {
				em := store.EpisodeMeta{Season: e.Season, Episode: e.Episode, Title: e.Title, Overview: e.Overview, Still: e.Still, Runtime: e.Runtime}
				if t, err := time.Parse("2006-01-02", e.AirDate); err == nil {
					em.AirDate = &t
				}
				metas = append(metas, em)
			}
			if err := s.st.SaveEpisodeMeta(ctx, it.ID, metas); err != nil {
				missed = err
			}
		}
		if missed != nil {
			return s.again(ctx, it.ID, missed)
		}
	}
	return nil
}

// again keeps a title pending whose data is only in part there: also when the
// panel is stopping or the key is no longer taken, where the caller does not.
func (s *Service) again(ctx context.Context, id int64, why error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.st.ItemMetadataRetry(ctx, id, why.Error()); err != nil {
		return errors.Join(why, err)
	}
	return why
}

// pick is the hit a title belongs to, 0 when none does: TMDB also answers
// with films that only share a word. A hit counts when its title or original
// title is alike, or its year is the title's (one off: festival, cinema).
// Title and year together come first, then the year alone (a
// translated title), then the title alone (a remake).
func pick(res []tmdb.SearchResult, title string, year int) int {
	key := store.TitleKey(title)
	best, id := 0, 0
	for _, r := range res {
		same, alike := false, false
		for _, t := range []string{r.DisplayTitle(), r.OriginalTitle()} {
			same = same || key != "" && store.TitleKey(t) == key
			alike = alike || store.TitlesAlike(t, title)
		}
		y := r.Year()
		near := year > 0 && y > 0 && y-year <= 1 && year-y <= 1
		rank := 0
		switch {
		case near && same:
			rank = 8
		case near && alike:
			rank = 6
		case near:
			rank = 4
		case same:
			rank = 3
		case alike:
			rank = 2
		default:
			continue
		}
		if near && y == year {
			rank++
		}
		if rank > best { // among equals TMDB's order
			best, id = rank, r.ID
		}
	}
	return id
}

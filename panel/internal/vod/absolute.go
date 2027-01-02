package vod

import (
	"context"
	"errors"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/tmdb"
)

// Series whose files are numbered through ("Show - 137", stored as season 1
// episode 137) while TMDB keeps them in seasons.
//
// numberedThrough says whether a series is one, and which season of the
// library holds the numbers. It is one only when nothing speaks against it:
// the library has a single season (specials apart), that season is 1, TMDB
// has more than one season, and the library has a number TMDB's season 1
// does not reach. A series that merely has more episodes in its last season
// than TMDB knows yet is not touched.
func numberedThrough(library map[int][]int, tmdbSeasons map[int]int) (season int, ok bool) {
	regular := 0
	for n, count := range tmdbSeasons {
		if n > 0 && count > 0 {
			regular++
		}
	}
	for n := range library {
		if n != 0 && n != 1 {
			return 0, false
		}
	}
	eps := library[1]
	if regular < 2 || len(eps) == 0 || tmdbSeasons[1] <= 0 {
		return 0, false
	}
	return 1, eps[len(eps)-1] > tmdbSeasons[1] // sorted: the highest number
}

// throughPlaces maps the library's numbers to TMDB's episodes: number n is
// entry n-1 of the order. A number past the end has no place.
func throughPlaces(numbers []int, order []tmdb.EpisodeRef) map[int]tmdb.EpisodeRef {
	out := map[int]tmdb.EpisodeRef{}
	for _, n := range numbers {
		if n >= 1 && n <= len(order) {
			out[n] = order[n-1]
		}
	}
	return out
}

// fillThrough gives the episodes of a season that is numbered through the
// details of the episodes TMDB has at their places: by the series' absolute
// episode group, else by its seasons in the order they were aired. Only the
// seasons that are needed are asked for.
func (s *Service) fillThrough(ctx context.Context, c *tmdb.Client, it store.PendingItem, d *tmdb.Details, season int, numbers []int) error {
	order, err := c.AbsoluteOrder(ctx, d.ID)
	if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
		return err
	}
	if len(order) == 0 {
		order = tmdb.AiredOrder(d.SeasonEpisodes)
	}
	places := throughPlaces(numbers, order)
	bySeason := map[int][]int{} // TMDB's season → the library's numbers in it
	for n, ref := range places {
		bySeason[ref.Season] = append(bySeason[ref.Season], n)
	}
	var missed error
	for tmdbSeason, mine := range bySeason {
		eps, err := c.Season(ctx, d.ID, tmdbSeason, it.Language)
		if err != nil {
			if !errors.Is(err, tmdb.ErrNotFound) {
				missed = err
			}
			continue
		}
		byNumber := map[int]*tmdb.Episode{}
		for i := range eps {
			byNumber[eps[i].Episode] = &eps[i]
		}
		metas := make([]store.EpisodeMeta, 0, len(mine))
		for _, n := range mine {
			e := byNumber[places[n].Episode]
			if e == nil {
				continue
			}
			em := store.EpisodeMeta{Season: season, Episode: n, Title: e.Title, Overview: e.Overview, Still: e.Still, Runtime: e.Runtime}
			if t, err := time.Parse("2006-01-02", e.AirDate); err == nil {
				em.AirDate = &t
			}
			metas = append(metas, em)
		}
		if err := s.st.SaveEpisodeMeta(ctx, it.ID, metas); err != nil {
			missed = err
		}
	}
	return missed
}

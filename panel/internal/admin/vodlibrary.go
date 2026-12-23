package admin

import (
	"context"
	"strconv"
	"time"
)

// RunVODLibrary puts every VOD stream into the library on its own (#516):
// films become titles of Movies, episodes of Series – whichever way they came
// in (a playlist or XUI import, a provider's titles, added by hand), with
// TMDB metadata like every library title. Nobody has to move them; only what
// a title would not keep whole stays a stream (moveToMovies: kept), and it is
// still listed and counted with the movies. It looks once a minute whether
// the VOD streams changed (and at once when woken), and every half hour
// anyway: a change that makes a kept stream movable (its bouquet, categories
// or backups) is found then.
func (h *Handler) RunVODLibrary(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	var mark string
	var full time.Time
	for {
		c, cancel := context.WithTimeout(ctx, 2*time.Minute)
		m, err := h.st.VODStreamMark(c)
		cancel()
		if err == nil && (m != mark || time.Since(full) > 30*time.Minute) {
			moved, ok := h.vodToLibrary(ctx)
			full = time.Now()
			switch {
			case !ok:
				mark = m // failed: again when the streams change, or at the half-hour pass
			case moved > 0:
				mark = "" // what came in during the move: one more look in a minute
			default:
				mark = m // nothing left to move until the streams change
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-h.vodWake:
		}
	}
}

// wakeVODLibrary has RunVODLibrary look at the VOD streams now.
func (h *Handler) wakeVODLibrary() {
	select {
	case h.vodWake <- struct{}{}:
	default:
	}
}

// vodToLibrary moves the episodes, then the films (an episode is never a
// film); how many streams moved, and whether both moves went through.
func (h *Handler) vodToLibrary(ctx context.Context) (moved int, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	ok = true
	if res, err := h.moveToSeries(ctx, nil, false); err != nil {
		ok = false
		h.log.Error("log.vod_library_failed", "kind", "series", "error", err.Error())
	} else if res.Moved > 0 {
		moved += res.Moved
		h.log.Info("log.vod_library_moved", "kind", "series", "n", strconv.Itoa(res.Moved))
	}
	if res, err := h.moveToMovies(ctx, nil, false); err != nil {
		ok = false
		h.log.Error("log.vod_library_failed", "kind", "movie", "error", err.Error())
	} else if res.Moved > 0 {
		moved += res.Moved
		h.log.Info("log.vod_library_moved", "kind", "movie", "n", strconv.Itoa(res.Moved))
	}
	return moved, ok
}

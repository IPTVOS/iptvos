package admin

import (
	"net/http"
	"sort"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// VOD OS: the overview above Movies and Series – is everything there the
// libraries need (TMDB, libraries, servers that keep files and their disks), the numbers of
// both kinds, what is going on now and what could be better, each with what
// to do about it.
//
//	GET  /api/admin/vod/overview          {checks, movies, series, added, activity, suggestions}

func (h *Handler) registerVODOS(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/vod/overview", h.protect(h.vodOverview))
}

// VODCheck is one thing the libraries need.
type VODCheck struct {
	Key    string `json:"key"`   // tmdb | libraries | servers | disk (only with a server that keeps files)
	Level  string `json:"level"` // ok | warning | critical
	Count  int    `json:"count"` // what there is (libraries …)
	Detail string `json:"detail,omitempty"`
}

// VODSuggestion is something worth doing, with its numbers.
type VODSuggestion struct {
	Key    string `json:"key"`
	Level  string `json:"level"` // info | warning
	Count  int    `json:"count"`
	Count2 int    `json:"count2,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	Name   string `json:"name,omitempty"` // a server, a library …
	Link   string `json:"link,omitempty"`
}

func (h *Handler) vodOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var checks []VODCheck
	add := func(c VODCheck) {
		if c.Level == "" {
			c.Level = "ok"
		}
		checks = append(checks, c)
	}
	// metadata
	if h.vod.TMDBConfigured(ctx) {
		add(VODCheck{Key: "tmdb", Count: 1})
	} else {
		add(VODCheck{Key: "tmdb", Level: "critical"})
	}
	libs, _ := h.st.ListLibraries(ctx)
	if len(libs) == 0 {
		add(VODCheck{Key: "libraries", Level: "critical"})
	} else {
		add(VODCheck{Key: "libraries", Count: len(libs)})
	}
	// the servers that keep files: playlist titles play without one
	var servers []streamlink.VODServerView
	if h.engine2 != nil {
		servers = h.engine2.VODServers()
	}
	keep, broken, worst, level := 0, []string{}, 0, "ok"
	for _, s := range servers {
		if s.State == "error" || s.State == "library_gone" || (s.Library && s.State == "no_ffmpeg") {
			broken = append(broken, s.Name)
		}
		if !s.Library {
			continue
		}
		keep++
		if s.Capacity > 0 {
			worst = max(worst, int(100*(s.Capacity-s.Free)/s.Capacity))
		}
		if s.State == "low_space" && level == "ok" {
			level = "warning"
		}
		if s.Full() {
			level = "critical"
		}
	}
	if len(broken) > 0 {
		add(VODCheck{Key: "servers", Level: "warning", Count: keep, Detail: strings.Join(broken, ", ")})
	} else {
		add(VODCheck{Key: "servers", Count: keep})
	}
	if keep > 0 {
		add(VODCheck{Key: "disk", Level: level, Count: worst})
	}

	// the numbers of both kinds
	movies, err := h.st.TitleStats(ctx, store.TitleQuery{Kind: "movie"}) // the libraries and the VOD streams: the same number as Movies and the dashboard
	if err != nil {
		h.fail(w, r, err)
		return
	}
	series, err := h.st.TitleStats(ctx, store.TitleQuery{Kind: "series"})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	added, _ := h.st.VODAddedPerDay(ctx, 30, h.set.Get().Location().String())
	act, _ := h.st.VODActivity(ctx)

	// what could be better
	sugg := []VODSuggestion{}
	if n, b := h.st.DuplicateMovies(ctx); n > 0 {
		sugg = append(sugg, VODSuggestion{Key: "duplicates", Level: "info", Count: n, Bytes: b, Link: "/movies?source=files&sort=size"})
	}
	// titles TMDB found nothing for (a scan or an M3U source): matched by hand on the title
	if nm, err := h.st.NoMatchCounts(ctx); err == nil {
		if nm.Movies > 0 {
			sugg = append(sugg, VODSuggestion{Key: "nomatch_movies", Level: "warning", Count: nm.Movies, Link: "/movies?state=nomatch"})
		}
		if nm.Series > 0 {
			sugg = append(sugg, VODSuggestion{Key: "nomatch_series", Level: "warning", Count: nm.Series, Link: "/series?state=nomatch"})
		}
	}
	for _, kind := range []string{"movie", "series"} {
		link := map[string]string{"movie": "/movies", "series": "/series"}[kind]
		if n, err := h.st.FaultyTitles(ctx, kind); err == nil && n > 0 {
			sugg = append(sugg, VODSuggestion{Key: "faulty_" + kind, Level: "warning", Count: n, Link: link + "?state=faulty"})
		}
		missing, off, err := h.st.SilentTitles(ctx, kind)
		if err != nil {
			continue
		}
		if missing > 0 {
			sugg = append(sugg, VODSuggestion{Key: "missing_" + kind, Level: "warning", Count: missing, Link: link + "?state=missing"})
		}
		if off > 0 {
			sugg = append(sugg, VODSuggestion{Key: "off_" + kind, Level: "warning", Count: off, Link: "/providers"})
		}
	}
	for _, s := range servers {
		if s.Library && s.State == "low_space" {
			sugg = append(sugg, VODSuggestion{Key: "disk_full", Level: "warning", Count: int(100 * (s.Capacity - s.Free) / s.Capacity), Bytes: s.Free, Name: s.Name, Link: "/libraries"})
		}
	}
	sort.SliceStable(sugg, func(i, j int) bool { return sugg[i].Level > sugg[j].Level }) // warnings first
	httpx.JSON(w, http.StatusOK, map[string]any{"checks": checks, "movies": movies, "series": series, "added": added,
		"activity": act, "suggestions": sugg})
}

package admin

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// VOD OS: the overview above Movies and Series – is everything there the
// libraries need (TMDB, libraries with folders, disk space), the numbers of
// both kinds, what is going on now and what could be better, each with what
// to do about it.
//
//	GET  /api/admin/vod/overview          {checks, movies, series, added, activity, suggestions}

func (h *Handler) registerVODOS(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/vod/overview", h.protect(h.vodOverview))
}

// VODCheck is one thing the libraries need.
type VODCheck struct {
	Key    string `json:"key"`   // tmdb | libraries | disk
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
	// libraries and their folders
	libs, _ := h.st.ListLibraries(ctx)
	roots, _ := h.st.ListRoots(ctx)
	withRoot := map[int]bool{}
	for _, rt := range roots {
		withRoot[rt.LibraryID] = true
	}
	noFolder := 0
	for _, l := range libs {
		if l.Enabled && !withRoot[l.ID] {
			noFolder++
		}
	}
	switch {
	case len(libs) == 0:
		add(VODCheck{Key: "libraries", Level: "critical"})
	case noFolder > 0:
		add(VODCheck{Key: "libraries", Level: "warning", Count: len(libs), Detail: strconv.Itoa(noFolder)})
	default:
		add(VODCheck{Key: "libraries", Count: len(libs)})
	}
	// disks of the library folders
	nodes, _ := h.st.ListNodes(ctx)
	var full []VODSuggestion
	worst := 0.0
	for _, n := range nodes {
		var info struct {
			Roots []struct {
				ID    string `json:"id"`
				Total int64  `json:"total_bytes"`
				Free  int64  `json:"free_bytes"`
			} `json:"roots"`
		}
		if json.Unmarshal(n.Info, &info) != nil {
			continue
		}
		seen := map[int64]bool{} // roots on one disk report the same numbers
		for _, rt := range info.Roots {
			if rt.Total <= 0 || seen[rt.Total] {
				continue
			}
			seen[rt.Total] = true
			used := 1 - float64(rt.Free)/float64(rt.Total)
			worst = max(worst, used)
			if used >= 0.85 {
				full = append(full, VODSuggestion{Key: "disk_full", Level: "warning", Count: int(used * 100), Bytes: rt.Free, Name: n.Name, Link: "/servers"})
			}
		}
	}
	switch {
	case worst >= 0.95:
		add(VODCheck{Key: "disk", Level: "critical", Count: int(worst * 100)})
	case worst >= 0.85:
		add(VODCheck{Key: "disk", Level: "warning", Count: int(worst * 100)})
	default:
		add(VODCheck{Key: "disk", Count: int(worst * 100)})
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
	added, _ := h.st.VODAddedPerDay(ctx, 30)
	act, _ := h.st.VODActivity(ctx)

	// what could be better
	sugg := []VODSuggestion{}
	if n, b := h.st.DuplicateMovies(ctx); n > 0 {
		sugg = append(sugg, VODSuggestion{Key: "duplicates", Level: "info", Count: n, Bytes: b, Link: "/movies?state=library&sort=size"})
	}
	unmatched := 0
	for _, l := range libs {
		unmatched += l.Unmatched
	}
	if unmatched > 0 {
		sugg = append(sugg, VODSuggestion{Key: "unmatched", Level: "warning", Count: unmatched, Link: "/libraries"})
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
	sugg = append(sugg, full...)
	for _, l := range libs {
		if l.ScanEvery > 0 && l.ScanEvery <= 1 && l.Files > 20000 {
			sugg = append(sugg, VODSuggestion{Key: "scan_often", Level: "info", Count: l.Files, Name: l.Name, Link: "/libraries"})
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"checks": checks, "movies": movies, "series": series, "added": added,
		"activity": act, "suggestions": sugg})
}

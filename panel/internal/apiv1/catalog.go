package apiv1

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// The content, for a shop, an app or a status display:
//
//	GET /api/v1/channels?category=&search=&status=&after=&limit=       live channels, a page at a time
//	GET /api/v1/bouquets
//	GET /api/v1/categories
//	GET /api/v1/titles?type=&search=&category=&updated_since=&after=&limit=  movies and series, a page at a time
//
// The team gets all of it. A reseller gets what its lines may contain: the
// bouquets of the packages it may sell and of its lines (its own and those
// of the accounts below it). Where a channel or a title comes from (source
// addresses, providers, servers) is in none of the answers, and how a
// channel does is the team's.

func (a *API) registerCatalog(mux Router) {
	mux.HandleFunc("GET /api/v1/channels", a.read(a.channels))
	mux.HandleFunc("GET /api/v1/bouquets", a.read(a.bouquets))
	mux.HandleFunc("GET /api/v1/categories", a.read(a.categories))
	mux.HandleFunc("GET /api/v1/titles", a.read(a.titles))
}

// content is what the caller may see. false: an error was written.
func (a *API) content(w http.ResponseWriter, r *http.Request) (store.ContentScope, bool) {
	p := adminauth.PrincipalFrom(r.Context())
	if p.IsStaff() {
		return store.TeamContent, true
	}
	packages, err := a.st.PackagesFor(r.Context(), p.Admin, a.guard.TrialDefaults())
	if err != nil {
		a.internal(w, r, err)
		return store.ContentScope{}, false
	}
	// an add-on it may sell shows its channels as a package does
	addons, err := a.st.AddonsFor(r.Context(), p.Admin, a.guard.TrialDefaults())
	if err != nil {
		a.internal(w, r, err)
		return store.ContentScope{}, false
	}
	packages = append(packages, addons...)
	accounts, err := a.guard.Scope(r.Context(), p)
	if err != nil {
		a.internal(w, r, err)
		return store.ContentScope{}, false
	}
	c, err := a.st.ContentOf(r.Context(), packages, accounts)
	if err != nil {
		a.internal(w, r, err)
		return store.ContentScope{}, false
	}
	return c, true
}

// States of a channel in v1.
const (
	stateOnAir    = "on_air"
	stateStarting = "starting"
	stateDown     = "down"
	stateIdle     = "idle"     // nobody watches: it starts with the next viewer
	stateStopped  = "stopped"  // stopped by the team
	stateDisabled = "disabled" // not in any line
	stateUnknown  = "unknown"  // no stream server could tell
)

var channelStates = []string{stateOnAir, stateStarting, stateDown, stateIdle, stateStopped, stateDisabled, stateUnknown}

// engineState is the v1 state of a channel the stream servers reported.
func engineState(s string) string {
	switch s {
	case uplink.ChannelRunning:
		return stateOnAir
	case uplink.ChannelStarting:
		return stateStarting
	case uplink.ChannelDown:
		return stateDown
	case "idle":
		return stateIdle
	}
	return stateUnknown
}

// liveState is how a channel does.
type liveState struct {
	state   string
	viewers int
}

// liveStates are the channels' states by id (empty without a stream engine).
func (a *API) liveStates(r *http.Request) (map[int64]liveState, error) {
	out := map[int64]liveState{}
	if a.engine == nil {
		return out, nil
	}
	list, err := a.engine.ChannelViews(r.Context())
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		out[c.ID] = liveState{engineState(c.State), c.Viewers}
	}
	return out, nil
}

// channelView is a live channel in v1.
type channelView struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Number      *int   `json:"number"`      // in the apps (null: no app gets it)
	CategoryID  *int   `json:"category_id"` // its first category
	Category    string `json:"category"`
	CategoryIDs []int  `json:"category_ids"`
	EPGID       string `json:"epg_id"`
	CatchupDays int    `json:"catchup_days"` // 0 = no catch-up
	IsAdult     bool   `json:"is_adult"`
	// The team's: null for resellers.
	State   *string `json:"state"`
	Viewers *int    `json:"viewers"`
	// RunMode: live | on_demand | stopped; RunState: what it does now
	// (streamlink.RunStates; "" = not known or disabled), RunReason: why, when
	// it does not run.
	RunMode   *string `json:"run_mode"`
	RunState  *string `json:"run_state"`
	RunReason *string `json:"run_reason"`
}

func (a *API) channels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	team := adminauth.PrincipalFrom(ctx).IsStaff()
	q := r.URL.Query()
	f := store.ChannelFilter{Search: strings.TrimSpace(q.Get("search"))}
	status := q.Get("status")
	switch {
	case status == "":
	case !slices.Contains(channelStates, status):
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "status must be one of "+strings.Join(channelStates, ", "))
		return
	case !team:
		a.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var ok bool
	if f.Category, f.AfterID, f.Limit, ok = a.pageOf(w, r); !ok {
		return
	}
	scope, ok := a.content(w, r)
	if !ok {
		return
	}
	var states map[int64]liveState
	if team {
		var err error
		if states, err = a.liveStates(r); err != nil {
			a.internal(w, r, err)
			return
		}
		filterState(&f, status, states)
	}
	list, more, err := a.st.PageChannels(ctx, scope, f)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	all, ord, err := a.st.ContentChannels(ctx, scope)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	cats, err := a.st.CachedCategories(ctx)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	numbers := xtream.ChannelNumbers(all, cats, ord)
	names := make(map[int]string, len(cats))
	for _, c := range cats {
		names[c.ID] = c.Name
	}
	var run map[int64]streamlink.RunState
	if team && a.engine != nil {
		run = a.engine.RunStates()
	}
	out := make([]channelView, 0, len(list))
	for i := range list {
		s := &list[i]
		v := channelView{ID: s.ID, Name: s.Name, CategoryIDs: s.CategoryIDs, EPGID: s.GuideKey(), IsAdult: s.IsAdult}
		if v.CategoryIDs == nil {
			v.CategoryIDs = []int{}
		}
		if len(v.CategoryIDs) > 0 {
			v.CategoryID, v.Category = &v.CategoryIDs[0], names[v.CategoryIDs[0]]
		}
		if n, ok := numbers[s.ID]; ok {
			v.Number = &n
		}
		if s.EngineOptions.Recorded() { // a channel that may not be recorded has no catch-up
			v.CatchupDays = s.ArchiveDays
		}
		if team {
			st := stateOf(s, states)
			v.State, v.Viewers = &st.state, &st.viewers
			now := run[s.ID]
			switch {
			case !s.Enabled:
				now = streamlink.RunState{}
			case s.StoppedAt != nil:
				now = streamlink.RunState{State: streamlink.RunStopped}
			}
			v.RunMode, v.RunState, v.RunReason = &s.RunMode, &now.State, &now.Reason
		}
		out = append(out, v)
	}
	var next *int64
	if more {
		next = &list[len(list)-1].ID
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": out, "next_after": next})
}

// stateOf: what the team set goes before what the servers reported.
func stateOf(s *store.Stream, states map[int64]liveState) liveState {
	l, ok := states[s.ID]
	switch {
	case !s.Enabled:
		l.state = stateDisabled
	case s.StoppedAt != nil:
		l.state = stateStopped
	case !ok:
		l.state = stateUnknown
	}
	return l
}

// filterState narrows f to the channels stateOf gives the state status.
func filterState(f *store.ChannelFilter, status string, states map[int64]liveState) {
	yes, no := true, false
	switch status {
	case "":
		return
	case stateDisabled:
		f.Enabled = &no
		return
	case stateStopped:
		f.Enabled, f.Stopped = &yes, &yes
		return
	}
	f.Enabled, f.Stopped = &yes, &no
	ids := []int64{}
	for id, l := range states {
		if (status == stateUnknown) != (l.state == status) { // unknown: the ones with another state are left out
			ids = append(ids, id)
		}
	}
	if status == stateUnknown {
		f.Not = ids
	} else {
		f.Only = ids
	}
}

// pageOf reads category, after and limit. false: an error was written.
func (a *API) pageOf(w http.ResponseWriter, r *http.Request) (category int, after int64, limit int, ok bool) {
	c, ok := a.number(w, r, "category", 1, 1<<31-1)
	if !ok {
		return 0, 0, 0, false
	}
	after, ok = a.number(w, r, "after", 0, 1<<63-1)
	if !ok {
		return 0, 0, 0, false
	}
	n, ok := a.number(w, r, "limit", 1, 500)
	return int(c), after, int(n), ok
}

// bouquetView is a bouquet in v1.
type bouquetView struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Channels int    `json:"channels"`
	Movies   int    `json:"movies"`
	Series   int    `json:"series"`
}

func (a *API) bouquets(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.content(w, r)
	if !ok {
		return
	}
	list, err := a.st.ContentBouquets(r.Context(), scope)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]bouquetView, 0, len(list))
	for _, b := range list {
		out = append(out, bouquetView{ID: b.ID, Name: b.Name, Channels: b.ChannelCount, Movies: b.MovieCount, Series: b.SeriesCount})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"bouquets": out})
}

// categoryView is a category in v1.
type categoryView struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"` // live | movie | series
	IsAdult  bool   `json:"is_adult"`
	Channels int    `json:"channels"`
	Titles   int    `json:"titles"`
}

func (a *API) categories(w http.ResponseWriter, r *http.Request) {
	scope, ok := a.content(w, r)
	if !ok {
		return
	}
	list, err := a.st.ContentCategories(r.Context(), scope)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]categoryView, 0, len(list))
	for _, c := range list {
		kind := c.Type
		if kind == "vod" {
			kind = "movie"
		}
		out = append(out, categoryView{ID: c.ID, Name: c.Name, Type: kind, IsAdult: c.IsAdult, Channels: c.Channels, Titles: c.Titles})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"categories": out})
}

// titleView is a movie or series in v1.
type titleView struct {
	ID            int64     `json:"id"`
	Type          string    `json:"type"` // movie | series
	Title         string    `json:"title"`
	OriginalTitle string    `json:"original_title"`
	Year          *int      `json:"year"`
	TMDBID        *int      `json:"tmdb_id"` // null = not matched
	Rating        float64   `json:"rating"`
	Genres        []string  `json:"genres"`
	Episodes      *int      `json:"episodes"` // series: the episodes that can be played
	IsAdult       bool      `json:"is_adult"`
	CategoryIDs   []int     `json:"category_ids"`
	AddedAt       time.Time `json:"added_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (a *API) titles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.ContentTitleFilter{Search: strings.TrimSpace(q.Get("search")), Kind: q.Get("type")}
	if f.Kind != "" && f.Kind != "movie" && f.Kind != "series" {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "type must be movie or series")
		return
	}
	if v := q.Get("updated_since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "updated_since must be an RFC 3339 time (2026-11-28T12:00:00Z)")
			return
		}
		f.UpdatedSince = &t
	}
	var ok bool
	if f.Category, f.AfterID, f.Limit, ok = a.pageOf(w, r); !ok {
		return
	}
	scope, ok := a.content(w, r)
	if !ok {
		return
	}
	list, more, err := a.st.PageTitles(r.Context(), scope, f)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]titleView, 0, len(list))
	for i := range list {
		t := &list[i]
		v := titleView{ID: t.ID, Type: t.Kind, Title: t.Title, OriginalTitle: t.OriginalTitle, Year: t.Year, Rating: t.Rating,
			Genres: t.Genres, IsAdult: t.IsAdult, CategoryIDs: t.CategoryIDs, AddedAt: t.AddedAt, UpdatedAt: t.UpdatedAt}
		if t.TMDB > 0 {
			v.TMDBID = &t.TMDB
		}
		if t.Kind == "series" {
			v.Episodes = &t.Episodes
		}
		out = append(out, v)
	}
	var next *int64
	if more {
		next = &list[len(list)-1].ID
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"titles": out, "next_after": next})
}

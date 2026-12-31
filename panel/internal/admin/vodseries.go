package admin

import (
	"context"
	"errors"
	"slices"

	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// Episode streams into the series library (#516): VOD streams that are
// series episodes (seriesEpisode: "Show S01 E02", "Show Sezon 1 Bölüm 2")
// become episodes of a remote series library, as the M3U import does with
// as_series. Each series goes into a series category named like the stream's
// category, in the same bouquets and adult like it; the streams are deleted
// once their episode is in the library. A stream that needs its own request
// headers stays a stream (kept): a library file is fetched without them; so
// does an adult one: it stays with the adult area, as adult films do.

// streamEpisode tells whether a VOD stream is a series episode by its name
// (isEp; not a 24/7 channel's source) and whether moving it into the series
// library takes it (movable: a library file is fetched without the stream's
// own request headers, from a source URL).
func streamEpisode(s *store.Stream) (ep vodparse.Episode, isEp, movable bool) {
	if s.StreamType != "vod" || playout.IsSource(s.SourceURL) {
		return ep, false, false
	}
	ep, isEp = seriesEpisode(store.ImportEntry{Type: "vod", Name: s.Name, Group: s.CategoryName, URL: s.SourceURL}, s.Name)
	movable = isEp && s.SourceUserAgent == "" && s.SourceReferer == "" && store.ValidSourceURL(s.SourceURL)
	return ep, isEp, movable
}

// streamSeries is what moving VOD streams into the series library does.
type streamSeries struct {
	series   []seriesTitle
	moved    map[string][]int64          // episode URL → its streams
	adult    map[store.CategoryRef]bool  // series categories of adult streams
	bouquets map[store.CategoryRef][]int // series category → the VOD categories whose bouquets it joins
	episodes int                         // streams that become episodes
	kept     int                         // episodes left as streams (keepWhy: adult, disabled, own headers, …)
	from     map[int64]*store.Stream     // the moved streams by id: provider and servers for their episode
}

// planStreamSeries groups the VOD streams that are episodes into series (want:
// only these ids; empty = all). An episode a library episode would not keep
// whole stays a stream, as a film does (keepWhy; inBouquet, backups:
// StreamMoveBlocks).
func planStreamSeries(streams []store.Stream, want, inBouquet, backups map[int64]bool) streamSeries {
	p := streamSeries{moved: map[string][]int64{}, adult: map[store.CategoryRef]bool{}, bouquets: map[store.CategoryRef][]int{}, from: map[int64]*store.Stream{}}
	at := map[string]int{}  // language and series key → index in p.series
	mixed := map[int]bool{} // series whose episodes are of several providers
	for i := range streams {
		s := &streams[i]
		if len(want) > 0 && !want[s.ID] {
			continue
		}
		ep, isEp, movable := streamEpisode(s)
		if !isEp {
			continue
		}
		if !movable || keepWhy(s, inBouquet, backups, false) != "" {
			p.kept++
			continue
		}
		p.from[s.ID] = s
		p.episodes++
		key := store.RemoteKey(ep.Show, ep.Year)
		lang := vodparse.GroupLanguage(s.CategoryName)
		n, seen := at[lang+key]
		if !seen {
			cat := s.CategoryName
			if cat == "" {
				cat = "Series"
			}
			n = len(p.series)
			at[lang+key] = n
			// provider and servers: each episode's own (RecordStreamMoves); the
			// provider they share finds a series in another library (FindSeries)
			p.series = append(p.series, seriesTitle{title: store.RemoteTitle{Key: key, Title: ep.Show, Year: ep.Year, Language: lang}, category: store.CategoryRef{Name: cat, Type: "series"}})
		}
		st := &p.series[n]
		switch id := s.ProviderID; {
		case !seen:
			st.title.ProviderID = id
		case mixed[n]:
		case id == nil || st.title.ProviderID == nil || *id != *st.title.ProviderID:
			st.title.ProviderID, mixed[n] = nil, true
		}
		if st.title.Poster == "" && s.LogoURL != "" && validLogo(s.LogoURL) {
			st.title.Poster = s.LogoURL
		}
		name := s.Name
		if s.ProviderID == nil && len(want) == 0 {
			name = "" // added by hand (planStreamMovies)
		}
		st.title.Episodes = append(st.title.Episodes, store.RemoteEpisode{Season: ep.Season, Episode: ep.Episode, Title: ep.Title, URL: s.SourceURL, SourceName: name})
		p.moved[s.SourceURL] = append(p.moved[s.SourceURL], s.ID)
		ref := st.category
		if s.IsAdult {
			p.adult[ref] = true
		}
		for _, c := range s.CategoryIDs {
			if !slices.Contains(p.bouquets[ref], c) {
				p.bouquets[ref] = append(p.bouquets[ref], c)
			}
		}
	}
	return p
}

// seriesResult is what moving the episode streams did (or would do: dry run).
type seriesResult struct {
	Episodes int    `json:"episodes"`
	Series   int    `json:"series"`
	Kept     int    `json:"kept"`
	Moved    int    `json:"moved"`
	Rejected int    `json:"rejected"`
	Library  string `json:"library,omitempty"`
}

// moveToSeries moves the VOD streams that are series episodes (want: only
// these ids; empty = all) into the series library – done on its own for
// every episode stream (RunVODLibrary). Nothing is deleted before its episode
// is in: a failure leaves the streams, the next run finds them again.
func (h *Handler) moveToSeries(ctx context.Context, want map[int64]bool, dryRun bool) (*seriesResult, error) {
	h.vodMoveMu.Lock() // an import and RunVODLibrary never move the same stream twice
	defer h.vodMoveMu.Unlock()
	streams, err := h.st.ListStreams(ctx)
	if err != nil {
		return nil, err
	}
	inBouquet, backups, err := h.st.StreamMoveBlocks(ctx)
	if err != nil {
		return nil, err
	}
	p := planStreamSeries(streams, want, inBouquet, backups)
	out := &seriesResult{Episodes: p.episodes, Series: len(p.series), Kept: p.kept}
	if dryRun || len(p.series) == 0 {
		return out, nil
	}
	lib, msg, err := h.seriesLibrary(ctx, "")
	if msg != "" {
		return nil, errors.New(msg)
	}
	if err != nil {
		return nil, err
	}
	res := &store.ImportResult{}
	stored, err := h.importSeries(ctx, lib.ID, p.series, p.adult, store.ImportOptions{DefaultLanguage: h.defaultContentLanguage()}, res)
	if err != nil {
		return nil, err // nothing deleted: trying again finds the same streams
	}
	// the series categories join the bouquets of the streams' categories
	if cats, err := h.st.ListCategories(ctx); err == nil {
		ids := map[store.CategoryRef]int{}
		for _, c := range cats {
			ids[store.CategoryRef{Name: c.Name, Type: c.Type}] = c.ID
		}
		for ref, from := range p.bouquets {
			to, ok := ids[ref]
			if !ok {
				continue
			}
			for _, f := range from {
				if err := h.st.CopyCategoryBouquets(ctx, f, to); err != nil {
					return nil, err
				}
			}
		}
	}
	// the old ids keep playing their episode; the provider and servers stay on its file
	urls := make([]string, 0, len(p.moved))
	for u := range p.moved {
		if stored[u] {
			urls = append(urls, u)
		}
	}
	eps, err := h.st.RemoteEpisodeFiles(ctx, lib.ID, urls)
	if err != nil {
		return nil, err
	}
	var done []store.StreamMove
	for u, ids := range p.moved {
		at, ok := eps[u]
		if !ok {
			delete(stored, u) // not found as an episode: its streams stay
			continue
		}
		for _, id := range ids {
			sm := store.StreamMove{StreamID: id, ItemID: at[0], EpisodeID: at[1]}
			if st := p.from[id]; st != nil {
				sm.ProviderID, sm.ServerIDs = st.ProviderID, store.TitleServers(st.Delivery.ServerIDs)
			}
			done = append(done, sm)
		}
	}
	if err := h.st.RecordStreamMoves(ctx, done); err != nil {
		return nil, err // the episodes are in, the streams stay: trying again finishes it
	}
	out.Moved = h.dropMoved(ctx, p.moved, stored)
	if h.vod != nil {
		h.vod.Invalidate()
		h.vod.Wake() // their first metadata, as for every import
	}
	h.c.FlushAccessCache(ctx)
	out.Series, out.Episodes, out.Rejected, out.Library = res.Series, res.Episodes, res.Rejected, lib.Name
	return out, nil
}

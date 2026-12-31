package admin

import (
	"context"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/playout"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/vodparse"
)

// VOD streams into the library (#516): each film becomes a remote movie –
// TMDB metadata, the content language of its category, one list with the
// titles on the servers. It stays in its category (so in the same bouquets);
// a direct stream goes to a remote library played directly, any other to one
// played through its servers: the stream's load balancers, none = the main
// server – where it played before. Its old id keeps playing
// (stream_moved), the provider stays on its file; the stream is deleted once
// its title is in. Only what a title keeps whole moves; the rest stays a
// stream (still listed and counted with the movies), by reason (kept): adult,
// disabled, own request headers, not in exactly one category (a title has
// one, and is granted through it), held by a bouquet itself, backup sources,
// a transcode profile or logo overlay, a link the library refuses. Episodes
// (moveToSeries) and 24/7 sources are left out. Nobody starts it: every
// import and RunVODLibrary do it on their own.

// movieMove is a stream that becomes a title of the library of its delivery.
type movieMove struct {
	stream store.Stream
	title  store.RemoteTitle
}

// keepReason says why a film stays a VOD stream ("" = it moves).
func keepReason(s *store.Stream, inBouquet, backups map[int64]bool) string {
	return keepWhy(s, inBouquet, backups, true)
}

// keepWhy: keepReason; oneCategory: the title needs exactly one category (a
// film; a series gets a series category named like the stream's).
func keepWhy(s *store.Stream, inBouquet, backups map[int64]bool, oneCategory bool) string {
	switch {
	case s.IsAdult:
		return "adult"
	case !s.Enabled:
		return "disabled"
	case s.SourceUserAgent != "" || s.SourceReferer != "":
		return "headers"
	case oneCategory && (len(s.CategoryIDs) != 1 || s.CategoryID == nil):
		return "categories"
	case inBouquet[s.ID]:
		return "bouquet"
	case backups[s.ID]:
		return "backups"
	case !store.ValidSourceURL(s.SourceURL):
		return "link"
	}
	return ""
}

// planStreamMovies sorts the VOD streams: the movable films by delivery
// ("direct" | "servers"), and those that stay streams by reason.
func planStreamMovies(streams []store.Stream, want, inBouquet, backups map[int64]bool) (moves map[string][]movieMove, films int, kept map[string]int) {
	moves, kept = map[string][]movieMove{}, map[string]int{}
	for i := range streams {
		s := streams[i]
		if s.StreamType != "vod" || (len(want) > 0 && !want[s.ID]) || playout.IsSource(s.SourceURL) {
			continue
		}
		if _, isEp, _ := streamEpisode(&s); isEp {
			continue // an episode: moveToSeries
		}
		films++
		if why := keepReason(&s, inBouquet, backups); why != "" {
			kept[why]++
			continue
		}
		title, year := vodparse.MovieName(s.Name)
		// the title's servers: the ones its import chose, none = the main server
		t := store.RemoteTitle{Key: "stream:" + strconv.FormatInt(s.ID, 10), Title: title, Year: year, URL: s.SourceURL, Container: urlContainer(s.SourceURL),
			ServerIDs: store.TitleServers(s.Delivery.ServerIDs), ProviderID: s.ProviderID, SourceName: s.Name,
			Language: vodparse.GroupLanguage(s.CategoryName)}
		if s.LogoURL != "" && validLogo(s.LogoURL) {
			t.Poster = s.LogoURL // until TMDB's
		}
		mode := "servers"
		if s.Delivery.Direct {
			mode = "direct"
		}
		moves[mode] = append(moves[mode], movieMove{stream: s, title: t})
	}
	return moves, films, kept
}

// urlContainer is a source's file extension when it is a video container ("" = unknown).
func urlContainer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(u.Path)), ".")
	switch ext {
	case "mp4", "mkv", "avi", "m4v", "mov", "ts", "webm", "wmv", "mpg", "mpeg", "flv":
		return ext
	}
	return ""
}

// moveResult is what moveToMovies did (or would do: dry run).
type moveResult struct {
	Movies    int            `json:"movies"`
	Kept      int            `json:"kept"`
	KeptBy    map[string]int `json:"kept_by"`
	Moved     int            `json:"moved"`
	Rejected  int            `json:"rejected"`
	Libraries []string       `json:"libraries"`
}

// moveToMovies moves the movable films among the VOD streams (want: only
// these ids; empty = all) into the library: the last step of a playlist
// import, and RunVODLibrary for every other way a VOD stream comes in.
func (h *Handler) moveToMovies(ctx context.Context, want map[int64]bool, dryRun bool) (*moveResult, error) {
	h.vodMoveMu.Lock() // an import and RunVODLibrary never move the same stream twice
	defer h.vodMoveMu.Unlock()
	return h.moveMovies(ctx, want, dryRun)
}

// moveMovies is moveToMovies with vodMoveMu held.
func (h *Handler) moveMovies(ctx context.Context, want map[int64]bool, dryRun bool) (*moveResult, error) {
	streams, err := h.st.ListStreams(ctx)
	if err != nil {
		return nil, err
	}
	inBouquet, backups, err := h.st.StreamMoveBlocks(ctx)
	if err != nil {
		return nil, err
	}
	moves, films, keptBy := planStreamMovies(streams, want, inBouquet, backups)
	out := &moveResult{KeptBy: keptBy, Libraries: []string{}}
	for _, n := range keptBy {
		out.Kept += n
	}
	out.Movies = films - out.Kept
	if dryRun || out.Movies == 0 {
		return out, nil
	}
	have, err := h.st.LibraryMovieURLs(ctx)
	if err != nil {
		return nil, err
	}
	var done []store.StreamMove
	var drop []int64
	for _, mode := range []string{"servers", "direct"} {
		list := moves[mode]
		// a film already in the library (the same link): its old id joins that title
		rest := list[:0:0]
		for _, m := range list {
			if item, ok := have[m.stream.SourceURL]; ok {
				done = append(done, store.StreamMove{StreamID: m.stream.ID, ItemID: item, ProviderID: m.stream.ProviderID, ServerIDs: m.stream.Delivery.ServerIDs})
				drop = append(drop, m.stream.ID)
				continue
			}
			rest = append(rest, m)
		}
		list = rest
		if len(list) == 0 {
			continue
		}
		lib, err := h.movieLibrary(ctx, mode)
		if err != nil {
			return nil, err
		}
		out.Libraries = append(out.Libraries, lib.Name)
		titles := make([]store.RemoteTitle, 0, len(list))
		for _, m := range list {
			t := m.title
			if checkRemoteTitle(&t) != "" {
				out.Rejected++
				continue
			}
			titles = append(titles, t)
		}
		for start := 0; start < len(titles); start += 500 {
			end := min(start+500, len(titles))
			res, err := h.st.UpsertRemoteTitles(ctx, lib.ID, titles[start:end])
			if err != nil {
				return nil, err // nothing deleted yet for these: trying again finds the same streams
			}
			byCat := map[int][]int64{}
			for _, m := range list {
				id, ok := res.ItemIDs[m.title.Ref()]
				if !ok {
					continue
				}
				byCat[*m.stream.CategoryID] = append(byCat[*m.stream.CategoryID], id) // exactly one (keepReason)
				done = append(done, store.StreamMove{StreamID: m.stream.ID, ItemID: id, ProviderID: m.stream.ProviderID})
				drop = append(drop, m.stream.ID)
			}
			for cat, ids := range byCat {
				if _, err := h.st.SetItemsCategory(ctx, ids, cat); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := h.st.RecordStreamMoves(ctx, done); err != nil {
		return nil, err // the titles are in, the streams stay: trying again finishes it
	}
	if out.Moved, err = h.st.DeleteVODStreams(ctx, drop); err != nil {
		return nil, err
	}
	if h.vod != nil {
		h.vod.Invalidate()
		h.vod.Wake() // their first metadata, as for every import
	}
	h.c.FlushAccessCache(ctx)
	return out, nil
}

// movieLibrary is the remote movie library of a delivery the moved streams
// go to: the first enabled one (not Adult Content) played that way and in no
// bouquet – a bouquet's library would show every moved film to its lines,
// while a title is meant to be seen through its category –, or a new one:
// "Movies" through the load balancers, "Movies (direct)" directly.
func (h *Handler) movieLibrary(ctx context.Context, mode string) (*store.Library, error) {
	libs, err := h.st.ListLibraries(ctx)
	if err != nil {
		return nil, err
	}
	for i := range libs {
		if l := &libs[i]; l.Kind == "movie" && l.Source == "remote" && l.Enabled && !l.Adult && l.RemoteMode == mode && len(l.BouquetIDs) == 0 {
			return l, nil
		}
	}
	base, kind, source := "Movies", "movie", "remote"
	if mode == "direct" {
		base = "Movies (direct)"
	}
	taken := map[string]bool{}
	for _, l := range libs {
		taken[strings.ToLower(l.Name)] = true
	}
	name := base
	for n := 2; taken[strings.ToLower(name)]; n++ {
		name = base + " " + strconv.Itoa(n)
	}
	in := store.LibraryInput{Name: &name, Kind: &kind, Source: &source, RemoteMode: &mode}
	if lang := h.metadataLanguage(ctx, "movie", ""); lang != "" {
		in.Language = &lang
	}
	lib, err := h.st.SaveLibrary(ctx, 0, in)
	if err != nil {
		return nil, err
	}
	if h.vod != nil {
		h.vod.Invalidate()
		h.vod.WakeAutoCategories()
	}
	return lib, nil
}

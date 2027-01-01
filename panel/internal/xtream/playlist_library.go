package xtream

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The M3U playlist (get.php) lists the library too, like XUI's m3u_plus:
// after the channels and VOD streams come the library's movies (/movie/,
// id movieOffset + item) and the episodes of its series (/series/, id
// episodeOffset + episode), each under its main category – what the player
// API shows (#450). Settings › Playlist & API › playlist_library turns it
// off. Only titles with a file (or URL) are listed.

// m3uLibEntry is one movie or episode of the playlist.
type m3uLibEntry struct {
	kind  secure.PlayKind // PlayMovie | PlaySeries
	id    int64           // as the player API names it (with the offset)
	name  string
	logo  string
	group string
	ext   string // the file's container: the link ends in it
}

// libCatName: the name players see for a category of a library view.
func (v libraryView) libCatName(id int) string {
	if id == libCatID(v.lib.ID, 0) {
		return v.catchAllName()
	}
	if c, ok := v.lc.cats[id]; ok {
		return c.Name
	}
	return v.catchAllName()
}

func containerExt(c string) string {
	if c != "" && len(c) <= 5 {
		return strings.ToLower(c)
	}
	return "mp4"
}

// streamContainer is the file extension of a VOD stream, for the apps: what
// its source is (m3u8 only when it is HLS), mp4 when the address does not say.
func streamContainer(s *store.Stream) string { return containerExt(store.ContainerOf(s.SourceURL)) }

// libraryMovieEntries: the movies the line sees, library by library.
func libraryMovieEntries(views []libraryView) []m3uLibEntry {
	var out []m3uLibEntry
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			out = append(out, m3uLibEntry{kind: secure.PlayMovie, id: movieOffset + it.ID, name: displayName(it), logo: it.Poster,
				group: v.libCatName(v.itemCat(it)), ext: containerExt(it.Container)})
		}
	}
	return out
}

// seriesItemIDs: the series the line sees (for their episodes), with the
// other versions of those listed for their work.
func seriesItemIDs(views []libraryView) []int64 {
	var ids []int64
	for _, v := range views {
		for _, it := range v.items() {
			ids = append(ids, it.ID)
			ids = append(ids, v.others[it.ID]...)
		}
	}
	return ids
}

// librarySeriesEntries: the episodes (eps by series) of the series the line
// sees, named "Series (year) S01 E02" (an adult scene: its title).
func librarySeriesEntries(views []libraryView, eps map[int64][]store.VODEpisode) []m3uLibEntry {
	var out []m3uLibEntry
	for _, v := range views {
		items := v.items()
		for i := range items {
			it := &items[i]
			group := v.libCatName(v.itemCat(it))
			for _, e := range withOtherVersions(eps, it.ID, v.others[it.ID]) {
				name := fmt.Sprintf("%s S%02d E%02d", displayName(it), e.Season, e.Episode)
				if v.lib.Adult && e.Title != "" {
					name = e.Title
				}
				out = append(out, m3uLibEntry{kind: secure.PlaySeries, id: episodeOffset + e.ID, name: name, logo: it.Poster, group: group,
					ext: containerExt(e.Container)})
			}
		}
	}
	return out
}

// withOtherVersions: a series' episodes, and those only its other versions
// have (a line that lists every work once reaches them under this series).
func withOtherVersions(eps map[int64][]store.VODEpisode, id int64, others []int64) []store.VODEpisode {
	list := eps[id]
	if len(others) == 0 {
		return list
	}
	type slot struct{ season, episode int }
	have := map[slot]bool{}
	for _, e := range list {
		have[slot{e.Season, e.Episode}] = true
	}
	list = slices.Clone(list)
	for _, o := range others {
		for _, e := range eps[o] {
			if !have[slot{e.Season, e.Episode}] {
				have[slot{e.Season, e.Episode}] = true
				list = append(list, e)
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Season != list[j].Season {
			return list[i].Season < list[j].Season
		}
		return list[i].Episode < list[j].Episode
	})
	return list
}

// libraryM3U: the library's movies, then its episodes, as the line sees them.
// The line's libraries and categories are loaded once for both kinds.
func (h *Handler) libraryM3U(r *http.Request, u *store.User) []m3uLibEntry {
	ctx := r.Context()
	if h.vod == nil {
		return nil
	}
	libs, err := h.st.LibrariesForUser(ctx, u.ID)
	if err != nil {
		h.log.Warn("log.playlist_library_failed", "user", u.Username, "error", err.Error())
		return nil
	}
	lc := h.libCats(ctx, u)
	movies, series := libraryViews(ctx, h.st, h.vod, libs, lc, "movie"), libraryViews(ctx, h.st, h.vod, libs, lc, "series")
	if h.perWork(u) {
		p := h.versionPref(ctx, u, "")
		onePerWork(movies, p)
		onePerWork(series, p)
	}
	out := libraryMovieEntries(movies)
	if ids := seriesItemIDs(series); len(ids) > 0 {
		eps, err := h.st.PlaylistEpisodes(ctx, ids)
		if err != nil {
			h.log.Warn("log.playlist_library_failed", "user", u.Username, "error", err.Error())
			return out
		}
		out = append(out, librarySeriesEntries(series, eps)...)
	}
	return out
}

// libraryLink: a movie's or episode's link in the playlist – an encrypted
// play link (checked when opened, like the app's), or the XC form
// /movie|series/user/pass/id.ext with Settings › playlist_links "legacy".
func (h *Handler) libraryLink(base, username, password string, e m3uLibEntry, t secure.PlayToken) string {
	if h.links == nil || h.set.Get().PlaylistLinks == "legacy" {
		kind := "movie"
		switch e.kind {
		case secure.PlaySeries:
			kind = "series"
		case secure.PlayLive: // a channel of an older API's list (legacy.go)
			kind = "live"
		}
		return base + "/" + kind + "/" + url.PathEscape(username) + "/" + url.PathEscape(password) + "/" + strconv.FormatInt(e.id, 10) + "." + e.ext
	}
	t.Kind, t.ID = e.kind, e.id
	return base + "/play/" + h.links.Seal(t) + "/" + e.ext
}

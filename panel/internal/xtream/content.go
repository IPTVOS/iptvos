package xtream

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A line's content for a module's own app (modules.LineContent, docs/modules.md):
// the player API's functions with the line given instead of taken from
// credentials – the line's categories and channels, films, series, the guide
// and the links to play them. The shapes are the player API's; a module
// authenticates its app and the line itself and calls these afterwards, so
// the line's bouquets, adult setting and order are the same as in every
// other player.

// LineCatalog is the line's whole catalogue in one answer: live categories
// and channels (with archive_days and has_epg), VOD categories and titles
// (VOD streams and the library's films) and series categories and series.
// There are no play links in it (the body stays the same while the
// catalogue does): an app asks LinePlayURL for one.
func (h *Handler) LineCatalog(r *http.Request, u *store.User) (map[string]any, error) {
	r = withAsks(r, asksParam(r)) // an app that asks for the PIN of the age lock says locks=1 (agelock.go)
	ctx, base := r.Context(), panelBase(r)
	cats, err := h.st.CachedCategories(ctx)
	if err != nil {
		return nil, err
	}
	ord, _ := h.st.OrderingFor(ctx, u.ID)
	section := func(typ string) (map[string]any, error) {
		streams, lock, err := h.listedStreams(ctx, u, typ)
		if err != nil {
			return nil, err
		}
		placed := place(streams, cats, ord)
		list := make([]map[string]any, 0, len(placed))
		for _, p := range placed {
			e := h.streamEntry(base, p.num, *p.s, strconv.Itoa(p.catID), lock)
			if p.s.StreamType == "live" {
				_, e["archive_days"] = archiveFlags(*p.s)
				// the placeholder programme of a channel without a guide is
				// for viewers' players: here the channel has no guide
				e["epg_channel_id"] = p.s.GuideKey()
				e["has_epg"] = p.s.GuideKey() != ""
			}
			list = append(list, e)
		}
		out := categoriesOf(placed, cats)
		if typ == "vod" {
			out = h.libraryVODCategories(ctx, u, out)
			list = append(list, h.libraryVODStreams(ctx, base, u, "", len(list))...)
		}
		return map[string]any{"categories": out, "streams": list}, nil
	}
	live, err := section("live")
	if err != nil {
		return nil, err
	}
	vod, err := section("vod")
	if err != nil {
		return nil, err
	}
	series := map[string]any{"categories": h.seriesCategories(ctx, u), "items": h.seriesList(ctx, base, u, "")}
	tz := ""
	if h.set != nil {
		tz = h.set.Get().Timezone
	}
	return map[string]any{"live": live, "vod": vod, "series": series, "timezone": tz}, nil
}

// LineVODInfo answers get_vod_info for the line (a VOD stream or a library film).
func (h *Handler) LineVODInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64) {
	r = withAsks(withDevice(r), asksParam(r))
	if id > movieOffset {
		h.libraryVODInfo(w, r, u, id)
		return
	}
	s, err := h.st.StreamForUser(r.Context(), u.ID, id)
	if err != nil || s.StreamType != "vod" {
		if item, ep, ok := h.movedStream(r.Context(), u, id); ok && ep == 0 { // a favourite from before the move (#516)
			h.libraryVODInfo(w, r, u, movieOffset+item)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"info": []any{}, "movie_data": map[string]any{}})
		return
	}
	base := panelBase(r)
	httpx.JSON(w, http.StatusOK, map[string]any{
		"info": map[string]any{"name": s.Name, "movie_image": logo(base, s.LogoURL), "cover_big": logo(base, s.LogoURL),
			"plot": "", "genre": s.CategoryName, "releasedate": "", "duration_secs": 0, "rating": ""},
		"movie_data": map[string]any{"stream_id": s.ID, "name": s.Name, "added": strconv.FormatInt(s.CreatedAt.Unix(), 10),
			"category_id": categoryID(*s), "container_extension": streamContainer(s), "custom_sid": "", "direct_source": "",
			"is_adult": adultFlag(s.IsAdult), "age_lock": adultFlag(lineAgeLock(r.Context(), u).holdsStream(s))},
	})
}

// LineSeriesInfo answers get_series_info for the line (its episodes play
// through LinePlayURL, kind series).
func (h *Handler) LineSeriesInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64) {
	h.seriesInfo(w, withAsks(withDevice(r), asksParam(r)), u, id)
}

// LineAdultUnlock checks the line's adult PIN for an app's parental lock, as
// the web player's (5 tries per 15 minutes; {"ok": true}, or 403
// error.adult_pin_wrong, 409 error.adult_pin_unset, 429 error.adult_pin_locked).
func (h *Handler) LineAdultUnlock(w http.ResponseWriter, r *http.Request, u *store.User, pin string) {
	h.adultUnlock(w, r, u, pin)
}

// LineFormats are the formats line u may play live channels in ("m3u8",
// "ts"; empty: none), so that an app asks for one the line gets.
func (h *Handler) LineFormats(u *store.User) []string { return outputFormats(u) }

// LinePlayURL is a sealed /play/ link of kind live | vod | series for an id
// as the player API names it (XUI ids and moved VOD streams too, as
// sendStream resolves them); ext ts or m3u8 (live without one: ts). A line
// that is limited to some output formats gets a live link in one it may
// have, whatever was asked for (appExt). false: the id is not the line's,
// or the line may have neither format (the refusal is kept for Monitor ›
// Refusals). Every /play/ link is checked again when opened.
func (h *Handler) LinePlayURL(r *http.Request, u *store.User, kind string, id int64, ext string) (string, bool) {
	if h.links == nil {
		return "", false
	}
	var pk secure.PlayKind
	switch kind {
	case "live":
		pk = secure.PlayLive
	case "vod":
		pk = secure.PlayMovie
	case "series":
		pk = secure.PlaySeries
	default:
		return "", false
	}
	if !h.lineHas(r.Context(), u, kind, id) {
		return "", false
	}
	if kind != "live" {
		if ext != "m3u8" {
			ext = "ts"
		}
	} else if ext = appExt(u, ext); ext == "" {
		h.auth.Refused(r.Context(), u, auth.ErrFormat, httpx.ClientIP(r))
		return "", false
	}
	return panelBase(r) + "/play/" + h.links.Seal(secure.PlayToken{Kind: pk, LineID: u.ID, ID: id,
		PassFP: secure.PasswordFingerprint(u.PasswordHash)}) + "/" + ext, true
}

// lineHas: the line may play kind/id as sendStream would resolve it – its
// own channel or VOD stream, a VOD stream moved into the library (#516), a
// title or channel under its XUI id; a library id above the offsets is
// checked when the link is opened (libraryRedirect).
func (h *Handler) lineHas(ctx context.Context, u *store.User, kind string, id int64) bool {
	switch {
	case kind == "series" && id > episodeOffset, kind == "vod" && id > movieOffset && id < episodeOffset:
		return true
	case kind == "series":
		eps, err := h.st.XUIMappedAll(ctx, store.XUIKindEpisode, id)
		for _, ep := range eps {
			if err == nil && h.libraryAccess(ctx, u, 0, ep) {
				return true
			}
		}
		return false
	}
	if s, err := h.st.StreamForUser(ctx, u.ID, id); err == nil && s.StreamType == kind {
		return true
	}
	switch kind {
	case "vod":
		if _, _, ok := h.movedStream(ctx, u, id); ok {
			return true
		}
		items, err := h.st.XUIMappedAll(ctx, store.XUIKindMovie, id)
		for _, it := range items {
			if err == nil && h.libraryAccess(ctx, u, it, 0) {
				return true
			}
		}
	case "live":
		return h.xuiChannel(ctx, u, id) != nil
	}
	return false
}

// LineLiveStreams are the live channels a line can see.
func (h *Handler) LineLiveStreams(ctx context.Context, userID int64) ([]store.Stream, error) {
	return h.st.StreamsForUser(ctx, userID, "live")
}

// LiveChannels are the panel's enabled live channels (a module computes
// every line's now/next once over them).
func (h *Handler) LiveChannels(ctx context.Context) ([]store.Stream, error) {
	all, err := h.st.ListStreams(ctx)
	if err != nil {
		return nil, err
	}
	out := all[:0]
	for _, s := range all {
		if s.Enabled && s.StreamType == "live" {
			out = append(out, s)
		}
	}
	return out, nil
}

// GuideProgrammes are the guide's listings of guide keys (Stream.EPGKey)
// between from and to (24/7 channels' schedules included); perChannel 0 = all.
func (h *Handler) GuideProgrammes(ctx context.Context, keys []string, from, to time.Time, perChannel int) ([]store.EPGProgramme, error) {
	if h.play == nil {
		return nil, nil
	}
	return h.play.Programmes(ctx, keys, from, to, perChannel)
}

// ArchiveSince is the moment from which a channel's catch-up archive can be
// watched; now when the channel has none (or may not be recorded).
func (h *Handler) ArchiveSince(s *store.Stream, now time.Time) time.Time {
	if _, days := archiveFlags(*s); days == 0 {
		return now
	}
	return h.archiveSince(s, now)
}

// CatchupURL is a sealed link to a range of a channel's archive,
// /play/<token>/ts (MPEG-TS: the stream engine's recording server serves
// that; format is reserved); "" when the panel seals no links. The range is
// checked against the archive again when the link is opened.
func (h *Handler) CatchupURL(r *http.Request, u *store.User, s *store.Stream, start time.Time, minutes int, format string) string {
	if h.links == nil || minutes <= 0 {
		return ""
	}
	return panelBase(r) + "/play/" + h.links.Seal(secure.PlayToken{Kind: secure.PlayCatchup, LineID: u.ID, ID: s.ID,
		PassFP: secure.PasswordFingerprint(u.PasswordHash), Start: start.Unix(), Minutes: min(minutes, maxShiftMinutes)}) + "/ts"
}

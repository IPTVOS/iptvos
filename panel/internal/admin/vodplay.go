package admin

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/provider"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/streamlink"
)

// Watching library titles in the panel:
//
//	GET /api/admin/vod/items/{id}/preview?episode_id=&file_id=   {url, hls, server}
//	GET /api/admin/vod/items/{id}/play?episode_id=&file_id=      the source, passed on by the panel
//
// A title plays as for a viewer: from its stream server (its own file, or
// one of the servers its URL is assigned to), else through the panel, which
// asks the provider as for a viewer and hands the bytes on with Range – same
// origin as the panel page. file_id: this source instead of the one a
// viewer gets. hls is the title as HLS ("": only the file).

// titleSource finds the source to play: file 0 = the one a viewer gets.
func (h *Handler) titleSource(r *http.Request) (item, episode int64, f *store.PlayFile, first bool, err error) {
	item, ok := pathID(r)
	if !ok || h.vod == nil {
		return 0, 0, nil, false, store.ErrNotFound
	}
	episode, _ = strconv.ParseInt(r.URL.Query().Get("episode_id"), 10, 64)
	file, _ := strconv.ParseInt(r.URL.Query().Get("file_id"), 10, 64)
	of := item
	if episode > 0 { // the episode's file, not the series' best one
		of = 0
	}
	if f, err = h.st.PlayingFile(r.Context(), of, episode); err != nil {
		return
	}
	first = file <= 0 || file == f.FileID
	if !first {
		f, err = h.st.TitleFile(r.Context(), item, file)
	}
	if err == nil && f.ItemID != item {
		err = store.ErrNotFound
	}
	return
}

func (h *Handler) previewItem(w http.ResponseWriter, r *http.Request) {
	item, _, f, first, err := h.titleSource(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	own := strings.HasPrefix(f.SourceURL, "engine://")
	out := map[string]any{"url": "", "hls": "", "server": false}
	if !own {
		if _, err := h.prov.TitleSource(r.Context(), f.SourceURL, f.SourceRequest, f.ProviderID); err != nil {
			h.sourceFail(w, r, err)
			return
		}
	}
	if h.engine2 != nil && first {
		ep := f.EpisodeID
		it := item
		if ep > 0 {
			it = 0
		}
		play := func(hls bool) (string, bool, error) {
			dest, _, found, err := h.engine2.VODPlayURL(streamlink.PreviewContext(r.Context()), streamlink.PreviewLine, 0, httpx.ClientIP(r), it, ep, hls)
			return dest, found, err
		}
		dest, found, err := play(false)
		if found && err == nil {
			out["url"], out["server"] = dest, true
			if own && f.HLS {
				if dest, _, err := play(true); err == nil {
					out["hls"] = dest
				}
			} else if !own && f.Container == "m3u8" {
				out["hls"] = dest
			}
			httpx.JSON(w, http.StatusOK, out)
			return
		}
		if !own && errors.Is(err, streamlink.ErrProviderFull) {
			h.sourceFail(w, r, err)
			return
		}
	}
	if own { // its server cannot play it now
		w.Header().Set("Retry-After", "10")
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
		return
	}
	link := "/api/admin/vod/items/" + strconv.FormatInt(item, 10) + "/play?file_id=" + strconv.FormatInt(f.FileID, 10)
	if f.EpisodeID > 0 {
		link += "&episode_id=" + strconv.FormatInt(f.EpisodeID, 10)
	}
	out["url"] = link
	if f.Container == "m3u8" {
		out["hls"] = link
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) playItem(w http.ResponseWriter, r *http.Request) {
	_, episode, f, _, err := h.titleSource(r)
	if err == nil && strings.HasPrefix(f.SourceURL, "engine://") {
		f, err = h.st.BestFile(r.Context(), f.ItemID, episode) // a file on a stream server plays there: its URL, if it has one
		if err == nil && strings.HasPrefix(f.SourceURL, "engine://") {
			err = store.ErrNotFound
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	id := strconv.FormatInt(f.FileID, 10)
	h.relaySource(w, r, "f"+id, f.SourceURL, f.SourceRequest, f.ProviderID, "play?file_id="+id+"&episode_id="+strconv.FormatInt(f.EpisodeID, 10)+"&")
}

// titleSlots is the providers' connection limit for titles the panel passes
// on (streamlink.Engine).
type titleSlots interface {
	PanelTitle(ctx context.Context, line int64, ip, session string, title uint64, provider int64, src *vodremote.Source) (release func(), err error)
}

// relaySource passes a source on to the team's browser (vodremote.Relay, as
// for the viewers). link is the address the parts of an HLS title are asked
// at, up to their u=.
func (h *Handler) relaySource(w http.ResponseWriter, r *http.Request, id, rawURL string, req store.SourceRequest, prov int64, link string) {
	src, err := h.prov.TitleSource(r.Context(), rawURL, req, prov)
	if err != nil {
		h.sourceFail(w, r, err)
		return
	}
	if ts, ok := h.engine2.(titleSlots); ok && prov != 0 { // a connection of the provider, as a viewer takes one
		release, err := ts.PanelTitle(r.Context(), streamlink.PreviewLine, httpx.ClientIP(r), "panel-"+httpx.ClientIP(r)+"-"+id, 0, prov, &src)
		if err != nil {
			h.sourceFail(w, r, err)
			return
		}
		defer release()
	}
	err = h.relay.Serve(w, r, vodremote.Request{Source: src, ID: id, Sealed: r.URL.Query().Get("u"),
		Link: func(sealed, _ string) string { return link + "u=" + url.QueryEscape(sealed) }})
	if err != nil {
		h.log.Warn("log.request_failed", "method", r.Method, "path", "/api/admin/vod/play", "error", err.Error())
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "source unavailable", http.StatusBadGateway)
	}
}

func (h *Handler) sourceFail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, provider.ErrDisabled) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.title_provider_off")
		return
	}
	if errors.Is(err, streamlink.ErrProviderFull) {
		w.Header().Set("Retry-After", "10")
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.provider_connections_full")
		return
	}
	h.fail(w, r, err)
}

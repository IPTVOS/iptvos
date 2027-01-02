package admin

import (
	"errors"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Channel preview and live data for staff.
//
//	POST /api/admin/streams/{id}/preview   short-lived HLS URL on a stream server to watch a channel in the panel
//	GET  /api/admin/streams/{id}/live      live state: tracks, bitrate, resolution, viewers, the source's streams
//	GET  /api/admin/streams/pictures       which channels have a live picture, and how old it is
//	GET  /api/admin/streams/{id}/picture   the newest live picture of a channel (JPEG)

const previewTTL = 2 * time.Hour

func (h *Handler) registerPreview(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/streams/{id}/preview", h.protect(h.previewStream))
	mux.HandleFunc("GET /api/admin/streams/{id}/preview-file/{token}/{file}", h.protect(h.previewFile))
	mux.HandleFunc("GET /api/admin/streams/{id}/live", h.protect(h.streamLive))
	mux.HandleFunc("GET /api/admin/streams/pictures", h.protect(h.livePictures))
	mux.HandleFunc("GET /api/admin/streams/{id}/picture", h.protect(h.livePicture))
}

func (h *Handler) previewStream(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var adminID int64
	if p := adminauth.PrincipalFrom(r.Context()); p != nil && p.Admin != nil {
		adminID = p.Admin.ID
	}
	if h.previews == nil {
		h.fail(w, r, errors.New("previews need SECRET_KEY"))
		return
	}
	if s.StreamType == "vod" {
		tok := h.previews.Issue(s.Slug, adminID, previewTTL)
		// A VOD stream: the file itself, relayed by the panel (the source is mostly plain
		// HTTP, which the HTTPS page could not load) – the browser seeks with ranges.
		src := s.SourceURL
		if i := strings.IndexAny(src, "?#"); i >= 0 {
			src = src[:i]
		}
		name := path.Base(src)
		if name == "" || name == "." || name == "/" || len(name) > 120 {
			name = "video"
		}
		httpx.JSON(w, http.StatusOK, map[string]any{
			"url":        "/api/admin/streams/" + strconv.FormatInt(id, 10) + "/preview-file/" + url.PathEscape(tok) + "/" + url.PathEscape(name),
			"kind":       "file",
			"expires_in": int(previewTTL.Seconds()),
		})
		return
	}
	// a live channel: its HLS on one of its stream servers, as a viewer
	// would get it (the token is for this browser's address)
	if h.engine2 == nil {
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
		return
	}
	if s.StoppedAt != nil {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.channel_stopped")
		return
	}
	u, err := h.engine2.PreviewURL(r.Context(), httpx.ClientIP(r), s.ID)
	if err != nil {
		w.Header().Set("Retry-After", "10")
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.stream_server_unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"url":        u,
		"expires_in": int(previewTTL.Seconds()),
	})
}

// previewFile serves GET /api/admin/streams/{id}/preview-file/{token}/{file}: a VOD
// stream's source file for the team's browser, asked for as for a viewer and
// with the Range the player asks for.
func (h *Handler) previewFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || h.previews == nil {
		http.NotFound(w, r)
		return
	}
	s, err := h.st.StreamByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if slug, ok := h.previews.Resolve(r.PathValue("token")); !ok || slug != s.Slug || s.StreamType != "vod" {
		http.NotFound(w, r)
		return
	}
	req, err := h.st.SourceRequestOf(r.Context(), s)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var prov int64
	if s.ProviderID != nil {
		prov = *s.ProviderID
	}
	h.relaySource(w, r, "s"+strconv.FormatInt(id, 10), s.SourceURL, req, prov, "?")
}

func (h *Handler) streamLive(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	if _, err := h.st.StreamByID(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	out := struct {
		liveInfo
		LastError string `json:"last_error,omitempty"` // why its source last failed: the preview says it when it cannot play
		// Streams: the agent's probe of the channel's output (Channel › Streams).
		Streams any `json:"streams"`
	}{liveInfo: liveInfo{Audio: []string{}, Tracks: []string{}}, Streams: []trackReport{}}
	if h.engine2 != nil { // from the stream servers' reports (#82)
		c := h.engine2.LiveChannels()[id]
		out.liveInfo, out.Streams = engineLiveInfo(c), engineTracks(c)
	}
	if hl, err := h.st.StreamHealthOf(r.Context(), id); err == nil && hl != nil {
		out.LastError = hl.LastError
	}
	httpx.JSON(w, http.StatusOK, out)
}

// livePictures serves GET /api/admin/streams/pictures. v changes with the
// picture; age is counted here, so the browser's clock does not matter.
func (h *Handler) livePictures(w http.ResponseWriter, _ *http.Request) {
	type pic struct {
		V   int64 `json:"v"`
		Age int64 `json:"age"` // seconds
	}
	out := struct {
		On       bool          `json:"on"`
		Pictures map[int64]pic `json:"pictures"`
	}{Pictures: map[int64]pic{}}
	if h.engine2 != nil {
		on, at := h.engine2.LivePictures()
		out.On = on
		for id, t := range at {
			out.Pictures[id] = pic{V: t.UnixMilli(), Age: max(0, int64(time.Since(t)/time.Second))}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, out)
}

// livePicture serves GET /api/admin/streams/{id}/picture: 404 when the channel
// has none. Its time is in Last-Modified.
func (h *Handler) livePicture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := pathID(r)
	if !ok || h.engine2 == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	b, at, ok := h.engine2.LivePicture(id)
	if !ok {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", "inline")
	w.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	_, _ = w.Write(b)
}

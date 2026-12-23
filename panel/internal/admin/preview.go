package admin

import (
	"errors"
	"io"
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

const previewTTL = 2 * time.Hour

func (h *Handler) registerPreview(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/streams/{id}/preview", h.protect(h.previewStream))
	mux.HandleFunc("GET /api/admin/streams/{id}/preview-file/{token}/{file}", h.protect(h.previewFile))
	mux.HandleFunc("GET /api/admin/streams/{id}/live", h.protect(h.streamLive))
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

// previewFileClient fetches whole films: no overall timeout, only one for the headers.
var previewFileClient = &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 30 * time.Second, Proxy: http.ProxyFromEnvironment}}

// previewFile serves GET /api/admin/streams/{id}/preview-file/{token}/{file}: a VOD
// stream's source file for the team's browser, with the Range the player asks for.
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
	up, err := http.NewRequestWithContext(r.Context(), http.MethodGet, s.SourceURL, nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	up.Header.Set("User-Agent", "IPTVOS-panel-preview")
	if rg := r.Header.Get("Range"); rg != "" {
		up.Header.Set("Range", rg)
	}
	resp, err := previewFileClient.Do(up)
	if err != nil {
		httpx.Text(w, r, h.b, http.StatusBadGateway, "error.internal")
		return
	}
	defer resp.Body.Close()
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "video/mp4")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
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

package admin

import (
	"errors"
	"io"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/statusclip"
)

// Status clips (Settings › Streaming): the videos a player gets instead of an
// error – expired, blocked, too many devices, not allowed here, channel offline.
//
//	GET    /api/admin/status-clips                 situations with on/off and own clip
//	PUT    /api/admin/status-clips/{kind}          {enabled}
//	POST   /api/admin/status-clips/{kind}          own clip (MPEG-TS, body or multipart "file")
//	DELETE /api/admin/status-clips/{kind}          back to the standard clip
//	GET    /api/admin/status-clips/{kind}/clip     the clip (preview)

// SetStatusClips enables the status clip settings.
func (h *Handler) SetStatusClips(c *statusclip.Service) { h.clips = c }

func (h *Handler) registerStatusClips(mux *http.ServeMux) {
	staff := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/status-clips", staff(h.listStatusClips))
	mux.HandleFunc("PUT /api/admin/status-clips/{kind}", admin(h.setStatusClip))
	mux.HandleFunc("POST /api/admin/status-clips/{kind}", admin(h.uploadStatusClip))
	mux.HandleFunc("DELETE /api/admin/status-clips/{kind}", admin(h.resetStatusClip))
	mux.HandleFunc("GET /api/admin/status-clips/{kind}/clip", staff(h.statusClipFile))
}

func (h *Handler) listStatusClips(w http.ResponseWriter, r *http.Request) {
	if h.clips == nil {
		httpx.JSON(w, http.StatusOK, []statusclip.Info{})
		return
	}
	list, err := h.clips.List(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) clipError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, statusclip.ErrKind):
		http.NotFound(w, r)
	case errors.Is(err, statusclip.ErrNotTS), errors.Is(err, statusclip.ErrTooLarge):
		h.badRequest(w, r, err.Error())
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) setStatusClip(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if h.clips == nil {
		http.NotFound(w, r)
		return
	}
	if err := h.clips.SetEnabled(r.Context(), statusclip.Kind(r.PathValue("kind")), in.Enabled); err != nil {
		h.clipError(w, r, err)
		return
	}
	h.listStatusClips(w, r)
}

func (h *Handler) uploadStatusClip(w http.ResponseWriter, r *http.Request) {
	if h.clips == nil {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	var src io.Reader = r.Body
	if f, _, err := r.FormFile("file"); err == nil {
		defer f.Close()
		src = f
	}
	data, err := io.ReadAll(src)
	if err != nil {
		h.badRequest(w, r, statusclip.ErrTooLarge.Error())
		return
	}
	if err := h.clips.Upload(statusclip.Kind(r.PathValue("kind")), data); err != nil {
		h.clipError(w, r, err)
		return
	}
	h.listStatusClips(w, r)
}

func (h *Handler) resetStatusClip(w http.ResponseWriter, r *http.Request) {
	if h.clips == nil {
		http.NotFound(w, r)
		return
	}
	if err := h.clips.Reset(statusclip.Kind(r.PathValue("kind"))); err != nil {
		h.clipError(w, r, err)
		return
	}
	h.listStatusClips(w, r)
}

func (h *Handler) statusClipFile(w http.ResponseWriter, r *http.Request) {
	if h.clips == nil {
		http.NotFound(w, r)
		return
	}
	data, err := h.clips.Clip(statusclip.Kind(r.PathValue("kind")))
	if err != nil {
		h.clipError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}

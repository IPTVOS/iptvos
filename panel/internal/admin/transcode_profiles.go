package admin

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg" // uploads may be JPEG
	"image/png"
	"io"
	"net/http"
	"time"

	"golang.org/x/image/draw"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/logos"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The operator's own transcoding profiles (Channels › Transcoding):
//
//	GET    /api/admin/transcode-profiles
//	POST   /api/admin/transcode-profiles                {name, spec, copy_logo_of?}
//	PUT    /api/admin/transcode-profiles/{id}           {name, spec, updated_at?} (updated_at: as read; changed since: 409)
//	DELETE /api/admin/transcode-profiles/{id}[?replace=<key>]  (replace: what its channels get; "" none)
//	GET    /api/admin/transcode-profiles/{id}/channels  the channels that use it
//	GET    /api/admin/transcode-profiles/{id}/logo      the PNG
//	PUT    /api/admin/transcode-profiles/{id}/logo      a PNG or JPEG (the body)
//	DELETE /api/admin/transcode-profiles/{id}/logo
//
// A change reaches the stream servers at once; the running channels of the
// profile read their sources again there, one after another.
func (h *Handler) registerTranscodeProfiles(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/transcode-profiles", h.protect(h.listTranscodeProfiles))
	mux.HandleFunc("POST /api/admin/transcode-profiles", h.protect(h.saveTranscodeProfile))
	mux.HandleFunc("PUT /api/admin/transcode-profiles/{id}", h.protect(h.saveTranscodeProfile))
	mux.HandleFunc("DELETE /api/admin/transcode-profiles/{id}", h.protect(h.deleteTranscodeProfile))
	mux.HandleFunc("GET /api/admin/transcode-profiles/{id}/channels", h.protect(h.transcodeProfileChannels))
	mux.HandleFunc("GET /api/admin/transcode-profiles/{id}/logo", h.protect(h.transcodeLogo))
	mux.HandleFunc("PUT /api/admin/transcode-profiles/{id}/logo", h.protect(h.setTranscodeLogo))
	mux.HandleFunc("DELETE /api/admin/transcode-profiles/{id}/logo", h.protect(h.setTranscodeLogo))
}

func (h *Handler) listTranscodeProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.TranscodeProfiles(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	builtin, err := h.st.BuiltinTranscodeUse(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// builtin: how many channels use each built-in profile
	httpx.JSON(w, http.StatusOK, map[string]any{"profiles": list, "builtin": builtin})
}

func (h *Handler) failProfile(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, store.ErrProfileName):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.profile_name_taken")
	case errors.Is(err, store.ErrProfileInUse):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.profile_in_use")
	case errors.Is(err, store.ErrChangedMeanwhile):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.profile_changed")
	default:
		h.fail(w, r, err)
	}
}

func (h *Handler) saveTranscodeProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       string              `json:"name"`
		Spec       store.TranscodeSpec `json:"spec"`
		CopyLogoOf int64               `json:"copy_logo_of"`
		UpdatedAt  *time.Time          `json:"updated_at"`
	}
	in.Spec = store.DefaultTranscodeSpec()
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	name, ok := store.CleanProfileName(in.Name)
	if !ok {
		h.badRequest(w, r, "name is required (up to 60 characters, no control characters)")
		return
	}
	if err := in.Spec.Clean(); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	var p store.TranscodeProfile
	var err error
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
		p, err = h.st.CreateTranscodeProfile(r.Context(), name, in.Spec, in.CopyLogoOf)
	} else {
		id, ok := pathID(r)
		if !ok {
			h.badRequest(w, r, "invalid id")
			return
		}
		p, err = h.st.UpdateTranscodeProfile(r.Context(), id, name, in.Spec, in.UpdatedAt)
	}
	if err != nil {
		h.failProfile(w, r, err)
		return
	}
	if p.Channels > 0 {
		h.refreshChannels(r.Context())
	}
	httpx.JSON(w, status, p)
}

func (h *Handler) deleteTranscodeProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var replace *string
	if q := r.URL.Query(); q.Has("replace") {
		v := q.Get("replace")
		replace = &v
	}
	moved, err := h.st.DeleteTranscodeProfile(r.Context(), id, replace)
	if err != nil {
		h.failProfile(w, r, err)
		return
	}
	if moved > 0 {
		h.refreshChannels(r.Context())
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": moved})
}

// profileChannelsShown is how many channels of a profile the page lists.
const profileChannelsShown = 200

func (h *Handler) transcodeProfileChannels(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	p, err := h.st.TranscodeProfile(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.st.TranscodeProfileChannels(r.Context(), p.Key, profileChannelsShown)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"channels": list, "total": p.Channels})
}

func (h *Handler) transcodeLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	b, err := h.st.TranscodeLogo(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(b)
}

// transcodeLogoSide is the longer side of a stored logo: more than a logo
// needs on a 4K picture at a sensible size.
const transcodeLogoSide = 512

// transcodeLogoBytes is the largest logo a stream server takes
// (ffsrc.MaxLogoBytes).
const transcodeLogoBytes = 1 << 20

// cleanTranscodeLogo checks an upload by the rules of the channel logos (a
// PNG or JPEG, 16 to 4000 pixels a side, at most 4 MB) and writes it anew as
// a PNG of at most 512 pixels: nothing else the file carries reaches a
// stream server's FFmpeg.
func cleanTranscodeLogo(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > logos.MaxUpload || (format != "png" && format != "jpeg") ||
		min(cfg.Width, cfg.Height) < 16 || max(cfg.Width, cfg.Height) > 4000 {
		return nil, logos.ErrImage
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, logos.ErrImage
	}
	// smaller until it fits what a stream server takes (a picture of noise
	// does not compress)
	for side := transcodeLogoSide; ; side /= 2 {
		w, ht := cfg.Width, cfg.Height
		if long := max(w, ht); long > side {
			w, ht = max(1, w*side/long), max(1, ht*side/long)
		}
		out := image.NewNRGBA(image.Rect(0, 0, w, ht))
		draw.CatmullRom.Scale(out, out.Bounds(), img, img.Bounds(), draw.Src, nil)
		var buf bytes.Buffer
		if err := png.Encode(&buf, out); err != nil {
			return nil, err
		}
		if buf.Len() <= transcodeLogoBytes || side <= 64 {
			return buf.Bytes(), nil
		}
	}
}

func (h *Handler) setTranscodeLogo(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	var logo []byte
	if r.Method == http.MethodPut {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, logos.MaxUpload))
		if err == nil {
			logo, err = cleanTranscodeLogo(data)
		}
		if err != nil {
			h.badRequest(w, r, logos.ErrImage.Error())
			return
		}
	}
	if err := h.st.SetTranscodeLogo(r.Context(), id, logo); err != nil {
		h.fail(w, r, err)
		return
	}
	if p, err := h.st.TranscodeProfile(r.Context(), id); err == nil && p.Channels > 0 {
		h.refreshChannels(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

// transcodeKnown refuses a transcode option that names no profile: true when
// the request was answered.
func (h *Handler) transcodeKnown(w http.ResponseWriter, r *http.Request, keys ...string) bool {
	for _, key := range keys {
		known, err := h.st.TranscodeKnown(r.Context(), key)
		if err != nil {
			h.fail(w, r, err)
			return true
		}
		if !known {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.profile_unknown")
			return true
		}
	}
	return false
}

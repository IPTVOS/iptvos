package xtream

import (
	"net/http"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// What the viewer chooses on the settings page of the panel's own portal,
// kept per box so that it is there again after a restart or a new firmware:
//
//	GET  /stb/api/settings   username, password=<session> → {settings: {…}, tz_offset: minutes east of UTC at the panel}
//	POST /stb/api/settings   the same and the keys below; every key is sent (one left out is reset)
//
// An empty value is "as the line or the box has it".
var boxSettingValues = map[string][]string{
	"lang":   {"en", "tr", "de", "fr", "es"},                                     // of the portal
	"audio":  {"en", "de", "tr", "fr", "es", "it", "nl", "pl", "pt", "ru", "ar"}, // preferred audio language
	"subs":   {"off", "en", "de", "tr", "fr", "es", "it", "nl", "pl", "pt", "ru", "ar"},
	"view":   {"large"},                             // channel list: larger rows
	"clock":  {"12"},                                // 12-hour clock
	"zone":   {"panel"},                             // times in the provider's time zone, not the box's
	"aspect": {"fit", "zoom", "optimal", "stretch"}, // picture on a box
}

func (h *Handler) stbSettings(w http.ResponseWriter, r *http.Request) {
	_, devID, r, ok := h.stbBox(w, r)
	if !ok {
		return
	}
	v, err := h.st.BoxSettings(r.Context(), devID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	if v == nil {
		v = map[string]string{}
	}
	_, offset := time.Now().In(h.loc()).Zone()
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": v, "tz_offset": offset / 60})
}

func (h *Handler) stbSaveSettings(w http.ResponseWriter, r *http.Request) {
	_, devID, r, ok := h.stbBox(w, r)
	if !ok {
		return
	}
	v := map[string]string{}
	for key, allowed := range boxSettingValues {
		val := r.PostForm.Get(key)
		if val == "" {
			continue
		}
		if !slices.Contains(allowed, val) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
			return
		}
		v[key] = val
	}
	if err := h.sink.SaveBoxSettings(r.Context(), devID, v); err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"settings": v})
}

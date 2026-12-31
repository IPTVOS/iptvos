package xtream

import (
	"math"
	"net/http"
	"regexp"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Watch progress for "continue watching" across devices:
//
//	GET  /api/line/progress                  {key: {pos, dur, at}}
//	POST /api/line/progress   key, pos, dur  (pos < 0 removes the entry)
var progressKeyRe = regexp.MustCompile(`^(movie|episode|series):[0-9]{1,15}$`)

func (h *Handler) lineProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	p, err := h.st.LineProgress(r.Context(), u.ID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

func (h *Handler) lineSaveProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	key := r.Form.Get("key")
	pos, err1 := strconv.ParseFloat(r.Form.Get("pos"), 64)
	dur, _ := strconv.ParseFloat(r.Form.Get("dur"), 64)
	if math.IsNaN(dur) {
		dur = 0
	}
	if !progressKeyRe.MatchString(key) || err1 != nil || math.IsNaN(pos) || pos > 1e6 || dur > 1e6 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request")
		return
	}
	if pos < 0 {
		err1 = h.sink.DeleteProgress(r.Context(), u.ID, key)
	} else {
		err1 = h.sink.SaveProgress(r.Context(), u.ID, key, pos, dur)
	}
	if err1 != nil {
		h.authError(w, r, err1)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

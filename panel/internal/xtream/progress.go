package xtream

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Watch progress for "continue watching" across devices:
//
//	GET  /api/line/progress                  {key: {pos, dur, at, work?}}
//	POST /api/line/progress   key, pos, dur  (pos < 0 removes the entry)
//
// Keys are the player ids as before (movie:<stream id>, episode:<episode id>,
// series:<series id>). A title that is a version of a work
// (store/titleworks.go) also gets "work": "work:<id>" for a film or a series'
// marker, "work:<id>:<season>:<episode>" for an episode – the same for every
// version, so a player finds the position under whichever version it opens.
// Of the entries with one work key only the newest is answered: a film
// watched in two languages is one entry, with the newest position of either.
var progressKeyRe = regexp.MustCompile(`^(movie|episode|series):[0-9]{1,15}$`)

type progressEntry struct {
	store.Progress
	Work string `json:"work,omitempty"`
}

func (h *Handler) lineProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	rows, err := h.st.LineWorkProgress(ctx, u.ID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	out := make(map[string]progressEntry, len(rows))
	type kept struct {
		row     store.WorkProgress
		checked bool // the line may (still) see its title
	}
	byWork := map[string]*kept{}
	for _, p := range rows { // newest first
		e := progressEntry{Progress: p.Progress}
		if p.Work != 0 {
			e.Work = "work:" + strconv.FormatInt(p.Work, 10)
			if p.Kind == "episode" {
				e.Work += ":" + strconv.Itoa(p.Season) + ":" + strconv.Itoa(p.Number)
			}
			if k := byWork[e.Work]; k != nil {
				// an older position of another version. The newer one stands, unless its
				// title is no longer the line's to see and this one is.
				if !k.checked {
					k.checked = h.progressAccess(ctx, u, k.row)
					if !k.checked && h.progressAccess(ctx, u, p) {
						delete(out, k.row.Key)
						k.row, k.checked = p, true
						out[p.Key] = e
					}
				}
				continue
			}
			byWork[e.Work] = &kept{row: p}
		}
		out[p.Key] = e
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) progressAccess(ctx context.Context, u *store.User, p store.WorkProgress) bool {
	if p.Kind == "episode" {
		return h.libraryAccess(ctx, u, 0, p.Episode)
	}
	return h.libraryAccess(ctx, u, p.Item, 0)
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
		// the entry of a work stands for all its versions: its other positions go with it
		for _, k := range h.workProgressKeys(r.Context(), u.ID, key) {
			if err1 = h.sink.DeleteProgress(r.Context(), u.ID, k); err1 != nil {
				break
			}
		}
	} else {
		err1 = h.sink.SaveProgress(r.Context(), u.ID, key, pos, dur)
	}
	if err1 != nil {
		h.authError(w, r, err1)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// workProgressKeys: key and the line's other positions of the same film,
// series or episode in another version.
func (h *Handler) workProgressKeys(ctx context.Context, userID int64, key string) []string {
	keys := []string{key}
	rows, err := h.st.LineWorkProgress(ctx, userID)
	if err != nil {
		return keys
	}
	for _, of := range rows {
		if of.Key != key || of.Work == 0 {
			continue
		}
		for _, p := range rows {
			if p.Key != key && p.Work == of.Work && p.Kind == of.Kind && p.Season == of.Season && p.Number == of.Number {
				keys = append(keys, p.Key)
			}
		}
	}
	return keys
}

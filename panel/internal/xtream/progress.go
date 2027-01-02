package xtream

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Watch progress for "continue watching" across devices:
//
//	GET  /api/line/progress                  {key: {pos, dur, at, work_key?, latest?}}
//	POST /api/line/progress   key, pos, dur  (pos < 0 removes the entry)
//
// Keys are the player ids (movie:<stream id>, episode:<episode id>,
// series:<series id>).
//
// A line that lists every language of a film as its own entry gets exactly
// what it saved: every version has its own position, and removing a key
// removes that key.
//
// For a line whose lists name every work once (versions.go) a position is
// the film's: versions of one work (store/titleworks.go) share it. An entry
// of such a title also has
//
//	"work_key": "work:<id>"                      a film, or a series' marker
//	"work_key": "work:<id>:<season>:<episode>"   an episode
//	"latest":   "movie:<stream id>"              the key the position was saved under
//
// When the line has positions of several versions of one work it gets one
// entry for the work: the newest among the versions it may see, under the
// key it was saved with. Removing a key (pos < 0) removes the work's other
// positions with it.
//
// Switching a line from one way of listing to the other changes no stored
// position, only how they are read. The work key is worked out when it is
// read, not stored: it is right after titles were grouped, separated or a
// run was undone.
var progressKeyRe = regexp.MustCompile(`^(movie|episode|series):[0-9]{1,15}$`)

type progressEntry struct {
	store.Progress
	WorkKey string `json:"work_key,omitempty"`
	Latest  string `json:"latest,omitempty"`
}

func (h *Handler) lineProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	if !h.perWork(u) {
		p, err := h.st.LineProgress(ctx, u.ID)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, p)
		return
	}
	rows, err := h.st.LineWorkProgress(ctx, u.ID)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	out := make(map[string]progressEntry, len(rows))
	byWork := map[string][]int{} // work key → its rows, newest first
	for i, p := range rows {     // newest first
		e := progressEntry{Progress: p.Progress}
		if p.Work != 0 {
			e.WorkKey = "work:" + strconv.FormatInt(p.Work, 10)
			if p.Kind == "episode" {
				e.WorkKey += ":" + strconv.Itoa(p.Season) + ":" + strconv.Itoa(p.Number)
			}
			byWork[e.WorkKey] = append(byWork[e.WorkKey], i)
		}
		out[p.Key] = e
	}
	for key, list := range byWork {
		if len(list) < 2 {
			continue
		}
		// Positions behind the line's PIN stay under their own keys and are
		// nobody's "latest": a player shows a position with the entry it
		// finds it under, and that one may need no PIN.
		if u.AdultMode == "pin" || u.AgePin > 0 {
			list = slices.DeleteFunc(list, func(i int) bool {
				if !h.progressPIN(ctx, u, rows[i]) {
					return false
				}
				out[rows[i].Key] = progressEntry{Progress: rows[i].Progress}
				return true
			})
		}
		// the newest position of a version the line may (still) see
		latest := -1
		for _, i := range list {
			if h.progressAccess(ctx, u, rows[i]) {
				latest = i
				break
			}
		}
		if latest < 0 {
			continue
		}
		for _, i := range list {
			if i != latest {
				delete(out, rows[i].Key)
			}
		}
		out[rows[latest].Key] = progressEntry{Progress: rows[latest].Progress, WorkKey: key, Latest: rows[latest].Key}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// progressPIN: the position is of a title behind the line's PIN.
func (h *Handler) progressPIN(ctx context.Context, u *store.User, p store.WorkProgress) bool {
	item, episode := p.Item, int64(0)
	if p.Kind == "episode" {
		item, episode = 0, p.Episode
	}
	it, v, ok := h.lineTitle(ctx, u, item, episode)
	return ok && needsPIN(u, v, it)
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
	if pos < 0 && !h.perWork(u) {
		err1 = h.sink.DeleteProgress(r.Context(), u.ID, key)
	} else if pos < 0 {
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

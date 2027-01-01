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
//	GET  /api/line/progress                  {key: {pos, dur, at, work_key?, latest?}}
//	POST /api/line/progress   key, pos, dur  (pos < 0 removes the entry)
//
// Keys are the player ids as before (movie:<stream id>, episode:<episode id>,
// series:<series id>), and every key that was saved is answered. A title that
// is a version of a work (store/titleworks.go) also gets
//
//	"work_key": "work:<id>"                      a film, or a series' marker
//	"work_key": "work:<id>:<season>:<episode>"   an episode
//
// the same for every version. When a line has positions of several versions
// of one work, each of those entries holds the newest position among the
// versions the line may see (pos, dur, at), and "latest" names the key that
// position was saved under: whichever version a player opens, it offers the
// position the viewer stopped at, and a player that shows each work_key once
// under "latest" has "continue watching" without doubles.
//
// A line whose lists name every work once (versions.go) gets only the
// "latest" entry of such a work: its lists hold that version, and players
// that do not know work_key show the film once as well.
//
// The work key is worked out when it is read, not stored: it is right after
// titles were grouped, separated or a run was undone.
var progressKeyRe = regexp.MustCompile(`^(movie|episode|series):[0-9]{1,15}$`)

type progressEntry struct {
	store.Progress
	WorkKey string `json:"work_key,omitempty"`
	Latest  string `json:"latest,omitempty"`
}

func (h *Handler) lineProgress(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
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
	once := h.perWork(u)
	for key, list := range byWork {
		if len(list) < 2 {
			continue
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
			if once && i != latest {
				delete(out, rows[i].Key)
				continue
			}
			out[rows[i].Key] = progressEntry{Progress: rows[latest].Progress, WorkKey: key, Latest: rows[latest].Key}
		}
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

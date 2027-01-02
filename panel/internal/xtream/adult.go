package xtream

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/edge"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Adult lock of a line. In mode "pin" the web player keeps adult categories
// locked until the PIN is entered; apps use their own parental lock. The same
// PIN opens the titles the line's age lock holds (agelock.go). Mode
// "hide" is enforced in the store (adult channels are never listed or
// played), mode "allow" shows everything.

const (
	adultPinTries  = 5
	adultPinWindow = 15 * time.Minute
)

// pinAllowed counts one attempt; false once the line used up its tries.
func (h *Handler) pinAllowed(r *http.Request, w http.ResponseWriter, u *store.User) bool {
	n, err := h.c.Hit(r.Context(), "rl:pin:"+strconv.FormatInt(u.ID, 10), adultPinWindow)
	if err == nil && n > adultPinTries {
		w.Header().Set("Retry-After", strconv.Itoa(int(adultPinWindow.Seconds())))
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.adult_pin_locked")
		return false
	}
	return true
}

func pinMatches(u *store.User, pin string) bool {
	return u.AdultPinHash != "" && bcrypt.CompareHashAndPassword([]byte(u.AdultPinHash), []byte(pin)) == nil
}

// freshUser reloads the line from the database: the cached profile does not
// carry the PIN hash.
func (h *Handler) freshUser(w http.ResponseWriter, r *http.Request, u *store.User) (*store.User, bool) {
	fu, err := h.st.UserByID(r.Context(), u.ID)
	if err != nil {
		h.authError(w, r, err)
		return nil, false
	}
	return fu, true
}

func (h *Handler) lineAdultUnlock(w http.ResponseWriter, r *http.Request, u *store.User) {
	h.adultUnlock(w, r, u, r.Form.Get("pin"))
}

func (h *Handler) adultUnlock(w http.ResponseWriter, r *http.Request, u *store.User, pin string) {
	u, ok := h.freshUser(w, r, u)
	if !ok {
		return
	}
	if u.AdultMode != "pin" && u.AgePin == 0 {
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": true}) // nothing locked
		return
	}
	if u.AdultPinHash == "" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.adult_pin_unset")
		return
	}
	if !h.pinAllowed(r, w, u) {
		return
	}
	if !pinMatches(u, pin) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_pin_wrong")
		return
	}
	_ = h.c.KVDel(r.Context(), "rl:pin:"+strconv.FormatInt(u.ID, 10))
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}

// lineAdultPin sets or changes the PIN; changing needs the current one.
func (h *Handler) lineAdultPin(w http.ResponseWriter, r *http.Request, u *store.User) {
	u, ok := h.freshUser(w, r, u)
	if !ok {
		return
	}
	if u.AdultMode == "hide" && u.AgePin == 0 {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_hidden")
		return
	}
	// With the age lock on, the first PIN is not chosen in a player: whoever
	// opens a locked title first would choose it.
	if u.AgePin > 0 && u.AdultPinHash == "" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.adult_pin_unset")
		return
	}
	next := r.Form.Get("new_pin")
	if !auth.ValidAdultPin(next) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.adult_pin_format")
		return
	}
	if u.AdultPinHash != "" {
		if !h.pinAllowed(r, w, u) {
			return
		}
		if !pinMatches(u, r.Form.Get("pin")) {
			httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_pin_wrong")
			return
		}
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		h.authError(w, r, err)
		return
	}
	nu, err := h.sink.SetAdultPin(r.Context(), u.ID, hash)
	if errors.Is(err, edge.ErrUnavailable) {
		httpx.Error(w, r, h.b, http.StatusServiceUnavailable, "error.panel_unreachable")
		return
	}
	if err != nil {
		h.authError(w, r, err)
		return
	}
	_ = h.c.DropUser(r.Context(), nu)
	_ = h.c.KVDel(r.Context(), "rl:pin:"+strconv.FormatInt(u.ID, 10))
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true})
}

func adultMode(u *store.User) string {
	if u.AdultMode == "" {
		return "allow"
	}
	return u.AdultMode
}

// CheckLinePin checks the PIN of a line that has one, for the customer area:
// it counts the attempt like the players' unlock and writes the answer when
// the PIN is wrong or the tries are used up. u is read from the database.
func (h *Handler) CheckLinePin(w http.ResponseWriter, r *http.Request, u *store.User, pin string) bool {
	if !h.pinAllowed(r, w, u) {
		return false
	}
	if !pinMatches(u, pin) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.adult_pin_wrong")
		return false
	}
	_ = h.c.KVDel(r.Context(), "rl:pin:"+strconv.FormatInt(u.ID, 10))
	return true
}

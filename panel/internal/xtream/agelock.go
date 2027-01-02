package xtream

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The age lock of a line (users.age_pin, migration 0340). A title rated at
// or above the line's age – with age_unrated also a title without a rating –
// is marked in the lists ("age_lock": "1"), and a player that knows the mark
// keeps the title out of sight until the line's PIN is entered (POST
// /api/line/adult/unlock, the PIN of the adult lock). That is a lock in the
// player, as the adult lock is: the line's login itself still plays the
// title.
//
// In doubt a title is held: an adult one counts as rated above every age, and
// a film that is a VOD stream and not in the library (holdsStream) has no
// rating.
//
// A player says that it asks with locks=1 in its request (the web player and
// the portal for set-top boxes do). Boxes and apps on the portal protocol
// get the title as "censored" and ask for the parental PIN of the box
// themselves. Every other player (a playlist, an app with the line's login)
// cannot ask: with age_leave_out the line's lists leave the titles out for
// those; without it they get them like any other title.

type asksPinKey struct{}

// withAsks notes that the player of this request asks for the PIN itself.
func withAsks(r *http.Request, asks bool) *http.Request {
	if !asks {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), asksPinKey{}, true))
}

// asksParam: the player said locks=1.
func asksParam(r *http.Request) bool {
	return r.URL.Query().Get("locks") == "1" || r.Form.Get("locks") == "1" // the form: where the handler has read it
}

func asksPin(ctx context.Context) bool {
	a, _ := ctx.Value(asksPinKey{}).(bool)
	return a
}

// ageLock is a line's age lock as its lists apply it.
type ageLock struct {
	from     int  // 0: off
	unrated  bool // titles without a rating are held too
	leaveOut bool // this player cannot ask: held titles are not listed
}

func lineAgeLock(ctx context.Context, u *store.User) ageLock {
	if u == nil || u.AgePin <= 0 {
		return ageLock{}
	}
	return ageLock{from: u.AgePin, unrated: u.AgeUnrated, leaveOut: u.AgeLeaveOut && !asksPin(ctx)}
}

// holds: the lock holds a title of this age (nil: not rated).
func (a ageLock) holds(age *int) bool {
	if a.from <= 0 {
		return false
	}
	if age == nil {
		return a.unrated
	}
	return *age >= a.from
}

// holdsStream: the lock holds this VOD stream: a film that stayed one is not
// in the library and has no rating.
func (a ageLock) holdsStream(s *store.Stream) bool {
	return s.StreamType == "vod" && (a.holds(nil) || a.from > 0 && s.IsAdult)
}

// listedStreams: the line's streams (typ live, vod, "" both) this player is
// shown, with the lock that marks the others. The list may be shared: it is
// not to be changed.
func (h *Handler) listedStreams(ctx context.Context, u *store.User, typ string) ([]store.Stream, ageLock, error) {
	lock := lineAgeLock(ctx, u)
	streams, err := h.st.StreamsForUser(ctx, u.ID, typ)
	if err != nil || !lock.leaveOut || typ == "live" {
		return streams, lock, err
	}
	held := 0
	for i := range streams {
		if lock.holdsStream(&streams[i]) {
			held++
		}
	}
	if held == 0 {
		return streams, lock, nil
	}
	out := make([]store.Stream, 0, len(streams)-held)
	for i := range streams {
		if !lock.holdsStream(&streams[i]) {
			out = append(out, streams[i])
		}
	}
	return out, lock, nil
}

// ageLocked: the line's player asks for the PIN before this title. An adult
// title counts as rated above every age, whatever its rating says.
func (v libraryView) ageLocked(it *store.VODItem) bool {
	return v.lc.age.holds(it.Age) || v.lc.age.from > 0 && v.adult(it)
}

// leftOut: the title is not in this player's lists (it cannot ask for the PIN).
func (v libraryView) leftOut(it *store.VODItem) bool { return v.lc.age.leaveOut && v.ageLocked(it) }

// ageStr is the age as the player API names it ("" = not rated).
func ageStr(it *store.VODItem) string {
	if it.Age == nil {
		return ""
	}
	return strconv.Itoa(*it.Age)
}

// mpaaStr is the title's rating when it is one of the United States ("PG-13"), else "".
func mpaaStr(it *store.VODItem) string {
	if t, ok := strings.CutSuffix(it.AgeText, " (US)"); ok {
		return t
	}
	return ""
}

// ageLockFlag is "1" for a title the player is to ask the PIN for.
func (v libraryView) ageLockFlag(it *store.VODItem) string { return adultFlag(v.ageLocked(it)) }

// ageFields adds to a list's entry what there is to say: the title's rating
// when it has one, and the mark when the lock holds it. A list of 150,000
// titles does not say "not rated, not locked" for each of them.
func (v libraryView) ageFields(e map[string]any, it *store.VODItem) {
	if it.Age != nil {
		e["age"], e["age_rating"] = ageStr(it), it.AgeText
	}
	if v.ageLocked(it) {
		e["age_lock"] = "1"
	}
}

// ageLabel is the age as boxes show it ("16+"; "" = not rated).
func ageLabel(it *store.VODItem) string {
	if it.Age == nil {
		return ""
	}
	return strconv.Itoa(*it.Age) + "+"
}

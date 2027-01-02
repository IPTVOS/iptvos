package xtream

import (
	"context"
	"errors"
	"hash/crc32"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Messages on the screen of a set-top box: what staff and resellers send to
// the line, the operator's broadcast and the line's expiry notice. Boxes ask
// for them again and again – the panel's own portal with its ping (stb.go),
// protocol clients with their events (stalkerEvents) – so what a line has to
// show is kept in Redis (boxStateKey): a box with nothing to show costs one
// read there and no database query.
//
// A message is handed out once: taking it from the database marks it, and two
// requests at the same time cannot take the same one.

const (
	boxStateTTL  = time.Hour
	boxOnScreen  = 10 * time.Minute // a client that names the message on its screen gets the next one after this at the latest
	boxStateNews = "?"              // something was sent: read the database
)

// boxStateKey holds whether messages wait for a line and which notices its box
// has shown: "0|b:…|x:…" ("1": messages wait).
func boxStateKey(userID int64) string { return "stb:msg:" + strconv.FormatInt(userID, 10) }

// boxShownKey: the line's box took a message a moment ago.
func boxShownKey(userID int64) string { return "stb:msgat:" + strconv.FormatInt(userID, 10) }

// BoxMessageSent makes the line's box look for messages at its next request.
func BoxMessageSent(ctx context.Context, c *cache.Cache, userID int64) error {
	return c.KVSet(ctx, boxStateKey(userID), boxStateNews, boxStateTTL)
}

// boxText is a message for the screen.
type boxText struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

type boxNotice struct{ key, text string }

// boxNotices are the texts the panel itself has for the line, under the same
// conditions as the message of IPTV apps (lineMessage).
func (h *Handler) boxNotices(r *http.Request, u *store.User) []boxNotice {
	var out []boxNotice
	if m := store.CleanBoxText(h.set.Get().BroadcastMessage); m != "" {
		out = append(out, boxNotice{store.BroadcastNotice(m), m})
	}
	if h.expiresSoon(u) {
		out = append(out, boxNotice{store.ExpiryNotice(*u.ExpDate), h.expiryNotice(i18n.LangFrom(r.Context()), u)})
	}
	return out
}

// boxState is what the line has to show. The database is read when Redis does
// not know it, or when something was sent since.
func (h *Handler) boxState(ctx context.Context, userID int64, notices []boxNotice) (waiting bool, shown []string, err error) {
	key := boxStateKey(userID)
	val, ok, err := h.c.KVGet(ctx, key)
	if err != nil {
		return false, nil, err
	}
	if !ok || val == boxStateNews {
		if ok { // before reading: a message sent meanwhile puts its mark back
			if err := h.c.KVDel(ctx, key); err != nil {
				return false, nil, err
			}
		}
		keys := make([]string, len(notices))
		for i, n := range notices {
			keys[i] = n.key
		}
		if waiting, shown, err = h.st.BoxWaiting(ctx, userID, keys); err != nil {
			_ = BoxMessageSent(ctx, h.c, userID)
			return false, nil, err
		}
		val = "0"
		if waiting {
			val = "1"
		}
		_, err = h.c.KVSetNX(ctx, key, strings.Join(append([]string{val}, shown...), "|"), boxStateTTL)
		return waiting, shown, err
	}
	p := strings.Split(val, "|")
	return p[0] == "1", p[1:], nil
}

// boxReads tells whether a message is still on the screen of a protocol
// client: it names the event it shows (event_active_id), and one that names
// none took a message less than boxOnScreen ago.
func (h *Handler) boxReads(r *http.Request, u *store.User) bool {
	if r.Form.Has("event_active_id") {
		active := r.Form.Get("event_active_id")
		return active != "" && active != "0"
	}
	_, shown, _ := h.c.KVGet(r.Context(), boxShownKey(u.ID))
	return shown
}

// nextBoxMessage hands out the next message for the line's box, nil when there
// is none.
func (h *Handler) nextBoxMessage(r *http.Request, u *store.User) *boxText {
	ctx := r.Context()
	failed := func(err error) *boxText {
		h.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		return nil
	}
	notices := h.boxNotices(r, u)
	waiting, shown, err := h.boxState(ctx, u.ID, notices)
	if err != nil {
		return failed(err)
	}
	notices = slices.DeleteFunc(notices, func(n boxNotice) bool { return slices.Contains(shown, n.key) })
	if !waiting && len(notices) == 0 {
		return nil
	}
	if active := r.Form.Get("event_active_id"); active != "" && active != "0" {
		if _, ok, _ := h.c.KVGet(ctx, boxShownKey(u.ID)); ok {
			return nil // the viewer still reads the one before
		}
	}
	take := func(t *boxText) *boxText {
		_ = h.c.KVDel(ctx, boxStateKey(u.ID))
		_ = h.c.KVSet(ctx, boxShownKey(u.ID), strconv.FormatInt(t.ID, 10), boxOnScreen)
		return t
	}
	if waiting {
		m, err := h.sink.TakeBoxMessage(ctx, u.ID)
		if err == nil {
			return take(&boxText{ID: m.ID, Text: m.Text})
		}
		if !errors.Is(err, store.ErrNotFound) {
			return failed(err)
		}
		_ = h.c.KVDel(ctx, boxStateKey(u.ID)) // it expired, or another request took it
	}
	for _, n := range notices {
		first, err := h.sink.TakeBoxNotice(ctx, u.ID, n.key)
		if err != nil {
			return failed(err)
		}
		if first {
			// an id of its own beside the messages' (a client tells them apart by it)
			return take(&boxText{ID: 1<<31 | int64(crc32.ChecksumIEEE([]byte(n.key))>>1), Text: n.text})
		}
		_ = h.c.KVDel(ctx, boxStateKey(u.ID)) // the state was older than the notice
	}
	return nil
}

var boxEntity = regexp.MustCompile(`(?i)&(#|lt|gt|amp|quot|apos)`)

// inertBoxText is a text that stays text wherever a client puts it: the
// characters that make HTML tags, attributes and entities are replaced by ones
// that look alike (not escaped: some clients show the text as it is).
func inertBoxText(s string) string {
	s = strings.NewReplacer("<", "‹", ">", "›", `"`, "”", "'", "’", "`", "’").Replace(s)
	return boxEntity.ReplaceAllString(s, "& $1")
}

// stalkerEvents answers the events a client asks for (type=watchdog, and
// type=stb&action=get_events). A message is the event "send_msg"; the fields
// are those boxes write to their own debug log, and stand in "data" as well as
// beside it. Every other action (a box reports that the viewer confirmed the
// message) gets the empty answer: the message was noted when it was handed out.
// A box with no message to show is handed the command that waits for it.
func (h *Handler) stalkerEvents(w http.ResponseWriter, r *http.Request, s *stalkerSession, action string) {
	none := map[string]any{"data": []any{}, "additional_services_on": "1", "msgs": 0}
	if s.u == nil || s.err != nil {
		stalkerJSON(w, none)
		return
	}
	if action != "get_events" {
		h.confirmBoxEvent(r, s) // a command it took (boxcommands.go)
		stalkerJSON(w, none)
		return
	}
	h.boxSeen(r.Context(), s.u.ID, "events")
	m := h.nextBoxMessage(r, s.u)
	if m == nil {
		if h.boxReads(r, s.u) {
			stalkerJSON(w, none)
			return
		}
		if c := h.nextBoxCommand(r, s.u, "events", true); c != nil {
			if ev := h.boxCommandEvent(r, s, c); ev != nil {
				stalkerJSON(w, ev)
				return
			}
		}
		stalkerJSON(w, none)
		return
	}
	event := func() map[string]any {
		return map[string]any{"msgs": 1, "id": m.ID, "event": "send_msg", "need_confirm": 1, "msg": inertBoxText(m.Text),
			"reboot_after_ok": 0, "auto_hide_timeout": 0, "additional_services_on": "1"}
	}
	out := event()
	out["data"] = event()
	stalkerJSON(w, out)
}

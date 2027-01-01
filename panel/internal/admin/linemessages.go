package admin

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/xtream"
)

// Messages on the screens of set-top boxes (xtream/boxmessages.go shows them).
// The scope is the lines' own: resellers reach their and their
// sub-resellers' lines.
//
//	GET  /api/admin/lines/{id}/messages          the last ones: {id, text, sent_by, created_at, expires_at, delivered_at, state}
//	POST /api/admin/lines/{id}/messages          {text, days}: plain text up to 500 characters; days (1–30, default 7):
//	                                             how long it waits for the box to come on
//	POST /api/admin/lines/bulk                   {ids, action: "message", text, days}; lines without a box: no_box

const (
	lineMessageDays     = 7 // how long a message waits unless the sender says
	lineMessageDaysMax  = 30
	lineMessagesPerHour = 60 // per sender; a mass message counts as one
)

const errNoBox = "error.line_no_box"

type lineMessageIn struct {
	Text string `json:"text"`
	Days int    `json:"days"`
}

// cleanMessage checks a message and makes it plain text; false = answered.
func (h *Handler) cleanMessage(w http.ResponseWriter, r *http.Request, in *lineMessageIn) bool {
	in.Text = store.CleanBoxText(in.Text)
	if n := utf8.RuneCountInString(in.Text); n == 0 || n > store.BoxMessageMax {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.line_message_length", "n", strconv.Itoa(store.BoxMessageMax))
		return false
	}
	if in.Days == 0 {
		in.Days = lineMessageDays
	}
	if in.Days < 1 || in.Days > lineMessageDaysMax {
		h.badRequest(w, r, "days: 1 to "+strconv.Itoa(lineMessageDaysMax))
		return false
	}
	return true
}

// messageRate counts a send of the caller; false = too many, answered.
func (h *Handler) messageRate(w http.ResponseWriter, r *http.Request) bool {
	n, left, err := h.c.HitLeft(r.Context(), "rl:linemsg:"+strconv.FormatInt(adminID(r), 10), time.Hour)
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	if n > lineMessagesPerHour {
		w.Header().Set("Retry-After", strconv.Itoa(int(left.Seconds())+1))
		httpx.Error(w, r, h.b, http.StatusTooManyRequests, "error.line_message_rate", "n", strconv.Itoa(lineMessagesPerHour))
		return false
	}
	return true
}

func (h *Handler) lineMessages(w http.ResponseWriter, r *http.Request) {
	u, scope, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	list, err := h.st.BoxMessages(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if scope != nil { // a reseller reads no names of accounts above
		for i, m := range list {
			if m.SenderID == nil || !slices.Contains(scope, *m.SenderID) {
				list[i].SentBy = ""
			}
		}
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) sendLineMessage(w http.ResponseWriter, r *http.Request) {
	var in lineMessageIn
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	u, _, ok := h.scopedLine(w, r)
	if !ok || !h.cleanMessage(w, r, &in) || !h.hasBox(w, r, u) || !h.messageRate(w, r) {
		return
	}
	h.queueMessage(w, r, u, in)
}

// hasBox: does the line have a set-top box? false = answered.
func (h *Handler) hasBox(w http.ResponseWriter, r *http.Request, u *store.User) bool {
	if u.Kind == "mag" {
		list, err := h.st.LineDevices(r.Context(), u.ID)
		if err != nil {
			h.fail(w, r, err)
			return false
		}
		if len(list) > 0 {
			return true
		}
	}
	httpx.Error(w, r, h.b, http.StatusConflict, errNoBox)
	return false
}

func (h *Handler) queueMessage(w http.ResponseWriter, r *http.Request, u *store.User, in lineMessageIn) {
	m, err := h.st.SendBoxMessage(r.Context(), u.ID, in.Text, principalID(r), time.Now().AddDate(0, 0, in.Days))
	if errors.Is(err, store.ErrBoxMessagesFull) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.line_messages_full", "n", strconv.Itoa(store.BoxMessagePending))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_ = xtream.BoxMessageSent(r.Context(), h.c, u.ID) // without it the box finds the message within an hour
	httpx.JSON(w, http.StatusCreated, m)
}

// bulkMessage sends one text to many lines; those without a box are counted.
func (h *Handler) bulkMessage(w http.ResponseWriter, r *http.Request, b *bulkIn) (bulkResult, bool) {
	in := lineMessageIn{Text: b.Text, Days: b.Days}
	if !h.cleanMessage(w, r, &in) {
		return bulkResult{}, false
	}
	// a background job comes here once per chunk: it counts as one message
	j, job := r.Context().Value(bulkJobKey{}).(*bulkJob)
	if first := !job || j.messageSent.CompareAndSwap(false, true); first && !h.messageRate(w, r) {
		return bulkResult{}, false
	}
	res := h.each(r, b.IDs, http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		if u, _, ok := h.scopedLine(w, r); ok && h.hasBox(w, r, u) {
			h.queueMessage(w, r, u, in)
		}
	}, nil)
	failed := res.Failed[:0]
	for _, f := range res.Failed {
		if f.code == errNoBox {
			res.NoBox++
		} else {
			failed = append(failed, f)
		}
	}
	res.Failed = failed
	return res, true
}

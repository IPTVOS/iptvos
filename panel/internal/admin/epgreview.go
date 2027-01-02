package admin

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// The review of the guide matcher (epg/match.go): what it is not sure of is
// listed with the reason, and a person accepts, refuses or chooses another
// guide channel. Decisions are remembered under the channel's name.

// decideMax: the channels one request decides.
const decideMax = 500

func pageOf(r *http.Request) (limit, offset int) {
	limit, _ = strconv.Atoi(r.URL.Query().Get("per_page"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	return limit, max(page-1, 0) * limit
}

func (h *Handler) epgSuggestions(w http.ResponseWriter, r *http.Request) {
	limit, offset := pageOf(r)
	list, total, err := h.st.EPGSuggestions(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// what is on there now: what a person compares the channel with
	ids := make([]string, len(list))
	for i, g := range list {
		ids[i] = g.ChannelID
	}
	on := map[string]string{}
	now := time.Now()
	if progs, err := h.play.Programmes(r.Context(), ids, now, now.Add(time.Minute), 1); err == nil {
		for _, p := range progs {
			on[p.ChannelID] = p.Title
		}
	}
	rows := make([]epg.Suggestion, len(list))
	for i, g := range list {
		rows[i] = epg.Suggestion{EPGSuggestion: g, Now: on[g.ChannelID]}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": total, "rows": rows})
}

// epgSuggest looks for suggestions again; nothing is linked.
func (h *Handler) epgSuggest(w http.ResponseWriter, r *http.Request) {
	res, err := h.epg.Suggest(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"unsure": res.Unsure})
}

func (h *Handler) epgDecide(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs       []int64 `json:"ids"`
		Verdict   string  `json:"verdict"`    // accept, refuse, choose
		ChannelID string  `json:"channel_id"` // choose: the guide channel instead
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ChannelID = strings.TrimSpace(in.ChannelID)
	switch {
	case len(in.IDs) == 0 || len(in.IDs) > decideMax:
		h.badRequest(w, r, "ids: 1 to "+strconv.Itoa(decideMax)+" channels")
		return
	case in.Verdict != "accept" && in.Verdict != "refuse" && in.Verdict != "choose":
		h.badRequest(w, r, "verdict must be accept, refuse or choose")
		return
	case (in.Verdict == "choose") != (in.ChannelID != "") || in.Verdict == "choose" && len(in.IDs) != 1:
		h.badRequest(w, r, "choose takes one channel and a channel_id")
		return
	}
	if in.ChannelID != "" {
		known, err := h.st.KnownEPGIDs(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if !known[in.ChannelID] {
			h.badRequest(w, r, "channel_id is not a channel of an enabled guide source")
			return
		}
	}
	n, err := h.epg.Decide(r.Context(), in.IDs, in.Verdict == "accept", in.ChannelID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"decided": n})
}

func (h *Handler) epgDecisions(w http.ResponseWriter, r *http.Request) {
	limit, offset := pageOf(r)
	list, total, err := h.st.ListEPGAliases(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), limit, offset)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"total": total, "rows": list})
}

// epgForget forgets remembered decisions: the channels keep their guide, and
// the matcher may propose again what was refused.
func (h *Handler) epgForget(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Items []struct {
			NameKey   string `json:"name_key"`
			ChannelID string `json:"channel_id"`
		} `json:"items"`
		All bool `json:"all"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.All == (len(in.Items) > 0) || len(in.Items) > decideMax {
		h.badRequest(w, r, "items (at most "+strconv.Itoa(decideMax)+") or all")
		return
	}
	keys, chans := make([]string, len(in.Items)), make([]string, len(in.Items))
	for i, it := range in.Items {
		keys[i], chans[i] = it.NameKey, it.ChannelID
	}
	n, err := h.st.ForgetEPGAliases(r.Context(), keys, chans)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]int{"forgotten": n})
}

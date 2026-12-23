package xtream

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// lineGuide serves the programme grid of the web player for many channels at
// once (one request per screen instead of one per channel):
//
//	GET /api/line/guide?ids=1,2,3&from=<unix>&to=<unix>
//
// At most 120 channels and 26 hours per request; channels the line may not
// watch are skipped.
const (
	guideMaxIDs  = 120
	guideMaxSpan = 26 * time.Hour
)

type guideProg struct {
	Start   int64  `json:"start"`
	Stop    int64  `json:"stop"`
	Title   string `json:"title"`
	Desc    string `json:"desc,omitempty"`
	Archive bool   `json:"archive,omitempty"` // watchable from the catch-up archive
}

func (h *Handler) lineGuide(w http.ResponseWriter, r *http.Request, u *store.User) {
	from := time.Unix(atoi64(r.Form.Get("from")), 0)
	to := time.Unix(atoi64(r.Form.Get("to")), 0)
	if !to.After(from) || to.Sub(from) > guideMaxSpan {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "from/to: at most 26 hours")
		return
	}
	streams, err := h.st.StreamsForUser(r.Context(), u.ID, "live")
	if err != nil {
		h.authError(w, r, err)
		return
	}
	byID := make(map[int64]*store.Stream, len(streams))
	for i := range streams {
		byID[streams[i].ID] = &streams[i]
	}
	wanted := map[string][]*store.Stream{} // EPG id -> channels using it
	var epgIDs []string
	for i, part := range strings.Split(r.Form.Get("ids"), ",") {
		if i >= guideMaxIDs {
			break
		}
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil {
			continue
		}
		if s := byID[id]; s != nil && s.EPGKey() != "" {
			if _, seen := wanted[s.EPGKey()]; !seen {
				epgIDs = append(epgIDs, s.EPGKey())
			}
			wanted[s.EPGKey()] = append(wanted[s.EPGKey()], s)
		}
	}
	out := map[string][]guideProg{}
	if len(epgIDs) > 0 {
		progs, err := h.play.Programmes(r.Context(), epgIDs, from, to, 0)
		if err != nil {
			h.authError(w, r, err)
			return
		}
		now := time.Now()
		for _, p := range progs {
			for _, s := range wanted[p.ChannelID] {
				gp := guideProg{Start: p.Start.Unix(), Stop: p.Stop.Unix(), Title: p.Title, Desc: p.Description}
				if s.ArchiveDays > 0 && p.Start.Before(now) {
					gp.Archive = p.Start.After(now.Add(-time.Duration(s.ArchiveDays) * 24 * time.Hour))
				}
				key := strconv.FormatInt(s.ID, 10)
				out[key] = append(out[key], gp)
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

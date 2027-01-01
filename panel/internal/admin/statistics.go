package admin

import (
	"net/http"
	"sort"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// GET /api/admin/statistics?range=24h|7d|30d|90d
//
// Series per server (bucketed), totals of the period, top channels and new
// lines / credits per day. 24h also carries the totals of the day before
// ("previous", null while it was not counted whole).

var statRanges = map[string]struct {
	span, bucket time.Duration
}{
	"24h": {24 * time.Hour, 5 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
	"30d": {30 * 24 * time.Hour, 6 * time.Hour},
	"90d": {90 * 24 * time.Hour, 24 * time.Hour},
}

type statServer struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Points []store.StatPoint `json:"points"`
}

func (h *Handler) statistics(w http.ResponseWriter, r *http.Request) {
	key := r.URL.Query().Get("range")
	rg, ok := statRanges[key]
	if !ok {
		key, rg = "24h", statRanges["24h"]
	}
	ctx := r.Context()
	end := time.Now()
	since := end.Add(-rg.span)
	series, names, err := h.st.StatSeries(ctx, since, rg.bucket)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	servers := make([]statServer, 0, len(series))
	for id, pts := range series {
		servers = append(servers, statServer{ID: id, Name: names[id], Points: pts})
	}
	sort.Slice(servers, func(i, j int) bool { // main first, then by name
		if (servers[i].ID == "main") != (servers[j].ID == "main") {
			return servers[i].ID == "main"
		}
		return servers[i].Name < servers[j].Name
	})
	totals, err := h.st.StatTotals(ctx, since, end.Add(time.Minute)) // a sample's time is rounded: the newest counts
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var previous *store.StatTotals
	if key == "24h" {
		if previous, err = h.st.StatDayBefore(ctx, since); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	tz := h.tz()
	now := time.Now().In(tz)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tz)
	days := int(rg.span / (24 * time.Hour))
	if days < 1 {
		days = 1
	}
	var top []store.TopChannel
	if key == "24h" {
		top, err = h.st.TopChannelsDay(ctx, now, dayStart, 15)
	} else {
		top, err = h.st.TopChannels(ctx, dayStart.AddDate(0, 0, -days+1), 15)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	bizDays := max(days, 7) // daily bars need a few days to be useful
	business, err := h.st.BusinessDays(ctx, dayStart.AddDate(0, 0, -bizDays+1), tz.String())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"range": key, "bucket_sec": int(rg.bucket.Seconds()), "since": since,
		"servers": servers, "totals": totals, "previous": previous, "top_channels": top, "days": business,
	})
}

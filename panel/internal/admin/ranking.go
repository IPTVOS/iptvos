package admin

import (
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// GET /api/admin/statistics/ranking?kind=live|playout|vod_stream|movie|series&days=7|30|90&order=top|bottom&by=plays|time&limit=
//
// The most (or least) watched channels and titles of a period with their
// daily values and distinct viewers. Channels show whether they run always-on,
// so popular ones can be switched there by hand. Movies and series rank by
// plays or (by=time) by watch time, with the peak of viewers at once.
func (h *Handler) statisticsRanking(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	kind := q.Get("kind")
	switch kind {
	case "live", "playout", "vod_stream", "movie", "series":
	default:
		kind = "live"
	}
	days := 7
	switch q.Get("days") {
	case "30":
		days = 30
	case "90":
		days = 90
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil || limit <= 0 || limit > 200 {
		limit = 50
	}
	asc := q.Get("order") == "bottom"
	now := time.Now().In(h.tz())
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	since := today.AddDate(0, 0, -days+1)
	ctx := r.Context()
	vod := kind == "movie" || kind == "series"
	var plain []store.RankRow
	if vod {
		plain, err = h.st.RankVOD(ctx, kind, since, asc, q.Get("by") == "time", limit)
	} else {
		plain, err = h.st.RankStreams(ctx, kind, since, asc, limit)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.st.DailyCounts(ctx, plain, vod, since, days); err != nil {
		h.fail(w, r, err)
		return
	}
	// Distinct viewers over the period (HyperLogLog per thing and day).
	dayKeys := make([]string, days)
	for i := range dayKeys {
		dayKeys[i] = since.AddDate(0, 0, i).Format("20060102")
	}
	things := make([]string, len(plain))
	for i, row := range plain {
		if vod {
			things[i] = "v:" + strconv.FormatInt(row.ID, 10)
		} else {
			things[i] = "s:" + row.Slug
		}
	}
	if uniq, err := h.c.UniqueViewers(ctx, things, dayKeys); err == nil {
		for i := range plain {
			plain[i].Unique = uniq[things[i]]
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"kind": kind, "days": days, "since": since.Format("2006-01-02"), "rows": plain})
}

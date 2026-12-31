package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// POST /api/admin/streams/replace-url
//
//	{find, replace, provider_id?, stream_type?, category_id?, backups, ignore_case, apply, restart}
//
// Replaces text in the source URLs of streams (a provider moved to another
// domain: domain.com -> newdomain.com). Without apply it only previews: how
// many sources change, with examples. restart restarts the changed streams
// that are running (others pick the new source up on their next start).
func (h *Handler) replaceSourceURLs(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Find       string `json:"find"`
		Replace    string `json:"replace"`
		ProviderID *int64 `json:"provider_id"` // 0 = own sources (no provider)
		StreamType string `json:"stream_type"`
		CategoryID int    `json:"category_id"`
		Backups    bool   `json:"backups"`
		IgnoreCase bool   `json:"ignore_case"`
		Apply      bool   `json:"apply"`
		Restart    bool   `json:"restart"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if strings.TrimSpace(in.Find) == "" || len(in.Find) > 1000 || len(in.Replace) > 1000 {
		h.badRequest(w, r, "find is required (max 1000 characters)")
		return
	}
	if in.StreamType != "" && in.StreamType != "live" && in.StreamType != "vod" {
		h.badRequest(w, r, "stream_type must be live or vod")
		return
	}
	res, err := h.st.ReplaceSourceURLs(r.Context(), in.Find, in.Replace, store.ReplaceFilter{
		ProviderID: in.ProviderID, StreamType: in.StreamType, CategoryID: in.CategoryID,
		WithBackups: in.Backups, CaseInsensit: in.IgnoreCase,
	}, in.Apply)
	if errors.Is(err, store.ErrInvalid) { // names the first stream it would leave without an address
		h.badRequest(w, r, err.Error())
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	restarted := 0
	if in.Apply {
		h.log.Info("log.sources_replaced", "find", in.Find, "replace", in.Replace,
			"streams", strconv.Itoa(res.Streams), "backups", strconv.Itoa(res.Backups))
		if in.Restart && len(res.Slugs) > 0 {
			h.refreshChannels(r.Context()) // the servers read the new addresses, not the old list again
			for _, slug := range res.Slugs {
				if ok, err := h.restartPath(r.Context(), "live/"+slug); err == nil && ok {
					restarted++
				}
			}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"streams": res.Streams, "backups": res.Backups, "samples": res.Samples,
		"applied": in.Apply, "restarted": restarted})
}

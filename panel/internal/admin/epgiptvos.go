package admin

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/epg"
	"github.com/IPTVOS/iptvos/panel/internal/hqlink"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// epgIPTVOS: IPTV OS EPG for the EPG page (K-229 / plan 22 WP5) – whether the
// panel runs the EPG module, and the countries it has now. Only a panel with
// the module asks IPTV OS anything here; the other states come from the
// panel's own link and entitlement document.
//
//	{"state": "included", "trial": bool, "until": time (the module's document), "ends": time (its own end), "countries": [{code, channels, programmes, updated}],
//	 "packs": [{code, countries, channels, programmes}]}   the module runs (trial or paid)
//	{"state": "not_linked", "hq": url}     the panel is not linked to an IPTV OS account
//	{"state": "not_entitled", "hq": url}   linked, no EPG subscription or trial now (never had one, or it ended)
//	{"state": "off"}                        no account link on this panel (HQ_URL unusable)
//	{"state": "unavailable", ...}           the module runs, but IPTV OS or its guide files did not answer
func (h *Handler) epgIPTVOS(w http.ResponseWriter, r *http.Request) {
	none := []epg.Country{}
	if h.hqLink == nil || h.hqLink.ConfigError() != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"state": "off", "countries": none})
		return
	}
	hq := h.hqLink.Status().HQ
	m, active := h.hqLink.Module(hqlink.ModuleEPG)
	switch {
	case !active && !h.hqLink.Linked():
		httpx.JSON(w, http.StatusOK, map[string]any{"state": "not_linked", "hq": hq, "countries": none})
		return
	case !active:
		httpx.JSON(w, http.StatusOK, map[string]any{"state": "not_entitled", "hq": hq, "countries": none})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	base := map[string]any{"hq": hq, "trial": m.Trial, "until": m.Until, "ends": m.Ends}
	countries, err := h.epg.IPTVOSCountries(ctx)
	switch {
	case err == nil:
		base["state"], base["countries"], base["packs"] = "included", countries, epg.Packs(countries)
	case errors.Is(err, epg.ErrNotEntitled): // IPTV OS says no (moved to another panel since the last document)
		base["state"], base["countries"] = "not_entitled", none
	case errors.Is(err, epg.ErrNotLinked):
		base["state"], base["countries"] = "not_linked", none
	default:
		h.log.Warn("log.epg_iptvos_unavailable", "error", err.Error())
		base["state"], base["countries"] = "unavailable", none
	}
	httpx.JSON(w, http.StatusOK, base)
}

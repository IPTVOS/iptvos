package admin

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/geoip"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/refusals"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// What was refused, and where the lines come from (the team only; the
// "security" prefix belongs to the settings area):
//
//	GET /api/admin/security/refusals?hours=&reason=&q=   Monitor › Refusals
//	GET /api/admin/security/networks                     networks of the lines, 30 days
//	GET /api/admin/security/countries/preview?mode=&countries=   lines a country rule would have refused, 7 days
func (h *Handler) registerRefusals(mux *http.ServeMux) {
	view := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	mux.HandleFunc("GET /api/admin/security/refusals", view(h.listRefusals))
	mux.HandleFunc("GET /api/admin/security/networks", view(h.lineNetworks))
	mux.HandleFunc("GET /api/admin/security/countries/preview", view(h.countryPreview))
}

const (
	refusalRows     = 200 // rows of the list
	refusalTops     = 10  // top addresses, top networks
	refusalMaxHours = 30 * 24
)

// orgOf is the name of the network of an address, or of the IPv6 /64 a
// refusal is counted under ("" = unknown).
func (h *Handler) orgOf(ip string) string {
	if h.geo == nil || ip == "" {
		return ""
	}
	_, org := h.geo.ASN(refusals.Host(ip))
	return org
}

type refusalView struct {
	store.Refusal
	Org string `json:"org"`
}

type refusalTopView struct {
	store.RefusalTop
	Org     string `json:"org"`
	Hosting bool   `json:"hosting"`
}

func (h *Handler) topViews(list []store.RefusalTop, network bool) []refusalTopView {
	out := make([]refusalTopView, 0, len(list))
	for _, t := range list {
		v := refusalTopView{RefusalTop: t, Org: h.orgOf(t.IP)}
		v.Hosting = t.ASN != 0 && geoip.HostingNetwork(t.ASN, v.Org)
		if network {
			v.IP = "" // only lent its network's name
		}
		out = append(out, v)
	}
	return out
}

func (h *Handler) listRefusals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	hours, _ := strconv.Atoi(q.Get("hours"))
	if hours <= 0 || hours > refusalMaxHours {
		hours = 24
	}
	text := strings.TrimSpace(q.Get("q"))
	if utf8.RuneCountInString(text) > 100 {
		h.badRequest(w, r, "q: at most 100 characters")
		return
	}
	// The counts are per clock hour: the answer covers the running hour and
	// the hours-1 before it, and says since when.
	since := time.Now().UTC().Truncate(time.Hour).Add(-time.Duration(hours-1) * time.Hour)
	// Who may not read the lines gets no user names, and cannot search by them.
	names := principal(r).Sees("lines")
	f := store.RefusalFilter{Since: since, Reason: q.Get("reason"), Text: text, NoNames: !names}
	ctx := r.Context()
	reasons, err := h.st.RefusalReasons(ctx, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	list, err := h.st.Refusals(ctx, f, refusalRows)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ips, err := h.st.RefusalTopIPs(ctx, f, refusalTops)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	nets, err := h.st.RefusalTopNetworks(ctx, f, refusalTops)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rows := make([]refusalView, 0, len(list))
	for _, x := range list {
		if !names {
			x.Username = ""
		}
		rows = append(rows, refusalView{Refusal: x, Org: h.orgOf(x.IP)})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"hours": hours, "since": since, "names": names, "reasons": reasons, "rows": rows, "more": len(list) == refusalRows,
		"top_ips": h.topViews(ips, false), "top_networks": h.topViews(nets, true),
		"max_per_hour": refusals.MaxPerHour, "keep_days": h.set.Get().RetainRefusalsDays, "your_ip": httpx.ClientIP(r),
	})
}

// ---- Security › Networks ---------------------------------------------------

const (
	networkDays  = 30
	networkRows  = 100
	networkReuse = 5 * time.Minute // the answer is a 30-day sum over the whole IP history
)

type networkView struct {
	ASN      int64  `json:"asn"`
	Org      string `json:"org"`
	Lines    int    `json:"lines"`
	Refusals int64  `json:"refusals"`
	Hosting  bool   `json:"hosting"`
}

type networkCache struct {
	mu   sync.Mutex
	at   time.Time
	rows []networkView
}

func (h *Handler) lineNetworks(w http.ResponseWriter, r *http.Request) {
	c := &h.networks
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.rows == nil || time.Since(c.at) > networkReuse {
		since := time.Now().AddDate(0, 0, -networkDays)
		list, err := h.st.LineNetworks(r.Context(), since, networkRows)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		refused, err := h.st.RefusalsByNetwork(r.Context(), since)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		rows := make([]networkView, 0, len(list))
		for _, n := range list {
			v := networkView{ASN: n.ASN, Org: h.orgOf(n.IP), Lines: n.Lines, Refusals: refused[n.ASN]}
			v.Hosting = geoip.HostingNetwork(n.ASN, v.Org)
			rows = append(rows, v)
		}
		c.rows, c.at = rows, time.Now()
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"days": networkDays, "as_of": c.at, "networks": c.rows,
		"asn_loaded": h.geo != nil && h.geo.ASNReady()})
}

// ---- Security › Countries --------------------------------------------------

const countryPreviewDays = 7

// countryPreview tries a country rule that is not saved yet on the IP
// history: how many of the lines used in the last days it would have refused.
func (h *Handler) countryPreview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("mode")
	list, ok := settings.NormCountries(q.Get("countries"))
	if !ok || (mode != "allow" && mode != "block") {
		h.badRequest(w, r, "mode must be allow or block, countries a list of ISO codes")
		return
	}
	rule := store.CountryRule{Block: mode == "block", Countries: []string{}}
	if list != "" {
		rule.Countries = strings.Split(list, ",")
	}
	out := map[string]any{"days": countryPreviewDays, "refused": 0, "active": 0, "geoip": h.geo != nil && h.geo.Ready()}
	if len(rule.Countries) > 0 { // a rule without countries refuses nobody
		rules, err := h.st.ActiveNetRules(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, x := range rules {
			switch x.Kind {
			case "allow_ip":
				rule.AllowIPs = append(rule.AllowIPs, x.Value)
			case "allow_asn":
				if n, err := strconv.ParseInt(x.Value, 10, 64); err == nil {
					rule.AllowASNs = append(rule.AllowASNs, n)
				}
			}
		}
		refused, active, err := h.st.CountryRuleWouldRefuse(r.Context(), time.Now().AddDate(0, 0, -countryPreviewDays), rule)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out["refused"], out["active"] = refused, active
	}
	httpx.JSON(w, http.StatusOK, out)
}

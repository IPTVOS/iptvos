package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/cloudflare"
	"github.com/IPTVOS/iptvos/panel/internal/domains"
	"github.com/IPTVOS/iptvos/panel/internal/domains/dns"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/origin"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Origin protection (Settings › Security › Origin protection):
//
//	GET  /api/admin/origin                  Cloudflare networks, this request, the mode's notice, the setup's steps
//	GET  /api/admin/origin/leaks            leak check
//	POST /api/admin/origin/cloudflare       {domain_id}: Cloudflare check of one domain, or of all (0)
//	POST /api/admin/origin/cloudflare/fix   {host, fix}: one change of the zone's settings (owner)
//	GET  /api/admin/origin/upload?size=N    204, or 413 when Cloudflare in front refuses a file that large
func (h *Handler) registerOrigin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/origin", h.guard.Protect("admin", h.getOrigin))
	mux.HandleFunc("GET /api/admin/origin/leaks", h.guard.Protect("admin", h.originLeaks))
	mux.HandleFunc("POST /api/admin/origin/cloudflare", h.guard.Protect("admin", h.checkCloudflare))
	mux.HandleFunc("POST /api/admin/origin/cloudflare/fix", h.guard.Protect("owner", h.fixCloudflare))
	mux.HandleFunc("GET /api/admin/origin/upload", h.guard.Protect("admin", h.uploadFits))
}

// SetOrigin plugs in the origin protection.
func (h *Handler) SetOrigin(o *origin.Service) { h.origin = o }

func (h *Handler) getOrigin(w http.ResponseWriter, r *http.Request) {
	ranges, updated := h.origin.Ranges()
	var upd any
	if !updated.IsZero() {
		upd = updated
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"cf_ranges": len(ranges), "cf_updated": upd,
		"via_cloudflare": httpx.ViaEdge(r), "your_ip": httpx.ClientIP(r),
		"state": h.origin.State(r.Context()),
	})
}

func (h *Handler) originLeaks(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"findings": h.origin.Leaks(r.Context()), "main_ips": h.origin.MainIPs(r.Context())})
}

// cfUploadMax is the largest request body Cloudflare passes on in its Free
// and Pro plans (100 MB; Business 200 MB). The panel cannot see the plan, so
// it warns from the smallest.
const cfUploadMax = 100 << 20

// uploadFits tells a page before it sends a large file whether Cloudflare in
// front of this request would refuse it: its own refusal is a page of
// Cloudflare's that names neither the limit nor the way around it.
func (h *Handler) uploadFits(w http.ResponseWriter, r *http.Request) {
	size, _ := strconv.ParseInt(r.URL.Query().Get("size"), 10, 64)
	if httpx.ViaEdge(r) && size > cfUploadMax {
		httpx.Error(w, r, h.b, http.StatusRequestEntityTooLarge, "error.cloudflare_upload", "limit", "100 MB")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// cfChecked is the Cloudflare check of one name.
type cfChecked struct {
	Host     string            `json:"host"`
	Proxied  bool              `json:"proxied"`
	Findings []domains.Finding `json:"findings"`
}

// checkCloudflare asks one domain, or every name of Main, through Cloudflare
// and reads its zone's settings when the API token may. Nothing is changed.
func (h *Handler) checkCloudflare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DomainID int64 `json:"domain_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()
	var hosts []string
	if in.DomainID != 0 {
		d := h.domainByID(r, in.DomainID)
		if d == nil {
			h.fail(w, r, store.ErrNotFound)
			return
		}
		hosts = []string{d.Host}
	} else {
		hosts = h.origin.MainNames(ctx)
	}
	mode := h.set.Get().CFMode
	out := []cfChecked{}
	general := []domains.Finding{}
	zones := h.dns.ZoneReader(ctx)
	bad, warn, sslOK, anyProxied := 0, 0, true, false
	for _, host := range hosts {
		c := cfChecked{Host: host, Findings: h.doms.CheckCloudflare(ctx, host)}
		c.Proxied = len(c.Findings) != 1 || c.Findings[0].Key != "not_proxied"
		if c.Proxied {
			anyProxied = true
			c.Findings = h.withZone(r, host, c.Findings, zones)
		}
		for _, f := range c.Findings {
			switch f.Level {
			case domains.LevelBad:
				bad++
			case domains.LevelWarn:
				warn++
			}
			if f.Key == "ssl_flexible" || f.Key == "ssl_origin" || f.Key == "edge_cert" {
				sslOK = false
			}
		}
		out = append(out, c)
	}
	if anyProxied && !mode {
		general = append(general, domains.Finding{Key: "mode_off", Level: domains.LevelWarn, Fix: &domains.Fix{ID: "mode", Setting: "cf_mode", From: "off", To: "on"}})
		warn++
	}
	// the stream servers' names: video does not run through Cloudflare's proxy
	streams := h.origin.MainStreams()
	for _, p := range h.origin.PlayHosts() {
		if !h.origin.Proxied(ctx, p.Host) {
			continue
		}
		switch {
		case !p.Main:
			general = append(general, domains.Finding{Key: "server_proxied", Level: domains.LevelBad, Args: map[string]string{"host": p.Host, "server": p.Server}})
			bad++
		case streams > 0:
			general = append(general, domains.Finding{Key: "video_proxied", Level: domains.LevelWarn, Args: map[string]string{"host": p.Host, "count": strconv.Itoa(streams)}})
			warn++
		}
	}
	if in.DomainID == 0 && anyProxied {
		h.origin.NoteCloudflareCheck(ctx, bad, warn, sslOK)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"domains": out, "general": general, "mode": mode, "token": h.dns.DNSConnected(ctx)})
}

// withZone adds what the zone's settings say to what the check saw from
// outside: a fault both found is one finding, with the change the panel can
// make. Without a token, or with one for other zones, a note says so.
func (h *Handler) withZone(r *http.Request, host string, seen []domains.Finding, zones *dns.ZoneReader) []domains.Finding {
	zf, err := zones.Findings(r.Context(), host)
	switch {
	case errors.Is(err, dns.ErrNoDNS):
		zf = []domains.Finding{{Key: "token_none", Level: domains.LevelInfo}}
	case errors.Is(err, dns.ErrNoZone):
		zf = []domains.Finding{{Key: "zone_unknown", Level: domains.LevelInfo, Args: map[string]string{"host": host}}}
	case err != nil:
		zf = []domains.Finding{{Key: "token_failed", Level: domains.LevelInfo, Args: map[string]string{"error": err.Error()}}}
	}
	out := append([]domains.Finding{}, seen...)
	for _, z := range zf {
		merged := false
		for i := range out {
			if out[i].Key == z.Key && out[i].Level != domains.LevelOK {
				if out[i].Fix == nil {
					out[i].Fix = z.Fix
				}
				merged = true
			}
		}
		if !merged {
			out = append(out, z)
		}
	}
	return out
}

// fixCloudflare makes one offered change in the zone of host. The page
// showed the change before; the answer and the audit log say what was made.
func (h *Handler) fixCloudflare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host string `json:"host"`
		Fix  string `json:"fix"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	// only names of this installation: the token may reach further
	known := false
	for _, n := range h.origin.MainNames(r.Context()) {
		known = known || n == in.Host
	}
	if !known {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	fix, err := h.dns.ApplyFix(r.Context(), in.Host, in.Fix)
	status := http.StatusOK
	switch {
	case errors.Is(err, dns.ErrNoFix):
		status = http.StatusConflict
	case err != nil:
		status = http.StatusBadRequest
	}
	details, _ := json.Marshal(map[string]string{"zone": fix.Zone, "setting": fix.Setting, "from": fix.From, "to": fix.To, "host": in.Host})
	h.guard.Audit(r, store.AuditEntry{Action: "cloudflare.fix", TargetType: "cloudflare", TargetID: in.Fix, TargetName: fix.Zone, Status: status, Details: details})
	switch {
	case errors.Is(err, dns.ErrNoFix):
		httpx.Error(w, r, h.b, status, "error.cloudflare_no_fix")
	case cloudflare.Denied(err):
		httpx.Error(w, r, h.b, status, "error.cloudflare_permission", "permission", dns.FixPermission(in.Fix))
	case errors.Is(err, dns.ErrNoDNS), errors.Is(err, dns.ErrNoZone):
		httpx.Error(w, r, h.b, status, "error.cloudflare_zones", "error", err.Error())
	case err != nil:
		h.badRequest(w, r, err.Error())
	default:
		httpx.JSON(w, http.StatusOK, fix)
	}
}

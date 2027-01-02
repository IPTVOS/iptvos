package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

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
//	GET  /api/admin/origin/upload?size=N    {warn, limit_mb, known}: would Cloudflare in front refuse a file that large?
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

// lookAtNames: the panel's names changed; which of them Cloudflare proxies
// is looked up again in the background.
func (h *Handler) lookAtNames() {
	if h.origin != nil {
		h.origin.LookSoon()
	}
}

// cfUploadMB is the largest request body Cloudflare passes on where the
// zone's own limit is not known: that of its Free and Pro plans, the
// smallest (100 MB; its documentation, error 413).
const cfUploadMB = 100

// uploadFits tells a page before it sends a large file whether Cloudflare in
// front of this request is likely to refuse it (its own refusal is a page of
// Cloudflare's that names neither the limit nor the way around it). It is a
// warning: the page asks and may send anyway. With the API token the limit
// is the zone's own ("known").
func (h *Handler) uploadFits(w http.ResponseWriter, r *http.Request) {
	size, _ := strconv.ParseInt(r.URL.Query().Get("size"), 10, 64)
	out := map[string]any{"warn": false}
	if httpx.ViaEdge(r) {
		limit, known := cfUploadMB, false
		if h.dns != nil {
			if mb, ok := h.dns.UploadLimit(r.Context(), domains.HostOnly(r.Host)); ok {
				limit, known = mb, true
			}
		}
		out = map[string]any{"warn": size > int64(limit)<<20, "limit_mb": limit, "known": known}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// cfChecked is the Cloudflare check of one name. Limited: the name is not
// one the panel answers on (a stream server's, or switched off), so only
// whether Cloudflare proxies it is told.
type cfChecked struct {
	Host     string            `json:"host"`
	Proxied  bool              `json:"proxied"`
	Limited  bool              `json:"limited,omitempty"`
	Findings []domains.Finding `json:"findings"`
}

// cfCheckTime is the longest a Cloudflare check takes, all names and their
// zones together: the page waits for the answer, also behind Cloudflare.
const cfCheckTime = 55 * time.Second

// checkCloudflare asks one domain, or every name of Main, through Cloudflare
// and reads its zone's settings when the API token may. Nothing is changed.
// The names are asked side by side. A name the panel does not answer on gets
// only the answer whether Cloudflare proxies it.
func (h *Handler) checkCloudflare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		DomainID int64 `json:"domain_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cfCheckTime)
	defer cancel()
	mode := h.set.Get().CFMode
	var hosts []string
	if in.DomainID != 0 {
		d := h.domainByID(r, in.DomainID)
		if d == nil {
			h.fail(w, r, store.ErrNotFound)
			return
		}
		if d.NodeID != nil || !d.Enabled {
			httpx.JSON(w, http.StatusOK, map[string]any{"domains": []cfChecked{h.proxiedOnly(ctx, d)}, "general": []domains.Finding{},
				"mode": mode, "token": h.dns.DNSConnected(ctx)})
			return
		}
		hosts = []string{d.Host}
	} else {
		hosts = h.origin.MainNames(ctx)
	}
	out := []cfChecked{}
	general := []domains.Finding{}
	// the zones are listed while the names are asked
	var zones *dns.ZoneReader
	listed := make(chan struct{})
	go func() {
		defer close(listed)
		zones = h.dns.ZoneReader(ctx)
	}()
	found := h.doms.CheckCloudflareAll(ctx, hosts)
	<-listed
	bad, warn, sslOK, anyProxied := 0, 0, true, false
	for i, host := range hosts {
		c := cfChecked{Host: host, Findings: found[i]}
		c.Proxied = len(c.Findings) != 1 || c.Findings[0].Key != "not_proxied"
		if c.Proxied {
			anyProxied = true
			c.Findings = h.withZone(ctx, host, c.Findings, zones)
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
	if in.DomainID == 0 && anyProxied && ctx.Err() == nil {
		h.origin.NoteCloudflareCheck(ctx, bad, warn, sslOK)
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"domains": out, "general": general, "mode": mode, "token": h.dns.DNSConnected(ctx)})
}

// proxiedOnly is the check of a name the panel does not answer on: the
// probes of the full check would be answered by nobody, and the zone's
// settings are not the panel's to judge there. A stream server's name that
// runs through Cloudflare's proxy is a fault (video does not belong there).
func (h *Handler) proxiedOnly(ctx context.Context, d *store.Domain) cfChecked {
	c := cfChecked{Host: d.Host, Limited: true, Proxied: h.origin.Proxied(ctx, d.Host)}
	switch {
	case !c.Proxied:
		c.Findings = []domains.Finding{{Key: "not_proxied", Level: domains.LevelInfo}}
	case d.NodeID != nil:
		c.Findings = []domains.Finding{{Key: "node_proxied", Level: domains.LevelBad, Args: map[string]string{"host": d.Host}}}
	default:
		c.Findings = []domains.Finding{{Key: "off_proxied", Level: domains.LevelInfo, Args: map[string]string{"host": d.Host}}}
	}
	return c
}

// withZone adds what the zone's settings say to what the check saw from
// outside: a fault both found is one finding, with the change the panel can
// make. Without a token, or with one for other zones, a note says so.
func (h *Handler) withZone(ctx context.Context, host string, seen []domains.Finding, zones *dns.ZoneReader) []domains.Finding {
	zf, err := zones.Findings(ctx, host)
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
				for k, v := range z.Args { // what the zone knows more (the mode, this server's certificate)
					if _, has := out[i].Args[k]; !has {
						if out[i].Args == nil {
							out[i].Args = map[string]string{}
						}
						out[i].Args[k] = v
					}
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

// fixCloudflare makes one offered change in the zone of host: a name the
// panel answers on (Main's, switched on). The page showed the change and
// the zone it counts for before; the answer and the audit log say what was
// made.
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
	case errors.Is(err, dns.ErrNoFix), errors.Is(err, dns.ErrNoCert):
		status = http.StatusConflict
	case err != nil:
		status = http.StatusBadRequest
	}
	details, _ := json.Marshal(map[string]string{"zone": fix.Zone, "setting": fix.Setting, "from": fix.From, "to": fix.To, "host": in.Host})
	h.guard.Audit(r, store.AuditEntry{Action: "cloudflare.fix", TargetType: "cloudflare", TargetID: in.Fix, TargetName: fix.Zone, Status: status, Details: details})
	switch {
	case errors.Is(err, dns.ErrNoFix):
		httpx.Error(w, r, h.b, status, "error.cloudflare_no_fix")
	case errors.Is(err, dns.ErrNoCert):
		httpx.Error(w, r, h.b, status, "error.cloudflare_no_cert", "host", in.Host)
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

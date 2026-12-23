package admin

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

func (h *Handler) registerGeo(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/geo", h.protect(h.hostCountry))
}

// hostCountry: the country of a server's address (a flag next to it on the
// Servers page). A name is resolved first.
//
//	GET /api/admin/geo?host=…  {country}
func (h *Handler) hostCountry(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	if hh, _, err := net.SplitHostPort(host); err == nil {
		host = hh
	}
	host = strings.Trim(host, "[]")
	ip := host
	if net.ParseIP(host) == nil {
		ip = ""
		if host != "" && len(host) <= 253 {
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			ips, _ := net.DefaultResolver.LookupHost(ctx, host)
			cancel()
			if len(ips) > 0 {
				ip = ips[0]
			}
		}
	}
	var c string
	if ip != "" {
		c = h.geo.Country(ip)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	httpx.JSON(w, http.StatusOK, map[string]string{"country": c})
}

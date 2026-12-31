package admin

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/netguard"
)

// VPN / proxy detection (Settings → Protection):
//
//	GET /api/admin/netguard              {asn_loaded, asn_built, key_set}
//	GET /api/admin/netguard/check?ip=    what the panel knows about an IP
//	PUT /api/admin/netguard/key          {key} proxycheck.io API key ("" removes it)
func (h *Handler) registerNetGuard(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/netguard", h.guard.Protect("admin", h.netGuardStatus))
	mux.HandleFunc("GET /api/admin/netguard/check", h.guard.Protect("admin", h.netGuardCheck))
	mux.HandleFunc("PUT /api/admin/netguard/key", h.guard.Protect("admin", h.netGuardKey))
}

// SetNetGuard enables the VPN detection endpoints.
func (h *Handler) SetNetGuard(g *netguard.Service) { h.ng = g }

func (h *Handler) netGuardStatus(w http.ResponseWriter, r *http.Request) {
	st := h.geo.Status()
	httpx.JSON(w, http.StatusOK, map[string]any{
		"asn_loaded": st.ASNLoaded, "asn_built": st.ASNBuilt, "key_set": h.ng != nil && h.ng.KeySet(r.Context()),
		"attribution": st.Attribution,
	})
}

func (h *Handler) netGuardCheck(w http.ResponseWriter, r *http.Request) {
	ip := strings.TrimSpace(r.URL.Query().Get("ip"))
	if _, err := netip.ParseAddr(ip); err != nil || h.ng == nil {
		h.badRequest(w, r, "ip must be an IP address")
		return
	}
	httpx.JSON(w, http.StatusOK, h.ng.Lookup(r.Context(), ip))
}

func (h *Handler) netGuardKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Key string `json:"key"`
	}
	if err := decode(w, r, &in); err != nil || h.ng == nil || len(in.Key) > 200 {
		h.badRequest(w, r, "invalid key")
		return
	}
	if err := h.ng.SetKey(r.Context(), in.Key); err != nil {
		if errors.Is(err, netguard.ErrKeyRefused) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.proxycheck_key", "detail", err.Error())
			return
		}
		httpx.Error(w, r, h.b, http.StatusBadGateway, "error.proxycheck_unreachable", "detail", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package admin

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/whmcsmod"
)

// The WHMCS module of this release (github.com/IPTVOS/whmcs-module, pinned in
// deploy/whmcs-module.lock; the panel release puts iptvos-whmcs-<version>.zip
// into the package), for every account that
// may have API keys (Account › API keys › WHMCS module):
//
//	GET /api/admin/whmcs-module           {available, offered, file, version, size, sha256}
//	GET /api/admin/whmcs-module/download  the zip
//
// The module comes with the panel, so the one offered here knows the panel's
// api_version (apiv1's TestWHMCSModuleKnowsVersion). A build without it
// (docker compose) answers available: false. WHMCS itself fetches it with its
// key from GET /api/v1/whmcs-module/download.
//
// With whmcsmod.Offered false (it was until the module's first public
// release, 1.0.0 with panel 1.1.0, IPT-369) nothing about it is offered: the
// info answers {available: false, offered: false}, both downloads 404,
// ping.whmcs_module is null and the panel shows no WHMCS module section, even
// in a release whose package carries the zip.
func (h *Handler) registerWHMCS(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/whmcs-module", h.guard.ProtectAny(h.whmcsModule))
	mux.HandleFunc("GET /api/admin/whmcs-module/download", h.guard.ProtectAny(h.whmcsModuleDownload))
}

// WHMCSModuleDir is where the module of this release lives (for apiv1).
func (h *Handler) WHMCSModuleDir() string { return h.releaseDir() }

func (h *Handler) whmcsModule(w http.ResponseWriter, r *http.Request) {
	if !whmcsmod.Offered {
		httpx.JSON(w, http.StatusOK, map[string]any{"available": false, "offered": false})
		return
	}
	m, err := whmcsmod.Find(h.releaseDir())
	if err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"available": false, "offered": true})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"available": true,
		"offered":   true,
		"file":      m.File,
		"version":   m.Version,
		"size":      m.Size,
		"sha256":    m.SHA256,
	})
}

func (h *Handler) whmcsModuleDownload(w http.ResponseWriter, r *http.Request) {
	if !whmcsmod.Serve(w, r, h.releaseDir()) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
	}
}

package admin

import (
	"net"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// The setup checklist of a new panel (the dashboard's card, the owner's and
// the admins'): the steps to the first stream in the order they build on each
// other – categories, bouquets, provider, streams, package, line, a test
// play – then what a panel needs before customers come: a domain, e-mail,
// two-factor sign-in and automatic backups. Ticked off from what the panel
// has.
//
//	GET /api/admin/setup  {categories, bouquets, providers, channels, packages, lines, played,
//	                       domain, mail, two_factor, backup}
//
// played: a line watched something once – the statistics note it within five
// minutes. two_factor: of the account that asks (a passkey counts too).
func (h *Handler) setupState(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := h.st.SetupCounts(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	twoFactor := false
	if p := adminauth.PrincipalFrom(ctx); p != nil && p.Admin != nil {
		n, err := h.st.PasskeyCount(ctx, p.Admin.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		twoFactor = p.Admin.TOTPEnabled || n > 0
	}
	backups := false
	if h.backups != nil {
		v, err := h.backups.Settings(ctx)
		backups = err == nil && v.Schedule != "off"
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"categories": c.Categories, "bouquets": c.Bouquets, "providers": c.Providers,
		"channels": c.Channels, "packages": c.Packages, "lines": c.Lines, "played": c.Played,
		"domain": h.hasDomain(r), "mail": h.mailOK(), "two_factor": twoFactor, "backup": backups,
	})
}

// hasDomain: the panel is reached under a name – its public address is one,
// or a domain added in the panel works.
func (h *Handler) hasDomain(r *http.Request) bool {
	if h.doms != nil {
		if host := h.doms.PublicHost(); host != "" && host != "localhost" && net.ParseIP(host) == nil {
			return true
		}
	}
	list, err := h.st.ListDomains(r.Context())
	if err != nil {
		return false
	}
	for _, d := range list {
		if d.Enabled && d.OwnerID == nil && d.Status == "ok" {
			return true
		}
	}
	return false
}

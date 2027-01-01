package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"sort"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/branding"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/updates"
)

//	GET    /api/admin/settings            values + server info + active IP bans
//	PATCH  /api/admin/settings            partial update {key: value}
//	DELETE /api/admin/settings/bans/{ip}  lift a temporary ban

func (h *Handler) registerSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/settings", h.protect(h.getSettings))
	mux.HandleFunc("PATCH /api/admin/settings", h.protect(h.patchSettings))
	mux.HandleFunc("DELETE /api/admin/settings/bans/{ip}", h.protect(h.unban))
	mux.HandleFunc("POST /api/admin/settings/logo", h.protect(h.uploadServerLogo))
}

// SetBranding stores the panel's logo upload (Settings › General).
func (h *Handler) SetBranding(b *branding.Service) { h.brands = b }

// uploadServerLogo: POST /api/admin/settings/logo (PNG / JPEG body) → {"path"}.
// The path is saved with the settings (server_logo) like any other field.
func (h *Handler) uploadServerLogo(w http.ResponseWriter, r *http.Request) {
	if h.brands == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		h.badRequest(w, r, "max 1 MB")
		return
	}
	path, err := h.brands.SaveLogo(0, data) // account 0: the panel itself
	if errors.Is(err, branding.ErrLogo) {
		h.badRequest(w, r, err.Error())
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"path": path})
}

func (h *Handler) settingsBody(r *http.Request) map[string]any {
	bans, _ := h.c.Bans(r.Context())
	lbMain, _ := h.st.Setting(r.Context(), "lb_main_url", "")
	return map[string]any{
		"values":   h.set.Get(),
		"defaults": settings.Defaults(), // Settings › Changed: what differs from a fresh panel
		"keys":     settingsPageKeys(),  // Settings › Changed, Export / Import
		"bans":     bans,
		"info": map[string]any{
			"version":         h.cfg.Version,
			"public_url":      h.cfg.PublicURL, // set on the server (installer --domain)
			"your_ip":         httpx.ClientIP(r),
			"mail_configured": h.mailOK(),
			"update_server":   h.cfg.UpdateURL != "",
			"lb_main_url":     lbMain, // where the load balancers ask ("" = this panel)
		},
	}
}

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, h.settingsBody(r))
}

func (h *Handler) patchSettings(w http.ResponseWriter, r *http.Request) {
	var patch map[string]any
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&patch); err != nil || len(patch) == 0 {
		h.badRequest(w, r, "expected a JSON object")
		return
	}
	// The access codes of the panels, the release channel and the address in
	// e-mail links are the owner's (API token included).
	_, a := patch["admin_path"]
	_, b := patch["reseller_path"]
	_, ch := patch["update_channel"]
	_, u := patch["panel_url"]
	if p := principal(r); (a || b || ch || u) && !p.APIKey && p.Role != "owner" {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	if p := principal(r); !p.APIKey && p.Role != "owner" && h.ticketNumbersChange(patch) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	if ch {
		to, _ := patch["update_channel"].(string)
		if to != h.set.Get().UpdateChannel && !updates.ValidChannel(to) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.invalid_setting", "field", "update_channel")
			return
		}
		if status, key := h.channelChange(r, to); key != "" {
			httpx.Error(w, r, h.b, status, key)
			return
		}
	}
	if _, err := h.set.Update(r.Context(), patch); err != nil {
		var inv settings.ErrInvalid
		if errors.As(err, &inv) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.invalid_setting", "field", inv.Field)
			return
		}
		h.fail(w, r, err)
		return
	}
	if ch && h.updates != nil {
		go h.updates.Check(context.WithoutCancel(r.Context())) // the new channel's newest release
	}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h.log.Info("log.settings_changed", "keys", strings.Join(keys, ", "), "by", h.guard.PrincipalName(r))
	httpx.JSON(w, http.StatusOK, h.settingsBody(r))
}

// ticketNumbersChange: the patch gives a number of Tickets › Settings another
// value (an import sends all settings). Those numbers are the owner's.
func (h *Handler) ticketNumbersChange(patch map[string]any) bool {
	v := h.set.Get()
	for k, cur := range map[string]int{
		"tickets_autoclose_days": v.TicketsAutoCloseDays, "tickets_reopen_days": v.TicketsReopenDays,
		"tickets_per_day": v.TicketsPerDay, "tickets_file_mb": v.TicketsFileMB,
	} {
		if to, ok := patch[k]; ok && to != float64(cur) {
			return true
		}
	}
	return false
}

func (h *Handler) unban(w http.ResponseWriter, r *http.Request) {
	ip := r.PathValue("ip")
	if _, err := netip.ParseAddr(ip); err != nil {
		h.badRequest(w, r, "invalid IP")
		return
	}
	if err := h.unbanIP(r.Context(), ip); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.ip_unbanned", "ip", ip, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

// settingsPageKeys are the settings of this page.
func settingsPageKeys() []string { return settings.Keys() }

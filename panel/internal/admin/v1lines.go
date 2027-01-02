package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/words"
)

// Line operations the Reseller API v1 (package apiv1) runs through the
// panel's own handlers, so a line made, suspended or renewed by a billing
// system behaves exactly like one handled in the panel: the same scope,
// credits, plan limits, audit entries and webhooks.

// PanelLines hands the panel's line handlers to the Reseller API v1. Each
// takes the panel's request body and path value "id" and answers as the
// panel API does; under /api/v1/ its errors carry the v1 codes.
type PanelLines struct{ h *Handler }

func (h *Handler) Lines() PanelLines { return PanelLines{h} }

func (l PanelLines) Create(w http.ResponseWriter, r *http.Request)  { l.h.createLine(w, r) }
func (l PanelLines) Update(w http.ResponseWriter, r *http.Request)  { l.h.updateLine(w, r) }
func (l PanelLines) Extend(w http.ResponseWriter, r *http.Request)  { l.h.extendLine(w, r) }
func (l PanelLines) Delete(w http.ResponseWriter, r *http.Request)  { l.h.deleteLine(w, r) }
func (l PanelLines) Access(w http.ResponseWriter, r *http.Request)  { l.h.lineAccess(w, r) }
func (l PanelLines) Package(w http.ResponseWriter, r *http.Request) { l.h.changeLinePackage(w, r) }

// A line's add-ons (addons.go).
func (l PanelLines) Addons(w http.ResponseWriter, r *http.Request)      { l.h.lineAddons(w, r) }
func (l PanelLines) AddAddons(w http.ResponseWriter, r *http.Request)   { l.h.addLineAddons(w, r) }
func (l PanelLines) RemoveAddon(w http.ResponseWriter, r *http.Request) { l.h.removeLineAddon(w, r) }

// FreeUsername is a username no line has yet ("harbor42").
func (l PanelLines) FreeUsername(ctx context.Context) (string, error) {
	return words.FreeName(lineUsernameAttempts, func(n string) (bool, error) { return l.h.st.UsernameTaken(ctx, n) })
}

// Password is a random line password.
func (PanelLines) Password() string { return randomLinePassword() }

// statusEvent is the webhook of a status change besides line.updated:
// line.suspended (active → disabled) and line.unsuspended (disabled → active).
func statusEvent(from, to string) string {
	switch {
	case from == "active" && to == "disabled":
		return "line.suspended"
	case from == "disabled" && to == "active":
		return "line.unsuspended"
	}
	return ""
}

// creditsCharged sends credits.low (webhook and e-mail) when the charge took
// the account's balance below its threshold (Account › API keys). It fires
// once per crossing: the balance before the charge was at or above it.
func (h *Handler) creditsCharged(ctx context.Context, c *store.LineCharge) {
	if c == nil || c.Credits <= 0 {
		return
	}
	a, err := h.st.AdminByID(ctx, c.AccountID)
	if err != nil || !crossedLow(c.Balance, c.Credits, a.CreditsLowAt) {
		return
	}
	h.hooks.Publish(ctx, "credits.low", &a.ID, map[string]any{
		"account_id": a.ID, "username": a.Username, "credits": c.Balance, "threshold": a.CreditsLowAt,
	})
	if h.notify != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
			defer cancel()
			if err := h.notify.MailCreditsLow(ctx, a, c.Balance); err != nil {
				h.log.Warn("log.notify_failed", "channel", a.Email, "error", err.Error())
			}
		}()
	}
}

// crossedLow: a charge of charged credits took the balance from at or
// above threshold to below it (threshold 0 = off).
func crossedLow(balance, charged, threshold credit.Amount) bool {
	return threshold > 0 && balance < threshold && balance+charged >= threshold
}

// changeLinePackage moves a line to another package and keeps its expiry
// (Reseller API v1 change-package; owner decision IPT-359 §6.2). Resellers
// pay store.UpgradeCredits – the difference of their prices of the packages
// (K-245) per day over the time left, rounded up; a downgrade costs nothing and gives
// nothing back. Lines of an unlimited plan and the team's changes are free.
// Add-ons of the line that do not fit the new package end with the change
// (store/addons.go).
//
//	{package_id} → {line, charged, addons_ended}
func (h *Handler) changeLinePackage(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	p := principal(r)
	var in struct {
		PackageID *int `json:"package_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch {
	case in.PackageID == nil:
		h.badRequest(w, r, "package_id is required")
		return
	case u0.Kind == "restream":
		h.badRequest(w, r, "restream lines use restream packages")
		return
	case u0.Status == "banned" && !p.IsStaff():
		httpx.Error(w, r, h.b, http.StatusConflict, "error.line_banned")
		return
	case u0.IsTrial:
		h.badRequest(w, r, "a trial line changes its package when it is renewed with the new package")
		return
	}
	pkg, ok := h.loadPackage(w, r, in.PackageID, p)
	if !ok {
		return
	}
	if pkg.IsTrial {
		h.badRequest(w, r, "trial packages cannot be used to change a line's package")
		return
	}
	if u0.PackageID != nil && *u0.PackageID == pkg.ID {
		httpx.JSON(w, http.StatusOK, map[string]any{"line": h.viewOne(r, u0), "charged": 0, "addons_ended": []store.EndedAddon{}})
		return
	}
	if !pkg.AllowsKind(u0.Kind) { // a package for the other kind of line only
		httpx.Error(w, r, h.b, http.StatusConflict, "error.package_line_kind")
		return
	}
	var bill *store.LineCharge
	if !p.IsStaff() {
		plan, ok := h.planAccess(w, r, p.ID(), false)
		if !ok {
			return
		}
		if plan == nil {
			actor := p.ID()
			bill = &store.LineCharge{AccountID: p.ID(), Reason: "line_package", ActorID: &actor}
		}
	}
	minutes, _, err := h.addonRefundMinutes(r) // for add-ons that do not fit the new package
	if err != nil {
		h.fail(w, r, err)
		return
	}
	u, ended, err := h.st.ChangeUserPackage(r.Context(), u0.ID, pkg, bill, minutes, principalID(r))
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	h.creditsCharged(r.Context(), bill)
	_ = h.c.DropUser(r.Context(), u)
	h.c.FlushAccessCache(r.Context()) // the package's bouquets
	h.hooks.Publish(r.Context(), "line.updated", u.OwnerID, h.lineData(r, u))
	var charged credit.Amount
	if bill != nil {
		charged = bill.Credits
	}
	if ended == nil {
		ended = []store.EndedAddon{}
	}
	// addons_ended: the line's add-ons that do not fit the package and went with the change
	httpx.JSON(w, http.StatusOK, map[string]any{"line": h.viewOne(r, u), "charged": charged, "addons_ended": ended})
}

// Connections lists the viewers' connections the caller may see (GET
// /api/admin/connections); Kick ends one (POST …/connections/{id}/kick).
func (l PanelLines) Connections(w http.ResponseWriter, r *http.Request) { l.h.listConnections(w, r) }
func (l PanelLines) Kick(w http.ResponseWriter, r *http.Request)        { l.h.kickConnection(w, r) }

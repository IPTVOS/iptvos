package account

import (
	"context"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// A storefront that sells through another shop (WHMCS) bills every line
// there: the customer area takes no money (billing refuses it with
// error.billed_externally). Its PanelLogin decides whether the customers
// still sign in here – read-only, or not at all (they manage everything in
// the other shop's client area).

// loginClosed: the other shop's client area when the customer area is
// closed to the request's storefront, or to the line's (ok = closed).
func (h *Handler) loginClosed(ctx context.Context, u *store.User) (manageURL string, closed bool) {
	if h.bill == nil {
		return "", false
	}
	if e := h.bill.ExternalIn(ctx, storefront.From(ctx)); e != nil && e.LoginOff() {
		return e.ManageURL(), true
	}
	if u != nil {
		if e := h.bill.ExternalIn(ctx, h.bill.FrontOfLine(ctx, u)); e != nil && e.LoginOff() {
			return e.ManageURL(), true
		}
	}
	return "", false
}

// loginOpen refuses every sign-in where the storefront closed its customer
// area (before anything else: no credentials are looked at) – sign-up,
// e-mail verification and password reset too, they sign in as well.
func (h *Handler) loginOpen(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if url, closed := h.loginClosed(r.Context(), nil); closed {
			h.refuseLogin(w, r, url)
			return
		}
		next(w, r)
	}
}

// refuseLogin answers a sign-in where the customer area is closed, with the
// address of the other shop's client area.
func (h *Handler) refuseLogin(w http.ResponseWriter, r *http.Request, manageURL string) {
	body := map[string]any{"error": map[string]string{"code": "error.panel_login_off",
		"message": h.b.T(i18n.LangFrom(r.Context()), "error.panel_login_off")}}
	if manageURL != "" {
		body["manage_url"] = manageURL
	}
	httpx.JSON(w, http.StatusForbidden, body)
}

// moneyRefused: the request may not price or pay anything – its storefront
// sells through another shop, or the signed-in line is a billing system's.
func (h *Handler) moneyRefused(ctx context.Context, s *session) bool {
	if h.bill == nil {
		return false
	}
	if s.Line != nil && h.bill.LineBilledExternally(ctx, s.Line) {
		return true
	}
	return h.bill.ExternalIn(ctx, storefront.From(ctx)) != nil
}

// payable drops how to pay an open order a storefront that now sells
// through another shop no longer takes the money for (nothing is
// cancelled: the team decides).
func (h *Handler) payable(ctx context.Context, o *store.Order, out map[string]any) map[string]any {
	if h.bill == nil || o.Status != "pending" || !h.bill.OrderBilledExternally(ctx, o) {
		return out
	}
	delete(out, "checkout_url")
	delete(out, "manual_info")
	out["billed_externally"] = true
	return out
}

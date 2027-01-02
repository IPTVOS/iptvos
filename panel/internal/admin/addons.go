package admin

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// Add-on packages (store/addons.go): extra bouquets on a line that has a
// package, for a price a month. The team makes them; resellers put those
// they may sell (their right "packages") on their lines and pay for the days
// the line still runs.
//
//	GET    /api/admin/addons                 the team: every add-on; a reseller: the enabled ones it may sell, at its price
//	POST   /api/admin/addons                 {name, credits, bouquet_ids, fits_package_ids, enabled} (team)
//	PATCH  /api/admin/addons/{id}            (team)
//	DELETE /api/admin/addons/{id}            (team; 409 while lines have it)
//	GET    /api/admin/lines/{id}/addons      what the line has and can get, priced: {block, has, offers, days, free}
//	POST   /api/admin/lines/{id}/addons      {addon_ids} → {line, added, charged}
//	DELETE /api/admin/lines/{id}/addons/{addon}  → {refunded}
func (h *Handler) registerAddons(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/addons", h.guard.ProtectAny(h.listAddons))
	mux.HandleFunc("POST /api/admin/addons", h.guard.Protect("admin", h.createAddon))
	mux.HandleFunc("PATCH /api/admin/addons/{id}", h.guard.Protect("admin", h.updateAddon))
	mux.HandleFunc("DELETE /api/admin/addons/{id}", h.guard.Protect("admin", h.deleteAddon))
	mux.HandleFunc("GET /api/admin/lines/{id}/addons", h.guard.ProtectAny(h.lineAddons))
	mux.HandleFunc("POST /api/admin/lines/{id}/addons", h.guard.ProtectAny(h.addLineAddons))
	mux.HandleFunc("DELETE /api/admin/lines/{id}/addons/{addon}", h.guard.ProtectAny(h.removeLineAddon))
}

// addonView is an add-on with the names of its bouquets (a reseller cannot
// list the bouquets).
type addonView struct {
	store.Package
	Bouquets []packageBouquet `json:"bouquets"`
}

func (h *Handler) listAddons(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var list []store.Package
	var err error
	if p.IsStaff() {
		list, err = h.st.ListAddons(r.Context(), false)
	} else {
		list, err = h.st.AddonsFor(r.Context(), p.Admin, h.guard.TrialDefaults())
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	names, err := h.st.BouquetNames(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := make([]addonView, len(list))
	for i, a := range list {
		out[i] = addonView{Package: a, Bouquets: []packageBouquet{}}
		for _, id := range a.BouquetIDs {
			if name, ok := names[id]; ok {
				out[i].Bouquets = append(out[i].Bouquets, packageBouquet{ID: id, Name: name})
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) saveAddon(w http.ResponseWriter, r *http.Request, id int) {
	var in struct {
		Name           *string        `json:"name"`
		Enabled        *bool          `json:"enabled"`
		Credits        *credit.Amount `json:"credits"` // a month, for resellers; 0 = free
		BouquetIDs     *[]int         `json:"bouquet_ids"`
		FitsPackageIDs *[]int         `json:"fits_package_ids"` // empty = every package
		// The shop: a month in the base currency (0 = not sold there), a
		// price per further currency, the lowest a reseller may ask.
		PriceCents *int           `json:"price_cents"`
		Prices     map[string]int `json:"prices"`
		MinPrices  map[string]int `json:"min_prices"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Name != nil {
		n, ok := cleanName(*in.Name)
		if !ok {
			h.badRequest(w, r, "name is required (max 100 characters)")
			return
		}
		in.Name = &n
	}
	if id == 0 && (in.Name == nil || in.BouquetIDs == nil) {
		h.badRequest(w, r, "name and bouquet_ids are required")
		return
	}
	// without a bouquet it would add nothing and still be paid for
	if in.BouquetIDs != nil && (len(*in.BouquetIDs) == 0 || len(*in.BouquetIDs) > 500) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.addon_needs_bouquet")
		return
	}
	if in.Credits != nil && (*in.Credits < 0 || *in.Credits > credit.Whole(1_000_000)) {
		h.badRequest(w, r, "credits must be 0-1000000")
		return
	}
	if in.FitsPackageIDs != nil {
		all, err := h.st.ListPackages(r.Context(), false)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		// A package it had that was deleted since stays named: the form sends it
		// back, and dropping the last one would make the add-on fit every package.
		var had []int
		if id != 0 {
			if a, err := h.st.AddonByID(r.Context(), id); err == nil {
				had = a.FitsPackageIDs
			}
		}
		fits := slices.Compact(slices.Sorted(slices.Values(*in.FitsPackageIDs)))
		for _, f := range fits {
			// a trial package has test lines, which take no add-on
			if !slices.Contains(had, f) && !slices.ContainsFunc(all, func(p store.Package) bool { return p.ID == f && !p.IsTrial }) {
				h.badRequest(w, r, "fits_package_ids: unknown package "+strconv.Itoa(f))
				return
			}
		}
		in.FitsPackageIDs = &fits
	}
	if in.PriceCents != nil && (*in.PriceCents < 0 || *in.PriceCents > 100_000_00) {
		h.badRequest(w, r, "price_cents: out of range")
		return
	}
	if in.Prices != nil || in.MinPrices != nil { // as a package's (savePackage)
		base := "EUR"
		if cfg, err := h.st.BillingConfig(r.Context()); err == nil {
			base = cfg.Currencies().Base
		}
		var err error
		if in.Prices != nil {
			if in.Prices, err = billing.ValidPrices(in.Prices, base); err != nil {
				h.badRequest(w, r, "prices: "+err.Error())
				return
			}
		}
		if in.MinPrices != nil {
			min, own := in.MinPrices, in.MinPrices[base]
			if in.MinPrices, err = billing.ValidPrices(min, base); err != nil || own < 0 || own > 100_000_00 {
				h.badRequest(w, r, "min_prices: out of range")
				return
			}
			if own > 0 {
				in.MinPrices[base] = own // the minimum in the base currency counts too
			}
		}
	}
	month := store.AddonMonthDays
	a, err := h.st.SavePackage(r.Context(), id, store.PackageInput{Addon: true, Name: in.Name, DurationDays: &month,
		Enabled: in.Enabled, Credits: in.Credits, BouquetIDs: in.BouquetIDs, FitsPackageIDs: in.FitsPackageIDs,
		PriceCents: in.PriceCents, Prices: in.Prices, MinPrices: in.MinPrices})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.BouquetIDs != nil {
		h.c.FlushAccessCache(r.Context()) // the lines that have it watch its bouquets
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, a)
}

func (h *Handler) createAddon(w http.ResponseWriter, r *http.Request) { h.saveAddon(w, r, 0) }

func (h *Handler) updateAddon(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	h.saveAddon(w, r, id)
}

// deleteAddon deletes an add-on no line has: lines paid for theirs, so one
// in use is switched off instead and runs out with them.
func (h *Handler) deleteAddon(w http.ResponseWriter, r *http.Request) {
	id, ok := intID(r)
	if !ok {
		h.badRequest(w, r, "invalid id")
		return
	}
	err := h.st.DeleteAddon(r.Context(), id)
	if errors.Is(err, store.ErrInvalidRef) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.addon_in_use")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// addonPayer is who pays for add-ons in this request and which ones it may
// use, with the list behind the prices. The team pays nothing and may use
// every add-on; a reseller pays its price for those it may sell, nothing on
// an unlimited plan (onPlan; as for its lines).
func (h *Handler) addonPayer(w http.ResponseWriter, r *http.Request, p *adminauth.Principal, onPlan bool) (*store.AddonPayer, []store.Package, bool) {
	pay := &store.AddonPayer{Prices: map[int]credit.Amount{}, ActorID: principalID(r)}
	var list []store.Package
	var err error
	if p.IsStaff() {
		list, err = h.st.ListAddons(r.Context(), false)
	} else {
		if id := p.ID(); !onPlan {
			pay.Account = &id
		}
		list, err = h.st.AddonsFor(r.Context(), p.Admin, h.guard.TrialDefaults())
	}
	if err != nil {
		h.fail(w, r, err)
		return nil, nil, false
	}
	for _, a := range list {
		pay.Prices[a.ID] = a.Credits
	}
	return pay, list, true
}

// linePayer is addonPayer for a request about one line's add-ons.
func (h *Handler) linePayer(w http.ResponseWriter, r *http.Request) (*store.AddonPayer, []store.Package, bool) {
	p, onPlan := principal(r), false
	if !p.IsStaff() {
		plan, ok := h.planAccess(w, r, p.ID(), false)
		if !ok {
			return nil, nil, false
		}
		onPlan = plan != nil
	}
	return h.addonPayer(w, r, p, onPlan)
}

// addonRenewal is what a renewal by p does with the line's add-ons: those in
// only (nil: all) that p may sell are renewed at p's prices.
func (h *Handler) addonRenewal(w http.ResponseWriter, r *http.Request, p *adminauth.Principal, onPlan bool, only *[]int) (*store.AddonRenewal, bool) {
	pay, _, ok := h.addonPayer(w, r, p, onPlan)
	if !ok {
		return nil, false
	}
	minutes, _, err := h.addonRefundMinutes(r)
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return &store.AddonRenewal{AddonPayer: *pay, Only: only, RefundMinutes: minutes}, true
}

// addonRefundMinutes is the refund window for an add-on the caller takes from
// a line. As for a line: only an account that may delete lines gets charges
// back (off: it may still remove the add-on, without a refund).
func (h *Handler) addonRefundMinutes(r *http.Request) (minutes int, off bool, err error) {
	if p := principal(r); !p.IsStaff() {
		rights, err := h.guard.Rights(r.Context(), p)
		if err != nil {
			return 0, false, err
		}
		if !rights.DeleteLines {
			return 0, true, nil
		}
	}
	return h.set.Get().CreditRefundMinutes, false, nil
}

// addonErrors: why an add-on is refused, as the text the caller reads.
var addonErrors = map[string]string{
	store.AddonRestream:    "error.addon_line_restream",
	store.AddonNoPackage:   "error.addon_line_no_package",
	store.AddonTrial:       "error.addon_line_trial",
	store.AddonOff:         "error.addon_line_off",
	store.AddonNotStarted:  "error.addon_line_not_started",
	store.AddonNoEnd:       "error.addon_line_no_end",
	store.AddonExpired:     "error.addon_line_expired",
	store.AddonAllChannels: "error.addon_line_all_channels",
	store.AddonNotAllowed:  "error.addon_not_allowed",
	store.AddonNoFit:       "error.addon_no_fit",
}

func (h *Handler) failAddon(w http.ResponseWriter, r *http.Request, err error) {
	var ae *store.AddonError
	if errors.As(err, &ae) {
		status := http.StatusConflict
		if ae.Reason == store.AddonNotAllowed {
			status = http.StatusForbidden
		}
		httpx.Error(w, r, h.b, status, addonErrors[ae.Reason])
		return
	}
	h.failCredits(w, r, err)
}

// lineAddonQuote is store.AddonQuote for the dialog: Free when the caller
// pays nothing.
type lineAddonQuote struct {
	*store.AddonQuote
	Free bool `json:"free"`
	// RefundOff: removing an add-on gives the caller nothing back, whatever
	// the refund window: its account may not delete lines.
	RefundOff bool `json:"refund_off"`
}

func (h *Handler) lineAddons(w http.ResponseWriter, r *http.Request) {
	u, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	pay, list, ok := h.linePayer(w, r)
	if !ok {
		return
	}
	minutes, refundOff, err := h.addonRefundMinutes(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	q, err := h.st.QuoteAddons(r.Context(), u, list, *pay, minutes)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, lineAddonQuote{AddonQuote: q, Free: pay.Account == nil, RefundOff: refundOff})
}

func (h *Handler) addLineAddons(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	var in struct {
		AddonIDs []int `json:"addon_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if len(in.AddonIDs) == 0 || len(in.AddonIDs) > 50 {
		h.badRequest(w, r, "addon_ids: 1-50 add-ons")
		return
	}
	pay, _, ok := h.linePayer(w, r)
	if !ok {
		return
	}
	added, err := h.st.AddLineAddons(r.Context(), u0.ID, in.AddonIDs, pay)
	if err != nil {
		h.failAddon(w, r, err)
		return
	}
	var charged credit.Amount
	for _, a := range added {
		charged += a.Credits
	}
	h.addonsCharged(r, pay, charged)
	h.addonsChanged(r, u0)
	httpx.JSON(w, http.StatusOK, map[string]any{"line": h.viewOne(r, u0), "added": nonNilAddons(added), "charged": charged})
}

func nonNilAddons(l []store.PaidAddon) []store.PaidAddon {
	if l == nil {
		return []store.PaidAddon{}
	}
	return l
}

// addonsCharged: the low-balance notice after a charge for add-ons.
func (h *Handler) addonsCharged(r *http.Request, pay *store.AddonPayer, charged credit.Amount) {
	if pay.Account != nil && charged > 0 {
		h.creditsCharged(r.Context(), &store.LineCharge{AccountID: *pay.Account, Credits: charged, Balance: pay.Balance})
	}
}

// addonsChanged: the line watches other bouquets now.
func (h *Handler) addonsChanged(r *http.Request, u *store.User) {
	h.c.FlushUserAccess(r.Context(), u.ID)
	_ = h.c.DropUser(r.Context(), u)
	h.hooks.Publish(r.Context(), "line.updated", u.OwnerID, h.lineData(r, u))
}

// lineData is webhooks.LineData with the line's add-ons (addon_ids).
func (h *Handler) lineData(r *http.Request, u *store.User) map[string]any {
	d := webhooks.LineData(u)
	ids := []int{}
	if m, err := h.st.AddonIDs(r.Context(), []int64{u.ID}); err == nil && m[u.ID] != nil {
		ids = m[u.ID]
	}
	d["addon_ids"] = ids
	return d
}

func (h *Handler) removeLineAddon(w http.ResponseWriter, r *http.Request) {
	u0, _, ok := h.scopedLine(w, r)
	if !ok {
		return
	}
	addon, err := strconv.Atoi(r.PathValue("addon"))
	if err != nil || addon <= 0 {
		h.badRequest(w, r, "invalid add-on")
		return
	}
	minutes, _, err := h.addonRefundMinutes(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ended, err := h.st.RemoveLineAddon(r.Context(), u0.ID, addon, minutes, principalID(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.addonsChanged(r, u0)
	httpx.JSON(w, http.StatusOK, map[string]any{"line": h.viewOne(r, u0), "refunded": ended.Refunded})
}

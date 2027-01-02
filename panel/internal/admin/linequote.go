package admin

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// lineQuote is what extending lines with a package, or changing a line's
// package, costs the caller now.
type lineQuote struct {
	Lines        int           `json:"lines"`         // lines the action changes
	NoPackage    int           `json:"no_package"`    // own_package: lines without a package they can be extended with
	NeverExpires int           `json:"never_expires"` // lines an extension leaves as they are
	Skipped      int           `json:"skipped"`       // lines an extension refuses: restream, and for resellers banned ones
	Credits      credit.Amount `json:"credits"`       // the whole price
	Upgrade      credit.Amount `json:"upgrade"`       // the part of it for the time left (a bigger package)
	Upgraded     int           `json:"upgraded"`      // lines that pay such a part
	Free         bool          `json:"free"`          // staff and unlimited plans pay nothing
	// Addons: the part of Credits that renews the lines' add-ons with them
	// (store/addons.go), AddonLines the lines that pay such a part.
	Addons     credit.Amount `json:"addons"`
	AddonLines int           `json:"addon_lines"`
}

// quoteLines prices an action before it is done, with the numbers the action
// itself charges (store.QuoteLines).
//
//	POST /api/admin/lines/quote {ids, action: extend | package, package_id | own_package, addon_ids} → lineQuote
func (h *Handler) quoteLines(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs       []int64 `json:"ids"`
		Action    string  `json:"action"`
		PackageID *int    `json:"package_id"`
		// OwnPackage (extend): each line with the package it has
		OwnPackage bool `json:"own_package"`
		// AddonIDs (extend): the add-ons renewed with the lines (absent: all they have)
		AddonIDs *[]int `json:"addon_ids"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	switch {
	case len(in.IDs) == 0 || len(in.IDs) > maxBulkJob:
		h.badRequest(w, r, "1–"+strconv.Itoa(maxBulkJob)+" ids are required")
		return
	case in.Action != "extend" && in.Action != "package":
		h.badRequest(w, r, "action must be extend or package")
		return
	case in.OwnPackage && in.Action != "extend":
		h.badRequest(w, r, "own_package is for extend")
		return
	case in.PackageID == nil && !in.OwnPackage:
		h.badRequest(w, r, "package_id is required")
		return
	}
	p := principal(r)
	scope, err := h.guard.Scope(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := lineQuote{Free: p.IsStaff()}
	if !out.Free {
		plan, ok := h.planAccess(w, r, p.ID(), false)
		if !ok {
			return
		}
		out.Free = plan != nil
	}
	ids := dedupe(in.IDs)
	if in.Action == "extend" {
		skip, err := h.st.NotExtendable(r.Context(), scope, ids, !p.IsStaff())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		ids = slices.DeleteFunc(ids, func(id int64) bool { return skip[id] })
		out.Skipped = len(skip)
	}
	var addonPrices map[int]credit.Amount // what the caller pays a month for the add-ons it renews
	if in.Action == "extend" && !out.Free {
		pay, _, ok := h.addonPayer(w, r, p, false)
		if !ok {
			return
		}
		addonPrices = pay.Prices
		if in.AddonIDs != nil {
			maps.DeleteFunc(addonPrices, func(id int, _ credit.Amount) bool { return !slices.Contains(*in.AddonIDs, id) })
		}
	}
	groups := map[int][]int64{}
	if in.OwnPackage {
		own, err := h.st.LinePackages(r.Context(), scope, ids)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, id := range ids {
			if pkg, ok := own[id]; ok { // else not the caller's
				groups[pkg] = append(groups[pkg], id)
			}
		}
	} else {
		groups[*in.PackageID] = ids
	}
	for id, ids := range groups {
		pkg, ok := h.quotePackage(w, r, id, p, in.OwnPackage)
		if !ok {
			return
		}
		if pkg == nil {
			out.NoPackage += len(ids)
			continue
		}
		var price credit.Amount // 0: nothing is charged, for the difference neither
		if !out.Free {
			if price, err = h.st.PriceFor(r.Context(), p.ID(), pkg); err != nil {
				h.fail(w, r, err)
				return
			}
		}
		list, err := h.st.QuoteLines(r.Context(), scope, ids, in.Action, pkg, p.ID(), price)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, q := range list {
			if q.NeverExpires && in.Action == "extend" {
				out.NeverExpires++
				continue
			}
			out.Lines++
			out.Credits += q.Total()
			if q.Upgrade > 0 {
				out.Upgrade += q.Upgrade
				out.Upgraded++
			}
		}
		if len(addonPrices) > 0 {
			sum, lines, err := h.st.RenewalAddons(r.Context(), scope, ids, pkg.ID, pkg.DurationDays, addonPrices, in.AddonIDs != nil)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			out.Credits, out.Addons, out.AddonLines = out.Credits+sum, out.Addons+sum, out.AddonLines+lines
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// quotePackage loads a package to price; own (each line's own package): nil
// when a line cannot be extended with it – none, a trial, disabled or not the
// caller's to sell – instead of an answer.
func (h *Handler) quotePackage(w http.ResponseWriter, r *http.Request, id int, p *adminauth.Principal, own bool) (*store.Package, bool) {
	if !own {
		return h.loadPackage(w, r, &id, p)
	}
	if id == 0 {
		return nil, true
	}
	rec := &jobRecorder{header: http.Header{}}
	pkg, ok := h.loadPackage(rec, r, &id, p)
	switch {
	case !ok && rec.status >= http.StatusInternalServerError:
		h.fail(w, r, errors.New("reading a package failed"))
		return nil, false
	case !ok, pkg.IsTrial && !p.IsStaff():
		return nil, true
	}
	return pkg, true
}

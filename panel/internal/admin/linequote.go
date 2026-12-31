package admin

import (
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// lineQuote is what extending lines with a package, or changing a line's
// package, costs the caller now.
type lineQuote struct {
	Lines        int           `json:"lines"`         // lines the action changes
	NeverExpires int           `json:"never_expires"` // lines an extension leaves as they are
	Credits      credit.Amount `json:"credits"`       // the whole price
	Upgrade      credit.Amount `json:"upgrade"`       // the part of it for the time left (a bigger package)
	Upgraded     int           `json:"upgraded"`      // lines that pay such a part
	Free         bool          `json:"free"`          // staff and unlimited plans pay nothing
}

// quoteLines prices an action before it is done, with the numbers the action
// itself charges (store.QuoteLines).
//
//	POST /api/admin/lines/quote {ids, action: extend | package, package_id} → lineQuote
func (h *Handler) quoteLines(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs       []int64 `json:"ids"`
		Action    string  `json:"action"`
		PackageID *int    `json:"package_id"`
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
	case in.PackageID == nil:
		h.badRequest(w, r, "package_id is required")
		return
	}
	p := principal(r)
	pkg, ok := h.loadPackage(w, r, in.PackageID, p)
	if !ok {
		return
	}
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
	var price credit.Amount // 0: nothing is charged, for the difference neither
	if !out.Free {
		if price, err = h.st.PriceFor(r.Context(), p.ID(), pkg); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	list, err := h.st.QuoteLines(r.Context(), scope, dedupe(in.IDs), in.Action, pkg, p.ID(), price)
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
	httpx.JSON(w, http.StatusOK, out)
}

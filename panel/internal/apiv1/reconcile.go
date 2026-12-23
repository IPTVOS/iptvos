package apiv1

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// What the WHMCS module's management needs beyond provisioning: re-linking
// a line to a billing system's service (reconciliation, import) and the
// panel orders on lines that system bills (the "panel charge" check).

// setExternalRef: POST /api/v1/lines/{id}/external-ref {external_ref} – the
// billing system's id of the line ("" clears it). Nothing is charged; the
// id is unique among the account's lines (external_ref_taken).
func (a *API) setExternalRef(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ExternalRef *string `json:"external_ref"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	if in.ExternalRef == nil {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "external_ref is required (\"\" clears it)")
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	if _, ok := a.panel(w, r, a.lines.Update, http.MethodPatch, u.ID, map[string]any{"external_ref": *in.ExternalRef}); ok {
		a.reply(w, r, http.StatusOK, u.ID)
	}
}

// panelOrders: GET /api/v1/lines/panel-orders?after=&limit= – the pending
// and paid panel orders on the caller's lines that have an external_ref, by
// order id a page at a time (limit 1-500, default 100; next_after as for
// lines). A line a billing system manages should never be charged by the
// panel; this lists the ones that were.
func (a *API) panelOrders(w http.ResponseWriter, r *http.Request) {
	after, ok := a.number(w, r, "after", 0, 1<<63-1)
	if !ok {
		return
	}
	limit, ok := a.number(w, r, "limit", 1, 500)
	if !ok {
		return
	}
	scope, err := a.guard.Scope(r.Context(), adminauth.PrincipalFrom(r.Context()))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	list, more, err := a.st.PageLineOrders(r.Context(), scope, after, int(limit))
	if err != nil {
		a.internal(w, r, err)
		return
	}
	var next *int64
	if more {
		next = &list[len(list)-1].ID
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"orders": list, "next_after": next})
}

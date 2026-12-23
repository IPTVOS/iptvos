package admin

import (
	"net/http"
	"strconv"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/ledger"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Credit ledger (owner):
//
//	GET  /api/admin/ledger?account=&reason=&q=&before=&limit=   bookings, newest first
//	GET  /api/admin/ledger/summary                              totals and the last check
//	POST /api/admin/ledger/check                                check the chain and the balances now
func (h *Handler) registerLedger(mux *http.ServeMux) {
	owner := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("owner", f) }
	mux.HandleFunc("GET /api/admin/ledger", owner(h.listLedger))
	mux.HandleFunc("GET /api/admin/ledger/summary", owner(h.ledgerSummary))
	mux.HandleFunc("POST /api/admin/ledger/check", owner(h.checkLedger))
}

// SetLedger enables the ledger check.
func (h *Handler) SetLedger(l *ledger.Service) { h.ledger = l }

func (h *Handler) listLedger(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LedgerFilter{Reason: q.Get("reason"), Search: q.Get("q")}
	if v, err := strconv.ParseInt(q.Get("account"), 10, 64); err == nil {
		f.AccountID = &v
	}
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	rows, err := h.st.Ledger(r.Context(), f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, rows)
}

func (h *Handler) ledgerSummary(w http.ResponseWriter, r *http.Request) {
	t, err := h.st.LedgerTotals(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var last *store.LedgerCheck
	if h.ledger != nil {
		last = h.ledger.Last()
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"totals": t, "check": last, "refund_minutes": h.set.Get().CreditRefundMinutes})
}

func (h *Handler) checkLedger(w http.ResponseWriter, r *http.Request) {
	if h.ledger == nil {
		h.fail(w, r, store.ErrNotFound)
		return
	}
	c, err := h.ledger.Check(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

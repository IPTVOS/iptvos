package admin

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// Reseller reports (team: all resellers; a reseller: itself and its
// sub-resellers):
//
//	GET /api/admin/reseller-reports?from=YYYY-MM-DD&to=YYYY-MM-DD[&format=csv]
//	GET /api/admin/reseller-reports/credits?months=12      credit movement per month
func (h *Handler) registerReports(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/reseller-reports", h.guard.ProtectAny(h.resellerReports))
	mux.HandleFunc("GET /api/admin/reseller-reports/credits", h.guard.ProtectAny(h.creditMonths))
}

// period reads from / to (dates, to inclusive); default: the current month.
func period(r *http.Request) (time.Time, time.Time) {
	now := time.Now().UTC()
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	to := now.Add(24 * time.Hour)
	if t, err := time.Parse("2006-01-02", r.URL.Query().Get("from")); err == nil {
		from = t
	}
	if t, err := time.Parse("2006-01-02", r.URL.Query().Get("to")); err == nil {
		to = t.Add(24 * time.Hour)
	}
	if !to.After(from) {
		to = from.Add(24 * time.Hour)
	}
	return from, to
}

func (h *Handler) resellerReports(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	from, to := period(r)
	list, err := h.st.ResellerReports(r.Context(), scope, from, to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("format") != "csv" {
		httpx.JSON(w, http.StatusOK, map[string]any{"from": from.Format("2006-01-02"), "to": to.Add(-24 * time.Hour).Format("2006-01-02"), "resellers": list})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="resellers-`+from.Format("20060102")+"-"+to.Add(-24*time.Hour).Format("20060102")+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"account", "group", "balance", "credits_in", "credits_used", "credits_to_subresellers", "lines_created", "lines_extended", "lines_active", "lines_total", "paid"})
	for _, x := range list {
		_ = cw.Write([]string{x.Username, x.Group, x.Balance.String(), x.CreditsIn.String(), x.CreditsUsed.String(), x.CreditsOut.String(),
			strconv.Itoa(x.LinesCreated), strconv.Itoa(x.LinesExtended), strconv.Itoa(x.LinesActive), strconv.Itoa(x.LinesTotal),
			strconv.FormatFloat(float64(x.PaidCents)/100, 'f', 2, 64)})
	}
	cw.Flush()
}

func (h *Handler) creditMonths(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	n, _ := strconv.Atoi(r.URL.Query().Get("months"))
	if n < 1 || n > 36 {
		n = 12
	}
	list, err := h.st.CreditMonths(r.Context(), scope, n)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

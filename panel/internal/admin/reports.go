package admin

import (
	"encoding/csv"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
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

// period reads from / to (days of the panel's timezone, to inclusive);
// default: the current month.
func period(r *http.Request, loc *time.Location) (time.Time, time.Time) {
	now := time.Now().In(loc)
	from := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	to := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
	if t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("from"), loc); err == nil {
		from = t
	}
	if t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("to"), loc); err == nil {
		to = t.AddDate(0, 0, 1)
	}
	if !to.After(from) {
		to = from.AddDate(0, 0, 1)
	}
	return from, to
}

func (h *Handler) resellerReports(w http.ResponseWriter, r *http.Request) {
	scope, err := h.guard.Scope(r.Context(), principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	from, to := period(r, h.tz())
	list, err := h.st.ResellerReports(r.Context(), scope, from, to)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("format") != "csv" {
		httpx.JSON(w, http.StatusOK, map[string]any{"from": from.Format("2006-01-02"), "to": to.AddDate(0, 0, -1).Format("2006-01-02"), "resellers": list})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="resellers-`+from.Format("20060102")+"-"+to.AddDate(0, 0, -1).Format("20060102")+`.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"account", "group", "balance", "credits_in", "credits_used", "credits_to_subresellers", "lines_created", "lines_extended", "lines_active", "lines_total", "paid", "paid_currency"})
	for _, x := range list {
		paid := x.Paid
		if len(paid) == 0 {
			paid = []store.MoneySum{{}}
		}
		for i, m := range paid { // a line per currency; the other figures stand in the first, so that sums stay right
			row := []string{x.Username, x.Group, "", "", "", "", "", "", "", ""}
			if i == 0 {
				row = []string{x.Username, x.Group, x.Balance.String(), x.CreditsIn.String(), x.CreditsUsed.String(), x.CreditsOut.String(),
					strconv.Itoa(x.LinesCreated), strconv.Itoa(x.LinesExtended), strconv.Itoa(x.LinesActive), strconv.Itoa(x.LinesTotal)}
			}
			_ = cw.Write(append(row, strconv.FormatFloat(float64(m.Cents)/100, 'f', 2, 64), m.Currency))
		}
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
	list, err := h.st.CreditMonths(r.Context(), scope, n, h.tz().String())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

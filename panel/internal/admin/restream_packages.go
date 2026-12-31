package admin

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/billing"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Restream packages (team; kept apart from the line packages):
//
//	GET    /api/admin/restream-packages
//	POST   /api/admin/restream-packages        {name, max_connections, price_cents (per month), enabled, in_shop, bouquet_ids}
//	PUT    /api/admin/restream-packages/{id}
//	DELETE /api/admin/restream-packages/{id}
func (h *Handler) registerRestreamPackages(mux *http.ServeMux) {
	staff := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/restream-packages", staff(h.listRestreamPackages))
	mux.HandleFunc("POST /api/admin/restream-packages", admin(func(w http.ResponseWriter, r *http.Request) { h.saveRestreamPackage(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/restream-packages/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			h.badRequest(w, r, "invalid id")
			return
		}
		h.saveRestreamPackage(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/restream-packages/{id}", admin(h.deleteRestreamPackage))
}

func (h *Handler) listRestreamPackages(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.ListRestreamPackages(r.Context(), false)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) saveRestreamPackage(w http.ResponseWriter, r *http.Request, id int) {
	var in store.RestreamPackage
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if in.Kind == "" {
		in.Kind = "live"
	}
	in.Name = strings.TrimSpace(in.Name)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 100:
		h.badRequest(w, r, "name is required (max 100 characters)")
		return
	case in.MaxConnections < 1 || in.MaxConnections > 100000:
		h.badRequest(w, r, "max_connections must be 1-100000")
		return
	case in.PriceCents < 1 || in.PriceCents > 100_000_00:
		h.badRequest(w, r, "price_cents (per month) must be 1-10000000")
		return
	case in.Kind != "live" && in.Kind != "vod":
		h.badRequest(w, r, "kind must be live or vod")
		return
	case in.VODDiscount < 0 || in.VODDiscount > 90:
		h.badRequest(w, r, "vod_discount must be 0-90")
		return
	case in.TrialDays < 0 || in.TrialDays > 30:
		h.badRequest(w, r, "trial_days must be 0-30 (0 = sold per month)")
		return
	case !validTranslations(in.Translations) || utf8.RuneCountInString(in.Features) > 2000:
		h.badRequest(w, r, "features or translations too long")
		return
	}
	if in.PeriodDiscounts != nil {
		clean := map[string]int{}
		for k, v := range in.PeriodDiscounts {
			m, err := strconv.Atoi(k)
			if err != nil || m < 2 || !store.ValidPeriod(m) || v < 0 || v > 90 {
				h.badRequest(w, r, "period_discounts: months 2-12 or 24, percent 0-90")
				return
			}
			if v > 0 {
				clean[strconv.Itoa(m)] = v
			}
		}
		in.PeriodDiscounts = clean
	}
	if in.Prices != nil {
		base := "EUR"
		if cfg, err := h.st.BillingConfig(r.Context()); err == nil {
			base = cfg.Currencies().Base
		}
		var err error
		if in.Prices, err = billing.ValidPrices(in.Prices, base); err != nil {
			h.badRequest(w, r, "prices: "+err.Error())
			return
		}
	}
	p, err := h.st.SaveRestreamPackage(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.c.FlushAccessCache(r.Context()) // the package's lines follow its bouquets (store/pkgfollow.go)
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, p)
}

func (h *Handler) deleteRestreamPackage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteRestreamPackage(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

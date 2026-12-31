package billing

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Further currencies and a reseller's own coupons.
//
//	GET  /api/admin/billing/currencies          staff: base currency, exchange table, rounding, live rates
//	PUT  /api/admin/billing/currencies          admin: {fx: {"USD": 1.08}, price_round,
//	                                            live: {"TRY": {live, markup_pct}}, max_move_pct,
//	                                            every_hours: 12 | 24}
//	GET  /api/admin/billing/sell/coupons        reseller account: its coupons (valid in all of its storefronts)
//	POST /api/admin/billing/sell/coupons
//	PUT  /api/admin/billing/sell/coupons/{id}
//	DELETE /api/admin/billing/sell/coupons/{id}
//
// The exchange table is the operator's: a storefront in another currency
// shows each plan at the price set for that currency, else at the base price
// times the rate, rounded to a shop price. A rate is typed by hand, or – a
// currency switched to Live – read by itself from Frankfurter (fxlive.go).

func (s *Service) registerCurrencies(mux *http.ServeMux, guard *adminauth.Service) {
	mux.HandleFunc("GET /api/admin/billing/currencies", guard.Protect("viewer", s.getCurrencies))
	mux.HandleFunc("PUT /api/admin/billing/currencies", guard.Protect("admin", s.putCurrencies))
	s.registerFXLive(mux, guard.Protect)
	res := func(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) {
			p := adminauth.PrincipalFrom(r.Context())
			if p.Admin == nil || !resellerRole(p.Role) {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
			h(w, r, p.ID())
		})
	}
	mux.HandleFunc("GET /api/admin/billing/sell/coupons", res(func(w http.ResponseWriter, r *http.Request, me int64) {
		list, err := s.st.ListCouponsOf(r.Context(), &me)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, list)
	}))
	mux.HandleFunc("POST /api/admin/billing/sell/coupons", res(func(w http.ResponseWriter, r *http.Request, me int64) { s.saveCouponOf(w, r, &me, 0) }))
	mux.HandleFunc("PUT /api/admin/billing/sell/coupons/{id}", res(func(w http.ResponseWriter, r *http.Request, me int64) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			s.bad(w, r, "invalid id")
			return
		}
		s.saveCouponOf(w, r, &me, id)
	}))
	mux.HandleFunc("DELETE /api/admin/billing/sell/coupons/{id}", res(func(w http.ResponseWriter, r *http.Request, me int64) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			s.bad(w, r, "invalid id")
			return
		}
		if err := s.st.DeleteCouponOf(r.Context(), &me, id); err != nil {
			s.Fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

// resellerRole: an account that can run storefronts of its own.
func resellerRole(role string) bool {
	return store.IsResellerRole(role)
}

func (s *Service) currenciesView(r *http.Request) (map[string]any, error) {
	cfg, err := s.st.BillingConfig(r.Context())
	if err != nil {
		return nil, err
	}
	fx := cfg.FX
	if fx == nil {
		fx = map[string]float64{}
	}
	cur := cfg.Currencies()
	live := cfg.FXLive
	if live.Currencies == nil {
		live.Currencies = map[string]store.FXLiveCur{}
	}
	return map[string]any{"base": cur.Base, "fx": fx, "price_round": cfg.PriceRound,
		"currencies": store.StorefrontCurrencies, "rounds": store.PriceRounds,
		"live": live, "every_hours": int(live.Every().Hours()), "hours": store.FXHours, "max_move_default": store.DefaultFXMaxMove}, nil
}

func (s *Service) getCurrencies(w http.ResponseWriter, r *http.Request) {
	out, err := s.currenciesView(r)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) putCurrencies(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Base       string                 `json:"base"` // what the rates are counted from; "" = not checked
		FX         map[string]float64     `json:"fx"`
		PriceRound string                 `json:"price_round"`
		Live       map[string]fxLiveInput `json:"live"`         // nil = unchanged
		MaxMovePct *float64               `json:"max_move_pct"` // nil = unchanged
		EveryHours *int                   `json:"every_hours"`  // nil = unchanged
	}
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	cfg, err := s.st.BillingConfig(r.Context())
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	base := cfg.Currencies().Base
	if in.Base != "" && in.Base != base {
		s.Fail(w, r, store.ErrCurrencyChanged) // a page from before the change
		return
	}
	fx := map[string]float64{}
	for cur, rate := range in.FX {
		cur = strings.ToUpper(strings.TrimSpace(cur))
		if cur == base || rate == 0 {
			continue
		}
		if !knownCurrency(cur) {
			s.bad(w, r, "unknown currency "+cur)
			return
		}
		// a rate is a plain factor: anything far off is a typing mistake
		if rate < 0.0001 || rate > 100000 {
			s.bad(w, r, "the rate of "+cur+" is out of range")
			return
		}
		fx[cur] = rate
	}
	if in.PriceRound == "" {
		in.PriceRound = "99"
	}
	ok := false
	for _, m := range store.PriceRounds {
		ok = ok || m == in.PriceRound
	}
	if !ok {
		s.bad(w, r, "price_round must be one of "+strings.Join(store.PriceRounds, ", "))
		return
	}
	live, needFetch, msg := mergeLive(cfg.FXLive, in.Live, in.MaxMovePct, in.EveryHours, fx, base)
	if msg != "" {
		s.bad(w, r, msg)
		return
	}
	if err := s.st.SaveCurrencies(r.Context(), base, live, fx, in.PriceRound); err != nil {
		s.Fail(w, r, err)
		return
	}
	if needFetch {
		// a currency just switched to live: its first rate now, not tomorrow
		if _, err := s.RefreshRates(r.Context(), true); err != nil && !errors.Is(err, errNoLive) {
			s.log.Warn("log.fx_failed", "error", err.Error())
		}
	}
	if s.fronts != nil {
		s.fronts.Invalidate()
	}
	s.getCurrencies(w, r)
}

func knownCurrency(cur string) bool {
	for _, c := range store.StorefrontCurrencies {
		if c == cur {
			return true
		}
	}
	return false
}

// ValidPrices checks a price list by currency ({"USD": 1600}): known
// currencies other than the base, amounts in a sane range. Zero entries are
// dropped.
func ValidPrices(prices map[string]int, base string) (map[string]int, error) {
	out := map[string]int{}
	for cur, cents := range prices {
		cur = strings.ToUpper(strings.TrimSpace(cur))
		if cents == 0 {
			continue
		}
		if cur == base {
			continue // the base price is price_cents
		}
		if !knownCurrency(cur) {
			return nil, errors.New("unknown currency " + cur)
		}
		if cents < 0 || cents > 100_000_00 {
			return nil, errors.New("the price in " + cur + " is out of range")
		}
		out[cur] = cents
	}
	return out, nil
}

// validCoupon checks a coupon of a seller (nil = the operator) before it is
// saved; "" = fine.
func validCoupon(in *store.Coupon, owner *int64) string {
	in.Code = NormCode(in.Code)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.OwnerID = owner
	switch {
	case !couponRe.MatchString(in.Code):
		return "the code needs 3-40 letters, digits, - or _"
	case in.Kind != "percent" && in.Kind != "fixed":
		return "kind must be percent or fixed"
	case in.Value < 1 || (in.Kind == "percent" && in.Value > 100) || in.Value > 100_000_00:
		return "value out of range"
	case in.Scope != "all" && in.Scope != "credits" && in.Scope != "renew" && in.Scope != "shop":
		return "scope must be all, credits, renew or shop"
	case in.MaxUses < 0 || utf8.RuneCountInString(in.Note) > 200:
		return "invalid value"
	case in.Currency != "" && !currencyRe.MatchString(in.Currency):
		return "currency must be a code like EUR"
	}
	if in.Kind == "percent" {
		in.Currency = ""
	}
	if owner != nil {
		// a reseller's coupons are for its storefronts: new lines and renewals
		if in.Scope == "credits" {
			return "scope must be all, renew or shop"
		}
		if in.Kind == "fixed" && !knownCurrency(in.Currency) {
			return "a fixed amount needs its currency"
		}
	}
	return ""
}

func (s *Service) saveCouponOf(w http.ResponseWriter, r *http.Request, owner *int64, id int) {
	var in store.Coupon
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if msg := validCoupon(&in, owner); msg != "" {
		s.bad(w, r, msg)
		return
	}
	c, err := s.st.SaveCoupon(r.Context(), id, in)
	if errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.coupon_exists")
		return
	}
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, c)
}

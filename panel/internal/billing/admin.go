package billing

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Panel endpoints:
//
//	GET    /api/admin/billing                  staff: setup
//	PUT    /api/admin/billing                  staff: save setup
//	GET    /api/admin/billing/packs            staff: the operator's credit packs · reseller accounts: the packs
//	                                           on sale by the account above them (or the operator) and its offer
//	POST   /api/admin/billing/packs            staff
//	PATCH  /api/admin/billing/packs/{id}       staff
//	DELETE /api/admin/billing/packs/{id}       staff
//	POST   /api/admin/billing/buy              reseller account: {pack_id, method} -> order (checkout_url for 11Pay)
//	GET    /api/admin/billing/orders[?all=1]   staff: the operator's orders (all = also the resellers' sales) ·
//	                                           reseller accounts: their purchases and their lines' orders
//	GET    /api/admin/billing/orders/{ref}     the order after paying (checks 11Pay): buyer, seller or staff
//	POST   /api/admin/billing/orders/{id}/check staff: ask 11Pay again
//	POST   /api/billing/11pay/webhook/{connection} 11Pay of the operator or a reseller account (signed)
//
// Selling credits to the accounts below (see seller.go): /api/admin/billing/sell…

// Register adds the panel endpoints and the webhook.
func (s *Service) Register(mux *http.ServeMux, guard *adminauth.Service) {
	s.rights = guard.Rights
	staff := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("viewer", h) }
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /api/admin/billing/11pay", staff(func(w http.ResponseWriter, r *http.Request) { s.pay11Setup(w, r, nil) }))
	}
	mux.HandleFunc("POST "+pay11HookPath+"{connection}", s.pay11Webhook)
	mux.HandleFunc("GET /api/admin/billing", staff(s.getSetup))
	mux.HandleFunc("PUT /api/admin/billing", staff(s.putSetup))
	mux.HandleFunc("GET /api/admin/billing/packs", guard.ProtectAny(s.listPacks))
	mux.HandleFunc("POST /api/admin/billing/packs", staff(s.createPack))
	mux.HandleFunc("PATCH /api/admin/billing/packs/{id}", staff(s.updatePack))
	mux.HandleFunc("DELETE /api/admin/billing/packs/{id}", staff(s.deletePack))
	mux.HandleFunc("POST /api/admin/billing/buy", guard.ProtectAny(s.buy))
	mux.HandleFunc("GET /api/admin/billing/orders", guard.ProtectAny(s.listOrders))
	mux.HandleFunc("GET /api/admin/billing/orders/{ref}", guard.ProtectAny(s.getOrder))
	mux.HandleFunc("POST /api/admin/billing/orders/{id}/check", staff(s.checkOrder))
	s.registerExtra(mux, guard)
	s.registerRewards(mux, guard)
	s.registerShopOptions(mux, guard)
	s.registerSeller(mux, guard)
	s.registerCurrencies(mux, guard)
}

func decode(w http.ResponseWriter, r *http.Request, v any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func (s *Service) bad(w http.ResponseWriter, r *http.Request, msg string) {
	httpx.Error(w, r, s.b, http.StatusBadRequest, "error.bad_request", "detail", msg)
}

// Fail answers an error of the billing service.
func (s *Service) Fail(w http.ResponseWriter, r *http.Request, err error) {
	var ie *InputError
	switch {
	case errors.As(err, &ie):
		s.bad(w, r, ie.Msg)
	case errors.Is(err, ErrBilledExternally):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.billed_externally")
	case errors.Is(err, ErrNotConfigured), errors.Is(err, ErrNotOffered):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.billing_not_offered")
	case errors.Is(err, ErrNotPaid):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.order_not_paid")
	case errors.Is(err, ErrLineOff):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.renew_line_off")
	case errors.Is(err, store.ErrNeverExpires):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.renew_never_expires")
	case errors.Is(err, store.ErrRewardBalance):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.reward_balance")
	case errors.Is(err, ErrTrialUsed):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.trial_used")
	case errors.Is(err, ErrTrialsFull):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.trials_full")
	case errors.Is(err, ErrTrialEmail):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.trial_email")
	case errors.Is(err, ErrLineKind):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.package_line_kind")
	case errors.Is(err, ErrFirstOnly):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.first_order_only")
	case errors.Is(err, ErrCoupon):
		httpx.Error(w, r, s.b, http.StatusUnprocessableEntity, "error.coupon_invalid")
	case errors.Is(err, ErrMethod):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.payment_method")
	case errors.Is(err, ErrTooMany):
		httpx.Error(w, r, s.b, http.StatusTooManyRequests, "error.rate_limited")
	case errors.Is(err, ErrSellerCredits), errors.Is(err, store.ErrInsufficientCredits):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.seller_no_credits")
	case errors.Is(err, store.ErrCurrencyChanged):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.currency_changed")
	case errors.Is(err, store.ErrConflict):
		httpx.Error(w, r, s.b, http.StatusConflict, "error.stb_mac_taken")
	case errors.Is(err, store.ErrNotFound):
		httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
	case errors.Is(err, errPay11):
		httpx.Error(w, r, s.b, http.StatusBadGateway, "error.billing_provider")
	default:
		s.log.Error("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
		httpx.Error(w, r, s.b, http.StatusInternalServerError, "error.internal")
	}
}

// Base is the scheme + host the request came in on.
func Base(r *http.Request) string { return httpx.Scheme(r) + "://" + r.Host }

func (s *Service) getSetup(w http.ResponseWriter, r *http.Request) {
	setup, err := s.Setup(r.Context())
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, setup)
}

func (s *Service) putSetup(w http.ResponseWriter, r *http.Request) {
	var in SetupInput
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	setup, err := s.SaveSetup(r.Context(), in)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"setup": setup})
}

func (s *Service) listPacks(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	if p.IsStaff() {
		list, err := s.st.ListCreditPacks(r.Context(), nil, false)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"packs": list, "offer": s.Offer(r.Context()), "can_buy": false})
		return
	}
	// A reseller account buys from the account above it (or the operator).
	seller := sellerOf(p)
	off := s.OfferFor(r.Context(), seller)
	list := []store.CreditPack{}
	canBuy := off.CreditsEnabled && store.IsResellerRole(p.Role)
	if canBuy {
		var err error
		if list, err = s.st.ListCreditPacks(r.Context(), seller, true); err != nil {
			s.Fail(w, r, err)
			return
		}
	}
	var from map[string]any
	if seller != nil {
		if a, err := s.st.AdminByID(r.Context(), *seller); err == nil {
			from = map[string]any{"id": a.ID, "name": a.Username, "company": a.Company}
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"packs": list, "offer": off, "can_buy": canBuy, "seller": from})
}

type packInput struct {
	Name       *string        `json:"name"`
	Credits    *credit.Amount `json:"credits"`
	PriceCents *int           `json:"price_cents"`
	Enabled    *bool          `json:"enabled"`
}

func (s *Service) savePack(w http.ResponseWriter, r *http.Request, id int) {
	s.savePackOf(w, r, nil, id)
}

// savePackOf saves a pack of a seller (nil = the operator).
func (s *Service) savePackOf(w http.ResponseWriter, r *http.Request, owner *int64, id int) {
	var in packInput
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || utf8.RuneCountInString(n) > 100 {
			s.bad(w, r, "name is required (max 100 characters)")
			return
		}
		in.Name = &n
	}
	if id == 0 && (in.Name == nil || in.Credits == nil || in.PriceCents == nil) {
		s.bad(w, r, "name, credits and price_cents are required")
		return
	}
	if in.Credits != nil && (*in.Credits < credit.Min || *in.Credits > credit.Whole(1_000_000)) {
		s.bad(w, r, "credits must be 1-1000000")
		return
	}
	if in.PriceCents != nil && (*in.PriceCents < 1 || *in.PriceCents > 100_000_00) {
		s.bad(w, r, "price_cents must be 1-10000000")
		return
	}
	p, err := s.st.SaveCreditPack(r.Context(), owner, id, store.CreditPackInput{Name: in.Name, Credits: in.Credits, PriceCents: in.PriceCents, Enabled: in.Enabled})
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, p)
}

func (s *Service) createPack(w http.ResponseWriter, r *http.Request) { s.savePack(w, r, 0) }

func (s *Service) updatePack(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	s.savePack(w, r, id)
}

func (s *Service) deletePack(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	if err := s.st.DeleteCreditPack(r.Context(), nil, id); err != nil {
		s.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// buy: a reseller account buys a credit pack from the account directly above
// it (a top-level reseller from the operator).
func (s *Service) buy(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	if p.Admin == nil || !store.IsResellerRole(p.Role) {
		httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in struct {
		PackID int    `json:"pack_id"`
		Coupon string `json:"coupon"`
		Method string `json:"method"`
	}
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	o, err := s.BuyCredits(r.Context(), p.ID(), sellerOf(p), in.PackID, Pay{Coupon: in.Coupon, Method: in.Method}, Base(r), httpx.ClientIP(r))
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, o)
}

// orderPage reads the filters of an order list: status, and limit and before
// (an order id) for the older ones. Newest first; without limit the last 200.
func orderPage(r *http.Request) store.OrderFilter {
	q := r.URL.Query()
	f := store.OrderFilter{Status: q.Get("status")}
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	f.BeforeID, _ = strconv.ParseInt(q.Get("before"), 10, 64)
	return f
}

// listOrders: staff see the operator's orders (all=1: also the resellers'
// sales), reseller accounts their purchases and their lines' orders.
func (s *Service) listOrders(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	f := orderPage(r)
	f.AllSellers = r.URL.Query().Get("all") == "1"
	if !p.IsStaff() {
		f.AccountIDs, f.AllSellers = []int64{p.ID()}, true
	}
	list, err := s.st.ListOrders(r.Context(), f)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	if !s.ordersFor(w, r, list) {
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// ordersFor makes orders what the caller may read: an account whose
// permissions hide line passwords gets the orders of new lines without what
// opens their order page (store.Order.WithoutAccess). It writes the error.
func (s *Service) ordersFor(w http.ResponseWriter, r *http.Request, list []store.Order) bool {
	p := adminauth.PrincipalFrom(r.Context())
	if p == nil || p.IsStaff() || s.rights == nil { // no principal: not a request of the panel (the guard sets one)
		return true
	}
	rights, err := s.rights(r.Context(), p)
	if err != nil {
		s.Fail(w, r, err)
		return false
	}
	if !rights.SeePasswords {
		for i := range list {
			list[i] = list[i].WithoutAccess()
		}
	}
	return true
}

// orderFor answers with one order as the caller may read it (ordersFor).
func (s *Service) orderFor(w http.ResponseWriter, r *http.Request, o *store.Order) {
	one := []store.Order{*o}
	if s.ordersFor(w, r, one) {
		httpx.JSON(w, http.StatusOK, one[0])
	}
}

func (s *Service) getOrder(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	o, err := s.st.OrderByRef(r.Context(), r.PathValue("ref"))
	if err == nil && !p.IsStaff() && (o.AccountID == nil || *o.AccountID != p.ID()) && (o.SellerID == nil || *o.SellerID != p.ID()) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	s.orderFor(w, r, s.CheckOrder(r.Context(), o))
}

func (s *Service) checkOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	o, err := s.st.OrderByID(r.Context(), id)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	s.checked.Delete(o.ID)
	httpx.JSON(w, http.StatusOK, s.CheckOrder(r.Context(), o))
}

// sellerOf is who sells credits to a reseller account: the account above
// it, or nil = the operator.
func sellerOf(p *adminauth.Principal) *int64 {
	if p.Admin == nil {
		return nil
	}
	return p.Admin.ParentID
}

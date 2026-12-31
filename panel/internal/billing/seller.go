package billing

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A reseller account with accounts below it sells credits to the accounts
// directly below it: its own prices (credit packs), its own 11Pay
// store and/or manual payment. On payment the credits move from its balance
// to the buyer, so it can only sell what it has.
//
//	GET    /api/admin/billing/sell                      its setup
//	PUT    /api/admin/billing/sell                      save: currency, credits on/off, manual payment,
//	                                                    seller_shop (its storefronts sell lines)
//	GET    /api/admin/billing/sell/packs                its credit packs
//	POST   /api/admin/billing/sell/packs                {name, credits, price_cents}
//	PATCH  /api/admin/billing/sell/packs/{id}
//	DELETE /api/admin/billing/sell/packs/{id}
//	GET    /api/admin/billing/sell/orders               orders of its buyers
//	POST   /api/admin/billing/sell/orders/{id}/confirm  manual payment received: deliver
//	POST   /api/admin/billing/sell/orders/{id}/cancel   manual order not paid
//	POST   /api/admin/billing/sell/orders/{id}/deliver  deliver a paid order again (it failed: not enough credits)
//	POST   /api/admin/billing/sell/orders/{id}/check    ask its 11Pay again
//	GET    /api/admin/billing/sell/margin               figures of the margin calculator (cost per credit, sales)
func (s *Service) registerSeller(mux *http.ServeMux, guard *adminauth.Service) {
	sel := func(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) {
			p := adminauth.PrincipalFrom(r.Context())
			if p.Admin == nil || !store.IsResellerRole(p.Role) {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
			h(w, r, p.ID())
		})
	}
	// The payment setup and the orders are every reseller account's (its
	// storefronts sell lines through them); its credit packs are bought by
	// the accounts directly below it.
	any := func(h func(http.ResponseWriter, *http.Request, int64)) http.HandlerFunc {
		return guard.ProtectAny(func(w http.ResponseWriter, r *http.Request) {
			p := adminauth.PrincipalFrom(r.Context())
			if p.Admin == nil || !resellerRole(p.Role) {
				httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
				return
			}
			h(w, r, p.ID())
		})
	}
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /api/admin/billing/sell/11pay", any(func(w http.ResponseWriter, r *http.Request, id int64) { s.pay11Setup(w, r, &id) }))
	}
	mux.HandleFunc("GET /api/admin/billing/sell", any(s.sellSetup))
	mux.HandleFunc("PUT /api/admin/billing/sell", any(s.sellSaveSetup))
	mux.HandleFunc("GET /api/admin/billing/sell/packs", sel(s.sellPacks))
	mux.HandleFunc("POST /api/admin/billing/sell/packs", sel(func(w http.ResponseWriter, r *http.Request, me int64) { s.savePackOf(w, r, &me, 0) }))
	mux.HandleFunc("PATCH /api/admin/billing/sell/packs/{id}", sel(s.sellUpdatePack))
	mux.HandleFunc("DELETE /api/admin/billing/sell/packs/{id}", sel(s.sellDeletePack))
	mux.HandleFunc("GET /api/admin/billing/sell/orders", any(s.sellOrders))
	mux.HandleFunc("GET /api/admin/billing/sell/margin", sel(s.sellMargin))
	mux.HandleFunc("POST /api/admin/billing/sell/orders/{id}/{action}", any(s.sellOrderAction))
}

func (s *Service) sellSetup(w http.ResponseWriter, r *http.Request, me int64) {
	setup, err := s.SetupFor(r.Context(), &me)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, setup)
}

func (s *Service) sellSaveSetup(w http.ResponseWriter, r *http.Request, me int64) {
	var in SetupInput
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	setup, err := s.SaveSetupFor(r.Context(), &me, in)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"setup": setup})
}

func (s *Service) sellPacks(w http.ResponseWriter, r *http.Request, me int64) {
	list, err := s.st.ListCreditPacks(r.Context(), &me, false)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"packs": list, "offer": s.OfferFor(r.Context(), &me)})
}

func (s *Service) sellUpdatePack(w http.ResponseWriter, r *http.Request, me int64) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	s.savePackOf(w, r, &me, id)
}

func (s *Service) sellDeletePack(w http.ResponseWriter, r *http.Request, me int64) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	if err := s.st.DeleteCreditPack(r.Context(), &me, id); err != nil {
		s.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) sellOrders(w http.ResponseWriter, r *http.Request, me int64) {
	f := orderPage(r)
	f.SellerID = &me
	list, err := s.st.ListOrders(r.Context(), f)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (s *Service) sellOrderAction(w http.ResponseWriter, r *http.Request, me int64) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	ctx := r.Context()
	switch r.PathValue("action") {
	case "confirm":
		o, err := s.ConfirmManualBy(ctx, &me, id)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, o)
	case "cancel":
		if err := s.CancelManualBy(ctx, &me, id); err != nil {
			s.Fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case "deliver":
		s.deliverAgain(w, r, &me, id)
	case "check":
		o, err := s.st.OrderByID(ctx, id)
		if err == nil && (o.SellerID == nil || *o.SellerID != me) {
			err = store.ErrNotFound
		}
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		s.checked.Delete(o.ID)
		httpx.JSON(w, http.StatusOK, s.CheckOrder(ctx, o))
	default:
		httpx.Error(w, r, s.b, http.StatusNotFound, "error.not_found")
	}
}

func (s *Service) sellMargin(w http.ResponseWriter, r *http.Request, me int64) {
	m, err := s.st.SellerMarginOf(r.Context(), me)
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	if m.Currency == "" {
		if cfg, err := s.configFor(r.Context(), &me); err == nil {
			m.Currency = cfg.Currency
		}
	}
	httpx.JSON(w, http.StatusOK, m)
}

// deliverAgain delivers a paid order of a seller (nil = the operator) that
// failed again: a reseller lacked credits, a MAG box was taken, a package was
// gone. FulfilOrder delivers an order once, however often this is asked.
func (s *Service) deliverAgain(w http.ResponseWriter, r *http.Request, seller *int64, id int64) {
	ctx := r.Context()
	o, err := s.st.OrderByID(ctx, id)
	if err == nil && (!sameID(o.SellerID, seller) || o.BySeller != (seller != nil)) {
		err = store.ErrNotFound
	}
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	err = s.retryDelivery(ctx, o)
	fresh, readErr := s.st.OrderByID(ctx, id)
	switch {
	case err == nil && readErr == nil && fresh.Status == "paid":
		httpx.JSON(w, http.StatusOK, fresh)
	case errors.Is(err, store.ErrInsufficientCredits):
		s.Fail(w, r, ErrSellerCredits)
	case err == nil:
		s.Fail(w, r, errors.Join(readErr, ErrNotPaid))
	case errors.Is(err, ErrNotOffered), errors.Is(err, ErrNotPaid), errors.Is(err, ErrNotConfigured), errors.Is(err, store.ErrConflict), errors.Is(err, errPay11), readErr != nil:
		s.Fail(w, r, err)
	case errors.Is(err, store.ErrRewardBalance):
		s.Fail(w, r, err)
	default: // what is in the way (a deleted package …) is on the order
		httpx.Error(w, r, s.b, http.StatusConflict, "error.order_not_delivered", "reason", strings.TrimPrefix(fresh.Error, notDelivered))
	}
}

// Failed includes both a failed invoice creation and a paid delivery failure.
// For gateway orders always confirm settlement again, even after a top-up.
func (s *Service) retryDelivery(ctx context.Context, o *store.Order) error {
	if o.Status != "failed" {
		return ErrNotOffered
	}
	switch o.Method {
	case "11pay":
		return s.check(ctx, o)
	case "manual", "free":
		return s.fulfilPaid(ctx, o, o.PaidCents)
	default:
		return ErrNotOffered
	}
}

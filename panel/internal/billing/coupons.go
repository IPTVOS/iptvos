package billing

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

var couponRe = regexp.MustCompile(`^[A-Z0-9_-]{3,40}$`)

// NormCode is the stored form of a coupon code.
func NormCode(code string) string { return strings.ToUpper(strings.TrimSpace(code)) }

// couponFor checks a code for an order of scope and buyer; it returns the
// coupon and the discount on amount.
func (s *Service) couponFor(ctx context.Context, code, scope string, amount int, o *store.Order) (*store.Coupon, int, error) {
	// A coupon belongs to its seller: the operator's work on the operator's
	// sales, a reseller's in every storefront of that reseller.
	c, err := s.st.CouponByCodeOf(ctx, o.SellerID, NormCode(code))
	if err != nil {
		return nil, 0, ErrCoupon
	}
	if !c.Enabled || (c.Scope != "all" && c.Scope != scope) || (c.ValidUntil != nil && time.Now().After(*c.ValidUntil)) ||
		(c.MaxUses > 0 && c.Used >= c.MaxUses) {
		return nil, 0, ErrCoupon
	}
	if c.MaxUses > 0 || c.OncePerBuyer { // as the order counts them: open orders hold a use
		pending, used, err := s.st.CouponUsedBy(ctx, c.ID, o.AccountID, o.CustomerID, o.UserID)
		if err != nil {
			return nil, 0, err
		}
		if (c.MaxUses > 0 && c.Used+pending >= c.MaxUses) || (c.OncePerBuyer && used) {
			return nil, 0, ErrCoupon
		}
	}
	d := c.Value
	if c.Kind == "percent" {
		d = (amount*c.Value + 50) / 100
	} else if o.Currency != "" && c.Currency != o.Currency {
		// A fixed amount is in the coupon's currency ("" = the operator's base
		// currency): in another one the operator's is converted, a reseller's
		// does not apply.
		cur := s.Currencies(ctx)
		if c.OwnerID != nil || (c.Currency != "" && c.Currency != cur.Base) {
			return nil, 0, ErrCoupon
		}
		if o.Currency != cur.Base {
			v, ok := cur.ConvertExact(c.Value, o.Currency)
			if !ok {
				return nil, 0, ErrCoupon
			}
			d = v
		}
	}
	return c, min(d, amount), nil
}

// applyCoupon lowers the order's amount (nothing for an empty code).
func (s *Service) applyCoupon(ctx context.Context, o *store.Order, scope, code string) error {
	if strings.TrimSpace(code) == "" {
		return nil
	}
	c, d, err := s.couponFor(ctx, code, scope, o.AmountCents, o)
	if err != nil {
		return err
	}
	o.CouponID, o.DiscountCents, o.CouponPercent = &c.ID, d, c.Kind == "percent"
	o.AmountCents -= d
	return nil
}

// Quote is the price of a purchase with a coupon (for the checkout page).
type Quote struct {
	Valid    bool `json:"valid"`
	Price    int  `json:"price_cents"`
	Discount int  `json:"discount_cents"`
	Total    int  `json:"total_cents"`
}

// QuoteCoupon prices a purchase: scope credits (packID), renew or shop (pkgID).
func (s *Service) QuoteCoupon(ctx context.Context, code, scope string, id int, buyer store.Order) Quote {
	price := 0
	switch scope {
	case "credits":
		if p, err := s.st.CreditPackByID(ctx, id); err == nil && p.Enabled && sameID(p.OwnerID, buyer.SellerID) {
			price = p.PriceCents
		}
	default:
		if p, err := s.shopPackage(ctx, id); err == nil {
			price = p.PriceCents
		}
	}
	q := Quote{Price: price, Total: price}
	if price == 0 || (scope == "credits" && buyer.SellerID != nil) { // no coupons on a reseller's credit packs (open)
		return q
	}
	if buyer.Currency == "" { // these prices are in the base currency
		buyer.Currency = s.Currencies(ctx).Base
	}
	if _, d, err := s.couponFor(ctx, code, scope, price, &buyer); err == nil {
		q.Valid, q.Discount, q.Total = true, d, price-d
	}
	return q
}

// ---- manual payments --------------------------------------------------------------------

// byHand: orders the seller settles itself – manual ones, and open ones of
// BTCPay, which the panel no longer asks (removed in 2.0.2).
func byHand(o *store.Order) bool {
	return o.Status != "paid" && (o.Method == "manual" || o.Method == "btcpay")
}

// ConfirmManual delivers a manual order the team received the money for.
func (s *Service) ConfirmManual(ctx context.Context, id int64) (*store.Order, error) {
	return s.ConfirmManualBy(ctx, nil, id)
}

// ConfirmManualBy confirms a manual order of a seller (nil = the operator);
// an order of another seller is not found. A failed order (the seller had
// not enough credits) can be confirmed again.
func (s *Service) ConfirmManualBy(ctx context.Context, seller *int64, id int64) (*store.Order, error) {
	o, err := s.st.OrderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !sameID(o.SellerID, seller) || o.BySeller != (seller != nil) {
		return nil, store.ErrNotFound
	}
	if !byHand(o) {
		return nil, ErrNotOffered
	}
	if err := s.fulfil(ctx, o); err != nil {
		return nil, err
	}
	return s.st.OrderByID(ctx, id)
}

// CancelManual closes a manual order that was not paid.
func (s *Service) CancelManual(ctx context.Context, id int64) error {
	return s.CancelManualBy(ctx, nil, id)
}

// CancelManualBy cancels a manual order of a seller (nil = the operator).
func (s *Service) CancelManualBy(ctx context.Context, seller *int64, id int64) error {
	o, err := s.st.OrderByID(ctx, id)
	if err != nil {
		return err
	}
	if !sameID(o.SellerID, seller) || o.BySeller != (seller != nil) {
		return store.ErrNotFound
	}
	if !byHand(o) {
		return ErrNotOffered
	}
	return s.closeOrder(ctx, o, "invalid", "cancelled")
}

// manualOrderDays: an open manual order nobody paid closes after a week
// (owner, 31 Dec 2026). The seller can still confirm it when the money comes.
const manualOrderDays = 7

func (s *Service) closeUnpaidManual(ctx context.Context) error {
	return s.st.CloseOldManualOrders(ctx, manualOrderDays*24*time.Hour, "not paid within "+strconv.Itoa(manualOrderDays)+" days")
}

// CancelOwn cancels an open manual order for its buyer. An order open at
// 11Pay is not cancelled: it can still be paid there.
func (s *Service) CancelOwn(ctx context.Context, o *store.Order) error {
	closed, err := s.st.CloseManualOrder(ctx, o.ID, "invalid", "cancelled by the customer")
	if err == nil && !closed {
		return ErrNotOffered
	}
	return err
}

// ---- renewal reminders --------------------------------------------------------------------

// sendReminders mails customers whose lines expire within the configured
// days, with a link to renew (once per line, expiry date and step).
func (s *Service) sendReminders(ctx context.Context) {
	cfg, err := s.st.BillingConfig(ctx)
	if err != nil || cfg.ReminderDays <= 0 || s.mail == nil || !s.mail.Enabled() {
		return
	}
	list, err := s.st.LinesToRemind(ctx, append([]int{cfg.ReminderDays}, cfg.ReminderAgain...), cfg.ReminderTrialHours)
	if err != nil {
		return
	}
	for _, l := range list {
		lang := s.b.Resolve(l.Lang)
		t := func(k string, args ...string) string { return s.b.T(lang, k, args...) }
		link := s.webURL() + "/account/lines/" + strconv.FormatInt(l.UserID, 10)
		at := s.renewLink(ctx, l.UserID, link)
		vals := map[string]string{"line.username": l.Username, "line.expires": l.ExpDate.In(s.set.Get().Location()).Format("2006-01-02"), "link": link,
			"customer.name": l.Name, "customer.email": l.Email}
		if at != "" {
			vals["link"], vals["renew"] = at, "yes"
		}
		if done, err := s.sendTemplate(ctx, "reminder", lang, l.Email, vals); done {
			if err != nil {
				s.log.Warn("log.billing_mail_failed", "order", "reminder "+l.Username, "error", err.Error())
				continue
			}
			_ = s.st.MarkReminded(ctx, l.UserID, l.ExpDate)
			continue
		}
		var b strings.Builder
		b.WriteString(t("mail.reminder_text", "name", s.serverName(), "line", l.Username, "date", l.ExpDate.In(s.set.Get().Location()).Format("2006-01-02")) + "\n\n")
		if at != "" {
			b.WriteString(t("mail.reminder_renew") + "\n" + at + "\n")
		} else {
			b.WriteString(t("mail.reminder_contact") + "\n" + link + "\n")
		}
		err := s.mail.Send(ctx, mailer.Message{Category: "reminder", To: l.Email, Subject: t("mail.reminder_subject", "name", s.serverName(), "line", l.Username), Text: b.String()})
		if err != nil {
			s.log.Warn("log.billing_mail_failed", "order", "reminder "+l.Username, "error", err.Error())
			continue
		}
		_ = s.st.MarkReminded(ctx, l.UserID, l.ExpDate)
	}
}

// renewLink is where the line is renewed: its page in the customer area
// (link) when the panel sells its renewal, the other shop that bills it, or
// "" when it cannot be renewed by the customer.
func (s *Service) renewLink(ctx context.Context, id int64, link string) string {
	u, err := s.st.UserByID(ctx, id)
	if err != nil {
		return ""
	}
	if s.LineBilledExternally(ctx, u) {
		return s.RenewURLFor(ctx, u)
	}
	off := s.OfferForLine(ctx, u)
	if !s.CanRenewLine(ctx, u) || (u.Kind == "restream" && !off.Restream) || (u.Kind != "restream" && !off.RenewEnabled) {
		return ""
	}
	return link + "?renew=1"
}

// ---- panel endpoints ---------------------------------------------------------------------

// GET    /api/admin/billing/coupons                staff
// POST   /api/admin/billing/coupons                staff
// PUT    /api/admin/billing/coupons/{id}           staff
// DELETE /api/admin/billing/coupons/{id}           staff
// POST   /api/admin/billing/quote                  {code, pack_id}: price of a credit pack with a coupon (resellers)
// POST   /api/admin/billing/orders/{id}/confirm    staff: a manual payment arrived
// POST   /api/admin/billing/orders/{id}/cancel     staff: close an unpaid manual order
// POST   /api/admin/billing/orders/{id}/deliver    staff: deliver a paid order again that failed
func (s *Service) registerExtra(mux *http.ServeMux, guard *adminauth.Service) {
	staff := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("viewer", h) }
	mux.HandleFunc("GET /api/admin/billing/coupons", staff(s.listCoupons))
	mux.HandleFunc("POST /api/admin/billing/coupons", staff(func(w http.ResponseWriter, r *http.Request) { s.saveCoupon(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/billing/coupons/{id}", staff(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			s.bad(w, r, "invalid id")
			return
		}
		s.saveCoupon(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/billing/coupons/{id}", staff(s.deleteCoupon))
	mux.HandleFunc("POST /api/admin/billing/quote", guard.ProtectAny(s.quoteCredits))
	mux.HandleFunc("POST /api/admin/billing/orders/{id}/confirm", staff(s.confirmOrder))
	mux.HandleFunc("POST /api/admin/billing/orders/{id}/cancel", staff(s.cancelOrder))
	mux.HandleFunc("POST /api/admin/billing/orders/{id}/deliver", staff(s.deliverOrder))
}

func (s *Service) listCoupons(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ListCoupons(r.Context())
	if err != nil {
		s.Fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (s *Service) saveCoupon(w http.ResponseWriter, r *http.Request, id int) {
	s.saveCouponOf(w, r, nil, id)
}

func (s *Service) deleteCoupon(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	if err := s.st.DeleteCoupon(r.Context(), id); err != nil {
		s.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) quoteCredits(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code   string `json:"code"`
		PackID int    `json:"pack_id"`
	}
	if err := decode(w, r, &in); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	p := adminauth.PrincipalFrom(r.Context())
	id := p.ID()
	httpx.JSON(w, http.StatusOK, s.QuoteCoupon(r.Context(), in.Code, "credits", in.PackID, store.Order{AccountID: &id, SellerID: sellerOf(p)}))
}

func (s *Service) orderAction(w http.ResponseWriter, r *http.Request, confirm bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	if confirm {
		o, err := s.ConfirmManual(r.Context(), id)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, o)
		return
	}
	if err := s.CancelManual(r.Context(), id); err != nil {
		s.Fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) confirmOrder(w http.ResponseWriter, r *http.Request) { s.orderAction(w, r, true) }
func (s *Service) cancelOrder(w http.ResponseWriter, r *http.Request)  { s.orderAction(w, r, false) }

// deliverOrder delivers one of the operator's paid orders again that failed.
func (s *Service) deliverOrder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.bad(w, r, "invalid id")
		return
	}
	s.deliverAgain(w, r, nil, id)
}

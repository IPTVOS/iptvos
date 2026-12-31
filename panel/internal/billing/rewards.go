package billing

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Rewards: invite a friend, both get a reward when the friend's first order
// is paid; a share of every paid order (loyalty); the balance pays part of
// the next order. Rules: store.RewardConfig, set under Shop → Rewards.

// Rewards: the rules in force.
func (s *Service) Rewards(ctx context.Context) store.RewardConfig {
	c, err := s.st.RewardConfig(ctx)
	if err != nil {
		c.Enabled = false
	}
	return c
}

// RewardsPublic is what the customer area shows.
type RewardsPublic struct {
	Enabled         bool   `json:"enabled"`
	Balance         int    `json:"balance_cents"`
	Currency        string `json:"currency"` // of every amount here: the operator's base currency, not the storefront's
	Code            string `json:"code"`
	ReferrerCents   int    `json:"referrer_cents"`
	ReferredCents   int    `json:"referred_cents"`
	LoyaltyPercent  int    `json:"loyalty_percent"`
	MaxSpendPercent int    `json:"max_spend_percent"`
}

// RewardsOf a customer (the code is made on first look).
func (s *Service) RewardsOf(ctx context.Context, c *store.Customer) RewardsPublic {
	cfg := s.Rewards(ctx)
	out := RewardsPublic{Enabled: cfg.Enabled, Balance: c.RewardCents, Currency: s.Currencies(ctx).Base, ReferrerCents: cfg.ReferrerCents, ReferredCents: cfg.ReferredCents,
		LoyaltyPercent: cfg.LoyaltyPercent, MaxSpendPercent: spendPercent(cfg)}
	if cfg.Enabled {
		out.Code, _ = s.st.CustomerRefCode(ctx, c.ID)
	}
	return out
}

func spendPercent(cfg store.RewardConfig) int {
	if cfg.MaxSpendPercent <= 0 || cfg.MaxSpendPercent > 100 {
		return 100
	}
	return cfg.MaxSpendPercent
}

// rewardSpend: how much of an amount the customer's balance pays.
func (s *Service) rewardSpend(ctx context.Context, customerID *int64, amount int) int {
	if customerID == nil || amount <= 0 {
		return 0
	}
	cfg := s.Rewards(ctx)
	if !cfg.Enabled {
		return 0
	}
	c, err := s.st.CustomerByID(ctx, *customerID)
	if err != nil || c.RewardCents <= 0 {
		return 0
	}
	return min(c.RewardCents, amount*spendPercent(cfg)/100, amount)
}

// rewardPaid hands out the rewards of a paid order: the inviter's and the
// friend's on the friend's first paid order, the loyalty share on every one.
// Balances and rules are in the base currency; an order in a currency without
// a rate earns nothing.
func (s *Service) rewardPaid(ctx context.Context, o *store.Order) {
	if o.CustomerID == nil || o.Method == "free" || o.SellerID != nil {
		return
	}
	cfg := s.Rewards(ctx)
	if !cfg.Enabled {
		return
	}
	c, err := s.st.CustomerByID(ctx, *o.CustomerID)
	if err != nil {
		return
	}
	ref := o.Ref
	if len(ref) > 8 {
		ref = ref[:8]
	}
	cur := s.Currencies(ctx)
	paid, ok := cur.ToBase(o.AmountCents, o.Currency) // money that arrived (the balance's share left out)
	if !ok {
		if cfg.LoyaltyPercent > 0 || c.ReferredBy != nil {
			s.log.Warn("log.reward_no_rate", "order", ref, "currency", o.Currency, "base", cur.Base)
		}
		return
	}
	if cfg.LoyaltyPercent > 0 && paid > 0 {
		if share := (paid*cfg.LoyaltyPercent + 50) / 100; share > 0 {
			_, _ = s.st.GrantReward(ctx, c.ID, share, "loyalty", &o.ID, nil, ref)
		}
	}
	if c.ReferredBy == nil {
		return
	}
	n, err := s.st.PaidOrders(ctx, c.ID)
	if err != nil {
		return
	}
	if n != 1 { // a later order: the inviter's share, for a while after the friend signed up
		if cfg.SharePercent > 0 && paid > 0 && (cfg.ShareMonths <= 0 || time.Now().Before(c.CreatedAt.AddDate(0, cfg.ShareMonths, 0))) {
			if share := (paid*cfg.SharePercent + 50) / 100; share > 0 {
				_, _ = s.st.GrantReward(ctx, *c.ReferredBy, share, "share", &o.ID, &c.ID, ref)
			}
		}
		return
	}
	if fromBalance, _ := cur.ToBase(o.RewardCents, o.Currency); paid+fromBalance < cfg.MinOrderCents {
		return
	}
	if given, _ := s.st.ReferralGiven(ctx, *c.ReferredBy, c.ID); given {
		return
	}
	inviter, err := s.st.CustomerByID(ctx, *c.ReferredBy)
	if err != nil || inviter.Status != "active" {
		return
	}
	if cfg.ReferredCents > 0 {
		_, _ = s.st.GrantReward(ctx, c.ID, cfg.ReferredCents, "referred", &o.ID, &inviter.ID, ref)
	}
	if cfg.ReferrerCents > 0 {
		if earned, _ := s.st.ReferralEarned(ctx, inviter.ID); cfg.MaxPerCustomer > 0 && earned+cfg.ReferrerCents > cfg.MaxPerCustomer {
			return
		}
		if balance, err := s.st.GrantReward(ctx, inviter.ID, cfg.ReferrerCents, "referral", &o.ID, &c.ID, ref); err == nil {
			s.mailReward(ctx, inviter, cfg.ReferrerCents, balance, cur.Base)
		}
	}
}

// mailReward tells the inviter about the reward (in their language).
func (s *Service) mailReward(ctx context.Context, c *store.Customer, cents, balance int, currency string) {
	if s.mail == nil || !s.mail.Enabled() {
		return
	}
	lang := s.b.Resolve(c.Lang, "", "")
	t := func(k string, args ...string) string { return s.b.T(lang, k, args...) }
	text := t("mail.reward_text", "name", s.serverName(), "amount", FormatAmount(cents)+" "+currency, "balance", FormatAmount(balance)+" "+currency, "url", s.webURL()+"/account")
	go func() {
		ctx := context.WithoutCancel(ctx)
		vals := map[string]string{"customer.name": c.Name, "customer.email": c.Email, "reward.amount": FormatAmount(cents) + " " + currency, "reward.balance": FormatAmount(balance) + " " + currency}
		if done, _ := s.sendTemplate(ctx, "reward", lang, c.Email, vals); done {
			return
		}
		_ = s.mail.Send(ctx, mailer.Message{Category: "reward", To: c.Email, Subject: t("mail.reward_subject", "name", s.serverName()), Text: text})
	}()
}

// closeOrder sets a final status of an unpaid order and gives spent
// balance back.
func (s *Service) closeOrder(ctx context.Context, o *store.Order, status, msg string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.st.CloseUnpaidOrder(ctx, o.ID, status, msg)
}

// ---- admin ---------------------------------------------------------------------

func (s *Service) registerRewards(mux *http.ServeMux, guard *adminauth.Service) {
	staff := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("viewer", h) }
	admin := func(h http.HandlerFunc) http.HandlerFunc { return guard.Protect("admin", h) }
	mux.HandleFunc("GET /api/admin/billing/rewards", staff(func(w http.ResponseWriter, r *http.Request) {
		cfg, err := s.st.RewardConfig(r.Context())
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"config": cfg})
	}))
	mux.HandleFunc("PUT /api/admin/billing/rewards", admin(func(w http.ResponseWriter, r *http.Request) {
		var in store.RewardConfig
		if err := decode(w, r, &in); err != nil {
			s.bad(w, r, err.Error())
			return
		}
		switch {
		case in.ReferrerCents < 0 || in.ReferredCents < 0 || in.MinOrderCents < 0 || in.MaxPerCustomer < 0:
			s.bad(w, r, "amounts must not be negative")
			return
		case in.LoyaltyPercent < 0 || in.LoyaltyPercent > 50:
			s.bad(w, r, "loyalty: 0-50 %")
			return
		case in.MaxSpendPercent < 0 || in.MaxSpendPercent > 100:
			s.bad(w, r, "max spend: 0-100 %")
			return
		case in.SharePercent < 0 || in.SharePercent > 50 || in.ShareMonths < 0 || in.ShareMonths > 120 || in.ExpireDays < 0 || in.ExpireDays > 3650:
			s.bad(w, r, "share: 0-50 %, months 0-120, expiry 0-3650 days")
			return
		}
		if err := s.st.SaveRewardConfig(r.Context(), in); err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"config": in})
	}))
	// a customer's balance: the log, and a manual change
	mux.HandleFunc("GET /api/admin/customers/{id}/rewards", staff(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		st, err := s.st.RewardStats(r.Context(), id)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		log, err := s.st.RewardLog(r.Context(), id, 100)
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"stats": st, "log": log})
	}))
	mux.HandleFunc("POST /api/admin/customers/{id}/rewards", admin(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var in struct {
			Delta int    `json:"delta"`
			Note  string `json:"note"`
		}
		if err := decode(w, r, &in); err != nil {
			s.bad(w, r, err.Error())
			return
		}
		if in.Delta == 0 || in.Delta > 100_000_00 || in.Delta < -100_000_00 {
			s.bad(w, r, "delta: a non-zero amount in cents")
			return
		}
		if utf8.RuneCountInString(in.Note) > 200 {
			s.bad(w, r, "note: at most 200 characters")
			return
		}
		balance, err := s.st.GrantReward(r.Context(), id, in.Delta, "manual", nil, nil, in.Note)
		if errors.Is(err, store.ErrRewardBalance) {
			s.bad(w, r, "the balance cannot go below zero")
			return
		}
		if err != nil {
			s.Fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]any{"balance_cents": balance})
	}))
}

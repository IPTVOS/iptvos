// Package plans runs the unlimited reseller plans: every account on a plan
// pays its monthly fee in credits from its balance. When the balance is too
// low on the due date the plan is overdue (no new lines, a reminder); after
// the grace period it is suspended and no line of the account's tree plays
// until the fee is paid – then everything works again at once.
package plans

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/notify"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

var (
	// ErrOverdue: the plan is not paid: no new lines or extensions.
	ErrOverdue = errors.New("plan not paid")
	// ErrLineLimit: the tree has as many active lines as the plan allows.
	ErrLineLimit = errors.New("plan line limit reached")
)

type Service struct {
	st     *store.Store
	set    *settings.Service
	log    *i18n.Logger
	notify *notify.Service

	suspended atomic.Pointer[map[int64]bool]
}

func New(st *store.Store, set *settings.Service, log *i18n.Logger) *Service {
	s := &Service{st: st, set: set, log: log}
	empty := map[int64]bool{}
	s.suspended.Store(&empty)
	return s
}

func (s *Service) SetNotifier(n *notify.Service) { s.notify = n }

// Suspended reports whether the lines of an account do not play (its tree's
// plan is suspended). Cheap: an in-memory set refreshed by the job.
func (s *Service) Suspended(accountID int64) bool {
	if s == nil {
		return false
	}
	return (*s.suspended.Load())[accountID]
}

// Refresh reloads the suspended accounts.
func (s *Service) Refresh(ctx context.Context) {
	m, err := s.st.SuspendedAccounts(ctx)
	if err != nil {
		s.log.Warn("log.plans_failed", "error", err.Error())
		return
	}
	s.suspended.Store(&m)
}

// Run renews due plans every 5 minutes.
func (s *Service) Run(ctx context.Context) {
	s.Refresh(ctx)
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick renews what is due, moves unpaid plans to overdue / suspended and
// reminds accounts whose balance will not cover the next fee.
func (s *Service) Tick(ctx context.Context) {
	// Reload the accounts whose lines do not play: a pause or a new account
	// below a paused one is also picked up here if an earlier reload failed.
	s.Refresh(ctx)
	list, err := s.st.AccountPlans(ctx)
	if err != nil {
		s.log.Warn("log.plans_failed", "error", err.Error())
		return
	}
	grace := time.Duration(s.set.Get().PlanGraceDays) * 24 * time.Hour
	now := time.Now()
	for i := range list {
		ap := &list[i]
		if now.Before(ap.PaidUntil) {
			// Three days ahead: tell the account when its balance is too low.
			if ap.PaidUntil.Sub(now) < 72*time.Hour && ap.Credits < ap.Fee && (ap.RemindedFor == nil || !ap.RemindedFor.Equal(ap.PaidUntil)) {
				s.mail(ctx, ap, "notify.plan_low_balance")
				_ = s.st.SetPlanReminded(ctx, ap.AccountID, ap.PaidUntil)
			}
			continue
		}
		// Due: pay from the balance (an overdue month still counts from its due date).
		if ap.Credits >= ap.Fee {
			base := ap.PaidUntil
			if ap.Status == "suspended" {
				base = now
			}
			if _, err := s.st.RenewPlan(ctx, ap, base, nil); err == nil {
				if ap.Status != "active" {
					s.mail(ctx, ap, "notify.plan_paid")
					s.Refresh(ctx)
				}
				continue
			} else if !errors.Is(err, store.ErrInsufficientCredits) {
				s.log.Warn("log.plans_failed", "error", err.Error())
				continue
			}
		}
		switch {
		case ap.Status == "active":
			if err := s.st.SetPlanStatus(ctx, ap.AccountID, "overdue", ap.PaidUntil); err != nil {
				continue
			}
			s.mail(ctx, ap, "notify.plan_overdue")
		case ap.Status == "overdue" && ap.OverdueSince != nil && now.Sub(*ap.OverdueSince) >= grace:
			if err := s.st.SetPlanStatus(ctx, ap.AccountID, "suspended", ap.PaidUntil); err != nil {
				continue
			}
			s.mail(ctx, ap, "notify.plan_suspended")
			s.Refresh(ctx)
		}
	}
}

// PayNow pays a due plan from the balance at once (the account after a top-up).
func (s *Service) PayNow(ctx context.Context, accountID int64, actorID *int64) (*store.AccountPlan, error) {
	ap, err := s.st.PlanFor(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if ap == nil || ap.AccountID != accountID {
		return nil, store.ErrNotFound
	}
	if ap.Status == "active" && time.Now().Before(ap.PaidUntil) {
		return ap, nil // nothing due
	}
	base := ap.PaidUntil
	if ap.Status == "suspended" {
		base = time.Now()
	}
	if _, err := s.st.RenewPlan(ctx, ap, base, actorID); err != nil {
		return nil, err
	}
	s.Refresh(ctx)
	return s.st.PlanFor(ctx, accountID)
}

// Start puts a top-level account on a plan; charge books the first month at once.
func (s *Service) Start(ctx context.Context, accountID int64, planID int, charge bool, actorID *int64) (*store.AccountPlan, error) {
	if err := s.st.StartPlan(ctx, accountID, planID, charge, time.Now().AddDate(0, 1, 0), actorID); err != nil {
		return nil, err
	}
	return s.st.PlanFor(ctx, accountID)
}

// End takes an account off its plan (the operator only).
func (s *Service) End(ctx context.Context, accountID int64) error {
	if err := s.st.EndPlan(ctx, accountID); err != nil {
		return err
	}
	s.Refresh(ctx)
	return nil
}

// LineAccess decides how an account creates and extends lines: plan nil =
// per line in credits; with a plan for free and of any length, while it is
// paid and below its line limit (adding says whether a line starts to count:
// a new one, one switched on again, an expired one that is extended).
func (s *Service) LineAccess(ctx context.Context, accountID int64, adding bool) (*store.AccountPlan, error) {
	ap, err := s.st.PlanFor(ctx, accountID)
	if err != nil || ap == nil {
		return nil, err
	}
	if ap.Status != "active" {
		return ap, ErrOverdue
	}
	if adding && ap.LinesActive >= ap.Plan.MaxLines {
		return ap, ErrLineLimit
	}
	return ap, nil
}

// mail tells the plan's account (e-mail) and the team.
func (s *Service) mail(ctx context.Context, ap *store.AccountPlan, key string) {
	args := map[string]string{"plan": ap.Plan.Name, "account": ap.AccountName, "fee": ap.Fee.String(),
		"credits": ap.Credits.String(), "until": ap.PaidUntil.Format("2006-01-02"),
		"days": strconv.Itoa(s.set.Get().PlanGraceDays)}
	if s.notify == nil {
		return
	}
	level := notify.LevelInfo
	if key == "notify.plan_overdue" || key == "notify.plan_low_balance" {
		level = notify.LevelWarning
	} else if key == "notify.plan_suspended" {
		level = notify.LevelCritical
	}
	s.notify.Notify(notify.Event{Type: notify.TypeBilling, Level: level, Key: key, Link: "/resellers", Args: args,
		Dedupe: key + ":" + strconv.FormatInt(ap.AccountID, 10) + ":" + ap.PaidUntil.Format("2006-01-02")})
	if a, err := s.st.AdminByID(ctx, ap.AccountID); err == nil {
		go s.notify.MailAccount(context.WithoutCancel(ctx), a, "mail.plan_subject", key, args, "/account")
	}
}

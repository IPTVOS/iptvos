package admin

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/plans"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Unlimited reseller plans:
//
//	GET    /api/admin/plans                     every plan (team) · the plans on offer (reseller accounts)
//	POST   /api/admin/plans                     team: new plan
//	PUT    /api/admin/plans/{id}                team
//	DELETE /api/admin/plans/{id}                team (only without accounts on it)
//	GET    /api/admin/account-plans             team: every account on a plan
//	POST   /api/admin/account-plans/run         team: renew due plans now (else every 5 minutes)
//	GET    /api/admin/accounts/{id}/plan        the plan covering an account (team, or an account above)
//	POST   /api/admin/accounts/{id}/plan        team: {plan_id, charge} put on a plan / change the plan
//	POST   /api/admin/accounts/{id}/plan/pay    team: pay a due month from the balance now
//	DELETE /api/admin/accounts/{id}/plan        owner: back to credits (after a quote – never by the account)
//	GET    /api/admin/my-plan                   the signed-in account's plan (or null) and whether it may subscribe
//	POST   /api/admin/my-plan                   {plan_id}: subscribe, first month from the balance
//	POST   /api/admin/my-plan/pay               pay a due month from the balance now
func (h *Handler) registerPlans(mux *http.ServeMux) {
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	owner := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("owner", f) }
	mux.HandleFunc("GET /api/admin/plans", h.guard.ProtectAny(h.listPlans))
	mux.HandleFunc("POST /api/admin/plans", admin(func(w http.ResponseWriter, r *http.Request) { h.savePlan(w, r, 0) }))
	mux.HandleFunc("PUT /api/admin/plans/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil {
			h.badRequest(w, r, "invalid id")
			return
		}
		h.savePlan(w, r, id)
	}))
	mux.HandleFunc("DELETE /api/admin/plans/{id}", admin(h.deletePlan))
	mux.HandleFunc("GET /api/admin/account-plans", admin(h.listAccountPlans))
	mux.HandleFunc("POST /api/admin/account-plans/run", admin(h.runPlans))
	mux.HandleFunc("GET /api/admin/accounts/{id}/plan", h.guard.ProtectAny(h.accountPlan))
	mux.HandleFunc("POST /api/admin/accounts/{id}/plan", admin(h.setAccountPlan))
	mux.HandleFunc("POST /api/admin/accounts/{id}/plan/pay", admin(h.payAccountPlan))
	mux.HandleFunc("DELETE /api/admin/accounts/{id}/plan", owner(h.endAccountPlan))
	mux.HandleFunc("GET /api/admin/my-plan", h.guard.ProtectAny(h.myPlan))
	mux.HandleFunc("POST /api/admin/my-plan", h.guard.ProtectAny(h.subscribePlan))
	mux.HandleFunc("POST /api/admin/my-plan/pay", h.guard.ProtectAny(h.payMyPlan))
}

// SetPlans enables the unlimited plans.
func (h *Handler) SetPlans(p *plans.Service) { h.plans = p }

// planAccess applies an account's plan to creating (adding) or extending a
// line: nil = it pays per line in credits; false = refused (answered).
func (h *Handler) planAccess(w http.ResponseWriter, r *http.Request, accountID int64, adding bool) (*store.AccountPlan, bool) {
	if h.plans == nil {
		return nil, true
	}
	ap, err := h.plans.LineAccess(r.Context(), accountID, adding)
	switch {
	case errors.Is(err, plans.ErrOverdue):
		httpx.Error(w, r, h.b, http.StatusPaymentRequired, "error.plan_overdue")
		return nil, false
	case errors.Is(err, plans.ErrLineLimit):
		httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_line_limit", "n", strconv.Itoa(ap.Plan.MaxLines))
		return nil, false
	case err != nil:
		h.fail(w, r, err)
		return nil, false
	}
	return ap, true
}

// planExpiry is the expiry a line of an unlimited plan gets: a date or a
// number of days (any length up to 10 years; nil = the package's).
func planExpiry(date *time.Time, days int) (*time.Time, string) {
	limit := time.Now().AddDate(10, 0, 0)
	switch {
	case date != nil:
		if date.Before(time.Now()) || date.After(limit) {
			return nil, "exp_date must be in the next 10 years"
		}
		return date, ""
	case days > 0:
		if days > 3660 {
			return nil, "exp_days must be 1-3660"
		}
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		return &t, ""
	}
	return nil, ""
}

func (h *Handler) listPlans(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	list, err := h.st.ListUnlimitedPlans(r.Context(), !p.IsStaff())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

func (h *Handler) savePlan(w http.ResponseWriter, r *http.Request, id int) {
	var in store.UnlimitedPlan
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 100:
		h.badRequest(w, r, "name is required (max 100 characters)")
		return
	case in.MaxLines < 1 || in.MaxLines > 1_000_000:
		h.badRequest(w, r, "max_lines must be 1-1000000")
		return
	case in.MonthlyCredits < credit.Min || in.MonthlyCredits > credit.Whole(10_000_000):
		h.badRequest(w, r, "monthly_credits must be 0.1-10000000")
		return
	case in.IncludedSubs < 0 || in.IncludedSubs > 10000 || in.ExtraSubCredits < 0 || in.ExtraSubCredits > credit.Whole(1_000_000):
		h.badRequest(w, r, "included_subs / extra_sub_credits out of range")
		return
	case utf8.RuneCountInString(in.Description) > 2000:
		h.badRequest(w, r, "description too long")
		return
	}
	p, err := h.st.SaveUnlimitedPlan(r.Context(), id, in)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, p)
}

func (h *Handler) deletePlan(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return
	}
	if err := h.st.DeleteUnlimitedPlan(r.Context(), id); errors.Is(err, store.ErrInvalidRef) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_in_use")
		return
	} else if err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) listAccountPlans(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.AccountPlans(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// planAccount loads the account in the path: the team, or an account above it.
func (h *Handler) planAccount(w http.ResponseWriter, r *http.Request) (*store.Admin, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.badRequest(w, r, "invalid id")
		return nil, false
	}
	a, err := h.st.AdminByID(r.Context(), id)
	if err == nil && !store.IsResellerRole(a.Role) {
		err = store.ErrNotFound
	}
	if err == nil {
		if p := principal(r); !p.IsStaff() && a.ID != p.ID() {
			if ok, e := h.st.IsAncestor(r.Context(), p.ID(), a.ID); e != nil || !ok {
				err = store.ErrNotFound
			}
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return nil, false
	}
	return a, true
}

func (h *Handler) accountPlan(w http.ResponseWriter, r *http.Request) {
	a, ok := h.planAccount(w, r)
	if !ok {
		return
	}
	ap, err := h.st.PlanFor(r.Context(), a.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plan": ap})
}

func (h *Handler) setAccountPlan(w http.ResponseWriter, r *http.Request) {
	a, ok := h.planAccount(w, r)
	if !ok {
		return
	}
	var in struct {
		PlanID int  `json:"plan_id"`
		Charge bool `json:"charge"` // book the first month from the balance now
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	if a.ParentID != nil {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_top_only")
		return
	}
	if _, err := h.st.UnlimitedPlanByID(r.Context(), in.PlanID); err != nil {
		h.badRequest(w, r, "unknown plan")
		return
	}
	cur, err := h.st.PlanFor(r.Context(), a.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if cur != nil && cur.AccountID == a.ID {
		err = h.st.ChangePlan(r.Context(), a.ID, in.PlanID)
	} else {
		_, err = h.plans.Start(r.Context(), a.ID, in.PlanID, in.Charge, principalID(r))
	}
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	h.writePlan(w, r, a.ID)
}

func (h *Handler) payAccountPlan(w http.ResponseWriter, r *http.Request) {
	a, ok := h.planAccount(w, r)
	if !ok {
		return
	}
	h.payPlan(w, r, a.ID)
}

func (h *Handler) endAccountPlan(w http.ResponseWriter, r *http.Request) {
	a, ok := h.planAccount(w, r)
	if !ok {
		return
	}
	if err := h.plans.End(r.Context(), a.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	h.log.Info("log.plan_ended", "user", a.Username, "by", h.guard.PrincipalName(r))
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) myPlan(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Admin == nil || !store.IsResellerRole(p.Role) {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	ap, err := h.st.PlanFor(r.Context(), p.ID())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// A top-level account in the credit model may subscribe (once: no way back).
	httpx.JSON(w, http.StatusOK, map[string]any{"plan": ap, "can_subscribe": ap == nil && p.Admin.ParentID == nil,
		"grace_days": h.set.Get().PlanGraceDays})
}

func (h *Handler) subscribePlan(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Admin == nil || !store.IsResellerRole(p.Role) || p.Admin.ParentID != nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.plan_top_only")
		return
	}
	var in struct {
		PlanID int `json:"plan_id"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	pl, err := h.st.UnlimitedPlanByID(r.Context(), in.PlanID)
	if err != nil || !pl.Enabled {
		h.badRequest(w, r, "unknown plan")
		return
	}
	id := p.ID()
	if _, err := h.plans.Start(r.Context(), id, pl.ID, true, &id); errors.Is(err, store.ErrConflict) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_exists")
		return
	} else if err != nil {
		h.failCredits(w, r, err)
		return
	}
	h.log.Info("log.plan_started", "user", p.Admin.Username, "plan", pl.Name)
	h.writePlan(w, r, id)
}

func (h *Handler) payMyPlan(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	if p.Admin == nil {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	h.payPlan(w, r, p.ID())
}

func (h *Handler) payPlan(w http.ResponseWriter, r *http.Request, accountID int64) {
	ap, err := h.plans.PayNow(r.Context(), accountID, principalID(r))
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plan": ap})
}

func (h *Handler) writePlan(w http.ResponseWriter, r *http.Request, accountID int64) {
	ap, err := h.st.PlanFor(r.Context(), accountID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"plan": ap})
}

func (h *Handler) runPlans(w http.ResponseWriter, r *http.Request) {
	h.plans.Tick(r.Context())
	h.listAccountPlans(w, r)
}

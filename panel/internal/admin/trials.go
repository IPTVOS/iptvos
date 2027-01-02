package admin

import (
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Test lines:
//
//	GET /api/admin/trials   the caller's quota (resellers), trial packages and the conversion of the last 30 days
func (h *Handler) registerTrials(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/trials", h.guard.ProtectAny(h.getTrials))
}

// trialQuota is what a reseller account may still create.
type trialQuota struct {
	Enabled   bool `json:"enabled"`
	PerDay    int  `json:"per_day"` // 0 = none
	UsedToday int  `json:"used_today"`
	MaxActive int  `json:"max_active"` // 0 = no cap
	Active    int  `json:"active"`
	// MinCredits: the balance the account needs to make test lines (0 =
	// none); Short: it has fewer.
	MinCredits credit.Amount `json:"min_credits"`
	Short      bool          `json:"short"`
}

func (h *Handler) dayStart() time.Time {
	now := time.Now().In(h.tz())
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

// tz is the panel's timezone (Settings › General).
func (h *Handler) tz() *time.Location { return h.set.Get().Location() }

// quota: the limits come from the account's permissions (its override, else
// its group, never above the account over it; null in both: the settings).
func (h *Handler) quota(r *http.Request, accountID int64) (trialQuota, error) {
	a, err := h.st.AdminByID(r.Context(), accountID)
	if err != nil {
		return trialQuota{}, err
	}
	rights, err := h.st.EffectiveRights(r.Context(), a, h.guard.TrialDefaults())
	if err != nil {
		return trialQuota{}, err
	}
	q := trialQuota{Enabled: rights.TrialsPerDay > 0, PerDay: rights.TrialsPerDay, MaxActive: rights.TrialsMaxActive}
	// the least balance is for accounts that pay per line: on an unlimited
	// plan the credits are not what a line costs
	if rights.TrialMinCredits > 0 {
		plan, err := h.st.PlanFor(r.Context(), accountID)
		if err != nil {
			return trialQuota{}, err
		}
		if plan == nil {
			q.MinCredits, q.Short = rights.TrialMinCredits, a.Credits < rights.TrialMinCredits
		}
	}
	q.UsedToday, q.Active, err = h.st.TrialUsage(r.Context(), accountID, h.dayStart())
	return q, err
}

// trialAllowed checks a reseller's quota before a test line is created (it writes the answer when not).
func (h *Handler) trialAllowed(w http.ResponseWriter, r *http.Request, accountID int64) bool {
	q, err := h.quota(r, accountID)
	if err != nil {
		h.fail(w, r, err)
		return false
	}
	switch {
	case !q.Enabled || q.PerDay == 0:
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.trials_off")
	case q.Short:
		httpx.Error(w, r, h.b, http.StatusConflict, "error.trial_min_credits", "n", q.MinCredits.String())
	case q.UsedToday >= q.PerDay:
		httpx.Error(w, r, h.b, http.StatusConflict, "error.trial_day_limit", "n", strconv.Itoa(q.PerDay))
	case q.MaxActive > 0 && q.Active >= q.MaxActive:
		httpx.Error(w, r, h.b, http.StatusConflict, "error.trial_active_limit", "n", strconv.Itoa(q.MaxActive))
	default:
		return true
	}
	return false
}

func (h *Handler) getTrials(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	pkgs, err := h.st.PackagesFor(r.Context(), p.Admin, h.guard.TrialDefaults())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	trials := []store.Package{}
	for _, x := range pkgs {
		if x.IsTrial {
			trials = append(trials, x)
		}
	}
	out := map[string]any{"packages": trials, "staff": p.IsStaff()}
	var owner *int64
	if !p.IsStaff() {
		id := p.ID()
		owner = &id
		q, err := h.quota(r, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out["quota"] = q
	}
	created, converted, err := h.st.TrialStats(r.Context(), owner, time.Now().AddDate(0, 0, -30))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out["stats"] = map[string]int{"created": created, "converted": converted}
	httpx.JSON(w, http.StatusOK, out)
}

package adminauth

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// PanelAccounts are the panel's account handlers the Reseller API v1 runs
// its reseller endpoints through (apiv1), so an account a billing system
// makes or changes gets the panel's checks, rights, audit entries and log
// lines. Each handler takes the panel's JSON body and the path value "id".
type PanelAccounts struct{ s *Service }

// Accounts returns the account handlers for apiv1.
func (s *Service) Accounts() PanelAccounts { return PanelAccounts{s} }

func (a PanelAccounts) Create(w http.ResponseWriter, r *http.Request) { a.s.addAccount(w, r) }   // POST /api/admin/accounts
func (a PanelAccounts) Update(w http.ResponseWriter, r *http.Request) { a.s.patchAccount(w, r) } // PATCH /api/admin/accounts/{id}
func (a PanelAccounts) Credits(w http.ResponseWriter, r *http.Request) {
	a.s.changeAccountCredits(w, r)
}                                                                        // POST /api/admin/accounts/{id}/credits
func (a PanelAccounts) Rights(w http.ResponseWriter, r *http.Request)    { a.s.setAccountRights(w, r) } // PUT /api/admin/accounts/{id}/permissions
func (a PanelAccounts) Prices(w http.ResponseWriter, r *http.Request)    { a.s.accountPrices(w, r) }    // GET /api/admin/accounts/{id}/prices
func (a PanelAccounts) SetPrices(w http.ResponseWriter, r *http.Request) { a.s.setAccountPrices(w, r) } // PUT /api/admin/accounts/{id}/prices

// CanView: p may see the account t (the team: everyone; a reseller: itself
// and every account below it).
func (a PanelAccounts) CanView(r *http.Request, p *Principal, t *store.Admin) bool {
	return a.s.canView(r.Context(), p, t)
}

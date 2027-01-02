package apiv1

import (
	"encoding/json"
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Add-ons in v1: extra bouquets on a line that has a package, for a price a
// month. Adding one charges the account for the days the line still runs;
// renew and extend take the line's add-ons along (their addon_ids says which).
//
//	GET    /api/v1/addons                       the add-ons the account may put on lines, at its price a month
//	GET    /api/v1/lines/{id}/addons            what the line has and can get, priced
//	POST   /api/v1/lines/{id}/addons            {addon_ids} → {line, added, charged}
//	DELETE /api/v1/lines/{id}/addons/{addon}    → {line, refunded}
func (a *API) registerAddons(mux Router) {
	mux.HandleFunc("GET /api/v1/lines/{id}/addons", a.read(a.lineAddons))
	mux.HandleFunc("POST /api/v1/lines/{id}/addons", a.write(a.addAddons))
	mux.HandleFunc("DELETE /api/v1/lines/{id}/addons/{addon}", a.write(a.removeAddon))
}

// addonView is an add-on in v1.
type addonView struct {
	ID             int           `json:"id"`
	Name           string        `json:"name"`
	Credits        credit.Amount `json:"credits"`          // a month (a reseller: its own price); one decimal place
	Enabled        bool          `json:"enabled"`          // resellers only see the enabled add-ons they may sell
	BouquetIDs     []int         `json:"bouquet_ids"`      // what it adds
	FitsPackageIDs []int         `json:"fits_package_ids"` // the packages it can be added to (empty = every package)
}

func (a *API) addons(w http.ResponseWriter, r *http.Request) {
	p := adminauth.PrincipalFrom(r.Context())
	var list []store.Package
	var err error
	if p.IsStaff() {
		list, err = a.st.ListAddons(r.Context(), false)
	} else {
		list, err = a.st.AddonsFor(r.Context(), p.Admin, a.guard.TrialDefaults())
	}
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]addonView, 0, len(list))
	for _, p := range list {
		out = append(out, addonView{ID: p.ID, Name: p.Name, Credits: p.Credits, Enabled: p.Enabled, BouquetIDs: p.BouquetIDs, FitsPackageIDs: p.FitsPackageIDs})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"addons": out})
}

func (a *API) lineAddons(w http.ResponseWriter, r *http.Request) {
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	answer, ok := a.panel(w, r, a.lines.Addons, http.MethodGet, u.ID, nil)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(answer)
}

func (a *API) addAddons(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AddonIDs []int `json:"addon_ids"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	answer, ok := a.panel(w, r, a.lines.AddAddons, http.MethodPost, u.ID, map[string]any{"addon_ids": in.AddonIDs})
	if !ok {
		return
	}
	booked(w)
	var out struct {
		Added   []store.PaidAddon `json:"added"`
		Charged credit.Amount     `json:"charged"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"line": a.view(r.Context(), u), "added": out.Added, "charged": out.Charged})
}

func (a *API) removeAddon(w http.ResponseWriter, r *http.Request) {
	u, ok := a.line(w, r)
	if !ok {
		return
	}
	remove := func(w http.ResponseWriter, req *http.Request) {
		req.SetPathValue("addon", r.PathValue("addon"))
		a.lines.RemoveAddon(w, req)
	}
	answer, ok := a.panel(w, r, remove, http.MethodDelete, u.ID, nil)
	if !ok {
		return
	}
	booked(w)
	var out struct {
		Refunded credit.Amount `json:"refunded"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		a.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"line": a.view(r.Context(), u), "refunded": out.Refunded})
}

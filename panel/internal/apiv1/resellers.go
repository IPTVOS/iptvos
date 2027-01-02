package apiv1

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/adminauth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Reseller accounts below the caller (the team: every reseller account):
//
//	GET    /api/v1/resellers?parent_id=&username=&after=&limit=  list, a page at a time
//	POST   /api/v1/resellers                  create {username, email, password?, group_id?, parent_id?, company?, notes?}
//	GET    /api/v1/resellers/{id}
//	PATCH  /api/v1/resellers/{id}             {disabled?, lines_paused?, group_id?, company?, notes?}
//	POST   /api/v1/resellers/{id}/credits     {amount, note?}: give (> 0) or take back (< 0)
//	GET    /api/v1/resellers/{id}/prices      its price per package
//	PUT    /api/v1/resellers/{id}/prices      {prices: [{package_id, credits}]}: replaces them all;
//	                                          {addon_prices: [{addon_id, credits}]}: the same for add-ons (left out: unchanged)
//
// The writes run through the panel's own account handlers
// (adminauth.PanelAccounts): a reseller changes only the accounts directly
// below it, opens only the groups its own group may open, and hands down
// its own credits; the team adjusts any balance. Keys need account:read to
// read and account:admin to change (scopes.go); the team's staff accounts
// need the "accounts" right.

func (a *API) registerResellers(mux Router) {
	mux.HandleFunc("GET /api/v1/resellers", a.read(a.listResellers))
	mux.HandleFunc("POST /api/v1/resellers", a.write(a.createReseller))
	mux.HandleFunc("GET /api/v1/resellers/{id}", a.read(a.getReseller))
	mux.HandleFunc("PATCH /api/v1/resellers/{id}", a.write(a.updateReseller))
	mux.HandleFunc("POST /api/v1/resellers/{id}/credits", a.write(a.resellerCredits))
	mux.HandleFunc("GET /api/v1/resellers/{id}/prices", a.read(a.resellerPrices))
	mux.HandleFunc("PUT /api/v1/resellers/{id}/prices", a.write(a.setResellerPrices))
}

// resellerView is a reseller account in v1.
type resellerView struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	// ParentID: the reseller above it (null: top level, below the operator).
	ParentID  *int64        `json:"parent_id"`
	GroupID   *int          `json:"group_id"`
	GroupName string        `json:"group_name"`
	Credits   credit.Amount `json:"credits"` // one decimal place
	// Disabled: it cannot sign in (its lines keep playing); LinesPaused: none
	// of its lines, nor of the accounts below it, play.
	Disabled          bool       `json:"disabled"`
	LinesPaused       bool       `json:"lines_paused"`
	LinesPausedByTeam bool       `json:"lines_paused_by_team"` // only the team resumes them
	LineCount         int        `json:"line_count"`           // its own lines
	Company           string     `json:"company"`
	Notes             string     `json:"notes"`        // the team's: "" for a reseller
	ParentNotes       string     `json:"parent_notes"` // the reseller's own: "" for the team
	Direct            bool       `json:"direct"`       // directly below the caller: the caller may change it (the team: always)
	CreatedAt         time.Time  `json:"created_at"`
	LastLoginAt       *time.Time `json:"last_login_at"`
}

func (a *API) resellerView(p *adminauth.Principal, r *store.Admin, lines map[int64]int) resellerView {
	notes, parentNotes := r.NotesFor(p.IsStaff(), p.ID())
	return resellerView{ID: r.ID, Username: r.Username, Email: r.Email, ParentID: r.ParentID, GroupID: r.GroupID, GroupName: r.GroupName,
		Credits: r.Credits, Disabled: r.Disabled, LinesPaused: r.LinesPaused, LinesPausedByTeam: r.LinesPaused && r.LinesPausedByStaff,
		LineCount: lines[r.ID], Company: r.Company, Notes: notes, ParentNotes: parentNotes, CreatedAt: r.CreatedAt, LastLoginAt: r.LastLoginAt,
		Direct: p.IsStaff() || (r.ParentID != nil && *r.ParentID == p.ID())}
}

// resellerRoles: only the team and reseller accounts have resellers.
func (a *API) resellerRoles(w http.ResponseWriter, r *http.Request) (*adminauth.Principal, bool) {
	p := adminauth.PrincipalFrom(r.Context())
	if !p.IsStaff() && (p.Admin == nil || !store.IsResellerRole(p.Role)) {
		a.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return nil, false
	}
	return p, true
}

// below lists the reseller accounts the caller sees: the team every one, a
// reseller its whole subtree (K-246), by id.
func (a *API) below(r *http.Request, p *adminauth.Principal) ([]store.Admin, error) {
	var root *int64
	if !p.IsStaff() {
		id := p.ID()
		root = &id
	}
	list, err := a.st.ListAdmins(r.Context(), root)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(list, func(x store.Admin) bool { return !store.IsResellerRole(x.Role) || x.ID == p.ID() }), nil
}

func (a *API) listResellers(w http.ResponseWriter, r *http.Request) {
	p, ok := a.resellerRoles(w, r)
	if !ok {
		return
	}
	parent, ok := a.number(w, r, "parent_id", 1, 1<<63-1)
	if !ok {
		return
	}
	after, ok := a.number(w, r, "after", 0, 1<<63-1)
	if !ok {
		return
	}
	limit, ok := a.number(w, r, "limit", 1, 500)
	if !ok {
		return
	}
	if limit == 0 {
		limit = 100
	}
	name := strings.TrimSpace(r.URL.Query().Get("username"))
	list, err := a.below(r, p)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	lines, err := a.st.LineCountsByOwner(r.Context())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	out := []resellerView{}
	var next *int64
	for i := range list {
		x := &list[i]
		if x.ID <= after || (parent > 0 && (x.ParentID == nil || *x.ParentID != parent)) || (name != "" && !strings.EqualFold(x.Username, name)) {
			continue
		}
		if len(out) == int(limit) {
			next = &out[len(out)-1].ID
			break
		}
		out = append(out, a.resellerView(p, x, lines))
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"resellers": out, "next_after": next})
}

// reseller loads the account in the path: a reseller account the caller
// sees, never the caller itself (not_found otherwise: other accounts are
// not revealed).
func (a *API) reseller(w http.ResponseWriter, r *http.Request) (*adminauth.Principal, *store.Admin, bool) {
	p, ok := a.resellerRoles(w, r)
	if !ok {
		return nil, nil, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid reseller id")
		return nil, nil, false
	}
	x, err := a.st.AdminByID(r.Context(), id)
	if err == nil && (!store.IsResellerRole(x.Role) || x.ID == p.ID() || !a.guard.Accounts().CanView(r, p, x)) {
		err = store.ErrNotFound
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		a.fail(w, r, http.StatusNotFound, "error.not_found")
		return nil, nil, false
	case err != nil:
		a.internal(w, r, err)
		return nil, nil, false
	}
	return p, x, true
}

// replyReseller answers the reseller id as it is now.
func (a *API) replyReseller(w http.ResponseWriter, r *http.Request, status int, id int64, extra map[string]any) {
	x, err := a.st.AdminByID(r.Context(), id)
	if err != nil {
		a.internal(w, r, err)
		return
	}
	lines, err := a.st.LineCountsByOwner(r.Context())
	if err != nil {
		a.internal(w, r, err)
		return
	}
	v := a.resellerView(adminauth.PrincipalFrom(r.Context()), x, lines)
	if extra == nil {
		httpx.JSON(w, status, v)
		return
	}
	extra["reseller"] = v
	httpx.JSON(w, status, extra)
}

func (a *API) getReseller(w http.ResponseWriter, r *http.Request) {
	if _, x, ok := a.reseller(w, r); ok {
		a.replyReseller(w, r, http.StatusOK, x.ID, nil)
	}
}

// createReseller: without a password the account gets an invitation e-mail
// (the panel's mail must be set up: email_disabled otherwise). A reseller
// opens accounts directly below itself, in one of the groups its group may
// open (group_id may be left out when there is only one); the team places
// it anywhere (parent_id; group_id: the default group).
func (a *API) createReseller(w http.ResponseWriter, r *http.Request) {
	p, ok := a.resellerRoles(w, r)
	if !ok {
		return
	}
	var in struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		GroupID  *int   `json:"group_id"`
		ParentID *int64 `json:"parent_id"`
		Company  string `json:"company"`
		Notes    string `json:"notes"`
		// ParentNotes: a reseller's own note (its notes, too, are stored there)
		ParentNotes string `json:"parent_notes"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	if in.ParentID != nil && !p.IsStaff() && *in.ParentID != p.ID() {
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "parent_id is for the team: a reseller opens accounts directly below itself")
		return
	}
	body := map[string]any{"username": in.Username, "email": in.Email, "password": in.Password, "role": store.RoleReseller,
		"group_id": in.GroupID, "company": in.Company, "notes": in.Notes, "parent_notes": in.ParentNotes}
	if p.IsStaff() {
		body["parent_id"] = in.ParentID
	}
	answer, ok := a.panel(w, r, a.guard.Accounts().Create, http.MethodPost, 0, body)
	if !ok {
		return
	}
	booked(w)
	var made struct {
		Admin struct {
			ID int64 `json:"id"`
		} `json:"admin"`
		Invited bool          `json:"invited"`
		Charged credit.Amount `json:"charged"`
	}
	if err := json.Unmarshal(answer, &made); err != nil || made.Admin.ID == 0 {
		a.internal(w, r, errors.New("the panel's account handler gave no account id"))
		return
	}
	a.replyReseller(w, r, http.StatusCreated, made.Admin.ID, map[string]any{"invited": made.Invited, "charged": made.Charged})
}

// updateReseller changes the fields sent. The group first (it is checked
// against the groups the caller may open), then the rest; what the rest
// would refuse is checked before the group changes, so a refused call
// changes nothing (a failed call keeps no Idempotency-Key).
func (a *API) updateReseller(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Disabled    *bool   `json:"disabled"`
		LinesPaused *bool   `json:"lines_paused"`
		GroupID     *int    `json:"group_id"`
		Company     *string `json:"company"`
		Notes       *string `json:"notes"`
		ParentNotes *string `json:"parent_notes"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	p, x, ok := a.reseller(w, r)
	if !ok {
		return
	}
	if in.LinesPaused != nil && x.LinesPaused && x.LinesPausedByStaff && !p.IsStaff() {
		a.fail(w, r, http.StatusForbidden, "error.lines_paused_by_team")
		return
	}
	if in.GroupID != nil {
		if _, ok := a.panel(w, r, a.guard.Accounts().Rights, http.MethodPut, x.ID, map[string]any{"group_id": *in.GroupID}); !ok {
			return
		}
	}
	patch := map[string]any{}
	if in.Disabled != nil {
		patch["disabled"] = *in.Disabled
	}
	if in.LinesPaused != nil {
		patch["lines_paused"] = *in.LinesPaused
	}
	if in.Company != nil {
		patch["company"] = *in.Company
	}
	if in.Notes != nil {
		patch["notes"] = *in.Notes
	}
	if in.ParentNotes != nil {
		patch["parent_notes"] = *in.ParentNotes
	}
	if len(patch) > 0 {
		if _, ok := a.panel(w, r, a.guard.Accounts().Update, http.MethodPatch, x.ID, patch); !ok {
			return
		}
	}
	a.replyReseller(w, r, http.StatusOK, x.ID, nil)
}

// resellerCredits: amount > 0 gives credits (a reseller: its own, moved
// down), amount < 0 takes them back (at most the account's balance). The
// answer has the account and, for a reseller, its own balance after.
func (a *API) resellerCredits(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Amount credit.Amount `json:"amount"`
		Note   string        `json:"note"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	p, x, ok := a.reseller(w, r)
	if !ok {
		return
	}
	if _, ok := a.panel(w, r, a.guard.Accounts().Credits, http.MethodPost, x.ID, map[string]any{"amount": in.Amount, "note": in.Note}); !ok {
		return
	}
	booked(w)
	extra := map[string]any{"your_credits": nil}
	if !p.IsStaff() {
		me, err := a.st.AdminByID(r.Context(), p.ID())
		if err != nil {
			a.internal(w, r, err)
			return
		}
		extra["your_credits"] = me.Credits
	}
	a.replyReseller(w, r, http.StatusOK, x.ID, extra)
}

// priceView is a package the account may sell and its price for it.
type priceView struct {
	PackageID    int           `json:"package_id"`
	Name         string        `json:"name"`
	DurationDays int           `json:"duration_days"`
	ListCredits  credit.Amount `json:"list_credits"`   // the package's own credits
	ParentPrice  credit.Amount `json:"parent_credits"` // what the account above pays for it (top level: list_credits)
	// Credits: the price set for this account (null = it pays list_credits).
	Credits *credit.Amount `json:"credits"`
}

// addonPriceView is an add-on the account may sell (GET /addons) and its
// price for a month of it.
type addonPriceView struct {
	AddonID     int            `json:"addon_id"`
	Name        string         `json:"name"`
	ListCredits credit.Amount  `json:"list_credits"`
	ParentPrice credit.Amount  `json:"parent_credits"`
	Credits     *credit.Amount `json:"credits"`
}

func (a *API) resellerPrices(w http.ResponseWriter, r *http.Request) {
	if _, x, ok := a.reseller(w, r); ok {
		a.replyPrices(w, r, x.ID)
	}
}

func (a *API) replyPrices(w http.ResponseWriter, r *http.Request, id int64) {
	answer, ok := a.panel(w, r, a.guard.Accounts().Prices, http.MethodGet, id, nil)
	if !ok {
		return
	}
	type row struct {
		ID           int            `json:"id"`
		Name         string         `json:"name"`
		DurationDays int            `json:"duration_days"`
		ListCredits  credit.Amount  `json:"list_credits"`
		ParentPrice  credit.Amount  `json:"parent_credits"`
		Credits      *credit.Amount `json:"credits"`
	}
	var got struct {
		Packages []row `json:"packages"`
		Addons   []row `json:"addons"`
	}
	if err := json.Unmarshal(answer, &got); err != nil {
		a.internal(w, r, err)
		return
	}
	out := make([]priceView, 0, len(got.Packages))
	for _, p := range got.Packages {
		out = append(out, priceView{PackageID: p.ID, Name: p.Name, DurationDays: p.DurationDays, ListCredits: p.ListCredits, ParentPrice: p.ParentPrice, Credits: p.Credits})
	}
	// add-ons on their own: a client that knows only packages does not take one for a package
	addons := make([]addonPriceView, 0, len(got.Addons))
	for _, p := range got.Addons {
		addons = append(addons, addonPriceView{AddonID: p.ID, Name: p.Name, ListCredits: p.ListCredits, ParentPrice: p.ParentPrice, Credits: p.Credits})
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"reseller_id": id, "prices": out, "addon_prices": addons})
}

// setResellerPrices replaces the account's prices: a package left out costs
// its own credits again. A price is at least 0.1 credit; one below what the
// caller pays is allowed (K-248). addon_prices does the same for add-ons;
// without it their prices stay as they are.
func (a *API) setResellerPrices(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Prices *[]struct {
			PackageID int           `json:"package_id"`
			Credits   credit.Amount `json:"credits"`
		} `json:"prices"`
		AddonPrices *[]struct {
			AddonID int           `json:"addon_id"`
			Credits credit.Amount `json:"credits"`
		} `json:"addon_prices"`
	}
	if !a.Decode(w, r, &in) {
		return
	}
	if in.Prices == nil { // a misspelt body must not clear every price
		a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "prices is required ([] clears them)")
		return
	}
	_, x, ok := a.reseller(w, r)
	if !ok {
		return
	}
	prices := map[int]credit.Amount{}
	for _, p := range *in.Prices {
		if _, dup := prices[p.PackageID]; dup || p.PackageID <= 0 {
			a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "each package_id once, a positive number")
			return
		}
		prices[p.PackageID] = p.Credits
	}
	body := map[string]any{"prices": prices}
	if in.AddonPrices != nil {
		addons := map[int]credit.Amount{}
		for _, p := range *in.AddonPrices {
			if _, dup := addons[p.AddonID]; dup || p.AddonID <= 0 {
				a.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "each addon_id once, a positive number")
				return
			}
			addons[p.AddonID] = p.Credits
		}
		body["addon_prices"] = addons
	}
	if _, ok := a.panel(w, r, a.guard.Accounts().SetPrices, http.MethodPut, x.ID, body); ok {
		a.replyPrices(w, r, x.ID)
	}
}

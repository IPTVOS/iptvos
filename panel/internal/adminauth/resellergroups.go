package adminauth

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Reseller groups, permissions (internally "rights") and prices (K-243 … K-246):
//
//	GET    /api/admin/reseller-groups            the groups (team)
//	POST   /api/admin/reseller-groups            create a group (team)
//	PUT    /api/admin/reseller-groups/{id}       change a group (team)
//	DELETE /api/admin/reseller-groups/{id}       delete a group without accounts (team)
//	GET    /api/admin/reseller-groups/creatable  the groups the caller may create accounts in
//	GET    /api/admin/accounts/{id}/permissions  group, override and effective rights, can_edit (whoever sees the account)
//	PUT    /api/admin/accounts/{id}/permissions  {group_id?, override?} (team or the account directly above)
//	GET    /api/admin/accounts/{id}/prices       {prices: {package id: credits}, packages: [...], can_edit} (whoever sees the account)
//	PUT    /api/admin/accounts/{id}/prices       replace them (team or the account directly above)
//	PUT    /api/admin/accounts/{id}/parent       {parent_id}: move one account (team)
//	POST   /api/admin/accounts/move              {ids, parent_id, dry_run}: move several, or show what would happen (team)
func (s *Service) registerResellerGroups(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/reseller-groups", s.Protect("viewer", s.listGroups))
	mux.HandleFunc("POST /api/admin/reseller-groups", s.Protect("viewer", s.createGroup))
	mux.HandleFunc("PUT /api/admin/reseller-groups/{id}", s.Protect("viewer", s.updateGroup))
	mux.HandleFunc("DELETE /api/admin/reseller-groups/{id}", s.Protect("viewer", s.deleteGroup))
	mux.HandleFunc("GET /api/admin/reseller-groups/creatable", s.ProtectAny(s.creatableGroups))
	mux.HandleFunc("GET /api/admin/accounts/{id}/permissions", s.ProtectAny(s.accountRights))
	mux.HandleFunc("PUT /api/admin/accounts/{id}/permissions", s.ProtectAny(s.setAccountRights))
	mux.HandleFunc("PUT /api/admin/accounts/{id}/parent", s.ProtectAny(s.moveAccount))
	mux.HandleFunc("POST /api/admin/accounts/move", s.ProtectAny(s.moveAccounts))
	mux.HandleFunc("GET /api/admin/accounts/{id}/prices", s.ProtectAny(s.accountPrices))
	mux.HandleFunc("PUT /api/admin/accounts/{id}/prices", s.ProtectAny(s.setAccountPrices))
}

// placeAccount checks who may create an account of role and puts a
// reseller account in the tree: the team anywhere (any group; without a
// group: the first group the parent may create, else the default group), a
// reseller only directly below itself, when it may create sub-resellers, in
// one of its sub_groups. Writes the refusal itself.
func (s *Service) placeAccount(w http.ResponseWriter, r *http.Request, p *Principal, role *string, parent **int64, group **int, dns *string) bool {
	if !p.IsStaff() && strings.TrimSpace(*dns) != "" {
		s.fail(w, r, http.StatusForbidden, "error.dns_inherited")
		return false
	}
	switch {
	case p.APIKey || p.Role == "owner":
	case (p.Role == "admin" || p.Role == "staff") && store.IsResellerRole(*role):
	case store.IsResellerRole(p.Role) && store.IsResellerRole(*role):
	default:
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return false
	}
	if !store.IsResellerRole(*role) {
		*parent, *group = nil, nil
		return true
	}
	ctx := r.Context()
	if p.IsStaff() {
		if *parent != nil {
			above, err := s.st.AdminByID(ctx, **parent)
			if err != nil || !store.IsResellerRole(above.Role) {
				s.fail(w, r, http.StatusBadRequest, "error.parent_required")
				return false
			}
			if *group == nil {
				if rights, err := s.st.EffectiveRights(ctx, above, s.TrialDefaults()); err == nil && len(rights.SubGroups) > 0 {
					*group = &rights.SubGroups[0]
				}
			}
		}
		if *group == nil {
			g, err := s.st.DefaultResellerGroup(ctx, s.registerGroup())
			if err != nil {
				s.internal(w, r, err)
				return false
			}
			*group = &g.ID
		}
	} else {
		id := p.ID()
		*parent, *dns = &id, ""
		rights, err := s.Rights(ctx, p)
		if err != nil {
			s.internal(w, r, err)
			return false
		}
		if !rights.CreateSubs {
			s.fail(w, r, http.StatusForbidden, "error.create_subs_off")
			return false
		}
		if *group == nil && len(rights.SubGroups) == 1 {
			*group = &rights.SubGroups[0]
		}
		if *group == nil || !rights.MaySubGroup(**group) {
			s.fail(w, r, http.StatusForbidden, "error.sub_group_not_allowed")
			return false
		}
	}
	if _, err := s.st.ResellerGroupByID(ctx, **group); err != nil {
		s.fail(w, r, http.StatusBadRequest, "error.group_not_found")
		return false
	}
	return true
}

func (s *Service) registerGroup() int {
	if s.set == nil {
		return 0
	}
	return s.set.Get().RegisterGroupID
}

// ---- groups ----------------------------------------------------------------

func (s *Service) listGroups(w http.ResponseWriter, r *http.Request) {
	list, err := s.st.ResellerGroups(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// groupInput reads and checks a group (writes the refusal itself). cur is
// the group as it is (nil: a new one): a caller that sends no notice keeps it.
func (s *Service) groupInput(w http.ResponseWriter, r *http.Request, cur *store.ResellerGroup) (store.GroupInput, bool) {
	var in struct {
		Name   string                     `json:"name"`
		Sort   int                        `json:"sort"`
		Color  string                     `json:"color"`
		Rights map[string]json.RawMessage `json:"permissions"`
		// The notice the group's accounts read in their panel ("" = none),
		// until a time (null: until it is taken away), dismissable unless false.
		Notice            *string    `json:"notice"`
		NoticeUntil       *time.Time `json:"notice_until"`
		NoticeDismissable *bool      `json:"notice_dismissable"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return store.GroupInput{}, false
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 60 {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "name: 1-60 characters")
		return store.GroupInput{}, false
	}
	if in.Color != "" && !colorRe.MatchString(in.Color) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "color: #rrggbb")
		return store.GroupInput{}, false
	}
	if in.Rights == nil {
		in.Rights = map[string]json.RawMessage{}
	}
	if !s.checkRights(w, r, in.Rights) {
		return store.GroupInput{}, false
	}
	out := store.GroupInput{Name: in.Name, Sort: in.Sort, Color: in.Color, Rights: in.Rights, NoticeDismissable: true}
	switch {
	case in.Notice != nil:
		out.Notice = strings.TrimSpace(*in.Notice)
		if utf8.RuneCountInString(out.Notice) > maxNotice {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "notice: up to "+strconv.Itoa(maxNotice)+" characters")
			return store.GroupInput{}, false
		}
		if out.Notice != "" {
			out.NoticeUntil, out.NoticeDismissable = in.NoticeUntil, in.NoticeDismissable == nil || *in.NoticeDismissable
		}
	case cur != nil:
		out.Notice, out.NoticeUntil, out.NoticeDismissable = cur.Notice, cur.NoticeUntil, cur.NoticeDismissable
	}
	return out, true
}

// maxNotice is the longest notice of a group, in characters.
const maxNotice = 1000

// checkRights validates rights (all keys optional) and that the groups and
// packages they name exist.
func (s *Service) checkRights(w http.ResponseWriter, r *http.Request, in map[string]json.RawMessage) bool {
	if msg := store.CheckRights(in, true); msg != "" {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", msg)
		return false
	}
	var ids []int
	if v, ok := in["sub_groups"]; ok && json.Unmarshal(v, &ids) == nil && len(ids) > 0 {
		missing, err := s.st.MissingGroups(r.Context(), ids)
		if err != nil {
			s.internal(w, r, err)
			return false
		}
		if len(missing) > 0 {
			s.fail(w, r, http.StatusBadRequest, "error.group_not_found")
			return false
		}
	}
	ids = nil
	if v, ok := in["packages"]; ok && json.Unmarshal(v, &ids) == nil && len(ids) > 0 {
		missing, err := s.st.MissingPackages(r.Context(), ids)
		if err != nil {
			s.internal(w, r, err)
			return false
		}
		if len(missing) > 0 {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "unknown package")
			return false
		}
	}
	return true
}

func (s *Service) createGroup(w http.ResponseWriter, r *http.Request) {
	in, ok := s.groupInput(w, r, nil)
	if !ok {
		return
	}
	g, err := s.st.CreateResellerGroup(r.Context(), in)
	if errors.Is(err, store.ErrConflict) {
		s.fail(w, r, http.StatusConflict, "error.group_exists")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.reseller_group_saved", "group", g.Name)
	httpx.JSON(w, http.StatusCreated, g)
}

func groupID(r *http.Request) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	return id, err == nil && id > 0
}

func (s *Service) updateGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "id")
		return
	}
	cur, err := s.st.ResellerGroupByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	in, ok := s.groupInput(w, r, cur)
	if !ok {
		return
	}
	g, err := s.st.UpdateResellerGroup(r.Context(), id, in)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	case errors.Is(err, store.ErrConflict):
		s.fail(w, r, http.StatusConflict, "error.group_exists")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if s.brands != nil {
		s.brands.Invalidate() // the permission "brand" may have changed
	}
	s.log.Info("log.reseller_group_saved", "group", g.Name)
	httpx.JSON(w, http.StatusOK, g)
}

func (s *Service) deleteGroup(w http.ResponseWriter, r *http.Request) {
	id, ok := groupID(r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "id")
		return
	}
	err := s.st.DeleteResellerGroup(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	case errors.Is(err, store.ErrInvalidRef):
		s.fail(w, r, http.StatusConflict, "error.group_has_accounts")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// creatableGroups: the groups the caller may create reseller accounts in
// (the team: all; a reseller: its sub_groups, none without create_subs).
func (s *Service) creatableGroups(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if !p.IsStaff() && !store.IsResellerRole(p.Role) {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	all, err := s.st.ResellerGroups(r.Context())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	type item struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Sort  int    `json:"sort"`
		Color string `json:"color"`
	}
	out := []item{}
	rights, err := s.Rights(r.Context(), p)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	for _, g := range all {
		if p.IsStaff() || rights.MaySubGroup(g.ID) {
			out = append(out, item{g.ID, g.Name, g.Sort, g.Color})
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// ---- rights of an account ----------------------------------------------------

// resellerTarget is the reseller account in the path that the caller manages
// (the team, or the account directly above it), or with readOnly one it
// sees (an account further above it, K-246).
func (s *Service) resellerTarget(w http.ResponseWriter, r *http.Request, readOnly bool) (*store.Admin, bool) {
	a, ok := s.target(w, r, readOnly)
	if !ok {
		return nil, false
	}
	if !store.IsResellerRole(a.Role) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "not a reseller account")
		return nil, false
	}
	return a, true
}

func (s *Service) rightsBody(r *http.Request, a *store.Admin) (map[string]any, error) {
	ctx := r.Context()
	eff, err := s.st.EffectiveRights(ctx, a, s.TrialDefaults())
	if err != nil {
		return nil, err
	}
	p := PrincipalFrom(ctx)
	body := map[string]any{"group_id": a.GroupID, "group_name": a.GroupName, "group_permissions": map[string]json.RawMessage{},
		"override": a.RightsOverride, "effective": eff, "parent": nil, "can_edit": canManage(p, a) && p.Role != "viewer"}
	// the names the form shows: every group, and the packages the caller may
	// hand on (the team: every enabled one; a reseller: its own)
	groups, err := s.st.ResellerGroups(ctx)
	if err != nil {
		return nil, err
	}
	type named struct {
		ID    int    `json:"id"`
		Name  string `json:"name"`
		Addon bool   `json:"addon,omitempty"` // an add-on: handed on like a package
	}
	gs := make([]named, 0, len(groups))
	for _, g := range groups {
		gs = append(gs, named{ID: g.ID, Name: g.Name})
	}
	pkgs, err := s.st.PackagesFor(ctx, p.Admin, s.TrialDefaults())
	if err != nil {
		return nil, err
	}
	ps := []named{}
	for _, pk := range pkgs {
		if !pk.IsTrial {
			ps = append(ps, named{ID: pk.ID, Name: pk.Name})
		}
	}
	// add-ons are handed on with the same permission; they are listed on
	// their own, so that nobody takes one for a package
	addons, err := s.st.AddonsFor(ctx, p.Admin, s.TrialDefaults())
	if err != nil {
		return nil, err
	}
	as := []named{}
	for _, pk := range addons {
		as = append(as, named{ID: pk.ID, Name: pk.Name, Addon: true})
	}
	body["groups"], body["packages"], body["addons"] = gs, ps, as
	// own: what its group and override give it before the account above caps
	// them (the form marks what the account above limits)
	chain, err := s.st.RightsChain(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	body["own"] = eff
	if len(chain) > 0 {
		body["own"] = store.ResolveRights(chain[len(chain)-1:], s.TrialDefaults())
	}
	if a.GroupID != nil {
		if g, err := s.st.ResellerGroupByID(ctx, *a.GroupID); err == nil {
			body["group_permissions"] = g.Rights
		}
	}
	if a.ParentID != nil && p.ID() != a.ID { // the limit the account cannot go beyond (its own rights already are within it)
		if above, err := s.st.AdminByID(ctx, *a.ParentID); err == nil {
			if up, err := s.st.EffectiveRights(ctx, above, s.TrialDefaults()); err == nil {
				body["parent"] = up
			}
		}
	}
	return body, nil
}

func (s *Service) accountRights(w http.ResponseWriter, r *http.Request) {
	a, ok := s.resellerTarget(w, r, true)
	if !ok {
		return
	}
	body, err := s.rightsBody(r, a)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, body)
}

func (s *Service) setAccountRights(w http.ResponseWriter, r *http.Request) {
	a, ok := s.resellerTarget(w, r, false)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	var in struct {
		GroupID  *int                        `json:"group_id"`
		Override *map[string]json.RawMessage `json:"override"` // replaces the override (only the keys set)
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	ctx := r.Context()
	if in.GroupID != nil && (a.GroupID == nil || *in.GroupID != *a.GroupID) {
		if !p.IsStaff() {
			rights, err := s.Rights(ctx, p)
			if err != nil {
				s.internal(w, r, err)
				return
			}
			if !rights.MaySubGroup(*in.GroupID) {
				s.fail(w, r, http.StatusForbidden, "error.sub_group_not_allowed")
				return
			}
		}
		if _, err := s.st.ResellerGroupByID(ctx, *in.GroupID); err != nil {
			s.fail(w, r, http.StatusBadRequest, "error.group_not_found")
			return
		}
	}
	if in.Override != nil {
		if *in.Override == nil {
			*in.Override = map[string]json.RawMessage{}
		}
		if !s.checkRights(w, r, *in.Override) {
			return
		}
	}
	if in.GroupID != nil {
		if err := s.st.SetAccountGroup(ctx, a.ID, *in.GroupID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if in.Override != nil {
		// the team: a team member in its own session, not one signed in as a reseller
		if err := s.st.SetRightsOverride(ctx, a.ID, *in.Override, p.IsStaff()); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	if s.brands != nil {
		s.brands.Invalidate() // the permission "brand" may have changed
	}
	s.log.Info("log.reseller_permissions_changed", "user", a.Username, "by", inviterName(p))
	updated, err := s.st.AdminByID(ctx, a.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	body, err := s.rightsBody(r, updated)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, body)
}

// moveAccount: PUT …/accounts/{id}/parent {parent_id} (null: top level), the
// team only. The accounts below it, its lines and its credits stay its own.
func (s *Service) moveAccount(w http.ResponseWriter, r *http.Request) {
	a, ok := s.resellerTarget(w, r, false)
	if !ok {
		return
	}
	p := PrincipalFrom(r.Context())
	if !p.IsStaff() {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in struct {
		ParentID json.RawMessage `json:"parent_id"`
	}
	var parent *int64
	if !decode(w, r, &in) || in.ParentID == nil || json.Unmarshal(in.ParentID, &parent) != nil {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "parent_id: an account or null")
		return
	}
	ctx, above := r.Context(), "–"
	if parent != nil {
		up, err := s.st.AdminByID(ctx, *parent)
		if err != nil || !store.IsResellerRole(up.Role) {
			s.fail(w, r, http.StatusBadRequest, "error.parent_required")
			return
		}
		above = up.Username
	}
	err := s.st.MoveAccount(ctx, a.ID, parent)
	switch {
	case errors.Is(err, store.ErrHasPlan):
		s.fail(w, r, http.StatusConflict, "error.move_has_plan")
		return
	case errors.Is(err, store.ErrInvalid):
		s.fail(w, r, http.StatusConflict, "error.move_below_itself")
		return
	case errors.Is(err, store.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, "error.not_found")
		return
	case err != nil:
		s.internal(w, r, err)
		return
	}
	if s.brands != nil {
		s.brands.Invalidate() // brand and domain come from above
	}
	if s.linesPaused != nil {
		s.linesPaused(ctx) // so do a pause and a suspended plan
	}
	s.log.Info("log.account_moved", "user", a.Username, "parent", above, "by", inviterName(p))
	updated, err := s.st.AdminByID(ctx, a.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, view(p, updated))
}

// maxMove is how many accounts one call moves.
const maxMove = 500

// moveAccounts: POST …/accounts/move {ids, parent_id, dry_run} – several
// accounts under parent_id (null: the top) in one transaction, each by the
// rules of the single move (store.MoveAccounts). An account that may not
// move stays and says why; with dry_run nothing changes and the answer is
// the preview.
func (s *Service) moveAccounts(w http.ResponseWriter, r *http.Request) {
	p := PrincipalFrom(r.Context())
	if !p.IsStaff() {
		s.fail(w, r, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in struct {
		IDs      []int64         `json:"ids"`
		ParentID json.RawMessage `json:"parent_id"`
		DryRun   bool            `json:"dry_run"`
	}
	var parent *int64
	if !decode(w, r, &in) || in.ParentID == nil || json.Unmarshal(in.ParentID, &parent) != nil {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "parent_id: an account or null")
		return
	}
	slices.Sort(in.IDs) // one order for every call: two of them never wait for each other
	in.IDs = slices.Compact(in.IDs)
	if len(in.IDs) == 0 || len(in.IDs) > maxMove {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "ids: 1 to "+strconv.Itoa(maxMove)+" accounts")
		return
	}
	ctx, above := r.Context(), "–"
	if parent != nil {
		up, err := s.st.AdminByID(ctx, *parent)
		if err != nil || !store.IsResellerRole(up.Role) {
			s.fail(w, r, http.StatusBadRequest, "error.parent_required")
			return
		}
		above = up.Username
	}
	list, err := s.st.MoveAccounts(ctx, in.IDs, parent, in.DryRun)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	moved := 0
	for _, m := range list {
		if m.Refused != "" {
			continue
		}
		moved++
		if !in.DryRun {
			s.log.Info("log.account_moved", "user", m.Username, "parent", above, "by", inviterName(p))
		}
	}
	if moved > 0 && !in.DryRun {
		if s.brands != nil {
			s.brands.Invalidate() // brand and domain come from above
		}
		if s.linesPaused != nil {
			s.linesPaused(ctx) // so do a pause and a suspended plan
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"accounts": list, "moved": moved, "refused": len(list) - moved, "dry_run": in.DryRun})
}

// ---- prices (K-245) ------------------------------------------------------------

// priceRow is a package the account may sell: the package's own credits,
// what the account above pays for it (top level: the package's credits) and
// the price set for the account (nil = the package's credits).
type priceRow struct {
	ID           int            `json:"id"`
	Name         string         `json:"name"`
	DurationDays int            `json:"duration_days"`
	ListCredits  credit.Amount  `json:"list_credits"`
	ParentPrice  credit.Amount  `json:"parent_credits"`
	Credits      *credit.Amount `json:"credits"`
	Addon        bool           `json:"addon"` // an add-on: the price is for a month
}

func (s *Service) accountPrices(w http.ResponseWriter, r *http.Request) {
	a, ok := s.resellerTarget(w, r, true)
	if !ok {
		return
	}
	ctx := r.Context()
	prices, err := s.st.ResellerPrices(ctx, a.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	var above *store.Admin
	if a.ParentID != nil {
		if above, err = s.st.AdminByID(ctx, *a.ParentID); err != nil {
			s.internal(w, r, err)
			return
		}
	}
	pkgs, err := s.st.PackagesFor(ctx, a, s.TrialDefaults()) // its own price in Credits
	if err != nil {
		s.internal(w, r, err)
		return
	}
	all, err := s.st.ListPackages(ctx, true)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	// the add-ons it may sell, after the packages: priced the same way
	addons, err := s.st.AddonsFor(ctx, a, s.TrialDefaults())
	if err != nil {
		s.internal(w, r, err)
		return
	}
	allAddons, err := s.st.ListAddons(ctx, false) // one that is switched off keeps its price, as an add-on's
	if err != nil {
		s.internal(w, r, err)
		return
	}
	pkgs, all = append(pkgs, addons...), append(all, allAddons...)
	isAddon := map[int]bool{}
	for _, p := range allAddons {
		isAddon[p.ID] = true
	}
	list := map[int]store.Package{}
	for _, p := range all {
		list[p.ID] = p
	}
	caller := PrincipalFrom(ctx)
	rows, addonRows := []priceRow{}, []priceRow{}
	for _, p := range pkgs {
		if p.IsTrial {
			continue
		}
		own := list[p.ID]
		row := priceRow{ID: p.ID, Name: p.Name, DurationDays: p.DurationDays, ListCredits: own.Credits, ParentPrice: own.Credits, Addon: p.IsAddon}
		if above != nil {
			if row.ParentPrice, err = s.st.PriceFor(ctx, above.ID, &own); err != nil {
				s.internal(w, r, err)
				return
			}
		}
		if c, ok := prices[p.ID]; ok {
			row.Credits = &c
		}
		if caller.ID() == a.ID { // its own prices: what it pays, nothing of the accounts above
			row.ListCredits, row.ParentPrice = p.Credits, p.Credits
		}
		if p.IsAddon {
			addonRows = append(addonRows, row)
		} else {
			rows = append(rows, row)
		}
	}
	// add-ons under keys of their own: a client that knows only packages
	// neither takes one for a package nor clears its price
	addonPrices := map[int]credit.Amount{}
	for id, c := range prices {
		if isAddon[id] {
			addonPrices[id] = c
			delete(prices, id)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"prices": prices, "packages": rows, "addon_prices": addonPrices, "addons": addonRows,
		"can_edit": canManage(caller, a) && caller.Role != "viewer"})
}

func (s *Service) setAccountPrices(w http.ResponseWriter, r *http.Request) {
	a, ok := s.resellerTarget(w, r, false)
	if !ok {
		return
	}
	var in struct {
		Prices map[int]credit.Amount `json:"prices"` // package id → credits (at least 0.1); a package left out costs its own credits
		// AddonPrices: the same for add-ons, a month. Absent: they stay as they are.
		AddonPrices *map[int]credit.Amount `json:"addon_prices"`
	}
	if !decode(w, r, &in) {
		s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "invalid JSON")
		return
	}
	all := maps.Clone(in.Prices)
	if all == nil {
		all = map[int]credit.Amount{}
	}
	var addonPrices map[int]credit.Amount
	if in.AddonPrices != nil {
		addonPrices = map[int]credit.Amount{}
		for id, c := range *in.AddonPrices {
			if _, dup := all[id]; dup {
				s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "an id is in prices and in addon_prices")
				return
			}
			all[id], addonPrices[id] = c, c
		}
	}
	ids := make([]int, 0, len(all))
	for id, c := range all {
		if c < credit.Min {
			// a price for an account below is at least 0.1 credit (the owner's decision of 19 Dec 2026)
			s.fail(w, r, http.StatusBadRequest, "error.price_min_credit")
			return
		}
		if c > credit.Whole(1_000_000) {
			s.fail(w, r, http.StatusBadRequest, "error.invalid_amount")
			return
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) > 0 {
		missing, err := s.st.MissingPackages(r.Context(), ids)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		if len(missing) > 0 {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "unknown package")
			return
		}
	}
	if err := s.st.SetPricesByKind(r.Context(), a.ID, in.Prices, addonPrices); err != nil {
		if errors.Is(err, store.ErrInvalidRef) {
			s.fail(w, r, http.StatusBadRequest, "error.bad_request", "detail", "prices takes packages, addon_prices takes add-ons")
			return
		}
		s.internal(w, r, err)
		return
	}
	s.log.Info("log.reseller_prices_changed", "user", a.Username, "by", inviterName(PrincipalFrom(r.Context())))
	if in.Prices == nil {
		in.Prices = map[int]credit.Amount{}
	}
	out := map[string]any{"prices": in.Prices}
	if addonPrices != nil {
		out["addon_prices"] = addonPrices
	}
	httpx.JSON(w, http.StatusOK, out)
}
